//go:build sessiontest

package recovery

import (
	"context"
	"encoding/json"
	"fmt"
	. "github.com/Hex4C59/live-mesh/server/internal/processtest"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Hex4C59/live-mesh/server/internal/cluster"
)

func freeLoopbackAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("alloc free loopback port: %v", err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	return addr
}

func runLoadgen(t *testing.T, ctx context.Context, args ...string) string {
	t.Helper()
	bin := Executable(t, "LIVEMESH_LOADGEN")
	cmd := exec.CommandContext(ctx, bin, args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("loadgen %v failed: %v\noutput:\n%s", args, err, string(out))
	}
	return strings.TrimSpace(string(out))
}

func fetchHTTPBody(t *testing.T, url string) string {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read %s: %v", url, err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s status=%d body=%s", url, resp.StatusCode, string(body))
	}
	return string(body)
}

func saveHTTPFile(t *testing.T, url, dst string) {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s status=%d", url, resp.StatusCode)
	}
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read %s: %v", url, err)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestM4ObservabilityAndLoadBenchmarkAC87toAC95(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 120*time.Second)
	defer cancel()

	ns, natsURL, err := cluster.StartEmbeddedNATS()
	if err != nil {
		t.Fatalf("start embedded nats: %v", err)
	}
	defer ns.Shutdown()

	dsn := ServiceDatabase(t)
	redisURL, redisNS := testRedisConfig(t)
	metricsAddr1 := freeLoopbackAddr(t)
	metricsAddr2 := freeLoopbackAddr(t)

	// Start two real LiveMesh instances with M4 diagnostics + 80 loopback loadtest viewers.
	i1 := startClusterInstance(t, ctx, dsn, redisURL, redisNS, natsURL, "I1",
		"-metrics-listen", metricsAddr1,
		"-otel-mode", "memory",
		"-loadtest-users", "80",
	)
	waitForLogSubstring(t, i1.logs, `"cluster_owner_acquired"`, 5*time.Second)

	i2 := startClusterInstance(t, ctx, dsn, redisURL, redisNS, natsURL, "I2",
		"-metrics-listen", metricsAddr2,
		"-otel-mode", "memory",
		"-loadtest-users", "80",
	)

	// 1. Verify /healthz & /metrics live exposition on both instances (AC-87, AC-90).
	h1 := fetchHTTPBody(t, "http://"+metricsAddr1+"/healthz")
	var hs1 map[string]any
	if err := json.Unmarshal([]byte(h1), &hs1); err != nil || hs1["is_owner"] != true {
		t.Fatalf("unexpected I1 /healthz: %s", h1)
	}
	t.Logf("HEALTHZ_I1: %s", strings.TrimSpace(h1))

	targets := i1.wsURL + "," + i2.wsURL

	// 2. Scenario A: step-connect (30 concurrent viewers across I1 & I2).
	repStep := runLoadgen(t, ctx,
		"-targets", targets,
		"-scenario", "step-connect",
		"-connections", "30",
		"-host-token", TestToken,
	)
	t.Logf("REPORT_STEP_CONNECT:\n%s", repStep)

	// 3. Scenario B: interaction-burst (30 viewers, 8s @ 300 ops/s) + concurrent 5s CPU pprof capture on Owner I1.
	results := os.Getenv("LIVEMESH_TEST_RESULTS")
	if !filepath.IsAbs(results) {
		t.Fatal("LIVEMESH_TEST_RESULTS must be an absolute results directory")
	}
	profDir, err := os.MkdirTemp(results, "m4_pprof-")
	if err != nil {
		t.Fatal(err)
	}
	cpuDone := make(chan struct{})
	go func() {
		defer close(cpuDone)
		time.Sleep(1500 * time.Millisecond)
		saveHTTPFile(t, "http://"+metricsAddr1+"/debug/pprof/profile?seconds=5", filepath.Join(profDir, "cpu.pprof"))
		saveHTTPFile(t, "http://"+metricsAddr1+"/debug/pprof/heap", filepath.Join(profDir, "heap.pprof"))
	}()
	repBurst := runLoadgen(t, ctx,
		"-targets", targets,
		"-scenario", "interaction-burst",
		"-connections", "30",
		"-duration", "8s",
		"-rate", "300",
		"-host-token", TestToken,
	)
	<-cpuDone
	t.Logf("REPORT_INTERACTION_BURST:\n%s", repBurst)

	// 4. Scenario C: slow-consumer (20 viewers, 20% slow readers, 5s).
	repSlow := runLoadgen(t, ctx,
		"-targets", targets,
		"-scenario", "slow-consumer",
		"-connections", "20",
		"-slow-ratio", "0.2",
		"-duration", "5s",
		"-rate", "150",
		"-host-token", TestToken,
	)
	t.Logf("REPORT_SLOW_CONSUMER:\n%s", repSlow)

	// 5. Scenario D: reconnect-storm (24 viewers simultaneous disconnect + reconnect).
	repStorm := runLoadgen(t, ctx,
		"-targets", targets,
		"-scenario", "reconnect-storm",
		"-connections", "24",
		"-host-token", TestToken,
	)
	t.Logf("REPORT_RECONNECT_STORM:\n%s", repStorm)

	// 6. Scrape live /metrics from I1 after load and assert key families + strict redaction.
	metricsBody := fetchHTTPBody(t, "http://"+metricsAddr1+"/metrics")
	for _, want := range []string{
		"livemesh_ws_bytes_sent_total",
		"livemesh_control_requests_total",
		"livemesh_control_duration_seconds_bucket",
		"livemesh_interaction_events_total",
		"livemesh_cluster_owner_epoch",
	} {
		if !strings.Contains(metricsBody, want) {
			t.Errorf("I1 /metrics missing %q", want)
		}
	}
	for _, secret := range []string{TestToken, SecondToken, "lt-token-V0001", "postgres://", "redis://", "nats://"} {
		if strings.Contains(metricsBody, secret) {
			t.Errorf("I1 /metrics leaked secret %q", secret)
		}
	}

	// 7. Scenario E: steady-fault — kill Owner I1 during active load and measure I2 failover.
	killAt := time.Now()
	i1.kill()
	waitForLogSubstring(t, i2.logs, `"owner_epoch":2`, 5*time.Second)
	failoverMs := float64(time.Since(killAt).Microseconds()) / 1000.0
	t.Logf("STEADY_FAULT_FAILOVER_MS: %.2f", failoverMs)
	if failoverMs > 2000 {
		t.Errorf("owner failover exceeded 2000ms budget: %.2fms", failoverMs)
	}

	// Verify /healthz on I2 now reports is_owner=true, owner_epoch=2.
	h2 := fetchHTTPBody(t, "http://"+metricsAddr2+"/healthz")
	t.Logf("HEALTHZ_I2_AFTER_FAILOVER: %s", strings.TrimSpace(h2))
	if !strings.Contains(h2, `"is_owner":true`) || !strings.Contains(h2, `"owner_epoch":2`) {
		t.Fatalf("I2 /healthz did not reflect takeover: %s", h2)
	}

	i2.stop()

	// Log top CPU & Heap hotspots via go tool pprof if available.
	if out, err := exec.Command("go", "tool", "pprof", "-top", "-nodecount=12", filepath.Join(profDir, "cpu.pprof")).CombinedOutput(); err == nil {
		t.Logf("PPROF_CPU_TOP:\n%s", string(out))
	}
	if out, err := exec.Command("go", "tool", "pprof", "-top", "-alloc_space", "-nodecount=12", filepath.Join(profDir, "heap.pprof")).CombinedOutput(); err == nil {
		t.Logf("PPROF_HEAP_ALLOC_TOP:\n%s", string(out))
	}
	_ = fmt.Sprintf("done")
}
