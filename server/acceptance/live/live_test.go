//go:build sessiontest

package live

import (
	"context"
	"encoding/json"
	. "github.com/Hex4C59/live-mesh/server/internal/processtest"
	"strings"
	"testing"
	"time"

	pb "github.com/Hex4C59/live-mesh/generated/go/client/v1"
	"github.com/coder/websocket"
	"google.golang.org/protobuf/proto"
)

func TestLivePreparingAC03AC19(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 18*time.Second)
	defer cancel()
	url, stop := StartServer(t, ctx, "-mock-media", "hold-ready")
	defer stop()
	a := StartConsole(t, ctx, url, TestToken)
	b := StartConsole(t, ctx, url, SecondToken)
	a.Send(t, "join 1001")
	a.Expect(t, "JOINED room-1", "self=A")
	a.Send(t, "start")
	a.Expect(t, "OP start L1 P1 PROCESSING", "live-1")
	a.Expect(t, "LIVE id=L1 phase=PREPARING", "revision=1")
	a.Expect(t, "ACCESS_GRANTED")
	b.Send(t, "join 1001")
	b.Expect(t, "JOINED room-1", "self=B", "phase=PREPARING", "id=L1")
	a.Expect(t, "SNAPSHOT", "revision=2 count=2")
	StopFirst(t, a, b, "revision=2")
	a.Send(t, "op P1")
	a.Expect(t, "OP start L1 P1 CANCELLED")
	b.Quit(t)
	a.Expect(t, "SNAPSHOT", "count=1")
	a.Quit(t)
}

func TestLiveNormalAC03AC06AC07(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 18*time.Second)
	defer cancel()
	url, stop := StartServer(t, ctx)
	defer stop()
	a := StartConsole(t, ctx, url, TestToken)
	b := StartConsole(t, ctx, url, SecondToken)
	a.Send(t, "join 1001")
	a.Expect(t, "JOINED room-1")
	b.Send(t, "join 1001")
	b.Expect(t, "JOINED room-1")
	a.Expect(t, "SNAPSHOT", "count=2")
	a.Send(t, "start")
	a.Expect(t, "OP start L1 P1 PROCESSING")
	for _, p := range []*Console{a, b} {
		p.Expect(t, "LIVE id=L1 phase=PREPARING", "revision=1")
	}
	a.Expect(t, "ACCESS_GRANTED")
	for _, p := range []*Console{a, b} {
		p.Expect(t, "LIVE id=L1 phase=LIVE", "revision=2")
	}
	ExpectGrant(t, b, "W1", "L1", "1")
	a.Send(t, "start")
	a.Expect(t, "OP start L1 P1 SUCCEEDED")
	b.Send(t, "stop L1")
	b.Expect(t, "REJECTED HOST_REQUIRED", "live-1")
	StopFirst(t, a, b, "revision=3")
	a.Send(t, "stop L1")
	a.Expect(t, "OP stop L1 S1 ")
	deadline := time.Now().Add(2 * time.Second)
	for {
		a.Send(t, "op S1")
		line := a.Expect(t, "OP stop L1 S1 ")
		if strings.Contains(line, " SUCCEEDED ") {
			break
		}
		if !strings.Contains(line, " PROCESSING ") || time.Now().After(deadline) {
			t.Fatal("revoke not confirmed")
		}
	}
	for _, p := range []*Console{a, b} {
		p.Send(t, "join 1001")
		p.Expect(t, "JOINED room-2", "revision=2 id=L1 phase=ENDED live_revision=3 count=2")
	}
	b.Quit(t)
	a.Expect(t, "SNAPSHOT", "count=1")
	a.Quit(t)
}

func TestLiveRestartAC12AC13AC14AC15AC23(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 22*time.Second)
	defer cancel()
	url, stop := StartServer(t, ctx, "-mock-media", "hold-revoke")
	defer stop()
	a := StartConsole(t, ctx, url, TestToken)
	b := StartConsole(t, ctx, url, SecondToken)
	for _, p := range []*Console{a, b} {
		p.Send(t, "join 1001")
		p.Expect(t, "JOINED room-1")
	}
	a.Expect(t, "SNAPSHOT", "count=2")
	for _, scene := range []struct{ id, op, preparing, live string }{
		{"L1", "P1", "revision=1", "revision=2"},
		{"L2", "P2", "revision=4", "revision=5"},
	} {
		a.Send(t, "start")
		a.Expect(t, "OP start "+scene.id+" "+scene.op+" PROCESSING")
		for _, p := range []*Console{a, b} {
			p.Expect(t, "LIVE id="+scene.id+" phase=PREPARING", scene.preparing)
		}
		a.Expect(t, "ACCESS_GRANTED")
		for _, p := range []*Console{a, b} {
			p.Expect(t, "LIVE id="+scene.id+" phase=LIVE", scene.live)
		}
		ExpectGrant(t, b, "W"+scene.id[1:], scene.id, "1")
		if scene.id == "L1" {
			StopFirst(t, a, b, "revision=3")
		}
	}
	b.Send(t, "op S1")
	b.Expect(t, "REJECTED HOST_REQUIRED live-1")
	a.Send(t, "stop L1")
	a.Expect(t, "OP stop L1 S1 PROCESSING live-4")
	a.Send(t, "stop L99")
	a.Expect(t, "REJECTED LIVE_NOT_FOUND", "live-5")
	a.Send(t, "op S99")
	a.Expect(t, "REJECTED OPERATION_NOT_FOUND live-6")
	// A second heartbeat crosses the revoke deadline without a fixed sleep.
	a.Expect(t, "PONG ping-1")
	a.Expect(t, "PONG ping-2")
	a.Send(t, "op S1")
	a.Expect(t, "OP stop L1 S1 PENDING live-7")
	a.Send(t, "op P2")
	a.Expect(t, "OP start L2 P2 SUCCEEDED live-8")
	b.Send(t, "join 1001")
	b.Expect(t, "JOINED room-2", "revision=2 id=L2 phase=LIVE live_revision=5 count=2")
	b.Quit(t)
	a.Expect(t, "SNAPSHOT", "count=1")
	a.Quit(t)
	logs := stop()
	want := map[string]string{"live-2": "L1 S1 PROCESSING", "live-3": "L2 P2 PROCESSING", "live-7": "L1 S1 PENDING", "live-8": "L2 P2 SUCCEEDED"}
	for _, line := range strings.Split(strings.TrimSpace(logs), "\n") {
		var row struct {
			Request   string `json:"request_id"`
			Live      string `json:"live_id"`
			Operation string `json:"operation_id"`
			Status    string
		}
		if err := json.Unmarshal([]byte(line), &row); err != nil {
			t.Fatal(err)
		}
		if expected, ok := want[row.Request]; ok && row.Live+" "+row.Operation+" "+row.Status == expected {
			delete(want, row.Request)
		}
	}
	if len(want) != 0 || strings.Contains(logs, "session_id") {
		t.Fatalf("unsafe or missing log correlations %v", want)
	}
}

func TestLiveReconnectAC16AC17(t *testing.T) {
	for _, tc := range []struct{ mode, phase, op string }{
		{"normal", "LIVE", "SUCCEEDED"},
		{"hold-ready", "PREPARING", "PROCESSING"},
	} {
		for _, exit := range []string{"leave", "quit", "kill"} {
			t.Run(tc.phase+"/"+exit, func(t *testing.T) {
				t.Parallel()
				ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
				defer cancel()
				url, stop := StartServer(t, ctx, "-mock-media", tc.mode)
				defer stop()
				a := StartConsole(t, ctx, url, TestToken)
				a.Send(t, "join 1001")
				a.Expect(t, "JOINED room-1", "count=1", "self=A")
				var b *Console
				if exit == "leave" {
					b = StartConsole(t, ctx, url, SecondToken)
					b.Send(t, "join 1001")
					b.Expect(t, "JOINED room-1", "count=2")
					a.Expect(t, "SNAPSHOT", "count=2")
				}
				a.Send(t, "start")
				a.Expect(t, "OP start L1 P1 PROCESSING")
				a.Expect(t, "LIVE id=L1 phase=PREPARING")
				a.Expect(t, "ACCESS_GRANTED")
				if b != nil {
					b.Expect(t, "LIVE id=L1 phase=PREPARING")
				}
				if tc.phase == "LIVE" {
					a.Expect(t, "LIVE id=L1 phase=LIVE")
					if b != nil {
						b.Expect(t, "LIVE id=L1 phase=LIVE")
						ExpectGrant(t, b, "W1", "L1", "1")
					}
				}
				switch exit {
				case "leave":
					a.Send(t, "leave 1001")
					a.Expect(t, "LEFT room-2")
					b.Expect(t, "SNAPSHOT", "count=1", "B VIEWER")
				case "quit":
					a.Quit(t)
				case "kill":
					if err := a.Cmd.Process.Kill(); err != nil {
						t.Fatal(err)
					}
					a.Cmd.Wait()
				}
				if exit != "leave" {
					a = StartConsole(t, ctx, url, TestToken)
				}
				a.Send(t, "stop L1")
				a.Expect(t, "REJECTED NOT_IN_ROOM")
				a.Send(t, "join 1001")
				a.Expect(t, "JOINED ", "id=L1 phase="+tc.phase, "A HOST")
				a.Send(t, "op P1")
				a.Expect(t, "OP start L1 P1 "+tc.op)
				a.Send(t, "stop L1")
				a.Expect(t, "OP stop L1 S1 PROCESSING")
				a.Expect(t, "LIVE id=L1 phase=ENDED")
				if b != nil {
					b.Expect(t, "SNAPSHOT", "count=2", "B VIEWER")
					b.Expect(t, "LIVE id=L1 phase=ENDED")
					b.Quit(t)
					a.Expect(t, "SNAPSHOT", "count=1")
				}
				a.Quit(t)
			})
		}
	}
}

func TestLivePeerAC20AC21AC24(t *testing.T) {
	for _, tc := range []struct{ mode, reason string }{
		{"lost-receipt", "LIVE_REQUEST_TIMEOUT"},
		{"no-pong", "HEARTBEAT_TIMEOUT"},
		{"wrong-session", "CORRELATION_MISMATCH"},
		{"bad-version", "INVALID_ENVELOPE"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(t.Context(), 22*time.Second)
			defer cancel()
			url, done := PeerServer(t, ctx, func(ctx context.Context, c *websocket.Conn, hello *pb.Envelope) {
				if err := Send(ctx, c, hello); err != nil {
					t.Error(err)
					return
				}
				started := false
				var revision uint64
				for {
					_, data, err := c.Read(ctx)
					if err != nil {
						return
					}
					var req pb.Envelope
					if proto.Unmarshal(data, &req) != nil || req.SessionId != hello.SessionId {
						t.Error("bad client envelope")
						return
					}
					res := &pb.Envelope{Version: 1, SessionId: hello.SessionId, RequestId: req.RequestId, RoomId: req.RoomId}
					switch {
					case req.GetAckEvents() != nil:
						if req.GetAckEvents().JoinedRevision != 1 {
							t.Error("wrong subscription")
						}
						continue
					case req.GetJoinRoom() != nil && !started:
						host := &pb.Member{UserId: "A", Nickname: "host", Role: pb.Role_HOST}
						res.EventSeq = 1
						res.Payload = &pb.Envelope_Joined{Joined: &pb.Joined{
							SelfUserId: "A", RoomTitle: "晚间直播", Roster: &pb.Roster{Revision: 1, Members: []*pb.Member{host}},
						}}
					case req.GetStartLive() != nil && !started:
						started = true
						if tc.mode == "lost-receipt" {
							continue
						}
						op := &pb.OperationStatus{LiveId: "L1", OperationId: "P1", Kind: pb.OperationKind_START, Status: pb.OperationState_PROCESSING}
						res.Payload = &pb.Envelope_OperationStatus{OperationStatus: op}
						if tc.mode == "wrong-session" {
							res.SessionId = "wrong"
						}
						if tc.mode == "bad-version" {
							res.Payload = &pb.Envelope_LiveSnapshot{LiveSnapshot: &pb.LiveSnapshot{LiveId: "L1", Phase: pb.LivePhase_PREPARING}}
						}
					case req.GetPing() != nil:
						if tc.mode == "no-pong" {
							revision++
							phase := pb.LivePhase_PREPARING
							if revision > 1 {
								phase = pb.LivePhase_LIVE
							}
							res.RequestId = "live-event"
							res.EventSeq = revision + 1
							res.RoomId = 1001
							res.Payload = &pb.Envelope_LiveSnapshot{LiveSnapshot: &pb.LiveSnapshot{LiveId: "L1", Revision: revision, Phase: phase}}
						} else {
							res.Payload = &pb.Envelope_Pong{Pong: &pb.Pong{}}
						}
					default:
						t.Error("unexpected or replayed business command")
						return
					}
					if err := Send(ctx, c, res); err != nil {
						t.Error(err)
						return
					}
				}
			})
			p := StartConsole(t, ctx, url, TestToken)
			p.Send(t, "join 1001")
			p.Expect(t, "JOINED room-1")
			// The first periodic Ping must be strictly inside the command's deadline.
			if tc.mode == "lost-receipt" {
				time.Sleep(time.Second)
			}
			p.Send(t, "start")
			switch tc.mode {
			case "lost-receipt":
				p.Send(t, "stop L1")
				p.Expect(t, "REJECTED ROOM_REQUEST_PENDING")
				p.Expect(t, "PONG ping-1")
			case "no-pong":
				p.Expect(t, "OP start L1 P1 PROCESSING")
				p.Expect(t, "LIVE id=L1 phase=PREPARING")
				p.Expect(t, "LIVE id=L1 phase=LIVE")
				p.Expect(t, "RECONNECTING", "HEARTBEAT_TIMEOUT", "attempt=1")
				p.Quit(t)
				select {
				case <-done:
				case <-ctx.Done():
					t.Fatal("controlled peer still running")
				}
				return
			}
			for line := range p.Lines {
				if strings.HasPrefix(line, "COMMAND ") {
					continue
				}
				t.Errorf("unexpected client output: %s", line)
			}
			if p.Cmd.Wait() == nil || strings.TrimSpace(p.Stderr.String()) != "DISCONNECTED "+tc.reason {
				t.Errorf("expected disconnect with %s", tc.reason)
			}
			select {
			case <-done:
			case <-ctx.Done():
				t.Fatal("controlled peer still running")
			}
		})
	}
}
