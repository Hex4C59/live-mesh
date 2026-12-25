//go:build rtc_it

package media

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Hex4C59/live-mesh/server/internal/adapters"
	"github.com/Hex4C59/live-mesh/server/internal/room"
)

// TestStreamRelayRTCMicRevokeRetryJointAC141 runs the real StreamRelay RTC process
// behind a loopback control proxy that can fail revocations, then drives the
// LiveMesh StreamRelay adapter against it.
func TestStreamRelayRTCMicRevokeRetryJointAC141(t *testing.T) {
	srDir := os.Getenv("LIVEMESH_SR_WSL_DIR")
	if srDir == "" {
		t.Skip("set LIVEMESH_SR_WSL_DIR")
	}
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
	controlPort := freeTCPPort()
	rtcPort := freeUDPPort()
	const ctlToken = "it-rtc-retry-control-secret-7a6b5c"

	logDir := filepath.Join("..", "..", "..", "test-results")
	_ = os.MkdirAll(logDir, 0o755)
	srLogPath := filepath.Join(logDir, "rtc_retry_it_streamrelay.log")
	sr := exec.Command("wsl", "-e", "bash", "-lc",
		fmt.Sprintf("cd %s && exec ./build/debug/streamrelay --rtmp --port 0 --http-port 0 --control-port %d --control-token %s --rtc-port %d",
			srDir, controlPort, ctlToken, rtcPort))
	srLog, _ := os.Create(srLogPath)
	if srLog != nil {
		sr.Stdout, sr.Stderr = srLog, srLog
		defer srLog.Close()
	}
	if err := sr.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_, _ = wslExec(srDir, fmt.Sprintf("fuser -k %d/tcp %d/udp 2>/dev/null || true",
			controlPort, rtcPort))
		_ = sr.Process.Kill()
	}()
	ready := false
	for i := 0; i < 60; i++ {
		rq, _ := http.NewRequest("GET",
			fmt.Sprintf("http://127.0.0.1:%d/control/v1/rtc/sessions?stream_key=x", controlPort), nil)
		rq.Header.Set("X-Control-Token", ctlToken)
		r, err := http.DefaultClient.Do(rq)
		if err == nil {
			r.Body.Close()
			if r.StatusCode == 200 {
				ready = true
				break
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	if !ready {
		t.Fatal("StreamRelay control/RTC not ready")
	}

	// Loopback proxy that fails every revoke while the injected outage is active.
	target, err := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", controlPort))
	if err != nil {
		t.Fatal(err)
	}
	proxy := httputil.NewSingleHostReverseProxy(target)
	var failRevokes atomic.Bool
	var revokeAttempts atomic.Int32
	ctrl := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/control/v1/grants/revoke" {
			revokeAttempts.Add(1)
			if failRevokes.Load() {
				w.WriteHeader(http.StatusBadGateway)
				_, _ = w.Write([]byte(`{"ok":false,"error":"injected"}`))
				return
			}
		}
		proxy.ServeHTTP(w, r)
	}))
	defer ctrl.Close()

	ad := adapters.StreamRelay{
		PublishBaseURL:      "rtmp://127.0.0.1:1935/live",
		PlayBaseURL:         "http://127.0.0.1:8080/live",
		ControlURL:          ctrl.URL,
		ControlToken:        ctlToken,
		RTCURL:              fmt.Sprintf("rtc://127.0.0.1:%d", rtcPort),
		RevokeRetryInterval: 200 * time.Millisecond,
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	jobs := make(chan room.MediaJob, 8)
	events := make(chan room.MediaEvent, 16)
	go ad.Run(ctx, jobs, events)

	type rtcAccess struct {
		PublishURL string `json:"publish_url"`
		ListenURL  string `json:"listen_url"`
	}
	requestMic := func(liveID, opID, appID string) (rtcAccess, []string) {
		t.Helper()
		jobs <- room.MediaJob{Action: room.RequestMic, LiveID: liveID, OperationID: opID,
			ApplicationID: appID, Reference: "streamrelay:" + liveID}
		ev := <-events
		if ev.Result != room.Granted {
			t.Fatalf("expected mic grant for %s/%s: %+v", liveID, appID, ev)
		}
		var parsed rtcAccess
		if err := json.Unmarshal([]byte(ev.Access), &parsed); err != nil {
			t.Fatalf("invalid access json: %v", err)
		}
		var tokens []string
		for _, raw := range []string{parsed.PublishURL, parsed.ListenURL} {
			u, err := url.Parse(raw)
			if err != nil {
				t.Fatal(err)
			}
			tokens = append(tokens, u.Query().Get("token"))
		}
		return parsed, tokens
	}
	peerOut := func(mode, rawURL, extra string) string {
		t.Helper()
		script := fmt.Sprintf("timeout 10 python3 tools/rtc_peer.py %s '%s' %s 2>&1 || true",
			mode, rawURL, extra)
		out, _ := wslExec(srDir, script)
		return out
	}

	access1, tokens1 := requestMic("L1", "M1", "A1")
	if out := peerOut("send", access1.PublishURL, "--count 1"); !strings.Contains(out, "SENT 1") {
		t.Fatalf("publish ticket should be accepted before revoke: %q", out)
	}

	// Injected control-plane outage: RevokeMic reports RevokeDenied and keeps tickets valid.
	failRevokes.Store(true)
	jobs <- room.MediaJob{Action: room.RevokeMic, LiveID: "L1", OperationID: "RM1", ApplicationID: "A1"}
	if ev := <-events; ev.Result != room.RevokeDenied {
		t.Fatalf("expected RevokeDenied during outage: %+v", ev)
	}
	if out := peerOut("send", access1.PublishURL, "--count 1"); !strings.Contains(out, "SENT 1") {
		t.Fatalf("ticket should stay valid while revoke is unconfirmed: %q", out)
	}

	// A new live grant is created while the old revoke is pending.
	access2, _ := requestMic("L2", "M2", "A2")

	// Control plane recovers: the pending revoke is retried to success.
	failRevokes.Store(false)
	deadline := time.Now().Add(6 * time.Second)
	rejected := false
	for time.Now().Before(deadline) {
		if strings.Contains(peerOut("send", access1.PublishURL, "--count 1"), "HELLO rejected") {
			rejected = true
			break
		}
		time.Sleep(150 * time.Millisecond)
	}
	if !rejected {
		t.Fatal("retried revoke did not invalidate the old publish ticket")
	}
	if out := peerOut("recv", access1.ListenURL, "--count 1 --timeout-ms 200"); !strings.Contains(out, "HELLO rejected") {
		t.Fatalf("retried revoke did not invalidate the old listen ticket: %q", out)
	}
	if attempts := revokeAttempts.Load(); attempts < 3 {
		t.Fatalf("expected initial attempts plus retries, got %d revoke calls", attempts)
	}

	// The new live's tickets stay active while the old live's retry succeeded.
	if out := peerOut("send", access2.PublishURL, "--count 1"); !strings.Contains(out, "SENT 1") {
		t.Fatalf("new live publish ticket must stay valid: %q", out)
	}
	if out := peerOut("recv", access2.ListenURL, "--count 1 --timeout-ms 200"); strings.Contains(out, "HELLO rejected") {
		t.Fatalf("new live listen ticket must stay valid: %q", out)
	}
	jobs <- room.MediaJob{Action: room.RevokeMic, LiveID: "L2", OperationID: "RM2", ApplicationID: "A2"}
	if ev := <-events; ev.Result != room.Revoked {
		t.Fatalf("expected new live revoke to succeed: %+v", ev)
	}
	if out := peerOut("send", access2.PublishURL, "--count 1"); !strings.Contains(out, "HELLO rejected") {
		t.Fatalf("new live ticket was not revoked: %q", out)
	}

	// Logs must not leak tickets or the control token.
	if srLog != nil {
		_ = srLog.Sync()
	}
	if b, err := os.ReadFile(srLogPath); err == nil {
		text := string(b)
		if strings.Contains(text, ctlToken) || strings.Contains(text, "token=") {
			t.Fatal("control token or token query leaked in StreamRelay log")
		}
		for _, tok := range tokens1 {
			if tok != "" && strings.Contains(text, tok) {
				t.Fatal("ticket leaked in StreamRelay log")
			}
		}
	}
	t.Log("REVOKE FAILURE INJECTED -> RevokeDenied -> RETRIED -> OLD TICKETS REJECTED; NEW LIVE UNAFFECTED")
}
