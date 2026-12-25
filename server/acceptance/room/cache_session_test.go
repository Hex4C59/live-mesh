//go:build cachetest && sessiontest

package room

import (
	"bytes"
	"context"
	. "github.com/Hex4C59/live-mesh/server/internal/processtest"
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
	dsn := ServiceDatabase(t)
	_, scope := testdb.Redis(t)
	raw := os.Getenv("LIVEMESH_TEST_REDIS_URL")
	env := []string{"LIVEMESH_REDIS_URL=" + raw, "LIVEMESH_CACHE_NAMESPACE=" + scope}
	url, stop := StartConfigured(t, ctx, dsn, false, env)
	a := StartConsole(t, ctx, url, TestToken)
	b := StartConsole(t, ctx, url, SecondToken)
	wait, unlock := lockReads(t, ctx, dsn)
	a.Send(t, "get-room 1001")
	wait()
	b.Send(t, "get-room 1001")
	// The follow-up join must complete before the two queries are released.
	b.Send(t, "join 1001")
	b.Expect(t, "JOINED", "晚间直播", "revision=1 count=1")
	unlock()
	for _, p := range []*Console{a, b} {
		p.Expect(t, "ROOM_PROFILE profile-1", "晚间直播", "profile_version=1")
	}
	a.Send(t, "get-room 1001")
	a.Expect(t, "ROOM_PROFILE profile-2", "profile_version=1")
	a.Send(t, "join 1001")
	a.Expect(t, "JOINED", "A HOST")
	b.Expect(t, "SNAPSHOT", "revision=2")
	StartProfileLive(t, a, b)
	StopFirst(t, a, b, "revision=3")
	a.Quit(t)
	b.Expect(t, "SNAPSHOT", "count=1")
	b.Quit(t)
	log := stop()
	if strings.Count(log, `"sql":1`) != 1 || !strings.Contains(log, "profile wait") || !strings.Contains(log, `"source":"l1"`) || strings.Contains(log, raw) {
		t.Fatal("cold and warm read evidence")
	}
	// Maintenance cannot reach the cache. Leave its old entry intact across restart.
	cmd := Maintenance(t, Executable(t, "LIVEMESH_SERVER"), dsn, "rename", "--expected-version", "1", "--title", "周末直播")
	cmd.Env = append(cmd.Env, "LIVEMESH_REDIS_URL=redis://127.0.0.1:1", env[1])
	out, err := cmd.CombinedOutput()
	ExpectResult(t, out, err, true, "UPDATED version=2", "CACHE_INVALIDATION_UNCONFIRMED")
	url, finish := StartConfigured(t, ctx, dsn, false, env)
	b = StartConsole(t, ctx, url, SecondToken)
	a = StartConsole(t, ctx, url, TestToken)
	for _, p := range []*Console{b, a} {
		p.Send(t, "get-room 1001")
		p.Expect(t, "ROOM_PROFILE profile-1", "周末直播", "profile_version=2")
		p.Send(t, "join 1001")
		p.Expect(t, "JOINED", "周末直播")
	}
	b.Expect(t, "SNAPSHOT", "revision=2")
	b.Send(t, "start")
	b.Expect(t, "REJECTED HOST_REQUIRED")
	if !strings.Contains(finish(), `"reason":"stale"`) {
		t.Fatal("startup floor not exercised")
	}
}

func TestInteractionStorageFailureAC24AC26(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	dsn := ServiceDatabase(t)
	_, scope := testdb.Redis(t)
	url, stop := StartConfigured(t, ctx, dsn, false, []string{"LIVEMESH_REDIS_URL=redis://127.0.0.1:1", "LIVEMESH_CACHE_NAMESPACE=" + scope})
	defer stop()
	a, b := StartConsole(t, ctx, url, TestToken), StartConsole(t, ctx, url, SecondToken)
	a.Send(t, "join 1001")
	a.Expect(t, "JOINED")
	b.Send(t, "join 1001")
	b.Expect(t, "JOINED")
	a.Expect(t, "SNAPSHOT", "count=2")
	StartProfileLive(t, a, b)
	b.Send(t, "get-room 1001")
	b.Expect(t, "ROOM_PROFILE")
	wait, unlock := lockReads(t, ctx, dsn)
	defer unlock()
	time.Sleep(2100 * time.Millisecond)
	b.Send(t, "get-room 1001")
	wait()
	b.Send(t, "rank")
	b.Expect(t, "REJECTED RANK_UNAVAILABLE")
	b.Send(t, "like")
	b.Expect(t, "LIKE_ACCEPTED like-1")
	for _, p := range []*Console{a, b} {
		p.Expect(t, "LIKES live=L1 batch=1 delta=1 total=1")
	}
	b.Send(t, "chat 查房期间")
	b.Expect(t, "CHAT_ACCEPTED")
	for _, p := range []*Console{a, b} {
		p.Expect(t, "CHAT live=L1 batch=1 user=B", "查房期间")
	}
	b.Expect(t, "REJECTED PROFILE_UNAVAILABLE")
	StopFirst(t, a, b, "revision=3")
	b.Quit(t)
	a.Expect(t, "SNAPSHOT", "count=1")
	a.Quit(t)
	if strings.Contains(stop(), "查房期间") {
		t.Fatal("chat text in diagnostics")
	}
}

func TestFailureAndShutdownAC19AC21AC22AC23(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 18*time.Second)
	defer cancel()
	dsn := ServiceDatabase(t)
	_, scope := testdb.Redis(t)
	env := []string{"LIVEMESH_REDIS_URL=redis://:query-secret@127.0.0.1:1", "LIVEMESH_CACHE_NAMESPACE=" + scope}
	url, stop := StartConfigured(t, ctx, dsn, false, env)
	a := StartConsole(t, ctx, url, TestToken)
	a.Send(t, "get-room 1001")
	a.Expect(t, "ROOM_PROFILE")
	wait, unlock := lockReads(t, ctx, dsn)
	a.Send(t, "get-room 1001")
	a.Expect(t, "ROOM_PROFILE")
	time.Sleep(2100 * time.Millisecond)
	a.Send(t, "get-room 1001")
	wait()
	a.Expect(t, "REJECTED PROFILE_UNAVAILABLE")
	unlock()
	a.Send(t, "get-room 1001")
	a.Expect(t, "ROOM_PROFILE")
	wait, unlock = lockReads(t, ctx, dsn)
	a.Send(t, "get-room 1002")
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
	dsn := ServiceDatabase(t)
	_, scope := testdb.Redis(t)
	env := []string{"LIVEMESH_REDIS_URL=" + os.Getenv("LIVEMESH_TEST_REDIS_URL"), "LIVEMESH_CACHE_NAMESPACE=" + scope}
	url, finish := StartConfigured(t, ctx, dsn, false, env)
	a := StartConsole(t, ctx, url, TestToken)
	a.Send(t, "get-room 1001")
	a.Expect(t, "ROOM_PROFILE")
	if !strings.Contains(finish(), `"fill":"stored"`) {
		t.Fatal("cache not seeded")
	}
	cmd := exec.CommandContext(ctx, Executable(t, "LIVEMESH_SERVER"), "-listen", "127.0.0.1:0", "-stdin-stop")
	cmd.Env = append(ChildEnv(), env...)
	cmd.Env = append(cmd.Env, "LIVEMESH_TOKEN_A="+TestToken, "LIVEMESH_TOKEN_B="+SecondToken, "LIVEMESH_DATABASE_URL=postgres://db:secret-db@127.0.0.1:1/none")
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
	dsn := ServiceDatabase(t)
	_, scope := testdb.Redis(t)
	env := []string{"LIVEMESH_REDIS_URL=" + os.Getenv("LIVEMESH_TEST_REDIS_URL"), "LIVEMESH_CACHE_NAMESPACE=" + scope}
	url, stop := StartConfigured(t, ctx, dsn, false, env)
	a, b := StartConsole(t, ctx, url, TestToken), StartConsole(t, ctx, url, SecondToken)
	a.Send(t, "join 1001")
	a.Expect(t, "JOINED")
	b.Send(t, "join 1001")
	b.Expect(t, "JOINED")
	a.Expect(t, "SNAPSHOT", "count=2")
	StartProfileLive(t, a, b)

	waitCtrl, unlockCtrl := lockControls(t, ctx, dsn)
	// Already-authorized interactions and profile reads stay available while control writes are locked.
	b.Send(t, "like")
	b.Expect(t, "LIKE_ACCEPTED like-1")
	for _, p := range []*Console{a, b} {
		p.Expect(t, "LIKES live=L1 batch=1 delta=1 total=1")
	}
	b.Send(t, "chat 控表锁期间")
	b.Expect(t, "CHAT_ACCEPTED")
	for _, p := range []*Console{a, b} {
		p.Expect(t, "CHAT live=L1 batch=1 user=B", "控表锁期间")
	}
	b.Send(t, "get-room 1001")
	b.Expect(t, "ROOM_PROFILE")

	// StopLive enters STOP_PENDING while room_controls is locked, then reconciles after unlock.
	a.Send(t, "stop L1")
	waitCtrl()
	a.Expect(t, "REJECTED STOP_PENDING")
	unlockCtrl()
	for _, p := range []*Console{a, b} {
		p.Expect(t, "LIVE id=L1 phase=ENDED")
	}
	b.Quit(t)
	a.Expect(t, "SNAPSHOT", "count=1")
	a.Quit(t)
	since := time.Now()
	log := stop()
	if time.Since(since) >= 5*time.Second {
		t.Fatal("shutdown exceeded 5s budget")
	}
	if strings.Contains(log, "控表锁期间") || strings.Contains(log, TestToken) || strings.Contains(log, SecondToken) {
		t.Fatal("sensitive content leaked in logs")
	}
}
