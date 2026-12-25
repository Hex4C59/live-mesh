//go:build sessiontest

package recovery

import (
	"context"
	. "github.com/Hex4C59/live-mesh/server/internal/processtest"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	pb "github.com/Hex4C59/live-mesh/generated/go/client/v1"
	"github.com/Hex4C59/live-mesh/server/internal/gateway"
	"github.com/Hex4C59/live-mesh/server/internal/testdb"
	"github.com/coder/websocket"
	"google.golang.org/protobuf/proto"
)

// The two halves can be interrupted independently. No protocol fields or
// tokens are synthesized by this proxy.
func TestRecoveryWindowsAC20AC23AC26AC33AC36AC37AC42(t *testing.T) {
	for _, takeover := range []bool{false, true} {
		t.Run(map[bool]string{true: "takeover", false: "drop"}[takeover], func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			url, stop := StartTestServer(t, ctx, true, "-mock-rtc", "normal")
			defer stop()
			a := StartConsole(t, ctx, url, TestToken)
			a.Send(t, "join 1001")
			a.Expect(t, "JOINED")
			a.Send(t, "start")
			a.Expect(t, "OP start")
			a.Expect(t, "LIVE id=L1 phase=PREPARING")
			a.Expect(t, "ACCESS_GRANTED")
			a.Expect(t, "LIVE id=L1 phase=LIVE")
			via, links := ProxyRecovery(t, ctx, url)
			b := StartConsole(t, ctx, via, SecondToken)
			link := <-links
			b.Send(t, "join 1001 小林")
			b.Expect(t, "JOINED", "小林")
			a.Expect(t, "SNAPSHOT", "count=2")
			ExpectGrant(t, b, "W1", "L1", "1")
			c := StartConsole(t, ctx, url, ThirdToken)
			c.Send(t, "join 1001")
			c.Expect(t, "JOINED")
			ExpectGrant(t, c, "W2", "L1", "1")
			for _, p := range []*Console{a, b} {
				p.Expect(t, "SNAPSHOT", "count=3")
			}
			since := time.Now()
			expected := "from=6 to=7 count=2"
			seat := "mock_seat=empty"
			if !takeover {
				ApplyMic(t, a, b, "Q1", "B")
				ApproveMic(t, a, b, "Q1")
				for _, p := range []*Console{a, b} {
					p.Expect(t, "MOCK_MIC Q1 L1 ACTIVE")
				}
				for _, p := range []*Console{a, b, c} {
					p.Expect(t, "MOCK_SEAT L1 guest=B")
				}
				link.Up.Close()
				for _, p := range []*Console{a, c} {
					p.Expect(t, "MOCK_SEAT L1 guest=empty")
				}
				a.Expect(t, "MOCK_MIC Q1 L1 ENDED", "DEPARTED")
				for _, p := range []*Console{a, c} {
					p.Expect(t, "SNAPSHOT", "count=2")
				}
				ApplyMic(t, a, c, "Q2", "C")
				ApproveMic(t, a, c, "Q2")
				for _, p := range []*Console{a, c} {
					p.Expect(t, "MOCK_MIC Q2 L1 ACTIVE")
					p.Expect(t, "MOCK_SEAT L1 guest=C")
				}
				expected = "from=7 to=10 count=4"
				seat = "mock_seat=C"
			}
			link.Down.Close()
			b.Expect(t, "RECONNECTING", "attempt=1")
			b.Expect(t, "SESSION_RESUMED")
			b.Expect(t, "RECOVERED mode=REPLAY", expected, seat, "小林", "self=B")
			ExpectGrant(t, b, "W1", "L1", "2")
			link.Up.Close()
			for _, p := range []*Console{a, c} {
				if takeover {
					p.Expect(t, "SNAPSHOT", "count=2")
				}
				p.Expect(t, "SNAPSHOT", "count=3")
			}
			if time.Since(since) >= 5*time.Second {
				t.Fatal("control stalled")
			}
			t.Logf("B pid=%d controls including recovery %v", b.Cmd.Process.Pid, time.Since(since))
			if takeover {
				ApplyMic(t, a, c, "Q1", "C")
				a.Send(t, "mic-reject L1 Q1")
				for _, p := range []*Console{a, c} {
					p.Expect(t, "MOCK_MIC Q1 L1 ENDED")
				}
			} else {
				b.Send(t, "mic-apply L1")
				b.Expect(t, "REJECTED MIC_FULL")
				c.Send(t, "mic-leave L1 Q2")
				for _, p := range []*Console{a, b, c} {
					p.Expect(t, "MOCK_SEAT L1 guest=empty")
				}
				for _, p := range []*Console{a, c} {
					p.Expect(t, "MOCK_MIC Q2 L1 ENDED", "LEFT")
				}
			}
			a.Send(t, "stop L1")
			a.Expect(t, "OP stop L1")
			for _, p := range []*Console{a, b, c} {
				p.Expect(t, "LIVE id=L1 phase=ENDED")
			}
			b.Quit(t)
			for _, p := range []*Console{a, c} {
				p.Expect(t, "SNAPSHOT", "count=2")
			}
			c.Quit(t)
			a.Expect(t, "SNAPSHOT", "count=1")
			a.Quit(t)
			if !strings.Contains(stop(), "RESUMED") {
				t.Fatal("missing resume evidence")
			}
		})
	}
}
func TestRecoveryClockAC18AC34AC35AC37AC41AC42(t *testing.T) {
	for _, delta := range []time.Duration{12 * time.Second, 35 * time.Second, time.Minute} {
		t.Run(delta.String(), func(t *testing.T) {
			var shift atomic.Int64
			s, err := gateway.NewRecoveryFixture(func() time.Time { return time.Now().Add(time.Duration(shift.Load())) }, gateway.Credentials{"A": TestToken, "B": SecondToken, "C": ThirdToken}, slog.New(slog.NewJSONHandler(io.Discard, nil)))
			if err != nil {
				t.Fatal(err)
			}
			l, err := gateway.Listen("127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			serving, shutdown := context.WithCancel(ctx)
			done := make(chan error, 1)
			go func() { done <- s.Serve(serving, l) }()
			defer func() {
				shutdown()
				select {
				case err := <-done:
					if err != nil {
						t.Error(err)
					}
				case <-time.After(5 * time.Second):
					t.Error("shutdown blocked")
				}
			}()
			url := "ws://" + l.Addr().String() + "/ws"
			a := StartConsole(t, ctx, url, TestToken)
			a.Send(t, "join 1001")
			a.Expect(t, "JOINED")
			a.Send(t, "start")
			a.Expect(t, "OP start")
			a.Expect(t, "LIVE id=L1 phase=PREPARING")
			a.Expect(t, "ACCESS_GRANTED")
			a.Expect(t, "LIVE id=L1 phase=LIVE")
			via, links := ProxyRecovery(t, ctx, url)
			b := StartConsole(t, ctx, via, SecondToken)
			link := <-links
			b.Send(t, "join 1001")
			b.Expect(t, "JOINED")
			a.Expect(t, "SNAPSHOT", "count=2")
			ExpectGrant(t, b, "W1", "L1", "1")
			link.Up.Close()
			a.Expect(t, "SNAPSHOT", "count=1")
			shift.Store(int64(delta))
			link.Down.Close()
			b.Expect(t, "RECONNECTING", "attempt=1")
			if delta == time.Minute {
				for line := range b.Lines {
					t.Errorf("unexpected auto login %q", line)
				}
				if b.Cmd.Wait() == nil || strings.TrimSpace(b.Stderr.String()) != "DISCONNECTED REAUTH_REQUIRED" {
					t.Fatal("expired session not rejected")
				}
				return
			}
			b.Expect(t, "SESSION_RESUMED")
			if delta >= 30*time.Second {
				b.Expect(t, "RECOVERED mode=SNAPSHOT seq=6")
			} else {
				b.Expect(t, "RECOVERED mode=REPLAY from=5 to=6 count=2")
			}
			ExpectGrant(t, b, "W2", "L1", "1")
			b.Quit(t)
			a.Expect(t, "SNAPSHOT", "count=2")
			a.Expect(t, "SNAPSHOT", "count=1")
			a.Quit(t)
		})
	}
}
func TestRecoveryBudgetsAC23AC24AC25AC29AC40(t *testing.T) {
	for _, mode := range []string{"retry", "busy", "lost", "quit", "exhaust"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(t.Context(), 14*time.Second)
			defer cancel()
			var calls atomic.Int32
			token := strings.Repeat("Q", 32)
			peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				n := calls.Add(1)
				if n > 1 && mode == "busy" {
					w.Header().Set("Retry-After", "1")
					w.WriteHeader(429)
					return
				}
				if n > 1 && (mode == "exhaust" || mode == "retry" && n == 2) {
					c, _, err := w.(http.Hijacker).Hijack()
					if err == nil {
						c.Close()
					}
					return
				}
				c, err := websocket.Accept(w, r, nil)
				if err != nil {
					t.Error(err)
					return
				}
				defer c.CloseNow()
				var m pb.Envelope
				read := func() bool { _, data, err := c.Read(ctx); return err == nil && proto.Unmarshal(data, &m) == nil }
				if !read() {
					t.Error("missing auth")
					return
				}
				res := &pb.Envelope{Version: 1, RequestId: m.RequestId, SessionId: "first"}
				if n == 1 {
					if m.GetConnect().GetCredential() != TestToken {
						t.Error("expected login")
					}
					res.Payload = &pb.Envelope_Connected{Connected: &pb.Connected{HeartbeatIntervalMs: 5000, ResumeCredential: []byte(token)}}
					if Send(ctx, c, res) != nil || !read() || m.GetJoinRoom() == nil {
						t.Error("expected join")
					}
					return
				}
				if string(m.GetResume().GetResumeCredential()) != token || m.GetResume().GetPreviousSessionId() != "first" || m.GetResume().GetCursor() != nil {
					t.Error("invalid resume")
				}
				if mode == "lost" {
					return
				}
				res.SessionId = "second"
				res.Payload = &pb.Envelope_Resumed{Resumed: &pb.Resumed{HeartbeatIntervalMs: 5000, ResumeCredential: []byte(strings.Repeat("R", 32))}}
				if Send(ctx, c, res) != nil {
					t.Error("resume failed")
				}
				if read() && m.GetPing() == nil {
					t.Error("unknown operation replayed")
				}
			}))
			defer peer.Close()
			b := StartConsole(t, ctx, "ws"+strings.TrimPrefix(peer.URL, "http")+"/ws", TestToken)
			b.Send(t, "join 1001")
			b.Expect(t, "REJECTED RESULT_UNKNOWN")
			b.Expect(t, "RECONNECTING", "attempt=1")
			switch mode {
			case "quit":
				b.Quit(t)
				if calls.Load() != 1 {
					t.Error("retried after cancellation")
				}
			case "retry":
				b.Send(t, "start")
				b.Expect(t, "REJECTED RECOVERY_IN_PROGRESS")
				b.Expect(t, "RECONNECTING", "attempt=2")
				b.Expect(t, "SESSION_RESUMED")
				b.Quit(t)
			default:
				expected := "REAUTH_REQUIRED"
				if mode == "busy" {
					expected = "UPGRADE_RATE_LIMITED retry_after_ms=1000"
				}
				count := int32(2)
				if mode == "exhaust" {
					b.Expect(t, "RECONNECTING", "attempt=2")
					b.Expect(t, "RECONNECTING", "attempt=3")
					count = 4
				}
				for range b.Lines {
					t.Error("unexpected recovery output")
				}
				if b.Cmd.Wait() == nil || strings.TrimSpace(b.Stderr.String()) != "DISCONNECTED "+expected || calls.Load() != count {
					t.Errorf("unexpected terminal reason or attempt count %q %d", b.Stderr.String(), calls.Load())
				}
			}
		})
	}
}

// AC-46, AC-48: drop a committed StartLive OperationStatus receipt on the wire,
// verify the Windows client reconnects without auto-resending StartLive, and
// confirms the committed L1/P1 outcome via explicit `result <command_id>`.
func TestRecoveryLostWriteReceiptAC46AC48(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	upstreamURL, stop := StartTestServer(t, ctx, false)
	defer stop()

	var dropped atomic.Bool
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		down, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer down.CloseNow()
		up, _, err := websocket.Dial(ctx, upstreamURL, nil)
		if err != nil {
			return
		}
		defer up.CloseNow()

		pctx, pcancel := context.WithCancel(ctx)
		defer pcancel()
		go func() {
			defer pcancel()
			for {
				typ, data, err := down.Read(pctx)
				if err != nil {
					return
				}
				if err := up.Write(pctx, typ, data); err != nil {
					return
				}
			}
		}()
		for {
			typ, data, err := up.Read(pctx)
			if err != nil {
				return
			}
			var env pb.Envelope
			if proto.Unmarshal(data, &env) == nil && env.GetOperationStatus() != nil && env.GetOperationStatus().GetKind() == pb.OperationKind_START && dropped.CompareAndSwap(false, true) {
				// Drop the committed StartLive receipt and sever the downstream socket.
				return
			}
			if err := down.Write(pctx, typ, data); err != nil {
				return
			}
		}
	}))
	defer proxy.Close()

	via := "ws" + strings.TrimPrefix(proxy.URL, "http") + "/ws"
	a := StartConsole(t, ctx, via, TestToken)
	a.Send(t, "join 1001")
	a.Expect(t, "JOINED")

	a.Send(t, "start")
	issued := a.Expect(t, "COMMAND start ")
	fields := strings.Fields(issued)
	if len(fields) < 3 {
		t.Fatalf("unexpected COMMAND line: %q", issued)
	}
	cmdID := fields[2]

	a.Expect(t, "REJECTED RESULT_UNKNOWN")
	a.Expect(t, "RECONNECTING", "attempt=1")
	a.Expect(t, "SESSION_RESUMED")
	a.Expect(t, "RECOVERED")

	a.Send(t, "result "+cmdID)
	a.Expect(t, "COMMAND_RESULT "+cmdID+" start L1 P1")

	a.Send(t, "stop L1")
	a.Expect(t, "OP stop L1 S1")
	a.Expect(t, "LIVE id=L1 phase=ENDED")
	a.Quit(t)
}

func TestSingleInstanceRestartRecoveryAC41AC71AC73AC74(t *testing.T) {
	t.Parallel()

	// Drill 1: restart while L1 is PREPARING (hold-ready) -> no auto-publish, P1 stays PENDING, host can stop L1.
	t.Run("preparing_no_auto_publish_then_stop", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
		defer cancel()
		dsn := ServiceDatabase(t)

		first, stop1 := StartWithProfile(t, ctx, dsn, false, "-mock-media", "hold-ready")
		a := StartConsole(t, ctx, first, TestToken)
		a.Send(t, "join 1001")
		a.Expect(t, "JOINED", "晚间直播")
		a.Send(t, "start")
		a.Expect(t, "OP start L1 P1 PROCESSING")
		a.Expect(t, "LIVE id=L1 phase=PREPARING")
		a.Expect(t, "ACCESS_GRANTED")
		stop1()

		second, stop2 := StartWithProfile(t, ctx, dsn, false, "-mock-media", "normal")
		defer stop2()

		AssertResumeRejectedAfterRestart(t, ctx, second)

		a2 := StartConsole(t, ctx, second, TestToken)
		a2.Send(t, "join 1001")
		a2.Expect(t, "JOINED", "count=1", "id=L1 phase=PREPARING")
		a2.Send(t, "op P1")
		a2.Expect(t, "OP start L1 P1 PENDING")

		a2.Send(t, "stop L1")
		a2.Expect(t, "OP stop L1 S1 PROCESSING")
		a2.Expect(t, "LIVE id=L1 phase=ENDED")
		a2.Quit(t)
	})

	// Drill 2: restart while L1 is LIVE with active W1 & Q1 -> stale watch/mic converged, fresh W2 granted, no ghost members.
	t.Run("live_converge_watch_and_mic_then_l2", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 50*time.Second)
		defer cancel()
		dsn := ServiceDatabase(t)

		first, stop1 := StartWithProfile(t, ctx, dsn, false, "-mock-rtc", "normal")
		a := StartConsole(t, ctx, first, TestToken)
		b := StartConsole(t, ctx, first, SecondToken)
		for _, p := range []*Console{a, b} {
			p.Send(t, "join 1001")
			p.Expect(t, "JOINED", "晚间直播")
		}
		a.Expect(t, "SNAPSHOT", "count=2")
		StartProfileLive(t, a, b)
		ApplyMic(t, a, b, "Q1", "B")
		ApproveMic(t, a, b, "Q1")
		for _, p := range []*Console{a, b} {
			p.Expect(t, "MOCK_MIC Q1 L1 ACTIVE")
			p.Expect(t, "MOCK_SEAT L1 guest=B")
		}
		stop1()

		second, stop2 := StartWithProfile(t, ctx, dsn, false, "-mock-rtc", "normal")
		defer stop2()

		AssertResumeRejectedAfterRestart(t, ctx, second)

		b2 := StartConsole(t, ctx, second, SecondToken)
		b2.Send(t, "join 1001")
		b2.Expect(t, "JOINED", "count=1", "id=L1 phase=LIVE", "mock_seat=empty", "LIKES live=L1 total=0")
		ExpectGrant(t, b2, "W2", "L1", "1")

		b2.Send(t, "watch-status W1")
		b2.Expect(t, "WATCH W1 L1 EXPIRED")
		b2.Send(t, "mic-status Q1")
		b2.Expect(t, "MOCK_MIC Q1 L1 ENDED user=B DEPARTED")

		a2 := StartConsole(t, ctx, second, TestToken)
		a2.Send(t, "join 1001")
		a2.Expect(t, "JOINED", "count=2", "id=L1 phase=LIVE")
		b2.Expect(t, "SNAPSHOT", "count=2")

		StopLiveAt(t, a2, b2, "L1", "S1", "revision=3")
		StartProfileLiveAt(t, a2, b2, "L2", "P2", "W3")
		StopLiveAt(t, a2, b2, "L2", "S2", "revision=6")
		b2.Quit(t)
		a2.Expect(t, "SNAPSHOT", "count=1")
		a2.Quit(t)
	})

	// Drill 3: restart while L1 is ENDED with unsettled S1 (hold-revoke) -> S1 stays PENDING and does not block L2.
	t.Run("ended_unsettled_revoke_does_not_block_l2", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
		defer cancel()
		dsn := ServiceDatabase(t)

		first, stop1 := StartWithProfile(t, ctx, dsn, false, "-mock-media", "hold-revoke")
		a := StartConsole(t, ctx, first, TestToken)
		a.Send(t, "join 1001")
		a.Expect(t, "JOINED", "晚间直播")
		a.Send(t, "start")
		a.Expect(t, "OP start L1 P1 PROCESSING")
		a.Expect(t, "LIVE id=L1 phase=PREPARING")
		a.Expect(t, "ACCESS_GRANTED")
		a.Expect(t, "LIVE id=L1 phase=LIVE")
		a.Send(t, "stop L1")
		a.Expect(t, "OP stop L1 S1 PROCESSING")
		a.Expect(t, "LIVE id=L1 phase=ENDED")
		// Wait until S1 has been claimed & dispatched to hold-revoke before crashing Server 1.
		c := testdb.Connect(t, dsn)
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			var disp string
			if err := c.QueryRow(ctx, "SELECT dispatch_state FROM control_operations WHERE room_id = 1001 AND operation_id = 'S1'").Scan(&disp); err == nil && disp == "DISPATCHED" {
				break
			}
			time.Sleep(15 * time.Millisecond)
		}
		stop1()

		second, stop2 := StartConfigured(t, ctx, dsn, false, nil, "-mock-media", "normal")
		a2 := StartConsole(t, ctx, second, TestToken)
		a2.Send(t, "join 1001")
		a2.Expect(t, "JOINED", "count=1", "id=L1 phase=ENDED")
		a2.Send(t, "op S1")
		a2.Expect(t, "OP stop L1 S1 PENDING")

		a2.Send(t, "start")
		a2.Expect(t, "OP start L2 P2 PROCESSING")
		a2.Expect(t, "LIVE id=L2 phase=PREPARING")
		a2.Expect(t, "ACCESS_GRANTED")
		a2.Expect(t, "LIVE id=L2 phase=LIVE")
		a2.Send(t, "stop L2")
		a2.Expect(t, "OP stop L2 S2 PROCESSING")
		a2.Expect(t, "LIVE id=L2 phase=ENDED")
		a2.Quit(t)
		logs := stop2()
		for _, secret := range []string{TestToken, SecondToken, dsn, "postgres://", "SQLSTATE"} {
			if secret != "" && strings.Contains(logs, secret) {
				t.Errorf("restart recovery logs leaked sensitive value")
			}
		}
	})
}
