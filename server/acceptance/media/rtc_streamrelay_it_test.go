//go:build rtc_it

package media

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	pb "github.com/Hex4C59/live-mesh/generated/go/client/v1"
	"github.com/coder/websocket"
	"google.golang.org/protobuf/proto"
)

type itWSClient struct {
	conn      *websocket.Conn
	sessionID string
	requestID int
	roomID    uint64
	t         *testing.T
}

func dialITClient(t *testing.T, ctx context.Context, wsURL, credential string) *itWSClient {
	t.Helper()
	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	c := &itWSClient{conn: conn, requestID: 0, t: t}
	env := &pb.Envelope{Version: 1, RequestId: "connect", Payload: &pb.Envelope_Connect{Connect: &pb.Connect{Credential: credential}}}
	raw, _ := proto.Marshal(env)
	if err := conn.Write(ctx, websocket.MessageBinary, raw); err != nil {
		t.Fatal(err)
	}
	_, data, err := conn.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var reply pb.Envelope
	if err := proto.Unmarshal(data, &reply); err != nil || reply.GetConnected() == nil {
		t.Fatalf("connect failed: %+v err=%v", reply.GetError(), err)
	}
	c.sessionID = reply.GetSessionId()
	return c
}

func (c *itWSClient) send(e *pb.Envelope) {
	c.t.Helper()
	c.requestID++
	e.Version = 1
	e.RequestId = fmt.Sprintf("it-req-%d", c.requestID)
	e.SessionId = c.sessionID
	if e.RoomId == 0 {
		e.RoomId = c.roomID
	}
	raw, err := proto.Marshal(e)
	if err != nil {
		c.t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := c.conn.Write(ctx, websocket.MessageBinary, raw); err != nil {
		c.t.Fatal(err)
	}
}

func (c *itWSClient) read(timeout time.Duration) *pb.Envelope {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	_, data, err := c.conn.Read(ctx)
	if err != nil {
		return nil
	}
	var env pb.Envelope
	if proto.Unmarshal(data, &env) != nil {
		return nil
	}
	return &env
}

func (c *itWSClient) waitFor(timeout time.Duration, pred func(*pb.Envelope) bool) *pb.Envelope {
	c.t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		env := c.read(time.Until(deadline))
		if env == nil {
			break
		}
		if pred(env) {
			return env
		}
	}
	return nil
}

type hostConsole struct {
	cmd   *exec.Cmd
	in    io.WriteCloser
	mu    sync.Mutex
	lines []string
}

func startHostConsole(ctx context.Context, bin, wsURL, token string) (*hostConsole, error) {
	absBin, err := filepath.Abs(bin)
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, absBin, "--endpoint", wsURL, "--headless",
		"--video", "synthetic", "--audio", "synthetic", "--auto-access")
	cmd.Env = append(os.Environ(),
		"PATH="+`D:\Dev\Toolchains\MSYS2\mingw64\bin;`+os.Getenv("PATH"),
		"LIVEMESH_TOKEN="+token)
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	h := &hostConsole{cmd: cmd, in: in}
	go func() {
		sc := bufio.NewScanner(out)
		sc.Buffer(make([]byte, 65536), 65536)
		for sc.Scan() {
			h.mu.Lock()
			h.lines = append(h.lines, sc.Text())
			h.mu.Unlock()
		}
	}()
	return h, nil
}

func (h *hostConsole) send(line string) {
	_, _ = io.WriteString(h.in, line+"\n")
}

func (h *hostConsole) snapshot() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.lines...)
}

func (h *hostConsole) waitFor(substr string, timeout time.Duration) string {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		for _, line := range h.snapshot() {
			if strings.Contains(line, substr) {
				return line
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	return ""
}

func wslExec(dir, script string) (string, error) {
	cmd := exec.Command("wsl", "-e", "bash", "-lc", fmt.Sprintf("cd %s && %s", dir, script))
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func TestStreamRelayRTCMicJointAC135(t *testing.T) {
	srDir := os.Getenv("LIVEMESH_SR_WSL_DIR")
	dsn := os.Getenv("LIVEMESH_DATABASE_URL")
	if srDir == "" || dsn == "" {
		t.Skip("set LIVEMESH_SR_WSL_DIR and LIVEMESH_DATABASE_URL")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Second)
	defer cancel()

	// Isolate control state in a new schema derived from the DSN.
	parsedDSN, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	itSchema := fmt.Sprintf("rtc_it_%d", time.Now().UnixNano()%1000000000)
	setup := fmt.Sprintf(`CREATE SCHEMA %s; SET search_path TO %s;`, itSchema, itSchema)
	createOut, err := exec.Command("wsl", "-e", "bash", "-lc",
		fmt.Sprintf(`psql '%s' -v ON_ERROR_STOP=1 -c %q`, dsn, setup)).CombinedOutput()
	if err != nil {
		t.Fatalf("create isolated schema failed: %v %s", err, string(createOut))
	}
	itDSN := *parsedDSN
	itDSN.RawQuery = parsedDSN.RawQuery + "&options=-c%20search_path%3D" + itSchema
	_ = itSchema

	freeTCPPort := func() int {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		p := l.Addr().(*net.TCPAddr).Port
		l.Close()
		return p
	}
	freeUDPPort := func() int {
		c, err := net.ListenPacket("udp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		p := c.LocalAddr().(*net.UDPAddr).Port
		c.Close()
		return p
	}
	rtmpPort := freeTCPPort()
	httpPort := freeTCPPort()
	controlPort := freeTCPPort()
	rtcPort := freeUDPPort()
	wsPort := freeTCPPort()
	const ctlToken = "it-rtc-control-secret-9c8b7a"

	logDir := filepath.Join("..", "..", "..", "test-results")
	sr := exec.Command("wsl", "-e", "bash", "-lc",
		fmt.Sprintf("cd %s && exec ./build/debug/streamrelay --rtmp --port %d --http-port %d --control-port %d --control-token %s --rtc-port %d",
			srDir, rtmpPort, httpPort, controlPort, ctlToken, rtcPort))
	srLog, _ := os.Create(filepath.Join(logDir, "rtc_it_streamrelay.log"))
	if srLog != nil {
		sr.Stdout, sr.Stderr = srLog, srLog
		defer srLog.Close()
	}
	if err := sr.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_, _ = wslExec(srDir, fmt.Sprintf("fuser -k %d/tcp %d/tcp %d/udp %d/tcp 2>/dev/null || true",
			controlPort, httpPort, rtcPort, rtmpPort))
		_ = sr.Process.Kill()
	}()

	readySR := false
	for i := 0; i < 60; i++ {
		rq, _ := http.NewRequest("GET", fmt.Sprintf("http://127.0.0.1:%d/control/v1/rtc/sessions?stream_key=x", controlPort), nil)
		rq.Header.Set("X-Control-Token", ctlToken)
		r, err := http.DefaultClient.Do(rq)
		if err == nil {
			r.Body.Close()
			if r.StatusCode == 200 {
				readySR = true
				break
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	if !readySR {
		t.Fatal("StreamRelay control/RTC not ready")
	}

	goBin, err := filepath.Abs(filepath.Join("..", "..", "..", "out", "livemesh.exe"))
	if err != nil {
		t.Fatal(err)
	}
	goCmd := exec.Command(goBin, "-listen", fmt.Sprintf("127.0.0.1:%d", wsPort),
		"-media-provider=streamrelay",
		"-publish-base=rtmp://127.0.0.1:"+itoa(rtmpPort)+"/live",
		"-play-base=http://127.0.0.1:"+itoa(httpPort)+"/live",
		"-media-control-url=http://127.0.0.1:"+itoa(controlPort),
		"-media-control-token="+ctlToken,
		"-rtc-url=rtc://127.0.0.1:"+itoa(rtcPort),
	)
	goCmd.Env = append(os.Environ(), "LIVEMESH_DATABASE_URL="+itDSN.String(),
		"LIVEMESH_TOKEN_A=it-rtc-token-a", "LIVEMESH_TOKEN_B=it-rtc-token-b")
	initCmd := exec.Command(goBin, "room", "init")
	initCmd.Env = goCmd.Env
	if initOut, err := initCmd.CombinedOutput(); err != nil {
		t.Fatalf("room init failed: %v %s", err, string(initOut))
	}
	goLog, _ := os.Create(filepath.Join(logDir, "rtc_it_go.log"))
	if goLog != nil {
		goCmd.Stderr = goLog
		defer goLog.Close()
	}
	goOutReader, err := goCmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := goCmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = goCmd.Process.Kill() }()
	goReadyCh := make(chan bool, 1)
	go func() {
		sc := bufio.NewScanner(goOutReader)
		for sc.Scan() {
			if strings.HasPrefix(sc.Text(), "READY ws://") {
				goReadyCh <- true
				return
			}
		}
		goReadyCh <- false
	}()
	select {
	case ok := <-goReadyCh:
		if !ok {
			t.Fatal("Go server exited before READY")
		}
	case <-time.After(15 * time.Second):
		t.Fatal("Go server READY timeout")
	}

	wsURL := fmt.Sprintf("ws://127.0.0.1:%d/ws", wsPort)
	host, err := startHostConsole(ctx, filepath.Join("..", "..", "..", "client", "build", "live_mesh_client.exe"), wsURL, "it-rtc-token-a")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		host.send("quit")
		time.Sleep(300 * time.Millisecond)
		_ = host.cmd.Process.Kill()
	}()
	if host.waitFor("CONNECTED", 10*time.Second) == "" {
		t.Fatalf("host client not connected, lines=%v", host.snapshot())
	}
	host.send("join 1001")
	if host.waitFor("JOINED", 10*time.Second) == "" {
		t.Fatal("host did not join")
	}
	host.send("start")
	if host.waitFor("PUBLISH_STARTED", 15*time.Second) == "" {
		t.Fatalf("host did not start publishing, lines=%v", host.snapshot())
	}
	if host.waitFor("phase=LIVE", 25*time.Second) == "" {
		t.Fatalf("live did not reach LIVE, lines=%v", host.snapshot())
	}
	t.Log("HOST LIVE WITH REAL RTMP MEDIA READY")

	viewer := dialITClient(t, ctx, wsURL, "it-rtc-token-b")
	defer viewer.conn.CloseNow()
	viewer.roomID = 1001
	viewer.send(&pb.Envelope{Payload: &pb.Envelope_JoinRoom{JoinRoom: &pb.JoinRoom{}}})
	if viewer.waitFor(8*time.Second, func(e *pb.Envelope) bool { return e.GetJoined() != nil }) == nil {
		t.Fatal("viewer join failed")
	}
	if viewer.waitFor(10*time.Second, func(e *pb.Envelope) bool {
		w := e.GetWatchChanged()
		return w != nil && w.GetStatus().GetState() == pb.WatchState_WATCH_GRANTED
	}) == nil {
		t.Fatal("viewer did not get watch grant")
	}

	liveID := "L1"
	viewer.send(&pb.Envelope{CommandId: hexCmd(1), Payload: &pb.Envelope_ApplyMic{ApplyMic: &pb.ApplyMic{LiveId: liveID}}})
	appID := ""
	waitAppDeadline := time.Now().Add(8 * time.Second)
	for appID == "" && time.Now().Before(waitAppDeadline) {
		for _, line := range host.snapshot() {
			if strings.HasPrefix(line, "MOCK_MIC ") && strings.Contains(line, "WAITING") {
				fields := strings.Fields(line)
				if len(fields) >= 4 {
					appID = fields[1]
				}
			}
		}
		if appID == "" {
			time.Sleep(100 * time.Millisecond)
		}
	}
	if appID == "" {
		t.Fatalf("could not parse application_id from host console: %v", host.snapshot())
	}
	t.Log("APPLICATION ID:", appID)

	host.send("mic-approve " + liveID + " " + appID)
	micUpd := viewer.waitFor(8*time.Second, func(e *pb.Envelope) bool {
		u := e.GetMicUpdated()
		return u != nil && u.GetStatus().GetState() == pb.MicState_MIC_ACTIVE
	})
	if micUpd == nil {
		t.Fatal("viewer did not get MIC_ACTIVE")
	}
	access := micUpd.GetMicUpdated().GetAccess()
	var parsed struct {
		PublishURL string `json:"publish_url"`
		ListenURL  string `json:"listen_url"`
	}
	if err := json.Unmarshal([]byte(access), &parsed); err != nil {
		t.Fatalf("mic access not JSON: %q (%v)", access, err)
	}
	if strings.Contains(access, ctlToken) {
		t.Fatal("control token leaked in access")
	}
	t.Logf("MIC_ACTIVE access ok publish_url=%s", redactURL(parsed.PublishURL))

	recvScript := fmt.Sprintf("timeout 15 python3 tools/rtc_peer.py recv '%s' --count 3 --timeout-ms 6000", parsed.ListenURL)
	sendScript := fmt.Sprintf("timeout 15 python3 tools/rtc_peer.py send '%s' --count 5 --interval-ms 50", parsed.PublishURL)

	recvOut := make(chan string, 1)
	go func() {
		out, _ := wslExec(srDir, recvScript)
		recvOut <- out
	}()
	time.Sleep(700 * time.Millisecond)
	if out, err := wslExec(srDir, sendScript); err != nil {
		t.Fatalf("rtc send failed: %v %s", err, out)
	}
	recvRes := <-recvOut
	if !strings.Contains(recvRes, "RECEIVED 3") {
		t.Fatalf("expected 3 forwarded RTP packets, got %q", recvRes)
	}
	t.Log("REAL RTP FORWARDED: RECEIVED 3")

	// Leave mic revokes tickets and disconnects endpoints.
	viewer.send(&pb.Envelope{CommandId: hexCmd(3), Payload: &pb.Envelope_LeaveMic{LeaveMic: &pb.LeaveMic{
		LiveId: liveID, ApplicationId: appID,
	}}})
	revoked := false
	pollDeadline := time.Now().Add(8 * time.Second)
	for !revoked && time.Now().Before(pollDeadline) {
		viewer.requestID++
		viewer.send(&pb.Envelope{RequestId: fmt.Sprintf("it-status-%d", viewer.requestID),
			Payload: &pb.Envelope_MicQuery{MicQuery: &pb.GetMicStatus{ApplicationId: appID}}})
		if env := viewer.waitFor(2*time.Second, func(e *pb.Envelope) bool {
			st := e.GetMicStatus()
			return st != nil && st.GetApplicationId() == appID
		}); env != nil && env.GetMicStatus().GetRevoke() == pb.OperationState_SUCCEEDED {
			revoked = true
		}
		if !revoked {
			time.Sleep(100 * time.Millisecond)
		}
	}
	if !revoked {
		t.Fatal("mic leave did not report revoke SUCCEEDED via mic-status")
	}
	replayOut, _ := wslExec(srDir, fmt.Sprintf("python3 tools/rtc_peer.py send '%s' --count 1 2>&1 || true", parsed.PublishURL))
	if !strings.Contains(replayOut, "HELLO rejected") {
		t.Fatalf("revoked publish ticket was not rejected on replay: %q", replayOut)
	}
	t.Log("REVOKED TICKET REPLAY REJECTED: HELLO rejected")

	// Re-grant then host stop -> RevokeLive revokes RTC tickets too.
	viewer.send(&pb.Envelope{CommandId: hexCmd(4), Payload: &pb.Envelope_ApplyMic{ApplyMic: &pb.ApplyMic{LiveId: liveID}}})
	appID2 := ""
	waitApp2 := time.Now().Add(8 * time.Second)
	for appID2 == "" && time.Now().Before(waitApp2) {
		for _, line := range host.snapshot() {
			if strings.HasPrefix(line, "MOCK_MIC ") && strings.Contains(line, "WAITING") {
				fields := strings.Fields(line)
				if len(fields) >= 4 && fields[1] != appID {
					appID2 = fields[1]
				}
			}
		}
		if appID2 == "" {
			time.Sleep(100 * time.Millisecond)
		}
	}
	if appID2 == "" {
		t.Fatalf("second mic app id missing: %v", host.snapshot())
	}
	host.send("mic-approve " + liveID + " " + appID2)
	micUpd2 := viewer.waitFor(8*time.Second, func(e *pb.Envelope) bool {
		u := e.GetMicUpdated()
		return u != nil && u.GetStatus().GetState() == pb.MicState_MIC_ACTIVE
	})
	if micUpd2 == nil {
		t.Fatal("second MIC_ACTIVE missing")
	}
	var parsed2 struct {
		PublishURL string `json:"publish_url"`
	}
	if err := json.Unmarshal([]byte(micUpd2.GetMicUpdated().GetAccess()), &parsed2); err != nil {
		t.Fatalf("second mic access not JSON: %v", err)
	}

	host.send("stop " + liveID)
	if host.waitFor("phase=ENDED", 15*time.Second) == "" {
		t.Fatal("live did not reach ENDED")
	}
	time.Sleep(500 * time.Millisecond)
	replayOut2, _ := wslExec(srDir, fmt.Sprintf("python3 tools/rtc_peer.py send '%s' --count 1 2>&1 || true", parsed2.PublishURL))
	if !strings.Contains(replayOut2, "HELLO rejected") {
		t.Fatalf("stop-live RTC ticket not revoked: %q", replayOut2)
	}
	t.Log("REVOKELIVE RTC TICKET REJECTED AFTER STOP")

	for _, line := range host.snapshot() {
		if strings.Contains(line, "token=") || strings.Contains(line, ctlToken) {
			t.Fatalf("client console leaked credential: %q", line)
		}
	}
	for _, p := range []string{filepath.Join(logDir, "rtc_it_streamrelay.log"), filepath.Join(logDir, "rtc_it_go.log")} {
		b, err := os.ReadFile(p)
		if err == nil {
			if strings.Contains(string(b), ctlToken) || strings.Contains(string(b), "token=") {
				t.Fatalf("secret or token query leaked in %s", p)
			}
		}
	}
}

func hexCmd(n int) string {
	return fmt.Sprintf("%032x", n)
}

func itoa(v int) string {
	return fmt.Sprintf("%d", v)
}

func redactURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "<redacted>"
	}
	u.RawQuery = "token=REDACTED"
	return u.String()
}
