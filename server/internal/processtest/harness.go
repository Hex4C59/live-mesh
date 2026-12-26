//go:build sessiontest || cachetest || dbtest || rtc_it

// Package processtest provides the shared black-box acceptance harness:
// launching the real server and client binaries, driving WebSocket sessions
// through the console client, and allocating isolated PostgreSQL/Redis fixtures.
// Imported (dot-import) only by server/acceptance test packages.
package processtest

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
	"strings"
	"sync"
	"testing"
	"time"

	pb "github.com/Hex4C59/live-mesh/generated/go/client/v1"
	"github.com/Hex4C59/live-mesh/server/internal/testdb"
	"github.com/coder/websocket"
	"google.golang.org/protobuf/proto"
)

const TestToken = "local-account-A-not-a-real-secret"

const SecondToken = "本机身份乙-test"

const ThirdToken = "third-guest-simulation"

func Executable(t *testing.T, key string) string {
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

func ServiceDatabase(t *testing.T) string {
	t.Helper()
	dsn := testdb.New(t)
	InitProfile(t, Executable(t, "LIVEMESH_SERVER"), dsn)
	return dsn
}

func StartServer(t *testing.T, ctx context.Context, options ...string) (string, func() string) {
	t.Helper()
	return StartTestServer(t, ctx, false, options...)
}

func StartTestServer(t *testing.T, ctx context.Context, third bool, options ...string) (string, func() string) {
	t.Helper()
	return StartWithProfile(t, ctx, ServiceDatabase(t), third, options...)
}

func StartWithProfile(t *testing.T, ctx context.Context, dsn string, third bool, options ...string) (string, func() string) {
	t.Helper()
	return StartConfigured(t, ctx, dsn, third, nil, options...)
}

func StartConfigured(t *testing.T, ctx context.Context, dsn string, third bool, env []string, options ...string) (string, func() string) {
	t.Helper()
	args := append([]string{"-listen", "127.0.0.1:0", "-stdin-stop"}, options...)
	cmd := exec.CommandContext(ctx, Executable(t, "LIVEMESH_SERVER"), args...)
	cmd.Env = append(ChildEnv(), "LIVEMESH_DATABASE_URL="+dsn, "LIVEMESH_TOKEN_A="+TestToken, "LIVEMESH_TOKEN_B="+SecondToken)
	cmd.Env = append(cmd.Env, env...)
	if third {
		cmd.Env = append(cmd.Env, "LIVEMESH_TOKEN_C="+ThirdToken)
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
		if strings.Contains(result, TestToken) || strings.Contains(result, SecondToken) || strings.Contains(result, ThirdToken) || ContainsAccess(result) {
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

func ClientCommand(t *testing.T, ctx context.Context, url, token, count string) *exec.Cmd {
	t.Helper()
	cmd := exec.CommandContext(ctx, Executable(t, "LIVEMESH_CLIENT"), "--endpoint", url, "--heartbeats", count)
	cmd.Env = append(ChildEnv(), "LIVEMESH_TOKEN="+token)
	return cmd
}

func RunClient(t *testing.T, ctx context.Context, url, token, count, want string, success bool) {
	t.Helper()
	out, err := ClientCommand(t, ctx, url, token, count).CombinedOutput()
	log := string(out)
	if (err == nil) != success || !strings.Contains(log, want) || strings.Contains(log, token) || strings.HasPrefix(log, "CONNECTED connect-1") != success {
		t.Fatalf("expected client result %q, status %v", want, err)
	}
	t.Log(strings.TrimSpace(log))
}

func PeerServer(t *testing.T, ctx context.Context, respond func(context.Context, *websocket.Conn, *pb.Envelope)) (string, <-chan struct{}) {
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
		if err := proto.Unmarshal(data, &req); err != nil || req.GetConnect().GetCredential() != TestToken {
			t.Error("invalid Connect")
			return
		}
		reply := &pb.Envelope{Version: 1, RequestId: req.RequestId, SessionId: "mock-secret", Payload: &pb.Envelope_Connected{Connected: &pb.Connected{HeartbeatIntervalMs: 5000, ResumeCredential: []byte(strings.Repeat("x", 32))}}}
		respond(ctx, c, reply)
	}))
	t.Cleanup(server.Close)
	return "ws" + strings.TrimPrefix(server.URL, "http") + "/ws", done
}

func RunPeer(t *testing.T, Expect string, respond func(context.Context, *websocket.Conn, *pb.Envelope)) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 23*time.Second)
	defer cancel()
	url, done := PeerServer(t, ctx, respond)
	cmd := exec.CommandContext(ctx, Executable(t, "LIVEMESH_CLIENT"), "--endpoint", url, "--heartbeats", "1")
	cmd.Env = append(ChildEnv(), "LIVEMESH_TOKEN="+TestToken)
	out, err := cmd.CombinedOutput()
	cancel()
	log := string(out)
	if strings.Contains(log, "mock-secret") || strings.Contains(log, TestToken) {
		t.Fatal("secret in client output")
	}
	if !strings.Contains(log, Expect) || (Expect == "PONG") != (err == nil) || (Expect == "PONG") != strings.Contains(log, "PONG ping-1") {
		t.Fatalf("wanted %s, got %s (%v)", Expect, log, err)
	}
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("no client")
	}
}

func Send(ctx context.Context, c *websocket.Conn, e *pb.Envelope) error {
	data, err := proto.Marshal(e)
	if err != nil {
		return err
	}
	return c.Write(ctx, websocket.MessageBinary, data)
}

func CheckControlOnly(t *testing.T, ctx context.Context, c *websocket.Conn, want time.Duration) {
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

func TestDial(t *testing.T, ctx context.Context, url string) *websocket.Conn {
	t.Helper()
	c, _, err := websocket.Dial(ctx, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.CloseNow() })
	return c
}

type Console struct {
	Cmd    *exec.Cmd
	Input  io.WriteCloser
	Lines  chan string
	Stderr bytes.Buffer
}

func StartConsole(t *testing.T, ctx context.Context, url, token string, options ...string) *Console {
	t.Helper()
	args := append([]string{"--endpoint", url}, options...)
	cmd := exec.CommandContext(ctx, Executable(t, "LIVEMESH_CLIENT"), args...)
	cmd.Env = append(ChildEnv(), "LIVEMESH_TOKEN="+token)
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	p := &Console{Cmd: cmd, Input: in, Lines: make(chan string, 32)}
	cmd.Stderr = &p.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		in.Close()
		if cmd.ProcessState == nil {
			cmd.Process.Kill()
			cmd.Wait()
		}
		if strings.Contains(p.Stderr.String(), token) || ContainsAccess(p.Stderr.String()) {
			t.Error("credential leaked on stderr")
		}
	})
	go func() {
		defer close(p.Lines)
		s := bufio.NewScanner(out)
		for s.Scan() {
			select {
			case p.Lines <- s.Text():
			case <-ctx.Done():
				return
			}
		}
	}()
	p.Expect(t, "CONNECTED connect-1")
	return p
}

func (p *Console) Send(t *testing.T, line string) {
	t.Helper()
	if _, err := io.WriteString(p.Input, line+"\n"); err != nil {
		t.Fatal(err)
	}
}

func (p *Console) Expect(t *testing.T, prefix string, want ...string) string {
	t.Helper()
	deadline := time.After(8 * time.Second)
	for {
		select {
		case line, ok := <-p.Lines:
			if !ok {
				t.Fatalf("exited waiting for %s", prefix)
			}
			if strings.Contains(line, TestToken) || strings.Contains(line, SecondToken) || strings.Contains(line, ThirdToken) || strings.Contains(line, "mock-secret") || ContainsAccess(line) {
				t.Fatal("credential leaked")
			}
			if strings.HasPrefix(line, "PONG ") && !strings.HasPrefix(prefix, "PONG") {
				continue
			}
			if strings.HasPrefix(line, "COMMAND ") && !strings.HasPrefix(prefix, "COMMAND") {
				continue
			}
			if !strings.HasPrefix(line, prefix) {
				t.Fatalf("wanted %s, got %s", prefix, line)
			}
			for _, part := range want {
				if !strings.Contains(line, part) {
					t.Fatalf("missing %s in %s", part, line)
				}
			}
			t.Log(line)
			return line
		case <-deadline:
			t.Fatalf("timeout waiting for %s", prefix)
		}
	}
}

func (p *Console) Quit(t *testing.T) {
	t.Helper()
	p.Send(t, "quit")
	p.Expect(t, "CLOSED")
	if err := p.Cmd.Wait(); err != nil {
		t.Fatal(err)
	}
}

func ChildEnv() []string {
	var env []string
	for _, v := range os.Environ() {
		key := strings.ToUpper(strings.SplitN(v, "=", 2)[0])
		if strings.HasPrefix(key, "LIVEMESH_") || strings.HasPrefix(key, "PG") {
			continue
		}
		env = append(env, v)
	}
	return env
}

func Maintenance(t *testing.T, bin, dsn string, args ...string) *exec.Cmd {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 9*time.Second)
	t.Cleanup(cancel)
	cmd := exec.CommandContext(ctx, bin, append([]string{"room"}, args...)...)
	cmd.Env = append(ChildEnv(), "LIVEMESH_DATABASE_URL="+dsn)
	return cmd
}

func ExpectResult(t *testing.T, out []byte, err error, success bool, parts ...string) {
	t.Helper()
	if (err == nil) != success || bytes.Contains(out, []byte("READY")) {
		t.Fatalf("unexpected management exit (%v), success wanted: %v", err, success)
	}
	for _, part := range parts {
		if !bytes.Contains(out, []byte(part)) {
			t.Fatalf("missing management result %q", part)
		}
	}
}

func InitProfile(t *testing.T, bin, dsn string) {
	t.Helper()
	out, err := Maintenance(t, bin, dsn, "init").CombinedOutput()
	ExpectResult(t, out, err, true, "CREATED")
}

func ContainsAccess(line string) bool {
	return strings.Contains(line, "mock://") || strings.Contains(line, "mock-access-") || strings.Contains(line, "ticket=") ||
		strings.Contains(line, "rtc://") || strings.Contains(line, "token=")
}

func ExpectGrant(t *testing.T, b *Console, id, live, generation string) {
	t.Helper()
	action := "REQUESTING"
	if generation != "1" {
		action = "RENEWING"
	}
	prefix := "WATCH " + id + " " + live + " "
	b.Expect(t, prefix+action, "generation="+generation)
	b.Expect(t, prefix+"GRANTED", "generation="+generation)
}

func StartWatching(t *testing.T, ctx context.Context, format, mode string) (string, *Console, *Console, func() string) {
	t.Helper()
	url, stop := StartServer(t, ctx, "-mock-address", format, "-mock-media", mode)
	a := StartConsole(t, ctx, url, TestToken)
	a.Send(t, "join 1001")
	a.Expect(t, "JOINED room-1", "self=A")
	a.Send(t, "start")
	a.Expect(t, "OP start L1 P1 PROCESSING")
	a.Expect(t, "LIVE id=L1 phase=PREPARING")
	a.Expect(t, "ACCESS_GRANTED")
	a.Expect(t, "LIVE id=L1 phase=LIVE")
	b := StartConsole(t, ctx, url, SecondToken)
	b.Send(t, "join 1001")
	b.Expect(t, "JOINED room-1", "self=B", "id=L1 phase=LIVE")
	a.Expect(t, "SNAPSHOT", "count=2")
	return url, a, b, stop
}

func StopFirst(t *testing.T, a, b *Console, rev string) {
	t.Helper()
	a.Send(t, "stop L1")
	a.Expect(t, "OP stop L1 S1 PROCESSING")
	for _, p := range []*Console{a, b} {
		p.Expect(t, "LIVE id=L1 phase=ENDED", rev)
	}
}

func StartMic(t *testing.T, ctx context.Context, mode, format string, third bool) (string, *Console, *Console, func() string) {
	t.Helper()
	url, stop := StartTestServer(t, ctx, third, "-mock-rtc", mode, "-mock-address", format)
	a := StartConsole(t, ctx, url, TestToken)
	a.Send(t, "join 1001")
	a.Expect(t, "JOINED", "self=A")
	a.Send(t, "start")
	a.Expect(t, "OP start L1 P1 PROCESSING")
	a.Expect(t, "LIVE id=L1 phase=PREPARING")
	a.Expect(t, "ACCESS_GRANTED")
	a.Expect(t, "LIVE id=L1 phase=LIVE")
	b := StartConsole(t, ctx, url, SecondToken)
	b.Send(t, "join 1001")
	b.Expect(t, "JOINED", "self=B", "mock_seat=empty")
	a.Expect(t, "SNAPSHOT", "count=2")
	ExpectGrant(t, b, "W1", "L1", "1")
	return url, a, b, stop
}

func ApplyMic(t *testing.T, a, v *Console, id, user string) {
	t.Helper()
	v.Send(t, "mic-apply L1")
	for _, p := range []*Console{a, v} {
		p.Expect(t, "MOCK_MIC "+id+" L1 WAITING", "user="+user)
	}
}

func ApproveMic(t *testing.T, a, v *Console, id string) {
	t.Helper()
	a.Send(t, "mic-approve L1 "+id)
	for _, p := range []*Console{a, v} {
		p.Expect(t, "MOCK_MIC "+id+" L1 RESERVED")
	}
}

func ChangeProfile(t *testing.T, dsn string) {
	t.Helper()
	out, err := Maintenance(t, Executable(t, "LIVEMESH_SERVER"), dsn, "rename", "--expected-version", "1", "--title", "周末直播").CombinedOutput()
	ExpectResult(t, out, err, true, "UPDATED version=2")
}

func StartProfileLive(t *testing.T, a, b *Console) {
	StartProfileLiveAt(t, a, b, "L1", "P1", "W1")
}

func StartProfileLiveAt(t *testing.T, a, b *Console, liveID, pubOp, watchID string) {
	t.Helper()
	a.Send(t, "start")
	a.Expect(t, "OP start "+liveID+" "+pubOp+" PROCESSING")
	a.Expect(t, "LIVE id="+liveID+" phase=PREPARING")
	a.Expect(t, "ACCESS_GRANTED")
	a.Expect(t, "LIVE id="+liveID+" phase=LIVE")
	b.Expect(t, "LIVE id="+liveID+" phase=PREPARING")
	b.Expect(t, "LIVE id="+liveID+" phase=LIVE")
	ExpectGrant(t, b, watchID, liveID, "1")
}

func StopLiveAt(t *testing.T, a, b *Console, liveID, stopOp, rev string) {
	t.Helper()
	a.Send(t, "stop "+liveID)
	a.Expect(t, "OP stop "+liveID+" "+stopOp+" PROCESSING")
	for _, p := range []*Console{a, b} {
		p.Expect(t, "LIVE id="+liveID+" phase=ENDED", rev)
	}
}

func VerifyProfile(t *testing.T, dsn string) {
	t.Helper()
	out, err := Maintenance(t, Executable(t, "LIVEMESH_SERVER"), dsn, "show").CombinedOutput()
	ExpectResult(t, out, err, true, `room=1001 title="周末直播" owner=A version=2`)
}

type Bridge struct{ Down, Up net.Conn }

func ProxyRecovery(t *testing.T, ctx context.Context, url string) (string, <-chan Bridge) {
	t.Helper()
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	links := make(chan Bridge, 4)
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
			case links <- Bridge{down, up}:
			case <-ctx.Done():
				return
			}
		}
	}()
	return "ws://" + l.Addr().String() + "/ws", links
}

func AssertResumeRejectedAfterRestart(t *testing.T, ctx context.Context, wsURL string) {
	t.Helper()
	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatalf("dial restarted server: %v", err)
	}
	defer conn.Close(websocket.StatusNormalClosure, "")
	env := &pb.Envelope{
		Version:   1,
		RequestId: "resume-after-restart",
		Payload: &pb.Envelope_Resume{Resume: &pb.Resume{
			PreviousSessionId: "pre-restart-session",
			ResumeCredential:  []byte(strings.Repeat("R", 32)),
		}},
	}
	raw, err := proto.Marshal(env)
	if err != nil {
		t.Fatal(err)
	}
	if err := conn.Write(ctx, websocket.MessageBinary, raw); err != nil {
		t.Fatal(err)
	}
	_, replyRaw, err := conn.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var reply pb.Envelope
	if err := proto.Unmarshal(replyRaw, &reply); err != nil {
		t.Fatal(err)
	}
	if reply.GetError() == nil || reply.GetError().GetCode() != "REAUTH_REQUIRED" {
		t.Fatalf("expected REAUTH_REQUIRED for pre-restart Resume, got %+v", reply.GetError())
	}
}
