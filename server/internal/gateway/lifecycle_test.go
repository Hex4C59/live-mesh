package gateway

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	pb "github.com/Hex4C59/live-mesh/generated/go/client/v1"
	"github.com/coder/websocket"
	"google.golang.org/protobuf/proto"
)

type scriptedSocket struct {
	read func(context.Context) (websocket.MessageType, []byte, error)
	send func(*pb.Envelope) error
}

func (c scriptedSocket) Read(ctx context.Context) (websocket.MessageType, []byte, error) {
	return c.read(ctx)
}
func (c scriptedSocket) Write(ctx context.Context, k websocket.MessageType, data []byte) error {
	var e pb.Envelope
	if err := proto.Unmarshal(data, &e); err != nil {
		return err
	}
	if c.send != nil {
		return c.send(&e)
	}
	return nil
}

func TestDeadlinesAC04AC11(t *testing.T) {
	for _, auth := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			s, _ := testGateway("alpha", "bravo", slog.New(slog.NewTextHandler(io.Discard, nil)))
			defer s.lobby.Close()
			ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
			defer cancel()
			sid := ""
			step := 0
			start := time.Now()
			sock := scriptedSocket{
				read: func(ctx context.Context) (websocket.MessageType, []byte, error) {
					step++
					if auth && step <= 3 {
						req := login("alpha")
						if step == 2 {
							time.Sleep(14 * time.Second)
							req = ping(sid)
						}
						if step == 3 {
							time.Sleep(time.Second)
						} // repeated Connect must not extend the lease
						data, _ := proto.Marshal(req)
						return websocket.MessageBinary, data, nil
					}
					<-ctx.Done()
					return 0, nil, ctx.Err()
				},
				send: func(e *pb.Envelope) error {
					if e.GetConnected() != nil {
						sid = e.SessionId
					}
					return nil
				},
			}
			got := s.run(ctx, sock, func() {})
			checkActive(t, s, 0)
			fresh := &session{out: newOutbox(func(error) {}, s.log)}
			if _, code := s.authenticate(fresh, login("alpha")); code != "" || fresh.id == sid {
				t.Fatal("could not reconnect after timeout")
			}
			s.release(fresh, "CLOSED", time.Now())
			want, duration := "AUTH_TIMEOUT", 5*time.Second
			if auth {
				want, duration = "HEARTBEAT_TIMEOUT", 29*time.Second
			}
			if got != want || time.Since(start) != duration {
				t.Errorf("got %q after %v, want %s after %v", got, time.Since(start), want, duration)
			}
		})
	}
}

func TestWriteFailureAC12AC16(t *testing.T) {
	var buf bytes.Buffer
	const key = "unique-test-key"
	s, _ := testGateway(key, "bravo", slog.New(slog.NewJSONHandler(&buf, nil)))
	defer s.lobby.Close()
	var sid string
	req, _ := proto.Marshal(login(key))
	sock := scriptedSocket{
		read: func(context.Context) (websocket.MessageType, []byte, error) { return websocket.MessageBinary, req, nil },
		send: func(e *pb.Envelope) error { sid = e.SessionId; return errors.New("write failed") },
	}
	for range 2 {
		if reason := s.run(t.Context(), sock, func() {}); reason != "WRITE_FAILED" || sid == "" {
			t.Fatalf("session not released: %s", reason)
		}
		if strings.Contains(buf.String(), sid) {
			t.Fatal("raw session ID logged")
		}
	}
	logs := buf.String()
	for _, want := range []string{"WRITE_FAILED", "login", "\"sessions\":0", "\"connections\":0"} {
		if !strings.Contains(logs, want) {
			t.Errorf("missing %s", want)
		}
	}
	if strings.Contains(logs, key) {
		t.Fatal("credential logged")
	}
}

func TestRedactionAC16(t *testing.T) {
	var log bytes.Buffer
	s, _ := testGateway("alpha", "bravo", slog.New(slog.NewJSONHandler(&log, nil)))
	defer s.lobby.Close()
	x := &session{number: 1, out: newOutbox(func(error) {}, s.log)}
	s.authenticate(x, login("alpha"))
	defer s.release(x, "CLOSED", time.Now())
	for _, id := range []string{"ref-alpha", "ref-bravo", "ref-" + x.id, strings.Repeat("x", 81), "req-123"} {
		s.event(x, 0, id, "PONG")
	}
	for _, secret := range []string{"alpha", "bravo", x.id, strings.Repeat("x", 81)} {
		if strings.Contains(log.String(), secret) {
			t.Error("sensitive data in request log")
		}
	}
	if !strings.Contains(log.String(), "req-123") {
		t.Error("missing safe request id")
	}
}

func TestRoomWriteFailureAC11AC13(t *testing.T) {
	s, url := serve(t)
	a := dial(t, url)
	as := exchange(t, a, login("alpha")).SessionId
	roomRequest(t, a, join(as, "host"))
	var old *session
	sock := scriptedSocket{
		read: func(context.Context) (websocket.MessageType, []byte, error) {
			req := login("bravo")
			if old != nil {
				req = join(old.id, "viewer")
			}
			b, _ := proto.Marshal(req)
			return websocket.MessageBinary, b, nil
		},
		send: func(e *pb.Envelope) error {
			if e.GetConnected() != nil {
				s.mu.Lock()
				old = s.active["B"]
				s.mu.Unlock()
				return nil
			}
			return errors.New("write failed after admission")
		},
	}
	if got := s.run(t.Context(), sock, func() {}); got != "WRITE_FAILED" {
		t.Fatal(got)
	}
	for _, v := range []uint64{2, 3} {
		r := snapshot(t, a, as)
		if r.Revision != v || len(r.Members) != 4-int(v) {
			t.Fatal("missing cleanup")
		}
	}
	checkPong(t, a, as)
	b := dial(t, url)
	bs := exchange(t, b, login("bravo")).SessionId
	checkPong(t, a, as)
	if roomRequest(t, b, join(bs, "new")).GetJoined().GetRoster().GetRevision() != 4 {
		t.Fatal("rejoin failed")
	}
	snapshot(t, a, as)
	s.release(old, "CLOSED", time.Now())
	checkPong(t, b, bs)
	checkPong(t, a, as)
	if roomRequest(t, b, leave(bs)).GetLeft().GetRevision() != 5 {
		t.Fatal("old session removed new member")
	}
	b.CloseNow()
	if snapshot(t, a, as).Revision != 5 {
		t.Fatal("bad leave")
	}
	checkPong(t, a, as)
}

func TestInvalidRoomEnvelopeAC03(t *testing.T) {
	s, _ := testGateway("alpha", "bravo", slog.New(slog.NewTextHandler(io.Discard, nil)))
	defer s.lobby.Close()
	for _, enter := range []bool{true, false} {
		for _, emptyID := range []bool{true, false} {
			sid := ""
			sock := scriptedSocket{
				read: func(context.Context) (websocket.MessageType, []byte, error) {
					e := login("alpha")
					if sid != "" {
						e = leave(sid)
						if enter {
							e = join(sid, "viewer")
						}
						if emptyID {
							e.RequestId = ""
						} else {
							e.RoomId = 0
						}
					}
					data, _ := proto.Marshal(e)
					return websocket.MessageBinary, data, nil
				},
				send: func(e *pb.Envelope) error {
					if e.GetConnected() == nil {
						return errors.New("unexpected reply")
					}
					sid = e.SessionId
					return nil
				},
			}
			if got := s.run(t.Context(), sock, func() {}); got != "INVALID_ENVELOPE" {
				t.Fatalf("invalid room envelope: %s", got)
			}
			checkActive(t, s, 0)
		}
	}
}
