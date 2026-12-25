//go:build sessiontest

package room

import (
	"bytes"
	"context"
	. "github.com/Hex4C59/live-mesh/server/internal/processtest"
	"net/url"
	"os/exec"
	"testing"
	"time"

	"github.com/Hex4C59/live-mesh/server/internal/testdb"
)

func TestProfileJoinAC01(t *testing.T) {
	dsn := ServiceDatabase(t)
	ChangeProfile(t, dsn)
	url, stop := StartWithProfile(t, t.Context(), dsn, false)
	defer stop()
	b := StartConsole(t, t.Context(), url, SecondToken)
	b.Send(t, "join 1001 小林")
	b.Expect(t, "JOINED room-1", "周末直播", "revision=1 count=1", "B VIEWER", "小林")
	b.Quit(t)
}

func TestProfileStartupAC12AC13AC14AC15AC16(t *testing.T) {
	dsn := testdb.New(t)
	check := func(url, code string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, Executable(t, "LIVEMESH_SERVER"), "-listen", "127.0.0.1:0", "-stdin-stop")
		cmd.Env = append(ChildEnv(), "LIVEMESH_TOKEN_A="+TestToken, "LIVEMESH_TOKEN_B="+SecondToken, "LIVEMESH_DATABASE_URL="+url)
		out, err := cmd.CombinedOutput()
		if err == nil || ctx.Err() != nil || bytes.Contains(out, []byte("READY")) || !bytes.Contains(out, []byte("START_FAILED "+code)) {
			t.Errorf("expected startup rejection %s", code)
		}
		for _, secret := range []string{TestToken, SecondToken, "postgres://", "profile-secret", "SQLSTATE"} {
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
	InitProfile(t, Executable(t, "LIVEMESH_SERVER"), dsn)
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
	ctrlDSN := ServiceDatabase(t)
	cc := testdb.Connect(t, ctrlDSN)
	if _, err := cc.Exec(t.Context(), "DELETE FROM room_controls"); err != nil {
		t.Fatal("fixture failed")
	}
	check(ctrlDSN, "CONTROL_NOT_INITIALIZED")
}

func TestProfileBlockedStorageAC17(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	dsn := ServiceDatabase(t)
	ChangeProfile(t, dsn)
	url, stop := StartWithProfile(t, ctx, dsn, false)
	defer stop()
	a := StartConsole(t, ctx, url, TestToken)
	a.Send(t, "join 1001")
	a.Expect(t, "JOINED", "周末直播", "A HOST")
	// Disable all reads of this test's table without interrupting other tests.
	tx, err := testdb.Connect(t, dsn).Begin(ctx)
	if err != nil {
		t.Fatal("begin")
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, "LOCK TABLE room_profiles IN ACCESS EXCLUSIVE MODE"); err != nil {
		t.Fatal("lock")
	}
	b := StartConsole(t, ctx, url, SecondToken)
	for range 2 {
		b.Send(t, "join 1001")
		b.Expect(t, "JOINED", "周末直播", "revision=2 count=2", "B VIEWER")
	}
	a.Expect(t, "SNAPSHOT", "count=2")
	StartProfileLive(t, a, b)
	// AC-06: a blocked query cannot block StopLive on the same socket.
	a.Send(t, "get-room 1001")
	a.Send(t, "get-room 1001")
	a.Expect(t, "REJECTED PROFILE_QUERY_PENDING")
	StopFirst(t, a, b, "revision=3")
	a.Expect(t, "REJECTED PROFILE_UNAVAILABLE profile-1")
	for _, p := range []*Console{a, b} {
		p.Expect(t, "PONG ping-")
	}
	if err = tx.Rollback(ctx); err != nil {
		t.Fatal("unlock")
	}
	VerifyProfile(t, dsn)
}

func TestProfileRestartAC18(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Second)
	defer cancel()

	// AC-54: structurally invalid control state must still block startup with CONTROL_INVALID_STATE.
	t.Run("corrupt_control_blocks_startup", func(t *testing.T) {
		dsn := ServiceDatabase(t)
		c := testdb.Connect(t, dsn)
		if _, err := c.Exec(ctx, "UPDATE room_controls SET active_live_id = 'L99' WHERE room_id = 1001"); err != nil {
			t.Fatal(err)
		}

		checkCtx, checkCancel := context.WithTimeout(ctx, 8*time.Second)
		defer checkCancel()
		cmd := exec.CommandContext(checkCtx, Executable(t, "LIVEMESH_SERVER"), "-listen", "127.0.0.1:0", "-stdin-stop")
		cmd.Env = append(ChildEnv(), "LIVEMESH_TOKEN_A="+TestToken, "LIVEMESH_TOKEN_B="+SecondToken, "LIVEMESH_DATABASE_URL="+dsn)
		out, err := cmd.CombinedOutput()
		if err == nil || checkCtx.Err() != nil || bytes.Contains(out, []byte("READY")) || !bytes.Contains(out, []byte("START_FAILED INVALID_CONTROL_STATE")) {
			t.Fatalf("expected startup block INVALID_CONTROL_STATE, err=%v out=%s", err, out)
		}
		for _, secret := range []string{TestToken, SecondToken, "postgres://", "SQLSTATE"} {
			if bytes.Contains(out, []byte(secret)) {
				t.Error("startup block leaked credentials or driver diagnostics")
			}
		}
	})

	// AC-18, AC-46: after stopping L1 cleanly, restart succeeds, historical W1/Q1 remain queryable,
	// and new broadcast/mic IDs advance to L2/P2/W2/Q2 without reusing L1/Q1.
	dsn := ServiceDatabase(t)
	first, stop := StartWithProfile(t, ctx, dsn, false, "-mock-rtc", "normal")
	a := StartConsole(t, ctx, first, TestToken)
	b := StartConsole(t, ctx, first, SecondToken)
	for _, p := range []*Console{a, b} {
		p.Send(t, "join 1001")
		p.Expect(t, "JOINED", "晚间直播")
	}
	a.Expect(t, "SNAPSHOT", "count=2")
	StartProfileLive(t, a, b)
	ApplyMic(t, a, b, "Q1", "B")
	ApproveMic(t, a, b, "Q1")
	for _, p := range []*Console{a, b} {
		p.Expect(t, "MOCK_MIC Q1 L1 ACTIVE")
		p.Expect(t, "MOCK_SEAT L1 guest=B")
	}
	// AC-02: querying while on mic produces no extra membership or access events.
	for _, p := range []*Console{a, b} {
		p.Send(t, "get-room 1001")
		p.Expect(t, "ROOM_PROFILE profile-1", "晚间直播", "profile_version=1")
	}
	a.Send(t, "stop L1")
	for _, p := range []*Console{a, b} {
		p.Expect(t, "MOCK_MIC Q1 L1 ENDED user=B LIVE_ENDED")
	}
	a.Expect(t, "OP stop L1 S1 PROCESSING")
	for _, p := range []*Console{a, b} {
		p.Expect(t, "LIVE id=L1 phase=ENDED", "revision=3")
	}
	b.Quit(t)
	a.Expect(t, "SNAPSHOT", "count=1")
	a.Quit(t)
	stop()

	ChangeProfile(t, dsn)
	out, err := Maintenance(t, Executable(t, "LIVEMESH_SERVER"), dsn, "init").CombinedOutput()
	ExpectResult(t, out, err, true, "EXISTS")
	second, stop2 := StartWithProfile(t, ctx, dsn, false, "-mock-rtc", "normal")
	defer stop2()
	b = StartConsole(t, ctx, second, SecondToken)
	b.Send(t, "get-room 1001")
	b.Expect(t, "ROOM_PROFILE profile-1", "周末直播", "profile_version=2")
	b.Send(t, "join 1001")
	b.Expect(t, "JOINED room-1", "周末直播", "revision=1", "id=L1 phase=ENDED", "count=1", "B VIEWER")
	b.Send(t, "watch-status W1")
	b.Expect(t, "WATCH W1 L1 EXPIRED")
	b.Send(t, "mic-status Q1")
	b.Expect(t, "MOCK_MIC Q1 L1 ENDED user=B")
	a = StartConsole(t, ctx, second, TestToken)
	a.Send(t, "join 1001")
	a.Expect(t, "JOINED", "周末直播", "revision=2", "id=L1 phase=ENDED", "count=2", "A HOST", "B VIEWER")
	b.Expect(t, "SNAPSHOT", "revision=2 count=2")
	b.Send(t, "start")
	b.Expect(t, "REJECTED HOST_REQUIRED")
	StartProfileLiveAt(t, a, b, "L2", "P2", "W2")
	b.Send(t, "join 1001")
	b.Expect(t, "JOINED", "mock_seat=empty")
	b.Send(t, "mic-apply L2")
	for _, p := range []*Console{a, b} {
		p.Expect(t, "MOCK_MIC Q2 L2 WAITING", "user=B")
	}
	a.Send(t, "stop L2")
	for _, p := range []*Console{a, b} {
		p.Expect(t, "MOCK_MIC Q2 L2 ENDED user=B LIVE_ENDED")
	}
	a.Expect(t, "OP stop L2 S2 PROCESSING")
	for _, p := range []*Console{a, b} {
		p.Expect(t, "LIVE id=L2 phase=ENDED", "revision=6")
	}
	VerifyProfile(t, dsn)
}
