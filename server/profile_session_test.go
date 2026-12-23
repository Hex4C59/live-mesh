//go:build sessiontest

package main

import (
	"bytes"
	"context"
	"net/url"
	"os/exec"
	"testing"
	"time"

	"github.com/Hex4C59/live-mesh/server/internal/testdb"
)

func changeProfile(t *testing.T, dsn string) {
	t.Helper()
	out, err := maintenance(t, executable(t, "LIVEMESH_SERVER"), dsn, "rename", "--expected-version", "1", "--title", "周末直播").CombinedOutput()
	expectResult(t, out, err, true, "UPDATED version=2")
}

func TestProfileJoinAC01(t *testing.T) {
	dsn := serviceDatabase(t)
	changeProfile(t, dsn)
	url, stop := startWithProfile(t, t.Context(), dsn, false)
	defer stop()
	b := startConsole(t, t.Context(), url, secondToken)
	b.send(t, "join 1001 小林")
	b.expect(t, "JOINED room-1", "周末直播", "revision=1 count=1", "B VIEWER", "小林")
	b.quit(t)
}

func TestProfileStartupAC12AC13AC14AC15AC16(t *testing.T) {
	dsn := testdb.New(t)
	check := func(url, code string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, executable(t, "LIVEMESH_SERVER"), "-listen", "127.0.0.1:0", "-stdin-stop")
		cmd.Env = append(childEnv(), "LIVEMESH_TOKEN_A="+testToken, "LIVEMESH_TOKEN_B="+secondToken, "LIVEMESH_DATABASE_URL="+url)
		out, err := cmd.CombinedOutput()
		if err == nil || ctx.Err() != nil || bytes.Contains(out, []byte("READY")) || !bytes.Contains(out, []byte("START_FAILED "+code)) {
			t.Errorf("expected startup rejection %s", code)
		}
		for _, secret := range []string{testToken, secondToken, "postgres://", "profile-secret", "SQLSTATE"} {
			if bytes.Contains(out, []byte(secret)) {
				t.Error("startup leaked credentials or driver diagnostics")
			}
		}
	}
	check("", "INVALID_DATABASE_CONFIG")
	check("postgres://%profile-secret", "INVALID_DATABASE_CONFIG")
	bad, _ := url.Parse(dsn)
	bad.User = url.UserPassword(bad.User.Username(), "profile-secret")
	check(bad.String(), "STORAGE_UNAVAILABLE")
	check(dsn, "PROFILE_NOT_INITIALIZED")
	initProfile(t, executable(t, "LIVEMESH_SERVER"), dsn)
	c := testdb.Connect(t, dsn)
	tx, err := c.Begin(t.Context())
	if err != nil {
		t.Fatal("begin")
	}
	if _, err = tx.Exec(t.Context(), "LOCK TABLE room_profiles IN ACCESS EXCLUSIVE MODE"); err != nil {
		t.Fatal("lock")
	}
	check(dsn, "STORAGE_UNAVAILABLE")
	if err = tx.Rollback(t.Context()); err != nil {
		t.Fatal("unlock")
	}
	if _, err := c.Exec(t.Context(), "UPDATE room_profiles SET owner_id='B'"); err != nil {
		t.Fatal("fixture failed")
	}
	check(dsn, "INVALID_PROFILE")
	if _, err := c.Exec(t.Context(), "DELETE FROM room_controls"); err != nil {
		t.Fatal("fixture failed")
	}
	if _, err := c.Exec(t.Context(), "DELETE FROM room_profiles"); err != nil {
		t.Fatal("fixture failed")
	}
	check(dsn, "ROOM_NOT_FOUND")

	// AC-54: control table missing row must block startup with CONTROL_NOT_INITIALIZED.
	ctrlDSN := serviceDatabase(t)
	cc := testdb.Connect(t, ctrlDSN)
	if _, err := cc.Exec(t.Context(), "DELETE FROM room_controls"); err != nil {
		t.Fatal("fixture failed")
	}
	check(ctrlDSN, "CONTROL_NOT_INITIALIZED")
}

func startProfileLiveAt(t *testing.T, a, b *console, liveID, pubOp, watchID string) {
	t.Helper()
	a.send(t, "start")
	a.expect(t, "OP start "+liveID+" "+pubOp+" PROCESSING")
	a.expect(t, "LIVE id="+liveID+" phase=PREPARING")
	a.expect(t, "MOCK_ACCESS_GRANTED")
	a.expect(t, "LIVE id="+liveID+" phase=LIVE")
	b.expect(t, "LIVE id="+liveID+" phase=PREPARING")
	b.expect(t, "LIVE id="+liveID+" phase=LIVE")
	expectGrant(t, b, watchID, liveID, "1")
}

func stopLiveAt(t *testing.T, a, b *console, liveID, stopOp, rev string) {
	t.Helper()
	a.send(t, "stop "+liveID)
	a.expect(t, "OP stop "+liveID+" "+stopOp+" PROCESSING")
	for _, p := range []*console{a, b} {
		p.expect(t, "LIVE id="+liveID+" phase=ENDED", rev)
	}
}

func startProfileLive(t *testing.T, a, b *console) {
	startProfileLiveAt(t, a, b, "L1", "P1", "W1")
}

func verifyProfile(t *testing.T, dsn string) {
	t.Helper()
	out, err := maintenance(t, executable(t, "LIVEMESH_SERVER"), dsn, "show").CombinedOutput()
	expectResult(t, out, err, true, `room=1001 title="周末直播" owner=A version=2`)
}

func TestProfileBlockedStorageAC17(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	dsn := serviceDatabase(t)
	changeProfile(t, dsn)
	url, stop := startWithProfile(t, ctx, dsn, false)
	defer stop()
	a := startConsole(t, ctx, url, testToken)
	a.send(t, "join 1001")
	a.expect(t, "JOINED", "周末直播", "A HOST")
	// Disable all reads of this test's table without interrupting other tests.
	tx, err := testdb.Connect(t, dsn).Begin(ctx)
	if err != nil {
		t.Fatal("begin")
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, "LOCK TABLE room_profiles IN ACCESS EXCLUSIVE MODE"); err != nil {
		t.Fatal("lock")
	}
	b := startConsole(t, ctx, url, secondToken)
	for range 2 {
		b.send(t, "join 1001")
		b.expect(t, "JOINED", "周末直播", "revision=2 count=2", "B VIEWER")
	}
	a.expect(t, "SNAPSHOT", "count=2")
	startProfileLive(t, a, b)
	// AC-06: a blocked query cannot block StopLive on the same socket.
	a.send(t, "get-room 1001")
	a.send(t, "get-room 1001")
	a.expect(t, "REJECTED PROFILE_QUERY_PENDING")
	stopFirst(t, a, b, "revision=3")
	a.expect(t, "REJECTED PROFILE_UNAVAILABLE profile-1")
	for _, p := range []*console{a, b} {
		p.expect(t, "PONG ping-")
	}
	if err = tx.Rollback(ctx); err != nil {
		t.Fatal("unlock")
	}
	verifyProfile(t, dsn)
}

func TestProfileRestartAC18(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Second)
	defer cancel()

	// AC-54: restarting while L1 is still active must be blocked by startup readiness.
	t.Run("active_live_blocks_startup", func(t *testing.T) {
		dsn := serviceDatabase(t)
		first, stop := startWithProfile(t, ctx, dsn, false, "-mock-rtc", "normal")
		a := startConsole(t, ctx, first, testToken)
		b := startConsole(t, ctx, first, secondToken)
		for _, p := range []*console{a, b} {
			p.send(t, "join 1001")
			p.expect(t, "JOINED", "晚间直播")
		}
		a.expect(t, "SNAPSHOT", "count=2")
		startProfileLive(t, a, b)
		stop()

		checkCtx, checkCancel := context.WithTimeout(ctx, 8*time.Second)
		defer checkCancel()
		cmd := exec.CommandContext(checkCtx, executable(t, "LIVEMESH_SERVER"), "-listen", "127.0.0.1:0", "-stdin-stop")
		cmd.Env = append(childEnv(), "LIVEMESH_TOKEN_A="+testToken, "LIVEMESH_TOKEN_B="+secondToken, "LIVEMESH_DATABASE_URL="+dsn)
		out, err := cmd.CombinedOutput()
		if err == nil || checkCtx.Err() != nil || bytes.Contains(out, []byte("READY")) || !bytes.Contains(out, []byte("START_FAILED CONTROL_RECOVERY_REQUIRED")) {
			t.Fatalf("expected startup block CONTROL_RECOVERY_REQUIRED, err=%v out=%s", err, out)
		}
		for _, secret := range []string{testToken, secondToken, "postgres://", "SQLSTATE"} {
			if bytes.Contains(out, []byte(secret)) {
				t.Error("startup block leaked credentials or driver diagnostics")
			}
		}
	})

	// AC-18, AC-46: after stopping L1 cleanly, restart succeeds, historical W1/Q1 remain queryable,
	// and new broadcast/mic IDs advance to L2/P2/W2/Q2 without reusing L1/Q1.
	dsn := serviceDatabase(t)
	first, stop := startWithProfile(t, ctx, dsn, false, "-mock-rtc", "normal")
	a := startConsole(t, ctx, first, testToken)
	b := startConsole(t, ctx, first, secondToken)
	for _, p := range []*console{a, b} {
		p.send(t, "join 1001")
		p.expect(t, "JOINED", "晚间直播")
	}
	a.expect(t, "SNAPSHOT", "count=2")
	startProfileLive(t, a, b)
	applyMic(t, a, b, "Q1", "B")
	approveMic(t, a, b, "Q1")
	for _, p := range []*console{a, b} {
		p.expect(t, "MOCK_MIC Q1 L1 ACTIVE")
		p.expect(t, "MOCK_SEAT L1 guest=B")
	}
	// AC-02: querying while on mic produces no extra membership or access events.
	for _, p := range []*console{a, b} {
		p.send(t, "get-room 1001")
		p.expect(t, "ROOM_PROFILE profile-1", "晚间直播", "profile_version=1")
	}
	a.send(t, "stop L1")
	for _, p := range []*console{a, b} {
		p.expect(t, "MOCK_MIC Q1 L1 ENDED user=B LIVE_ENDED")
	}
	a.expect(t, "OP stop L1 S1 PROCESSING")
	for _, p := range []*console{a, b} {
		p.expect(t, "LIVE id=L1 phase=ENDED", "revision=3")
	}
	b.quit(t)
	a.expect(t, "SNAPSHOT", "count=1")
	a.quit(t)
	stop()

	changeProfile(t, dsn)
	out, err := maintenance(t, executable(t, "LIVEMESH_SERVER"), dsn, "init").CombinedOutput()
	expectResult(t, out, err, true, "EXISTS")
	second, stop2 := startWithProfile(t, ctx, dsn, false, "-mock-rtc", "normal")
	defer stop2()
	b = startConsole(t, ctx, second, secondToken)
	b.send(t, "get-room 1001")
	b.expect(t, "ROOM_PROFILE profile-1", "周末直播", "profile_version=2")
	b.send(t, "join 1001")
	b.expect(t, "JOINED room-1", "周末直播", "revision=1 count=1", "B VIEWER")
	b.send(t, "watch-status W1")
	b.expect(t, "WATCH W1 L1 EXPIRED")
	b.send(t, "mic-status Q1")
	b.expect(t, "MOCK_MIC Q1 L1 ENDED user=B")
	a = startConsole(t, ctx, second, testToken)
	a.send(t, "join 1001")
	a.expect(t, "JOINED", "周末直播", "revision=2 count=2", "A HOST", "B VIEWER")
	b.expect(t, "SNAPSHOT", "revision=2 count=2")
	b.send(t, "start")
	b.expect(t, "REJECTED HOST_REQUIRED")
	startProfileLiveAt(t, a, b, "L2", "P2", "W2")
	b.send(t, "join 1001")
	b.expect(t, "JOINED", "mock_seat=empty")
	b.send(t, "mic-apply L2")
	for _, p := range []*console{a, b} {
		p.expect(t, "MOCK_MIC Q2 L2 WAITING", "user=B")
	}
	a.send(t, "stop L2")
	for _, p := range []*console{a, b} {
		p.expect(t, "MOCK_MIC Q2 L2 ENDED user=B LIVE_ENDED")
	}
	a.expect(t, "OP stop L2 S2 PROCESSING")
	for _, p := range []*console{a, b} {
		p.expect(t, "LIVE id=L2 phase=ENDED", "revision=6")
	}
	verifyProfile(t, dsn)
}
