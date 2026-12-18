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

	pb "github.com/Hex4C59/live-mesh/gen/go/client/v1"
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
			s, _ := New("alpha", "bravo", slog.New(slog.NewTextHandler(io.Discard, nil)))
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
			got := s.run(ctx, sock)
			checkActive(t, s, 0)
			fresh := &session{}
			if s.claim(fresh, "alpha") != "" || fresh.id == sid {
				t.Fatal("could not reconnect after timeout")
			}
			s.release(fresh)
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
	s, _ := New(key, "bravo", slog.New(slog.NewJSONHandler(&buf, nil)))
	var sid string
	req, _ := proto.Marshal(login(key))
	sock := scriptedSocket{
		read: func(context.Context) (websocket.MessageType, []byte, error) { return websocket.MessageBinary, req, nil },
		send: func(e *pb.Envelope) error { sid = e.SessionId; return errors.New("write failed") },
	}
	for range 2 {
		if reason := s.run(t.Context(), sock); reason != "WRITE_FAILED" || sid == "" {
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
	s, _ := New("alpha", "bravo", slog.New(slog.NewJSONHandler(&log, nil)))
	x := &session{number: 1}
	s.claim(x, "alpha")
	defer s.release(x)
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
