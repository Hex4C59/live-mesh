//go:build cachetest && sessiontest

package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/Hex4C59/live-mesh/server/internal/testdb"
)

func lockReads(t *testing.T, ctx context.Context, dsn string) (wait, unlock func()) {
	t.Helper()
	c := testdb.Connect(t, dsn)
	tx, err := c.Begin(ctx)
	if err != nil {
		t.Fatal("begin")
	}
	t.Cleanup(func() { tx.Rollback(context.Background()) })
	if _, err = tx.Exec(ctx, "lock table room_profiles in access exclusive mode"); err != nil {
		t.Fatal("lock")
	}
	return func() {
			limit := time.Now().Add(time.Second)
			for {
				var waiting bool
				if err := tx.QueryRow(ctx, "select exists(select 1 from pg_locks where relation='room_profiles'::regclass and not granted)").Scan(&waiting); err != nil {
					t.Fatal("inspect blocked reads")
				}
				if waiting {
					return
				}
				if time.Now().After(limit) {
					t.Fatal("no blocked query")
				}
				time.Sleep(5 * time.Millisecond)
			}
		}, func() {
			if tx.Rollback(ctx) != nil {
				t.Fatal("unlock")
			}
		}
}

func TestConcurrentWindowsAC01AC06AC10AC12AC18AC23(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	dsn := serviceDatabase(t)
	_, scope := testdb.Redis(t)
	raw := os.Getenv("LIVEMESH_TEST_REDIS_URL")
	env := []string{"LIVEMESH_REDIS_URL=" + raw, "LIVEMESH_CACHE_NAMESPACE=" + scope}
	url, stop := startConfigured(t, ctx, dsn, false, env)
	a := startConsole(t, ctx, url, testToken)
	b := startConsole(t, ctx, url, secondToken)
	wait, unlock := lockReads(t, ctx, dsn)
	a.send(t, "get-room 1001")
	wait()
	b.send(t, "get-room 1001")
	// The follow-up join must complete before the two queries are released.
	b.send(t, "join 1001")
	b.expect(t, "JOINED", "晚间直播", "revision=1 count=1")
	unlock()
	for _, p := range []*console{a, b} {
		p.expect(t, "ROOM_PROFILE profile-1", "晚间直播", "profile_version=1")
	}
	a.send(t, "get-room 1001")
	a.expect(t, "ROOM_PROFILE profile-2", "profile_version=1")
	a.send(t, "join 1001")
	a.expect(t, "JOINED", "A HOST")
	b.expect(t, "SNAPSHOT", "revision=2")
	startProfileLive(t, a, b)
	stopFirst(t, a, b, "revision=3")
	a.quit(t)
	b.expect(t, "SNAPSHOT", "count=1")
	b.quit(t)
	log := stop()
	if strings.Count(log, `"sql":1`) != 1 || !strings.Contains(log, "profile wait") || !strings.Contains(log, `"source":"l1"`) || strings.Contains(log, raw) {
		t.Fatal("cold and warm read evidence")
	}
	// Maintenance cannot reach the cache. Leave its old entry intact across restart.
	cmd := maintenance(t, executable(t, "LIVEMESH_SERVER"), dsn, "rename", "--expected-version", "1", "--title", "周末直播")
	cmd.Env = append(cmd.Env, "LIVEMESH_REDIS_URL=redis://127.0.0.1:1", env[1])
	out, err := cmd.CombinedOutput()
	expectResult(t, out, err, true, "UPDATED version=2", "CACHE_INVALIDATION_UNCONFIRMED")
	url, finish := startConfigured(t, ctx, dsn, false, env)
	b = startConsole(t, ctx, url, secondToken)
	a = startConsole(t, ctx, url, testToken)
	for _, p := range []*console{b, a} {
		p.send(t, "get-room 1001")
		p.expect(t, "ROOM_PROFILE profile-1", "周末直播", "profile_version=2")
		p.send(t, "join 1001")
		p.expect(t, "JOINED", "周末直播")
	}
	b.expect(t, "SNAPSHOT", "revision=2")
	b.send(t, "start")
	b.expect(t, "REJECTED HOST_REQUIRED")
	if !strings.Contains(finish(), `"reason":"stale"`) {
		t.Fatal("startup floor not exercised")
	}
}

func TestInteractionStorageFailureAC24AC26(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	dsn := serviceDatabase(t)
	_, scope := testdb.Redis(t)
	url, stop := startConfigured(t, ctx, dsn, false, []string{"LIVEMESH_REDIS_URL=redis://127.0.0.1:1", "LIVEMESH_CACHE_NAMESPACE=" + scope})
	defer stop()
	a, b := startConsole(t, ctx, url, testToken), startConsole(t, ctx, url, secondToken)
	a.send(t, "join 1001")
	a.expect(t, "JOINED")
	b.send(t, "join 1001")
	b.expect(t, "JOINED")
	a.expect(t, "SNAPSHOT", "count=2")
	startProfileLive(t, a, b)
	b.send(t, "get-room 1001")
	b.expect(t, "ROOM_PROFILE")
	wait, unlock := lockReads(t, ctx, dsn)
	defer unlock()
	time.Sleep(2100 * time.Millisecond)
	b.send(t, "get-room 1001")
	wait()
	b.send(t, "rank")
	b.expect(t, "REJECTED RANK_UNAVAILABLE")
	b.send(t, "like")
	b.expect(t, "LIKE_ACCEPTED like-1")
	for _, p := range []*console{a, b} {
		p.expect(t, "LIKES live=L1 batch=1 delta=1 total=1")
	}
	b.send(t, "chat 查房期间")
	b.expect(t, "CHAT_ACCEPTED")
	for _, p := range []*console{a, b} {
		p.expect(t, "CHAT live=L1 batch=1 user=B", "查房期间")
	}
	b.expect(t, "REJECTED PROFILE_UNAVAILABLE")
	stopFirst(t, a, b, "revision=3")
	b.quit(t)
	a.expect(t, "SNAPSHOT", "count=1")
	a.quit(t)
	if strings.Contains(stop(), "查房期间") {
		t.Fatal("chat text in diagnostics")
	}
}

func TestFailureAndShutdownAC19AC21AC22AC23(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 18*time.Second)
	defer cancel()
	dsn := serviceDatabase(t)
	_, scope := testdb.Redis(t)
	env := []string{"LIVEMESH_REDIS_URL=redis://:query-secret@127.0.0.1:1", "LIVEMESH_CACHE_NAMESPACE=" + scope}
	url, stop := startConfigured(t, ctx, dsn, false, env)
	a := startConsole(t, ctx, url, testToken)
	a.send(t, "get-room 1001")
	a.expect(t, "ROOM_PROFILE")
	wait, unlock := lockReads(t, ctx, dsn)
	a.send(t, "get-room 1001")
	a.expect(t, "ROOM_PROFILE")
	time.Sleep(2100 * time.Millisecond)
	a.send(t, "get-room 1001")
	wait()
	a.expect(t, "REJECTED PROFILE_UNAVAILABLE")
	unlock()
	a.send(t, "get-room 1001")
	a.expect(t, "ROOM_PROFILE")
	wait, unlock = lockReads(t, ctx, dsn)
	a.send(t, "get-room 1002")
	wait()
	log := stop()
	unlock()
	if strings.Contains(log, "redis://") || strings.Contains(log, "query-secret") || !strings.Contains(log, `"reason":"timeout"`) {
		t.Fatal("unsafe or missing diagnostics")
	}
}

func TestStartupNeverUsesRedisAC22AC23(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	dsn := serviceDatabase(t)
	_, scope := testdb.Redis(t)
	env := []string{"LIVEMESH_REDIS_URL=" + os.Getenv("LIVEMESH_TEST_REDIS_URL"), "LIVEMESH_CACHE_NAMESPACE=" + scope}
	url, finish := startConfigured(t, ctx, dsn, false, env)
	a := startConsole(t, ctx, url, testToken)
	a.send(t, "get-room 1001")
	a.expect(t, "ROOM_PROFILE")
	if !strings.Contains(finish(), `"fill":"stored"`) {
		t.Fatal("cache not seeded")
	}
	cmd := exec.CommandContext(ctx, executable(t, "LIVEMESH_SERVER"), "-listen", "127.0.0.1:0", "-stdin-stop")
	cmd.Env = append(childEnv(), env...)
	cmd.Env = append(cmd.Env, "LIVEMESH_TOKEN_A="+testToken, "LIVEMESH_TOKEN_B="+secondToken, "LIVEMESH_DATABASE_URL=postgres://db:secret-db@127.0.0.1:1/none")
	out, err := cmd.CombinedOutput()
	if err == nil || !bytes.Contains(out, []byte("START_FAILED STORAGE_UNAVAILABLE")) || bytes.Contains(out, []byte("READY")) || bytes.Contains(out, []byte("secret-db")) {
		t.Fatal("startup used hot cache or leaked database error")
	}
}

func lockControls(t *testing.T, ctx context.Context, dsn string) (wait, unlock func()) {
	t.Helper()
	c := testdb.Connect(t, dsn)
	tx, err := c.Begin(ctx)
	if err != nil {
		t.Fatal("begin")
	}
	t.Cleanup(func() { tx.Rollback(context.Background()) })
	if _, err = tx.Exec(ctx, "lock table room_controls in access exclusive mode"); err != nil {
		t.Fatal("lock controls")
	}
	return func() {
			limit := time.Now().Add(3 * time.Second)
			for {
				var waiting bool
				if err := tx.QueryRow(ctx, "select exists(select 1 from pg_locks where relation='room_controls'::regclass and not granted)").Scan(&waiting); err != nil {
					t.Fatal("inspect blocked control writes")
				}
				if waiting {
					return
				}
				if time.Now().After(limit) {
					t.Fatal("no blocked control write")
				}
				time.Sleep(5 * time.Millisecond)
			}
		}, func() {
			if tx.Rollback(ctx) != nil {
				t.Fatal("unlock controls")
			}
		}
}

// AC-19, AC-21, AC-22, AC-58: locking room_controls isolates control writes from profile reads
// and already-authorized interactions, transitions StopLive to STOP_PENDING without premature ENDED,
// and finishes stopping automatically once unlocked.
func TestControlLockIsolationAC19AC21AC22AC58(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	dsn := serviceDatabase(t)
	_, scope := testdb.Redis(t)
	env := []string{"LIVEMESH_REDIS_URL=" + os.Getenv("LIVEMESH_TEST_REDIS_URL"), "LIVEMESH_CACHE_NAMESPACE=" + scope}
	url, stop := startConfigured(t, ctx, dsn, false, env)
	a, b := startConsole(t, ctx, url, testToken), startConsole(t, ctx, url, secondToken)
	a.send(t, "join 1001")
	a.expect(t, "JOINED")
	b.send(t, "join 1001")
	b.expect(t, "JOINED")
	a.expect(t, "SNAPSHOT", "count=2")
	startProfileLive(t, a, b)

	waitCtrl, unlockCtrl := lockControls(t, ctx, dsn)
	// Already-authorized interactions and profile reads stay available while control writes are locked.
	b.send(t, "like")
	b.expect(t, "LIKE_ACCEPTED like-1")
	for _, p := range []*console{a, b} {
		p.expect(t, "LIKES live=L1 batch=1 delta=1 total=1")
	}
	b.send(t, "chat 控表锁期间")
	b.expect(t, "CHAT_ACCEPTED")
	for _, p := range []*console{a, b} {
		p.expect(t, "CHAT live=L1 batch=1 user=B", "控表锁期间")
	}
	b.send(t, "get-room 1001")
	b.expect(t, "ROOM_PROFILE")

	// StopLive enters STOP_PENDING while room_controls is locked, then reconciles after unlock.
	a.send(t, "stop L1")
	waitCtrl()
	a.expect(t, "REJECTED STOP_PENDING")
	unlockCtrl()
	for _, p := range []*console{a, b} {
		p.expect(t, "LIVE id=L1 phase=ENDED")
	}
	b.quit(t)
	a.expect(t, "SNAPSHOT", "count=1")
	a.quit(t)
	since := time.Now()
	log := stop()
	if time.Since(since) >= 5*time.Second {
		t.Fatal("shutdown exceeded 5s budget")
	}
	if strings.Contains(log, "控表锁期间") || strings.Contains(log, testToken) || strings.Contains(log, secondToken) {
		t.Fatal("sensitive content leaked in logs")
	}
}
