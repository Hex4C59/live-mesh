//go:build sessiontest

package main

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	pb "github.com/Hex4C59/live-mesh/generated/go/client/v1"
	"github.com/Hex4C59/live-mesh/server/internal/testdb"
	"github.com/coder/websocket"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
)

const testToken = "local-account-A-not-a-real-secret"
const thirdToken = "third-guest-simulation"
const secondToken = "本机身份乙-test"

func executable(t *testing.T, key string) string {
	t.Helper()
	path := os.Getenv(key)
	if path == "" {
		t.Fatal(key + " must point to the product executable")
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
	return path
}

func serviceDatabase(t *testing.T) string {
	t.Helper()
	dsn := testdb.New(t)
	initProfile(t, executable(t, "LIVEMESH_SERVER"), dsn)
	return dsn
}
func TestProcessAC15(t *testing.T) {
	dsn := serviceDatabase(t)
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	for _, url := range []string{"ws://0.0.0.0:8787/ws", "ws://localhost:8787/ws", "ws://127.0.0.1:0/ws", "ws://127.0.0.1:8787/ws?token=unsafe"} {
		runClient(t, ctx, url, testToken, "0", "INVALID_ENDPOINT", false)
	}
	for _, cfg := range []struct{ addr, a, b string }{
		{"0.0.0.0:0", testToken, "local-B"}, {l.Addr().String(), testToken, "local-B"},
		{"127.0.0.1:0", testToken, ""}, {"127.0.0.1:0", "", testToken}, {"127.0.0.1:0", testToken, testToken},
	} {
		cmd := exec.CommandContext(ctx, executable(t, "LIVEMESH_SERVER"), "-listen", cfg.addr)
		cmd.Env = append(childEnv(), "LIVEMESH_DATABASE_URL="+dsn, "LIVEMESH_TOKEN_A="+cfg.a, "LIVEMESH_TOKEN_B="+cfg.b)
		out, err := cmd.CombinedOutput()
		if err == nil || ctx.Err() != nil || !bytes.Contains(out, []byte("START_FAILED")) || bytes.Contains(out, []byte("READY")) || bytes.Contains(out, []byte(testToken)) {
			t.Fatal("expected explicit startup failure without credentials")
		}
		if bytes.Contains(out, []byte("DATABASE")) || bytes.Contains(out, []byte("STORAGE")) || bytes.Contains(out, []byte("PROFILE")) || bytes.Contains(out, []byte("ROOM_NOT_FOUND")) {
			t.Fatal("database setup masked invalid credentials or endpoint")
		}
	}
}

func startServer(t *testing.T, ctx context.Context, options ...string) (string, func() string) {
	t.Helper()
	return startTestServer(t, ctx, false, options...)
}
func startTestServer(t *testing.T, ctx context.Context, third bool, options ...string) (string, func() string) {
	t.Helper()
	return startWithProfile(t, ctx, serviceDatabase(t), third, options...)
}

func startWithProfile(t *testing.T, ctx context.Context, dsn string, third bool, options ...string) (string, func() string) {
	t.Helper()
	return startConfigured(t, ctx, dsn, third, nil, options...)
}
func startConfigured(t *testing.T, ctx context.Context, dsn string, third bool, env []string, options ...string) (string, func() string) {
	t.Helper()
	args := append([]string{"-listen", "127.0.0.1:0", "-stdin-stop"}, options...)
	cmd := exec.CommandContext(ctx, executable(t, "LIVEMESH_SERVER"), args...)
	cmd.Env = append(childEnv(), "LIVEMESH_DATABASE_URL="+dsn, "LIVEMESH_TOKEN_A="+testToken, "LIVEMESH_TOKEN_B="+secondToken)
	cmd.Env = append(cmd.Env, env...)
	if third {
		cmd.Env = append(cmd.Env, "LIVEMESH_TOKEN_C="+thirdToken)
	}
	input, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var log bytes.Buffer
	cmd.Stderr = &log
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	stop := sync.OnceValue(func() string {
		start := time.Now()
		input.Close()
		io.Copy(io.Discard, output)
		if err := cmd.Wait(); err != nil || time.Since(start) >= 5*time.Second {
			t.Errorf("server shutdown: %v", err)
		}
		result := log.String()
		if strings.Contains(result, testToken) || strings.Contains(result, secondToken) || strings.Contains(result, thirdToken) || containsAccess(result) {
			t.Fatal("credential in logs")
		}
		if !strings.Contains(result, "\"result\":\"STOPPED\",\"connections\":0,\"sessions\":0,\"members\":0") {
			t.Error("server did not drain")
		}
		return result
	})
	t.Cleanup(func() { stop() })
	line, err := bufio.NewReader(output).ReadString('\n')
	if err != nil || !strings.HasPrefix(line, "READY ws://127.0.0.1:") {
		t.Fatalf("server not ready: %s %v", line, err)
	}
	return strings.TrimSpace(strings.TrimPrefix(line, "READY ")), stop
}

func TestHotManualRetryAC19(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 7*time.Second)
	defer cancel()
	ws, done := peerServer(t, ctx, func(ctx context.Context, c *websocket.Conn, hello *pb.Envelope) {
		if send(ctx, c, hello) != nil {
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
			if send(ctx, c, &pb.Envelope{Version: 1, RequestId: e.RequestId, Payload: &pb.Envelope_Error{Error: advice}}) != nil {
				t.Error("reject")
				return
			}
		}
		if _, _, err := c.Read(ctx); err == nil {
			t.Error("automatic retry")
		}
	})
	p := startConsole(t, ctx, ws, testToken)
	p.send(t, "join 1001")
	p.expect(t, "REJECTED ROOM_BUSY action=join retry_after_ms=90 room-1")
	time.Sleep(200 * time.Millisecond)
	p.send(t, "join 1002")
	if p.expect(t, "REJECTED ROOM_BUSY room-2") != "REJECTED ROOM_BUSY room-2" {
		t.Fatal("unexpected advice")
	}
	p.quit(t)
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
		runClient(t, ctx, "ws"+strings.TrimPrefix(ts.URL, "http")+"/ws", testToken, "1", want, false)
		cancel()
	}
}

func clientCommand(t *testing.T, ctx context.Context, url, token, count string) *exec.Cmd {
	t.Helper()
	cmd := exec.CommandContext(ctx, executable(t, "LIVEMESH_CLIENT"), "--endpoint", url, "--heartbeats", count)
	cmd.Env = append(childEnv(), "LIVEMESH_TOKEN="+token)
	return cmd
}

func runClient(t *testing.T, ctx context.Context, url, token, count, want string, success bool) {
	t.Helper()
	out, err := clientCommand(t, ctx, url, token, count).CombinedOutput()
	log := string(out)
	if (err == nil) != success || !strings.Contains(log, want) || strings.Contains(log, token) || strings.HasPrefix(log, "CONNECTED connect-1") != success {
		t.Fatalf("expected client result %q, status %v", want, err)
	}
	t.Log(strings.TrimSpace(log))
}

func TestProcessAC01(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	url, stop := startServer(t, ctx)
	defer stop()
	runClient(t, ctx, url, testToken, "0", "CONNECTED connect-1", true)
	runClient(t, ctx, url, secondToken, "0", "CONNECTED connect-1", true)
}

func TestProcessLifecycleAC05AC08AC12AC16(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 35*time.Second)
	defer cancel()
	url, stop := startServer(t, ctx)
	defer stop()
	a := clientCommand(t, ctx, url, testToken, "4")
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
	runClient(t, ctx, url, testToken, "0", "SESSION_IN_USE connect-1", false)
	runClient(t, ctx, url, secondToken, "1", "PONG ping-1", true)
	runClient(t, ctx, url, "invalid-test", "0", "AUTH_FAILED connect-1", false)
	rest, err := io.ReadAll(reader)
	sequence := regexp.MustCompile(`^PONG ping-1 rtt_us=[0-9]+ PONG ping-2 rtt_us=[0-9]+ PONG ping-3 rtt_us=[0-9]+ PONG ping-4 rtt_us=[0-9]+ CLOSED$`)
	if err != nil || a.Wait() != nil || !sequence.MatchString(strings.Join(strings.Fields(string(rest)), " ")) {
		t.Fatal("original client lost its session")
	}
	t.Log(strings.TrimSpace(string(rest)))
	runClient(t, ctx, url, testToken, "0", "CONNECTED connect-1", true)
	log := stop()
	for _, want := range []string{"SESSION_IN_USE", "AUTH_FAILED", "\"request_id\":\"ping-4\",\"result\":\"PONG\"", "\"sessions\":2", "\"result\":\"CLOSED\""} {
		if !strings.Contains(log, want) {
			t.Errorf("missing %s", want)
		}
	}
	t.Log(log)
}

func peerServer(t *testing.T, ctx context.Context, respond func(context.Context, *websocket.Conn, *pb.Envelope)) (string, <-chan struct{}) {
	t.Helper()
	done := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(done)
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer c.CloseNow()
		_, data, err := c.Read(ctx)
		if err != nil {
			t.Error(err)
			return
		}
		var req pb.Envelope
		if err := proto.Unmarshal(data, &req); err != nil || req.GetConnect().GetCredential() != testToken {
			t.Error("invalid Connect")
			return
		}
		reply := &pb.Envelope{Version: 1, RequestId: req.RequestId, SessionId: "mock-secret", Payload: &pb.Envelope_Connected{Connected: &pb.Connected{HeartbeatIntervalMs: 5000, ResumeCredential: []byte(strings.Repeat("x", 32))}}}
		respond(ctx, c, reply)
	}))
	t.Cleanup(server.Close)
	return "ws" + strings.TrimPrefix(server.URL, "http") + "/ws", done
}

func runPeer(t *testing.T, expect string, respond func(context.Context, *websocket.Conn, *pb.Envelope)) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 23*time.Second)
	defer cancel()
	url, done := peerServer(t, ctx, respond)
	cmd := exec.CommandContext(ctx, executable(t, "LIVEMESH_CLIENT"), "--endpoint", url, "--heartbeats", "1")
	cmd.Env = append(childEnv(), "LIVEMESH_TOKEN="+testToken)
	out, err := cmd.CombinedOutput()
	cancel()
	log := string(out)
	if strings.Contains(log, "mock-secret") || strings.Contains(log, testToken) {
		t.Fatal("secret in client output")
	}
	if !strings.Contains(log, expect) || (expect == "PONG") != (err == nil) || (expect == "PONG") != strings.Contains(log, "PONG ping-1") {
		t.Fatalf("wanted %s, got %s (%v)", expect, log, err)
	}
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("no client")
	}
}

func send(ctx context.Context, c *websocket.Conn, e *pb.Envelope) error {
	data, err := proto.Marshal(e)
	if err != nil {
		return err
	}
	return c.Write(ctx, websocket.MessageBinary, data)
}
func TestClientAC10(t *testing.T) {
	for _, which := range []string{"login", "request", "session"} {
		t.Run(which, func(t *testing.T) {
			t.Parallel()
			runPeer(t, "CORRELATION_MISMATCH", func(ctx context.Context, c *websocket.Conn, e *pb.Envelope) {
				if which == "login" {
					e.RequestId = "wrong"
				}
				if err := send(ctx, c, e); err != nil {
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
					if err := send(ctx, c, e); err != nil {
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
			runPeer(t, code, func(ctx context.Context, c *websocket.Conn, e *pb.Envelope) {
				if code == "HEARTBEAT_TIMEOUT" {
					if err := send(ctx, c, e); err != nil {
						t.Error(err)
						return
					}
				}
				duration := 5 * time.Second
				if code == "HEARTBEAT_TIMEOUT" {
					duration = 15 * time.Second
				}
				checkControlOnly(t, ctx, c, duration)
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
			runPeer(t, code, func(ctx context.Context, c *websocket.Conn, e *pb.Envelope) {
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
					if err := send(ctx, c, e); err != nil {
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
func checkControlOnly(t *testing.T, ctx context.Context, c *websocket.Conn, want time.Duration) {
	t.Helper()
	start := time.Now()
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			if _, _, err := c.Read(ctx); err != nil {
				return
			}
		}
	}()
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	pongs := 0
	for {
		select {
		case <-done:
			if d := time.Since(start); d < want-time.Second || d > want+2*time.Second || pongs < 1 {
				t.Errorf("closed after %s with %d control replies, expected %s", d, pongs, want)
			}
			return
		case <-ticker.C:
			if c.Ping(ctx) == nil {
				pongs++
			}
		case <-ctx.Done():
			if time.Since(start) < want-time.Second || pongs < 1 {
				t.Error("control frames missing or premature close")
			}
			return
		}
	}
}

func testDial(t *testing.T, ctx context.Context, url string) *websocket.Conn {
	t.Helper()
	c, _, err := websocket.Dial(ctx, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.CloseNow() })
	return c
}

func TestProcessIdleAC04AC11AC15AC16(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	url, stop := startServer(t, ctx)
	defer stop()
	login := func() (*websocket.Conn, string) {
		c := testDial(t, ctx, url)
		e := &pb.Envelope{Version: 1, RequestId: "idle-login", Payload: &pb.Envelope_Connect{Connect: &pb.Connect{Credential: testToken}}}
		if err := send(ctx, c, e); err != nil {
			t.Fatal(err)
		}
		_, data, err := c.Read(ctx)
		if err != nil || proto.Unmarshal(data, e) != nil || e.GetConnected() == nil || e.SessionId == "" {
			t.Fatal("unable to claim released identity")
		}
		return c, e.SessionId
	}
	idle, oldID := login()
	partial := testDial(t, ctx, url)
	w, err := partial.Writer(ctx, websocket.MessageBinary)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = w.Write(make([]byte, 8192)); err != nil {
		t.Fatal(err)
	}
	// Never finish this message. Authentication must still expire.
	var checks sync.WaitGroup
	checks.Go(func() { checkControlOnly(t, ctx, partial, 5*time.Second) })
	checks.Go(func() { checkControlOnly(t, ctx, idle, 15*time.Second) })
	t.Cleanup(checks.Wait)
	runClient(t, ctx, url, secondToken, "4", "PONG ping-4", true)
	checks.Wait()
	_, newID := login()
	if newID == oldID {
		t.Fatal("reused session")
	}
	testDial(t, ctx, url)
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
	dsn := serviceDatabase(t)
	for _, token := range []string{"", testToken, secondToken} {
		cmd := exec.CommandContext(t.Context(), executable(t, "LIVEMESH_SERVER"), "-listen", "127.0.0.1:0", "-stdin-stop")
		cmd.Env = append(childEnv(), "LIVEMESH_DATABASE_URL="+dsn, "LIVEMESH_TOKEN_A="+testToken, "LIVEMESH_TOKEN_B="+secondToken, "LIVEMESH_TOKEN_C="+token)
		out, err := cmd.CombinedOutput()
		if err == nil || !bytes.Contains(out, []byte("START_FAILED invalid or duplicate test credential")) || bytes.Contains(out, []byte(testToken)) || bytes.Contains(out, []byte(secondToken)) {
			t.Error("invalid C must fail at startup without exposing tokens")
		}
	}
}
