//go:build sessiontest

package main

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	pb "github.com/Hex4C59/live-mesh/generated/go/client/v1"
	"github.com/Hex4C59/live-mesh/server/internal/gateway"
	"github.com/coder/websocket"
	"google.golang.org/protobuf/proto"
)

// The two halves can be interrupted independently. No protocol fields or
// tokens are synthesized by this proxy.
type bridge struct{ down, up net.Conn }

func proxyRecovery(t *testing.T, ctx context.Context, url string) (string, <-chan bridge) {
	t.Helper()
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	links := make(chan bridge, 4)
	go func() {
		for {
			down, err := l.Accept()
			if err != nil {
				return
			}
			up, err := net.DialTimeout("tcp4", strings.TrimSuffix(strings.TrimPrefix(url, "ws://"), "/ws"), time.Second)
			if err != nil {
				down.Close()
				return
			}
			context.AfterFunc(ctx, func() { down.Close(); up.Close() })
			go io.Copy(up, down)
			go io.Copy(down, up)
			select {
			case links <- bridge{down, up}:
			case <-ctx.Done():
				return
			}
		}
	}()
	return "ws://" + l.Addr().String() + "/ws", links
}

func TestRecoveryWindowsAC20AC23AC26AC33AC36AC37AC42(t *testing.T) {
	for _, takeover := range []bool{false, true} {
		t.Run(map[bool]string{true: "takeover", false: "drop"}[takeover], func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			url, stop := startTestServer(t, ctx, true, "-mock-rtc", "normal")
			defer stop()
			a := startConsole(t, ctx, url, testToken)
			a.send(t, "join 1001")
			a.expect(t, "JOINED")
			a.send(t, "start")
			a.expect(t, "OP start")
			a.expect(t, "LIVE id=L1 phase=PREPARING")
			a.expect(t, "MOCK_ACCESS_GRANTED")
			a.expect(t, "LIVE id=L1 phase=LIVE")
			via, links := proxyRecovery(t, ctx, url)
			b := startConsole(t, ctx, via, secondToken)
			link := <-links
			b.send(t, "join 1001 小林")
			b.expect(t, "JOINED", "小林")
			a.expect(t, "SNAPSHOT", "count=2")
			expectGrant(t, b, "W1", "L1", "1")
			c := startConsole(t, ctx, url, thirdToken)
			c.send(t, "join 1001")
			c.expect(t, "JOINED")
			expectGrant(t, c, "W2", "L1", "1")
			for _, p := range []*console{a, b} {
				p.expect(t, "SNAPSHOT", "count=3")
			}
			since := time.Now()
			expected := "from=6 to=7 count=2"
			seat := "mock_seat=empty"
			if !takeover {
				applyMic(t, a, b, "Q1", "B")
				approveMic(t, a, b, "Q1")
				for _, p := range []*console{a, b} {
					p.expect(t, "MOCK_MIC Q1 L1 ACTIVE")
				}
				for _, p := range []*console{a, b, c} {
					p.expect(t, "MOCK_SEAT L1 guest=B")
				}
				link.up.Close()
				for _, p := range []*console{a, c} {
					p.expect(t, "MOCK_SEAT L1 guest=empty")
				}
				a.expect(t, "MOCK_MIC Q1 L1 ENDED", "DEPARTED")
				for _, p := range []*console{a, c} {
					p.expect(t, "SNAPSHOT", "count=2")
				}
				applyMic(t, a, c, "Q2", "C")
				approveMic(t, a, c, "Q2")
				for _, p := range []*console{a, c} {
					p.expect(t, "MOCK_MIC Q2 L1 ACTIVE")
					p.expect(t, "MOCK_SEAT L1 guest=C")
				}
				expected = "from=7 to=10 count=4"
				seat = "mock_seat=C"
			}
			link.down.Close()
			b.expect(t, "RECONNECTING", "attempt=1")
			b.expect(t, "SESSION_RESUMED")
			b.expect(t, "RECOVERED mode=REPLAY", expected, seat, "小林", "self=B")
			expectGrant(t, b, "W1", "L1", "2")
			link.up.Close()
			for _, p := range []*console{a, c} {
				if takeover {
					p.expect(t, "SNAPSHOT", "count=2")
				}
				p.expect(t, "SNAPSHOT", "count=3")
			}
			if time.Since(since) >= 5*time.Second {
				t.Fatal("control stalled")
			}
			t.Logf("B pid=%d controls including recovery %v", b.cmd.Process.Pid, time.Since(since))
			if takeover {
				applyMic(t, a, c, "Q1", "C")
				a.send(t, "mic-reject L1 Q1")
				for _, p := range []*console{a, c} {
					p.expect(t, "MOCK_MIC Q1 L1 ENDED")
				}
			} else {
				b.send(t, "mic-apply L1")
				b.expect(t, "REJECTED MIC_FULL")
				c.send(t, "mic-leave L1 Q2")
				for _, p := range []*console{a, b, c} {
					p.expect(t, "MOCK_SEAT L1 guest=empty")
				}
				for _, p := range []*console{a, c} {
					p.expect(t, "MOCK_MIC Q2 L1 ENDED", "LEFT")
				}
			}
			a.send(t, "stop L1")
			a.expect(t, "OP stop L1")
			for _, p := range []*console{a, b, c} {
				p.expect(t, "LIVE id=L1 phase=ENDED")
			}
			b.quit(t)
			for _, p := range []*console{a, c} {
				p.expect(t, "SNAPSHOT", "count=2")
			}
			c.quit(t)
			a.expect(t, "SNAPSHOT", "count=1")
			a.quit(t)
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
			s, err := gateway.NewRecoveryFixture(func() time.Time { return time.Now().Add(time.Duration(shift.Load())) }, gateway.Credentials{"A": testToken, "B": secondToken, "C": thirdToken}, slog.New(slog.NewJSONHandler(io.Discard, nil)))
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
			a := startConsole(t, ctx, url, testToken)
			a.send(t, "join 1001")
			a.expect(t, "JOINED")
			a.send(t, "start")
			a.expect(t, "OP start")
			a.expect(t, "LIVE id=L1 phase=PREPARING")
			a.expect(t, "MOCK_ACCESS_GRANTED")
			a.expect(t, "LIVE id=L1 phase=LIVE")
			via, links := proxyRecovery(t, ctx, url)
			b := startConsole(t, ctx, via, secondToken)
			link := <-links
			b.send(t, "join 1001")
			b.expect(t, "JOINED")
			a.expect(t, "SNAPSHOT", "count=2")
			expectGrant(t, b, "W1", "L1", "1")
			link.up.Close()
			a.expect(t, "SNAPSHOT", "count=1")
			shift.Store(int64(delta))
			link.down.Close()
			b.expect(t, "RECONNECTING", "attempt=1")
			if delta == time.Minute {
				for line := range b.lines {
					t.Errorf("unexpected auto login %q", line)
				}
				if b.cmd.Wait() == nil || strings.TrimSpace(b.stderr.String()) != "DISCONNECTED REAUTH_REQUIRED" {
					t.Fatal("expired session not rejected")
				}
				return
			}
			b.expect(t, "SESSION_RESUMED")
			if delta >= 30*time.Second {
				b.expect(t, "RECOVERED mode=SNAPSHOT seq=6")
			} else {
				b.expect(t, "RECOVERED mode=REPLAY from=5 to=6 count=2")
			}
			expectGrant(t, b, "W2", "L1", "1")
			b.quit(t)
			a.expect(t, "SNAPSHOT", "count=2")
			a.expect(t, "SNAPSHOT", "count=1")
			a.quit(t)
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
					if m.GetConnect().GetCredential() != testToken {
						t.Error("expected login")
					}
					res.Payload = &pb.Envelope_Connected{Connected: &pb.Connected{HeartbeatIntervalMs: 5000, ResumeCredential: []byte(token)}}
					if send(ctx, c, res) != nil || !read() || m.GetJoinRoom() == nil {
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
				if send(ctx, c, res) != nil {
					t.Error("resume failed")
				}
				if read() && m.GetPing() == nil {
					t.Error("unknown operation replayed")
				}
			}))
			defer peer.Close()
			b := startConsole(t, ctx, "ws"+strings.TrimPrefix(peer.URL, "http")+"/ws", testToken)
			b.send(t, "join 1001")
			b.expect(t, "REJECTED RESULT_UNKNOWN")
			b.expect(t, "RECONNECTING", "attempt=1")
			switch mode {
			case "quit":
				b.quit(t)
				if calls.Load() != 1 {
					t.Error("retried after cancellation")
				}
			case "retry":
				b.send(t, "start")
				b.expect(t, "REJECTED RECOVERY_IN_PROGRESS")
				b.expect(t, "RECONNECTING", "attempt=2")
				b.expect(t, "SESSION_RESUMED")
				b.quit(t)
			default:
				expected := "REAUTH_REQUIRED"
				if mode == "busy" {
					expected = "UPGRADE_RATE_LIMITED retry_after_ms=1000"
				}
				count := int32(2)
				if mode == "exhaust" {
					b.expect(t, "RECONNECTING", "attempt=2")
					b.expect(t, "RECONNECTING", "attempt=3")
					count = 4
				}
				for range b.lines {
					t.Error("unexpected recovery output")
				}
				if b.cmd.Wait() == nil || strings.TrimSpace(b.stderr.String()) != "DISCONNECTED "+expected || calls.Load() != count {
					t.Errorf("unexpected terminal reason or attempt count %q %d", b.stderr.String(), calls.Load())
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
	upstreamURL, stop := startTestServer(t, ctx, false)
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
	a := startConsole(t, ctx, via, testToken)
	a.send(t, "join 1001")
	a.expect(t, "JOINED")

	a.send(t, "start")
	issued := a.expect(t, "COMMAND start ")
	fields := strings.Fields(issued)
	if len(fields) < 3 {
		t.Fatalf("unexpected COMMAND line: %q", issued)
	}
	cmdID := fields[2]

	a.expect(t, "REJECTED RESULT_UNKNOWN")
	a.expect(t, "RECONNECTING", "attempt=1")
	a.expect(t, "SESSION_RESUMED")
	a.expect(t, "RECOVERED")

	a.send(t, "result "+cmdID)
	a.expect(t, "COMMAND_RESULT "+cmdID+" start L1 P1")

	a.send(t, "stop L1")
	a.expect(t, "OP stop L1 S1")
	a.expect(t, "LIVE id=L1 phase=ENDED")
	a.quit(t)
}
