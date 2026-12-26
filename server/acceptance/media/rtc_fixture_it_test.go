//go:build rtc_it

package media

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	. "github.com/Hex4C59/live-mesh/server/internal/processtest"
)

// Each test owns its relay and uses only public endpoints and the external test peer.
type rtcRelay struct {
	dir, control, token, rtmp, http, rtc string
	tickets                              []string
}

func startRTCRelay(t *testing.T) *rtcRelay {
	t.Helper()
	dir := os.Getenv("LIVEMESH_SR_WSL_DIR")
	bin := os.Getenv("LIVEMESH_SR_WSL_BIN")
	if !strings.HasPrefix(dir, "/") || !strings.HasPrefix(bin, "/") {
		t.Fatal("set LIVEMESH_SR_WSL_DIR and LIVEMESH_SR_WSL_BIN to absolute Linux paths")
	}
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	r := &rtcRelay{dir: dir, control: fmt.Sprintf("http://127.0.0.1:%d", port), token: rand.Text()}
	// Close stdin to signal only this shell's child, never unrelated port occupants.
	// Block shutdown signals before StreamRelay creates its RTC thread so the
	// main thread's signalfd receives SIGTERM, not the UDP worker's default handler.
	const run = `python3 -I -c 'import os,signal,sys
signal.pthread_sigmask(signal.SIG_BLOCK, {signal.SIGTERM, signal.SIGINT})
os.execv(sys.argv[1], sys.argv[1:])' "$@" & pid=$!
read -r stop
kill -TERM "$pid"
wait "$pid"`
	cmd := exec.Command("wsl", "--cd", dir, "-e", "sh", "-c", run, "rtc-test", bin,
		"--rtmp", "--port", "0", "--http-port", "0", "--control-port", fmt.Sprint(port), "--rtc-port", "0")
	cmd.Env = append(ChildEnv(), "WSLENV=STREAMRELAY_CONTROL_TOKEN/u", "STREAMRELAY_CONTROL_TOKEN="+r.token)
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	ready := make(chan string, 1)
	var stdout bytes.Buffer
	done := make(chan error, 1)
	go func() {
		sc := bufio.NewScanner(out)
		if sc.Scan() {
			ready <- sc.Text()
			stdout.WriteString(sc.Text())
		}
		for sc.Scan() {
			stdout.WriteString(sc.Text())
		}
		done <- cmd.Wait()
	}()
	t.Cleanup(func() {
		in.Close()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("StreamRelay exit: %v", err)
			}
			r.checkLogs(t, stderr.String(), stdout.String())
		case <-time.After(8 * time.Second):
			t.Error("timeout stopping test StreamRelay")
		}
	})
	select {
	case line := <-ready:
		var rtmp, httpPort, rtc int
		if n, _ := fmt.Sscanf(line, "READY rtmp://127.0.0.1:%d http://127.0.0.1:%d rtc.udp://127.0.0.1:%d", &rtmp, &httpPort, &rtc); n != 3 {
			t.Fatal("unexpected StreamRelay READY line")
		}
		r.rtmp = fmt.Sprintf("rtmp://127.0.0.1:%d/live", rtmp)
		r.http = fmt.Sprintf("http://127.0.0.1:%d/live", httpPort)
		r.rtc = fmt.Sprintf("rtc://127.0.0.1:%d", rtc)
	case <-time.After(12 * time.Second):
		t.Fatal("StreamRelay did not report the RTC ports")
	}
	for deadline := time.Now().Add(8 * time.Second); time.Now().Before(deadline); {
		if _, ok := r.sessions("ready"); ok {
			return r
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("StreamRelay control/RTC not ready")
	return nil
}

func (r *rtcRelay) checkLogs(t *testing.T, logs ...string) {
	t.Helper()
	for _, log := range logs {
		for _, secret := range append([]string{r.token, "token=", "rtc://", "subscribe_access"}, r.tickets...) {
			if strings.Contains(log, secret) {
				t.Fatal("private RTC access or control token in process output")
			}
		}
	}
}

type rtcSessions struct {
	Publishers  int `json:"publishers"`
	Subscribers int `json:"subscribers"`
}

func (r *rtcRelay) sessions(key string) (rtcSessions, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, r.control+"/control/v1/rtc/sessions?stream_key="+url.QueryEscape(key), nil)
	req.Header.Set("X-Control-Token", r.token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return rtcSessions{}, false
	}
	defer resp.Body.Close()
	state := rtcSessions{Publishers: -1, Subscribers: -1}
	ok := resp.StatusCode == http.StatusOK && json.NewDecoder(resp.Body).Decode(&state) == nil && state.Publishers >= 0 && state.Subscribers >= 0
	return state, ok
}

type rtcGrants struct{ publish, listen, key string }

// Decode each recipient independently; merging into one JSON object would mask a leak.
func (r *rtcRelay) grants(t *testing.T, guest, host string) rtcGrants {
	t.Helper()
	parse := func(raw, name string) *url.URL {
		t.Helper()
		var obj map[string]string
		if json.Unmarshal([]byte(raw), &obj) != nil || len(obj) != 1 || strings.Contains(raw, r.token) {
			t.Fatalf("expected an isolated %s grant", name)
		}
		u, err := url.Parse(obj[name])
		if err != nil || u.Scheme+"://"+u.Host != r.rtc || u.Path == "" || u.Query().Get("token") == "" {
			t.Fatalf("invalid %s grant", name)
		}
		r.tickets = append(r.tickets, u.Query().Get("token"))
		return u
	}
	pub, sub := parse(guest, "publish_url"), parse(host, "listen_url")
	if pub.Path != sub.Path || strings.Contains(guest, sub.Query().Get("token")) || strings.Contains(host, pub.Query().Get("token")) {
		t.Fatal("expected distinct RTC grants on the same stream")
	}
	return rtcGrants{pub.String(), sub.String(), strings.TrimPrefix(pub.Path, "/")}
}

func (r *rtcRelay) peer(mode, endpoint string, options ...string) string {
	args := []string{"--cd", r.dir, "-e", "timeout", "10", "python3", "-I", "tools/rtc_peer.py", mode, endpoint}
	cmd := exec.Command("wsl", append(args, options...)...)
	cmd.Env = ChildEnv()
	out, err := cmd.CombinedOutput()
	if err != nil && !strings.Contains(string(out), "HELLO_DENIED") {
		return "peer failed"
	}
	return strings.TrimSpace(string(out))
}

func (r *rtcRelay) requireRevoked(t *testing.T, grants rtcGrants) {
	t.Helper()
	for mode, endpoint := range map[string]string{"send": grants.publish, "recv": grants.listen} {
		if !strings.Contains(r.peer(mode, endpoint, "--count", "1", "--timeout-ms", "300"), "HELLO_DENIED") {
			t.Fatalf("%s: expected HELLO_DENIED after revocation", mode)
		}
	}
	if s, ok := r.sessions(grants.key); !ok || s.Publishers != 0 || s.Subscribers != 0 {
		t.Fatal("RTC endpoints not cleared after revocation")
	}
}
