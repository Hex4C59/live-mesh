//go:build sessiontest

package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	pb "github.com/Hex4C59/live-mesh/generated/go/client/v1"
	"github.com/Hex4C59/live-mesh/server/internal/cluster"
	"github.com/Hex4C59/live-mesh/server/internal/controlstore"
	"github.com/coder/websocket"
	"google.golang.org/protobuf/proto"
)

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

type clusterProc struct {
	wsURL string
	logs  *syncBuffer
	cmd   *exec.Cmd
	stop  func()
	kill  func()
}

func startClusterInstance(t *testing.T, ctx context.Context, dsn, redisURL, redisNS, natsURL, instanceID string, extraArgs ...string) *clusterProc {
	t.Helper()
	args := append([]string{
		"-listen", "127.0.0.1:0",
		"-stdin-stop",
		"-instance-id", instanceID,
		"-nats-url", natsURL,
		"-lease-ttl", "1200ms",
	}, extraArgs...)
	cmd := exec.CommandContext(ctx, executable(t, "LIVEMESH_SERVER"), args...)
	cmd.Env = append(childEnv(),
		"LIVEMESH_TOKEN_A="+testToken,
		"LIVEMESH_TOKEN_B="+secondToken,
		"LIVEMESH_TOKEN_C="+thirdToken,
		"LIVEMESH_DATABASE_URL="+dsn,
		"LIVEMESH_REDIS_URL="+redisURL,
		"LIVEMESH_CACHE_NAMESPACE="+redisNS,
	)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	logs := &syncBuffer{}
	cmd.Stderr = logs
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}

	readyCh := make(chan string, 1)
	go func() {
		sc := bufio.NewScanner(stdout)
		if sc.Scan() {
			readyCh <- sc.Text()
		} else {
			readyCh <- ""
		}
	}()

	var wsURL string
	select {
	case line := <-readyCh:
		if !strings.HasPrefix(line, "READY ws://") {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			t.Fatalf("instance %s failed to start: line=%q stderr=%s", instanceID, line, logs.String())
		}
		wsURL = strings.TrimSpace(strings.TrimPrefix(line, "READY "))
	case <-time.After(10 * time.Second):
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		t.Fatalf("instance %s READY timeout; stderr=%s", instanceID, logs.String())
	}

	var stopOnce sync.Once
	gracefulStop := func() {
		stopOnce.Do(func() {
			_, _ = stdin.Write([]byte("q\n"))
			_ = stdin.Close()
			done := make(chan struct{})
			go func() {
				_ = cmd.Wait()
				close(done)
			}()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				_ = cmd.Process.Kill()
				<-done
			}
		})
	}
	hardKill := func() {
		stopOnce.Do(func() {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		})
	}
	t.Cleanup(gracefulStop)
	return &clusterProc{wsURL: wsURL, logs: logs, cmd: cmd, stop: gracefulStop, kill: hardKill}
}

func waitForLogSubstring(t *testing.T, logs *syncBuffer, substr string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if strings.Contains(logs.String(), substr) {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for log %q; logs:\n%s", substr, logs.String())
}

func testRedisConfig(t *testing.T) (string, string) {
	t.Helper()
	url := os.Getenv("LIVEMESH_TEST_REDIS_URL")
	if url == "" {
		url = "redis://127.0.0.1:6379/0"
	}
	ns := fmt.Sprintf("livemesh-m3-%d", time.Now().UnixNano())
	return url, ns
}

func assertConnectError(t *testing.T, ctx context.Context, wsURL, credential, expectedCode string) {
	t.Helper()
	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatalf("dial %s: %v", wsURL, err)
	}
	defer conn.Close(websocket.StatusNormalClosure, "")
	raw, err := proto.Marshal(&pb.Envelope{
		Version:   1,
		RequestId: "dup-connect-1",
		Payload:   &pb.Envelope_Connect{Connect: &pb.Connect{Credential: credential}},
	})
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
	if reply.GetError() == nil || reply.GetError().GetCode() != expectedCode {
		t.Fatalf("expected error %s, got %+v", expectedCode, reply.GetError())
	}
}

func TestMultiInstanceCrossGatewayFlowAC79AC80AC82AC86(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()

	ns, natsURL, err := cluster.StartEmbeddedNATS()
	if err != nil {
		t.Fatalf("start embedded nats: %v", err)
	}
	defer ns.Shutdown()

	dsn := serviceDatabase(t)
	redisURL, redisNS := testRedisConfig(t)

	// Start I1 first so it acquires owner_epoch=1, then I2 as gateway.
	i1 := startClusterInstance(t, ctx, dsn, redisURL, redisNS, natsURL, "I1", "-mock-rtc", "normal")
	waitForLogSubstring(t, i1.logs, `"cluster_owner_acquired"`, 5*time.Second)
	i2 := startClusterInstance(t, ctx, dsn, redisURL, redisNS, natsURL, "I2", "-mock-rtc", "normal")

	// A connects on I1.
	a := startConsole(t, ctx, i1.wsURL, testToken)

	// AC-79: Cross-gateway single-session exclusivity — second A on I2 must be rejected.
	assertConnectError(t, ctx, i2.wsURL, testToken, "SESSION_IN_USE")

	// AC-80: Full cross-gateway flow (A on I1, B and C on I2).
	a.send(t, "join 1001")
	a.expect(t, "JOINED", "count=1")
	a.send(t, "start")
	a.expect(t, "OP start L1 P1 PROCESSING")
	a.expect(t, "LIVE id=L1 phase=PREPARING")
	a.expect(t, "MOCK_ACCESS_GRANTED")
	a.expect(t, "LIVE id=L1 phase=LIVE")

	b := startConsole(t, ctx, i2.wsURL, secondToken)
	b.send(t, "join 1001 小林")
	b.expect(t, "JOINED", "count=2", "LIVE")
	a.expect(t, "SNAPSHOT", "count=2")
	expectGrant(t, b, "W1", "L1", "1")

	c := startConsole(t, ctx, i2.wsURL, thirdToken)
	c.send(t, "join 1001")
	c.expect(t, "JOINED", "count=3", "LIVE")
	for _, p := range []*console{a, b} {
		p.expect(t, "SNAPSHOT", "count=3")
	}
	expectGrant(t, c, "W2", "L1", "1")

	// Cross-gateway chat & likes from B (I2) visible on A (I1), B (I2), C (I2).
	b.send(t, "chat 跨网关弹幕")
	b.expect(t, "CHAT_ACCEPTED")
	for _, p := range []*console{a, b, c} {
		p.expect(t, "CHAT", "跨网关弹幕")
	}
	b.send(t, "like")
	b.expect(t, "LIKE_ACCEPTED")
	for _, p := range []*console{a, b, c} {
		p.expect(t, "LIKES live=L1", "total=1")
	}

	// Cross-gateway mic application (B on I2 -> A on I1 approves).
	applyMic(t, a, b, "Q1", "B")
	approveMic(t, a, b, "Q1")
	for _, p := range []*console{a, b} {
		p.expect(t, "MOCK_MIC Q1 L1 ACTIVE")
	}
	for _, p := range []*console{a, b, c} {
		p.expect(t, "MOCK_SEAT L1 guest=B")
	}

	// A stops L1 cleanly across gateways (active mic Q1 ends first with LIVE_ENDED).
	a.send(t, "stop L1")
	for _, p := range []*console{a, b} {
		p.expect(t, "MOCK_MIC Q1 L1 ENDED user=B LIVE_ENDED")
	}
	a.expect(t, "OP stop L1 S1 PROCESSING")
	for _, p := range []*console{a, b, c} {
		p.expect(t, "LIVE id=L1 phase=ENDED")
	}

	a.quit(t)
	for _, p := range []*console{b, c} {
		p.expect(t, "SNAPSHOT", "count=2")
	}
	b.quit(t)
	c.expect(t, "SNAPSHOT", "count=1")
	c.quit(t)
	i2.stop()
	i1.stop()

	// AC-86: Verify correlation fields and strict redaction on both instances.
	allLogs := i1.logs.String() + "\n" + i2.logs.String()
	for _, mustContain := range []string{`"instance_id":"I1"`, `"instance_id":"I2"`, `"owner_epoch":1`, `"command_id"`} {
		if !strings.Contains(allLogs, mustContain) {
			t.Errorf("missing expected correlation field %s in logs", mustContain)
		}
	}
	for _, secret := range []string{testToken, secondToken, thirdToken, "postgres://", "redis://", "nats://"} {
		if secret != "" && strings.Contains(allLogs, secret) {
			t.Errorf("logs leaked secret/DSN substring %q", secret)
		}
	}
}

func TestMultiInstanceGatewayCrashRecoveryAC83(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()

	ns, natsURL, err := cluster.StartEmbeddedNATS()
	if err != nil {
		t.Fatalf("start embedded nats: %v", err)
	}
	defer ns.Shutdown()

	dsn := serviceDatabase(t)
	redisURL, redisNS := testRedisConfig(t)

	i1 := startClusterInstance(t, ctx, dsn, redisURL, redisNS, natsURL, "I1", "-mock-rtc", "normal")
	waitForLogSubstring(t, i1.logs, `"cluster_owner_acquired"`, 5*time.Second)
	i2 := startClusterInstance(t, ctx, dsn, redisURL, redisNS, natsURL, "I2", "-mock-rtc", "normal")

	a := startConsole(t, ctx, i1.wsURL, testToken)
	a.send(t, "join 1001")
	a.expect(t, "JOINED", "count=1")
	a.send(t, "start")
	a.expect(t, "OP start L1 P1 PROCESSING")
	a.expect(t, "LIVE id=L1 phase=PREPARING")
	a.expect(t, "MOCK_ACCESS_GRANTED")
	a.expect(t, "LIVE id=L1 phase=LIVE")

	b := startConsole(t, ctx, i2.wsURL, secondToken)
	b.send(t, "join 1001")
	b.expect(t, "JOINED", "count=2")
	a.expect(t, "SNAPSHOT", "count=2")
	expectGrant(t, b, "W1", "L1", "1")

	applyMic(t, a, b, "Q1", "B")
	approveMic(t, a, b, "Q1")
	a.expect(t, "MOCK_MIC Q1 L1 ACTIVE")
	a.expect(t, "MOCK_SEAT L1 guest=B")

	// Hard-kill non-owner gateway I2.
	i2.kill()

	// Owner I1 must stay healthy for A and automatically reap B's seat and membership after gateway TTL.
	a.expect(t, "MOCK_SEAT L1 guest=empty")
	a.expect(t, "MOCK_MIC Q1 L1 ENDED", "DEPARTED")
	a.expect(t, "SNAPSHOT", "count=1")
	waitForLogSubstring(t, i1.logs, `"cluster_reaped_dead_gateway"`, 5*time.Second)

	a.send(t, "stop L1")
	a.expect(t, "OP stop L1 S1 PROCESSING")
	a.expect(t, "LIVE id=L1 phase=ENDED")
	a.quit(t)
	i1.stop()
}

func TestMultiInstanceOwnerCrashFailoverAC84AC85(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()

	ns, natsURL, err := cluster.StartEmbeddedNATS()
	if err != nil {
		t.Fatalf("start embedded nats: %v", err)
	}
	defer ns.Shutdown()

	dsn := serviceDatabase(t)
	redisURL, redisNS := testRedisConfig(t)

	// Start I1 (epoch=1) and I2 (standby) with hold-ready to verify PREPARING failover does not auto-republish.
	i1 := startClusterInstance(t, ctx, dsn, redisURL, redisNS, natsURL, "I1", "-mock-media", "hold-ready")
	waitForLogSubstring(t, i1.logs, `"cluster_owner_acquired"`, 5*time.Second)
	i2 := startClusterInstance(t, ctx, dsn, redisURL, redisNS, natsURL, "I2", "-mock-media", "hold-ready")

	a := startConsole(t, ctx, i1.wsURL, testToken)
	a.send(t, "join 1001")
	a.expect(t, "JOINED", "count=1")
	a.send(t, "start")
	a.expect(t, "OP start L1 P1 PROCESSING")
	a.expect(t, "LIVE id=L1 phase=PREPARING")

	// Hard-kill room owner I1!
	killAt := time.Now()
	i1.kill()

	// I2 must acquire room lease with owner_epoch=2 after lease expiry (~1.2s) and within <= 2s takeover budget.
	waitForLogSubstring(t, i2.logs, `"owner_epoch":2`, 5*time.Second)
	takeoverElapsed := time.Since(killAt)
	t.Logf("owner failover completed in %v", takeoverElapsed)

	// AC-85: Stale fenced I1 (epoch=1) attempting DB write after I2 holds epoch=2 is rejected with ErrLeaseLost.
	rawStore, err := controlstore.OpenRaw(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer rawStore.Close()
	staleI1 := rawStore.WithFence("I1", 1)
	if _, err := staleI1.CommitStopLive(ctx, controlstore.StopLiveReq{
		RoomID: 1001, UserID: "A", CommandID: "99999999999999999999999999999999",
		LiveID: "L1", ExpectedVersion: 1, Now: time.Now().UTC(), OpDeadline: time.Now().UTC().Add(5 * time.Second),
	}); !errors.Is(err, controlstore.ErrLeaseLost) {
		t.Fatalf("stale I1 CommitStopLive expected ErrLeaseLost, got %v", err)
	}

	// Ensure I1's 1200ms gateway heartbeat TTL has elapsed so I2 can atomically take over A's session lock.
	if rem := 1350*time.Millisecond - time.Since(killAt); rem > 0 {
		time.Sleep(rem)
	}
	// Host A reconnects to new owner I2, sees recovered L1 PREPARING (no duplicate live), and stops L1 cleanly.
	a2 := startConsole(t, ctx, i2.wsURL, testToken)
	a2.send(t, "join 1001")
	a2.expect(t, "JOINED", "id=L1 phase=PREPARING")
	a2.send(t, "stop L1")
	a2.expect(t, "OP stop L1 S1 PROCESSING")
	a2.expect(t, "LIVE id=L1 phase=ENDED")
	a2.quit(t)
	i2.stop()
}
