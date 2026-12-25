//go:build sessiontest

package process

import (
	"bufio"
	"bytes"
	"context"
	. "github.com/Hex4C59/live-mesh/server/internal/processtest"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	pb "github.com/Hex4C59/live-mesh/generated/go/client/v1"
	"github.com/coder/websocket"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
)

func TestProcessAC15(t *testing.T) {
	dsn := ServiceDatabase(t)
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	for _, url := range []string{"ws://0.0.0.0:8787/ws", "ws://localhost:8787/ws", "ws://127.0.0.1:0/ws", "ws://127.0.0.1:8787/ws?token=unsafe"} {
		RunClient(t, ctx, url, TestToken, "0", "INVALID_ENDPOINT", false)
	}
	for _, cfg := range []struct{ addr, a, b string }{
		{"0.0.0.0:0", TestToken, "local-B"}, {l.Addr().String(), TestToken, "local-B"},
		{"127.0.0.1:0", TestToken, ""}, {"127.0.0.1:0", "", TestToken}, {"127.0.0.1:0", TestToken, TestToken},
	} {
		cmd := exec.CommandContext(ctx, Executable(t, "LIVEMESH_SERVER"), "-listen", cfg.addr)
		cmd.Env = append(ChildEnv(), "LIVEMESH_DATABASE_URL="+dsn, "LIVEMESH_TOKEN_A="+cfg.a, "LIVEMESH_TOKEN_B="+cfg.b)
		out, err := cmd.CombinedOutput()
		if err == nil || ctx.Err() != nil || !bytes.Contains(out, []byte("START_FAILED")) || bytes.Contains(out, []byte("READY")) || bytes.Contains(out, []byte(TestToken)) {
			t.Fatal("expected explicit startup failure without credentials")
		}
		if bytes.Contains(out, []byte("DATABASE")) || bytes.Contains(out, []byte("STORAGE")) || bytes.Contains(out, []byte("PROFILE")) || bytes.Contains(out, []byte("ROOM_NOT_FOUND")) {
			t.Fatal("database setup masked invalid credentials or endpoint")
		}
	}
}

func TestHotManualRetryAC19(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 7*time.Second)
	defer cancel()
	ws, done := PeerServer(t, ctx, func(ctx context.Context, c *websocket.Conn, hello *pb.Envelope) {
		if Send(ctx, c, hello) != nil {
			t.Error("hello")
			return
		}
		for n, room := range []uint64{1001, 1002} {
			_, data, err := c.Read(ctx)
			var e pb.Envelope
			if err != nil || proto.Unmarshal(data, &e) != nil || e.GetJoinRoom() == nil || e.RoomId != room {
				t.Error("unexpected retry")
				return
			}
			advice := &pb.Error{Code: "ROOM_BUSY"}
			if n == 0 {
				advice.RetryAfterMs = new(uint32(90))
			}
			if Send(ctx, c, &pb.Envelope{Version: 1, RequestId: e.RequestId, Payload: &pb.Envelope_Error{Error: advice}}) != nil {
				t.Error("reject")
				return
			}
		}
		if _, _, err := c.Read(ctx); err == nil {
			t.Error("automatic retry")
		}
	})
	p := StartConsole(t, ctx, ws, TestToken)
	p.Send(t, "join 1001")
	p.Expect(t, "REJECTED ROOM_BUSY action=join retry_after_ms=90 room-1")
	time.Sleep(200 * time.Millisecond)
	p.Send(t, "join 1002")
	if p.Expect(t, "REJECTED ROOM_BUSY room-2") != "REJECTED ROOM_BUSY room-2" {
		t.Fatal("unexpected advice")
	}
	p.Quit(t)
	<-done
}

func TestHotUpgradeAC01AC19(t *testing.T) {
	for _, code := range []int{429, 403} {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(code)
		}))
		defer ts.Close()
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		want := "UPGRADE_REJECTED"
		if code == 429 {
			want = "UPGRADE_RATE_LIMITED retry_after_ms=1000"
		}
		RunClient(t, ctx, "ws"+strings.TrimPrefix(ts.URL, "http")+"/ws", TestToken, "1", want, false)
		cancel()
	}
}

func TestProcessAC01(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	url, stop := StartServer(t, ctx)
	defer stop()
	RunClient(t, ctx, url, TestToken, "0", "CONNECTED connect-1", true)
	RunClient(t, ctx, url, SecondToken, "0", "CONNECTED connect-1", true)
}

func TestProcessLifecycleAC05AC08AC12AC16(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 35*time.Second)
	defer cancel()
	url, stop := StartServer(t, ctx)
	defer stop()
	a := ClientCommand(t, ctx, url, TestToken, "4")
	out, err := a.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = a.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if a.ProcessState == nil {
			a.Process.Kill()
			a.Wait()
		}
	}()
	reader := bufio.NewReader(out)
	first, err := reader.ReadString('\n')
	if err != nil || strings.TrimSpace(first) != "CONNECTED connect-1" {
		t.Fatal("no login")
	}
	RunClient(t, ctx, url, TestToken, "0", "SESSION_IN_USE connect-1", false)
	RunClient(t, ctx, url, SecondToken, "1", "PONG ping-1", true)
	RunClient(t, ctx, url, "invalid-test", "0", "AUTH_FAILED connect-1", false)
	rest, err := io.ReadAll(reader)
	sequence := regexp.MustCompile(`^PONG ping-1 rtt_us=[0-9]+ PONG ping-2 rtt_us=[0-9]+ PONG ping-3 rtt_us=[0-9]+ PONG ping-4 rtt_us=[0-9]+ CLOSED$`)
	if err != nil || a.Wait() != nil || !sequence.MatchString(strings.Join(strings.Fields(string(rest)), " ")) {
		t.Fatal("original client lost its session")
	}
	t.Log(strings.TrimSpace(string(rest)))
	RunClient(t, ctx, url, TestToken, "0", "CONNECTED connect-1", true)
	log := stop()
	for _, want := range []string{"SESSION_IN_USE", "AUTH_FAILED", "\"request_id\":\"ping-4\",\"result\":\"PONG\"", "\"sessions\":2", "\"result\":\"CLOSED\""} {
		if !strings.Contains(log, want) {
			t.Errorf("missing %s", want)
		}
	}
	t.Log(log)
}

func TestClientAC10(t *testing.T) {
	for _, which := range []string{"login", "request", "session"} {
		t.Run(which, func(t *testing.T) {
			t.Parallel()
			RunPeer(t, "CORRELATION_MISMATCH", func(ctx context.Context, c *websocket.Conn, e *pb.Envelope) {
				if which == "login" {
					e.RequestId = "wrong"
				}
				if err := Send(ctx, c, e); err != nil {
					t.Error(err)
					return
				}
				if which != "login" {
					_, data, err := c.Read(ctx)
					if err != nil || proto.Unmarshal(data, e) != nil || e.GetPing() == nil {
						t.Error("no Ping")
						return
					}
					e.Payload = &pb.Envelope_Pong{Pong: &pb.Pong{}}
					if which == "request" {
						e.RequestId = "wrong"
					} else {
						e.SessionId = "wrong"
					}
					if err := Send(ctx, c, e); err != nil {
						t.Error(err)
					}
				}
				c.Read(ctx)
			})
		})
	}
}
func TestBlockedClientAC04AC11(t *testing.T) {
	for _, code := range []string{"AUTH_TIMEOUT", "HEARTBEAT_TIMEOUT"} {
		t.Run(code, func(t *testing.T) {
			t.Parallel()
			RunPeer(t, code, func(ctx context.Context, c *websocket.Conn, e *pb.Envelope) {
				if code == "HEARTBEAT_TIMEOUT" {
					if err := Send(ctx, c, e); err != nil {
						t.Error(err)
						return
					}
				}
				duration := 5 * time.Second
				if code == "HEARTBEAT_TIMEOUT" {
					duration = 15 * time.Second
				}
				CheckControlOnly(t, ctx, c, duration)
			})
		})
	}
}

func TestClientLimitsAC13AC14(t *testing.T) {
	for name, code := range map[string]string{
		"text": "UNSUPPORTED_DATA", "bad": "MALFORMED_MESSAGE", "large": "MESSAGE_TOO_LARGE", "limit": "PONG",
		"version": "UNSUPPORTED_VERSION", "request": "INVALID_ENVELOPE", "session": "INVALID_ENVELOPE", "room": "INVALID_ENVELOPE",
		"direction": "UNEXPECTED_PAYLOAD", "missing": "UNEXPECTED_PAYLOAD",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			RunPeer(t, code, func(ctx context.Context, c *websocket.Conn, e *pb.Envelope) {
				switch name {
				case "version":
					e.Version = 2
				case "request":
					e.RequestId = ""
				case "session":
					e.SessionId = ""
				case "room":
					e.RoomId = 1
				case "direction":
					e.Payload = &pb.Envelope_Ping{Ping: &pb.Ping{}}
				case "missing":
					e.Payload = nil
				}
				data, _ := proto.Marshal(e)
				kind := websocket.MessageBinary
				switch name {
				case "text":
					kind = websocket.MessageText
					data = []byte("hello")
				case "bad":
					data = []byte{0xff}
				case "large", "limit":
					// Field 100 (length-delimited) fills the outer message exactly.
					size := 65536
					if name == "large" {
						size++
					}
					data = protowire.AppendBytes(protowire.AppendTag(data, 100, protowire.BytesType), make([]byte, size-len(data)-5))
					if len(data) != size {
						t.Error("bad fixture")
					}
				}
				w, err := c.Writer(ctx, kind)
				if err != nil {
					t.Error(err)
					return
				}
				for _, part := range [][]byte{data[:1], data[1:]} {
					if _, err := w.Write(part); err != nil {
						t.Error(err)
						return
					}
				}
				if err := w.Close(); err != nil && name != "large" {
					t.Error(err)
					return
				}
				if name == "limit" {
					_, data, err = c.Read(ctx)
					if err != nil || proto.Unmarshal(data, e) != nil || e.GetPing() == nil {
						t.Error("expected ping")
						return
					}
					e.Payload = &pb.Envelope_Pong{Pong: &pb.Pong{}}
					if err := Send(ctx, c, e); err != nil {
						t.Error(err)
						return
					}
				}
				c.Read(ctx)
			})
		})
	}
}

// Keep the transport alive without sending any application replies.
func TestProcessIdleAC04AC11AC15AC16(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	url, stop := StartServer(t, ctx)
	defer stop()
	login := func() (*websocket.Conn, string) {
		c := TestDial(t, ctx, url)
		e := &pb.Envelope{Version: 1, RequestId: "idle-login", Payload: &pb.Envelope_Connect{Connect: &pb.Connect{Credential: TestToken}}}
		if err := Send(ctx, c, e); err != nil {
			t.Fatal(err)
		}
		_, data, err := c.Read(ctx)
		if err != nil || proto.Unmarshal(data, e) != nil || e.GetConnected() == nil || e.SessionId == "" {
			t.Fatal("unable to claim released identity")
		}
		return c, e.SessionId
	}
	idle, oldID := login()
	partial := TestDial(t, ctx, url)
	w, err := partial.Writer(ctx, websocket.MessageBinary)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = w.Write(make([]byte, 8192)); err != nil {
		t.Fatal(err)
	}
	// Never finish this message. Authentication must still expire.
	var checks sync.WaitGroup
	checks.Go(func() { CheckControlOnly(t, ctx, partial, 5*time.Second) })
	checks.Go(func() { CheckControlOnly(t, ctx, idle, 15*time.Second) })
	t.Cleanup(checks.Wait)
	RunClient(t, ctx, url, SecondToken, "4", "PONG ping-4", true)
	checks.Wait()
	_, newID := login()
	if newID == oldID {
		t.Fatal("reused session")
	}
	TestDial(t, ctx, url)
	log := stop()
	if strings.Contains(log, oldID) || strings.Contains(log, newID) {
		t.Fatal("session in logs")
	}
	for _, want := range []string{"AUTH_TIMEOUT", "HEARTBEAT_TIMEOUT", "STOPPING", "idle-login", "\"sessions\":2"} {
		if !strings.Contains(log, want) {
			t.Errorf("missing %s", want)
		}
	}
	t.Log(log)
}

func TestMicStartupAC25(t *testing.T) {
	dsn := ServiceDatabase(t)
	for _, token := range []string{"", TestToken, SecondToken} {
		cmd := exec.CommandContext(t.Context(), Executable(t, "LIVEMESH_SERVER"), "-listen", "127.0.0.1:0", "-stdin-stop")
		cmd.Env = append(ChildEnv(), "LIVEMESH_DATABASE_URL="+dsn, "LIVEMESH_TOKEN_A="+TestToken, "LIVEMESH_TOKEN_B="+SecondToken, "LIVEMESH_TOKEN_C="+token)
		out, err := cmd.CombinedOutput()
		if err == nil || !bytes.Contains(out, []byte("START_FAILED invalid or duplicate test credential")) || bytes.Contains(out, []byte(TestToken)) || bytes.Contains(out, []byte(SecondToken)) {
			t.Error("invalid C must fail at startup without exposing tokens")
		}
	}
}
