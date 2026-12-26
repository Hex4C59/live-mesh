//go:build rtc_it

package media

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	pb "github.com/Hex4C59/live-mesh/generated/go/client/v1"
	. "github.com/Hex4C59/live-mesh/server/internal/processtest"
	"github.com/coder/websocket"
	"google.golang.org/protobuf/proto"
)

type itWSClient struct {
	t         *testing.T
	conn      *websocket.Conn
	sessionID string
	requestID int
	joined    uint64
}

func joinRTCClient(t *testing.T, ctx context.Context, wsURL, credential, user string) *itWSClient {
	t.Helper()
	c := &itWSClient{t: t, conn: TestDial(t, ctx, wsURL)}
	login := &pb.Envelope{Version: 1, RequestId: "connect", Payload: &pb.Envelope_Connect{Connect: &pb.Connect{Credential: credential}}}
	if err := Send(ctx, c.conn, login); err != nil {
		t.Fatal(err)
	}
	c.sessionID = c.expect("login", func(e *pb.Envelope) bool { return e.GetConnected() != nil }).SessionId
	c.send(&pb.Envelope{Payload: &pb.Envelope_JoinRoom{JoinRoom: &pb.JoinRoom{}}})
	joined := c.expect("join", func(e *pb.Envelope) bool { return e.GetJoined() != nil }).GetJoined()
	if joined.SelfUserId != user {
		t.Fatal("wrong RTC test identity")
	}
	c.joined = joined.Roster.Revision
	if user != "A" {
		c.expect("watch", func(e *pb.Envelope) bool {
			return e.GetWatchChanged().GetStatus().GetState() == pb.WatchState_WATCH_GRANTED
		})
	}
	return c
}

func (c *itWSClient) send(e *pb.Envelope) {
	c.t.Helper()
	c.requestID++
	e.Version, e.SessionId, e.RoomId = 1, c.sessionID, 1001
	e.RequestId = fmt.Sprintf("it-req-%d", c.requestID)
	ctx, cancel := context.WithTimeout(c.t.Context(), 3*time.Second)
	defer cancel()
	if err := Send(ctx, c.conn, e); err != nil {
		c.t.Fatal(err)
	}
}

func (c *itWSClient) expect(label string, matches func(*pb.Envelope) bool) *pb.Envelope {
	c.t.Helper()
	ctx, cancel := context.WithTimeout(c.t.Context(), 8*time.Second)
	defer cancel()
	for {
		_, data, err := c.conn.Read(ctx)
		if err != nil {
			c.t.Fatalf("reading %s: %v", label, err)
		}
		var msg pb.Envelope
		if err := proto.Unmarshal(data, &msg); err != nil || msg.GetError() != nil {
			c.t.Fatalf("invalid response waiting for %s (%s)", label, msg.GetError().GetCode())
		}
		if c.sessionID != "" && (msg.SessionId != c.sessionID || msg.RoomId != 1001) {
			c.t.Fatalf("wrong connection or room for %s", label)
		}
		if matches(&msg) {
			return &msg
		}
		if u := msg.GetMicUpdated(); u.GetAccess() != "" || u.GetSubscribeAccess() != "" {
			c.t.Fatalf("unexpected private grant while waiting for %s", label)
		}
	}
}

func (c *itWSClient) activeMic(live, app string) *pb.MicUpdated {
	c.t.Helper()
	e := c.expect("private ACTIVE", func(e *pb.Envelope) bool {
		return e.GetMicUpdated().GetStatus().GetState() == pb.MicState_MIC_ACTIVE
	})
	u := e.GetMicUpdated()
	if e.EventSeq != 0 || u.JoinedRevision != c.joined || u.Status.UserId != "B" || u.Status.LiveId != live || u.Status.ApplicationId != app {
		c.t.Fatal("private grant did not match current seat and membership")
	}
	return u
}

func (c *itWSClient) expectSeat(live, guest string) {
	c.t.Helper()
	e := c.expect("public seat", func(e *pb.Envelope) bool { return e.GetMicChanged() != nil })
	if seat := e.GetMicChanged(); e.EventSeq == 0 || seat.LiveId != live || seat.UserId != guest {
		c.t.Fatal("unexpected public seat")
	}
}

func (c *itWSClient) waitMicRevoked(app string) {
	c.t.Helper()
	for deadline := time.Now().Add(8 * time.Second); ; {
		query := &pb.Envelope{Payload: &pb.Envelope_MicQuery{MicQuery: &pb.GetMicStatus{ApplicationId: app}}}
		c.send(query)
		result := c.expect("mic revoke", func(e *pb.Envelope) bool { return e.RequestId == query.RequestId }).GetMicStatus()
		if result.GetApplicationId() != app || result.GetState() != pb.MicState_MIC_ENDED || result.Revoke == pb.OperationState_FAILED {
			c.t.Fatal("unexpected mic termination or revocation result")
		}
		if result.Revoke == pb.OperationState_SUCCEEDED {
			return
		}
		if time.Now().After(deadline) {
			c.t.Fatal("mic leave did not confirm revocation")
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func startRTCBackend(t *testing.T) (*rtcRelay, context.Context, string, func() string) {
	t.Helper()
	// Keep the rtc_it runner's existing environment contract and reuse the schema
	// isolation and process lifecycle of the other black-box acceptance suites.
	if os.Getenv("LIVEMESH_TEST_DATABASE_URL") == "" {
		t.Setenv("LIVEMESH_TEST_DATABASE_URL", os.Getenv("LIVEMESH_DATABASE_URL"))
	}
	for name, rel := range map[string]string{"LIVEMESH_SERVER": "out/livemesh.exe", "LIVEMESH_CLIENT": "client/build/live_mesh_client.exe"} {
		if os.Getenv(name) == "" {
			bin, err := filepath.Abs(filepath.Join("..", "..", "..", rel))
			if err != nil {
				t.Fatal(err)
			}
			t.Setenv(name, bin)
		}
	}
	relay := startRTCRelay(t)
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	t.Cleanup(cancel)
	wsURL, stop := StartConfigured(t, ctx, ServiceDatabase(t), true,
		[]string{"LIVEMESH_MEDIA_CONTROL_TOKEN=" + relay.token}, "-media-provider=streamrelay",
		"-publish-base="+relay.rtmp, "-play-base="+relay.http, "-media-control-url="+relay.control, "-rtc-url="+relay.rtc)
	return relay, ctx, wsURL, stop
}

func TestStreamRelayRTCMicJointAC135(t *testing.T) {
	relay, ctx, wsURL, stop := startRTCBackend(t)
	// A's test session receives its own private grants, never a console dump or B's subscription.
	host := joinRTCClient(t, ctx, wsURL, TestToken, "A")
	host.send(&pb.Envelope{CommandId: hexCmd(1), Payload: &pb.Envelope_StartLive{StartLive: &pb.StartLive{}}})
	grant := host.expect("RTMP publish access", func(e *pb.Envelope) bool { return e.GetPublishAccess() != nil }).GetPublishAccess()
	live := grant.LiveId
	if !strings.HasPrefix(grant.Access, relay.rtmp+"/") || live == "" {
		t.Fatal("missing authorized RTMP target")
	}
	publisher := exec.CommandContext(ctx, Executable(t, "LIVEMESH_CLIENT"), "--publish", grant.Access,
		"--video", "synthetic", "--audio", "synthetic", "--headless", "--duration-ms", "60000")
	publisher.Env = ChildEnv()
	var console bytes.Buffer
	publisher.Stdout, publisher.Stderr = &console, &console
	if err := publisher.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if publisher.ProcessState == nil {
			_ = publisher.Process.Kill()
			_ = publisher.Wait()
		}
		relay.checkLogs(t, console.String())
	})
	host.expect("LIVE", func(e *pb.Envelope) bool {
		return e.GetLiveSnapshot().GetLiveId() == live && e.GetLiveSnapshot().GetPhase() == pb.LivePhase_LIVE
	})
	t.Log("Windows synthetic RTMP reached LIVE")
	guest := joinRTCClient(t, ctx, wsURL, SecondToken, "B")
	observer := joinRTCClient(t, ctx, wsURL, ThirdToken, "C")

	approve := func(n int) (string, rtcGrants) {
		t.Helper()
		guest.send(&pb.Envelope{CommandId: hexCmd(n), Payload: &pb.Envelope_ApplyMic{ApplyMic: &pb.ApplyMic{LiveId: live}}})
		app := host.expect("mic request", func(e *pb.Envelope) bool { return e.GetMicRequested() != nil }).GetMicRequested().Status.ApplicationId
		host.send(&pb.Envelope{CommandId: hexCmd(n + 1), Payload: &pb.Envelope_DecideMic{DecideMic: &pb.DecideMic{
			LiveId: live, ApplicationId: app, Decision: pb.MicDecision_MIC_APPROVE,
		}}})
		b := guest.activeMic(live, app)
		host.expectSeat(live, "B")
		a := host.activeMic(live, app)
		observer.expectSeat(live, "B")
		if b.SubscribeAccess != "" || a.Access != "" || !proto.Equal(a.Status, b.Status) {
			t.Fatal("RTC grant delivered to the wrong role or seat")
		}
		return app, relay.grants(t, b.Access, a.SubscribeAccess)
	}
	app, first := approve(2)
	received := make(chan string, 1)
	go func() { received <- relay.peer("recv", first.listen, "--count", "3", "--timeout-ms", "6000") }()
	for deadline := time.Now().Add(5 * time.Second); ; {
		if s, ok := relay.sessions(first.key); ok && s.Subscribers == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("host subscriber did not attach")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if relay.peer("send", first.publish, "--count", "5", "--interval-ms", "50") != "SENT 5" || <-received != "RECEIVED 3" {
		t.Fatal("failed real RTP forwarding between independent grants")
	}
	t.Log("B publish only, A listen only, C public seat; RECEIVED 3")
	guest.send(&pb.Envelope{CommandId: hexCmd(4), Payload: &pb.Envelope_LeaveMic{LeaveMic: &pb.LeaveMic{LiveId: live, ApplicationId: app}}})
	host.expectSeat(live, "")
	observer.expectSeat(live, "")
	guest.waitMicRevoked(app)
	relay.requireRevoked(t, first)
	t.Log("RevokeMic SUCCEEDED; both HELLO_DENIED; endpoints cleared")

	app2, second := approve(5)
	host.send(&pb.Envelope{Payload: &pb.Envelope_LeaveRoom{LeaveRoom: &pb.LeaveRoom{}}})
	host.expect("host left", func(e *pb.Envelope) bool { return e.GetLeft() != nil })
	host.send(&pb.Envelope{Payload: &pb.Envelope_JoinRoom{JoinRoom: &pb.JoinRoom{}}})
	rejoin := host.expect("host rejoin", func(e *pb.Envelope) bool { return e.GetJoined() != nil }).GetJoined()
	host.joined = rejoin.Roster.Revision
	managed := host.activeMic(live, app2)
	if app2 == app || rejoin.GetMic().GetUserId() != "B" || managed.Access != "" || managed.SubscribeAccess != "" {
		t.Fatal("host rejoin must keep the seat but not reissue access")
	}
	if relay.peer("recv", second.listen, "--count", "0") != "RECEIVED 0" || relay.peer("send", second.publish, "--count", "1") != "SENT 1" {
		t.Fatal("host departure unexpectedly revoked a ticket for an active guest")
	}
	host.send(&pb.Envelope{CommandId: hexCmd(7), Payload: &pb.Envelope_LeaveMic{LeaveMic: &pb.LeaveMic{LiveId: live, ApplicationId: app2}}})
	host.expectSeat(live, "")
	observer.expectSeat(live, "")
	guest.waitMicRevoked(app2)
	relay.requireRevoked(t, second)
	t.Log("Host returned without a new credential; host removal revoked both tickets")

	app3, third := approve(8)
	guest.conn.CloseNow()
	host.expectSeat(live, "")
	observer.expectSeat(live, "")
	host.waitMicRevoked(app3)
	relay.requireRevoked(t, third)
	t.Log("Guest disconnect revoked both tickets")
	guest = joinRTCClient(t, ctx, wsURL, SecondToken, "B")
	_, last := approve(10)
	if relay.peer("recv", last.listen, "--count", "0") != "RECEIVED 0" || relay.peer("send", last.publish, "--count", "1") != "SENT 1" {
		t.Fatal("new mic grants not usable after previous leave")
	}
	host.send(&pb.Envelope{CommandId: hexCmd(12), Payload: &pb.Envelope_StopLive{StopLive: &pb.StopLive{LiveId: live}}})
	op := host.expect("stop", func(e *pb.Envelope) bool { return e.GetOperationStatus().GetKind() == pb.OperationKind_STOP }).GetOperationStatus()
	for _, c := range []*itWSClient{host, guest, observer} {
		c.expect("ENDED", func(e *pb.Envelope) bool { return e.GetLiveSnapshot().GetPhase() == pb.LivePhase_ENDED })
	}
	for deadline := time.Now().Add(8 * time.Second); op.Status != pb.OperationState_SUCCEEDED; {
		if time.Now().After(deadline) || op.Status == pb.OperationState_FAILED {
			t.Fatal("stop did not confirm revocation")
		}
		host.send(&pb.Envelope{Payload: &pb.Envelope_GetOperation{GetOperation: &pb.GetOperation{OperationId: op.OperationId}}})
		op = host.expect("stop revoke", func(e *pb.Envelope) bool { return e.GetOperationStatus().GetOperationId() == op.OperationId }).GetOperationStatus()
		if op.Status != pb.OperationState_SUCCEEDED {
			time.Sleep(100 * time.Millisecond)
		}
	}
	relay.requireRevoked(t, last)
	t.Log("RevokeLive SUCCEEDED; both HELLO_DENIED; endpoints cleared")
	for _, c := range []*itWSClient{guest, observer, host} {
		c.conn.CloseNow()
	}
	relay.checkLogs(t, stop())
}

// Exercise the product sessions as well as the wire-level assertions in AC-135.
// No credential is extracted from the Windows clients or their console output.
func TestStreamRelayWindowsMicDeliveryAC149AC151AC152(t *testing.T) {
	relay, ctx, wsURL, stop := startRTCBackend(t)
	host := StartConsole(t, ctx, wsURL, TestToken, "--auto-access", "--headless", "--video", "synthetic", "--audio", "synthetic")
	guest := StartConsole(t, ctx, wsURL, SecondToken)
	// Auto-publishing interleaves redacted media lifecycle lines with control replies.
	waitHost := func(prefix string) {
		t.Helper()
		deadline := time.After(12 * time.Second)
		for {
			select {
			case line, ok := <-host.Lines:
				if !ok || strings.HasPrefix(line, "REJECTED") || strings.HasPrefix(line, "RECONNECTING") {
					t.Fatalf("host failed while waiting for %s", prefix)
				}
				relay.checkLogs(t, line)
				if strings.HasPrefix(line, prefix) {
					return
				}
			case <-deadline:
				t.Fatalf("no host output for %s", prefix)
			}
		}
	}
	host.Send(t, "join 1001")
	waitHost("JOINED")
	host.Send(t, "start")
	waitHost("PUBLISH_STARTED")
	waitHost("LIVE id=L1 phase=LIVE")
	guest.Send(t, "join 1001")
	guest.Expect(t, "JOINED", "self=B")
	ExpectGrant(t, guest, "W1", "L1", "1")
	guest.Send(t, "mic-apply L1")
	guest.Expect(t, "MOCK_MIC Q1 L1 WAITING")
	waitHost("MOCK_MIC Q1 L1 WAITING")
	host.Send(t, "mic-approve L1 Q1")
	waitHost("MOCK_MIC Q1 L1 RESERVED")
	waitHost("MOCK_SEAT L1 guest=B")
	waitHost("MOCK_MIC Q1 L1 ACTIVE")
	guest.Expect(t, "MOCK_MIC Q1 L1 RESERVED")
	guest.Expect(t, "MOCK_MIC Q1 L1 ACTIVE")
	guest.Expect(t, "MOCK_SEAT L1 guest=B")
	host.Send(t, "leave 1001")
	waitHost("LEFT")
	guest.Expect(t, "SNAPSHOT", "count=1")
	host.Send(t, "join 1001")
	waitHost("JOINED")
	waitHost("MOCK_MIC Q1 L1 ACTIVE")
	guest.Expect(t, "SNAPSHOT", "count=2")
	host.Send(t, "mic-leave L1 Q1")
	waitHost("MOCK_MIC Q1 L1 ENDED")
	guest.Expect(t, "MOCK_SEAT L1 guest=empty")
	guest.Expect(t, "MOCK_MIC Q1 L1 ENDED", "REMOVED")
	guest.Send(t, "watch-status W1")
	guest.Expect(t, "WATCH W1 L1 GRANTED")
	host.Send(t, "stop L1")
	waitHost("LIVE id=L1 phase=ENDED")
	guest.Expect(t, "LIVE id=L1 phase=ENDED")
	guest.Quit(t)
	host.Send(t, "quit")
	waitHost("CLOSED")
	if err := host.Cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	relay.checkLogs(t, host.Stderr.String(), guest.Stderr.String(), stop())
}

func hexCmd(n int) string { return fmt.Sprintf("%032x", n) }
