//go:build cachetest

package roomquery

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Hex4C59/live-mesh/server/internal/room"
	"github.com/Hex4C59/live-mesh/server/internal/roomstore"
	"github.com/Hex4C59/live-mesh/server/internal/testdb"
)

func fixture(t *testing.T) (string, *Cache) {
	t.Helper()
	dsn := testdb.New(t)
	if _, err := roomstore.Init(t.Context(), dsn); err != nil {
		t.Fatal(err)
	}
	_, ns := testdb.Redis(t)
	cache := OpenCache(os.Getenv("LIVEMESH_TEST_REDIS_URL"), ns, slog.New(slog.DiscardHandler))
	if cache == nil {
		t.Fatal("cache disabled")
	}
	t.Cleanup(cache.Close)
	return dsn, cache
}

func testReader(t *testing.T, dsn string, c *Cache, log *bytes.Buffer) *Reader {
	t.Helper()
	r := New(dsn, profile(1), c, slog.New(slog.NewJSONHandler(log, nil)))
	t.Cleanup(r.Close)
	return r
}

func TestRedisLayersAC07AC08AC09AC23(t *testing.T) {
	dsn, c := fixture(t)
	ctx := t.Context()
	var logs bytes.Buffer
	calls := 0
	fresh := func() *Reader {
		r := testReader(t, dsn, c, &logs)
		load := r.load
		r.load = func(ctx context.Context, id uint64, sql func()) (room.Profile, error) {
			return load(ctx, id, func() { calls++; sql() })
		}
		return r
	}
	check := func(r *Reader, id uint64, want string, count int) {
		t.Helper()
		p, code := r.Get(ctx, id)
		if code != want || code == "" && p != profile(1) || calls != count {
			t.Fatalf("id=%d code=%s sql=%d want %d", id, code, calls, count)
		}
	}
	r := fresh()
	check(r, 1001, "", 1)
	check(r, 1001, "", 1)
	check(fresh(), 1001, "", 1)
	key := c.key(1001)
	ttl := c.client.PTTL(ctx, key).Val()
	if ttl < 23*time.Second || ttl > 30*time.Second {
		t.Fatalf("ttl %v", ttl)
	}
	if err := c.client.PExpire(ctx, key, 150*time.Millisecond).Err(); err != nil {
		t.Fatal("shorten TTL")
	}
	s := fresh()
	check(s, 1001, "", 1)
	time.Sleep(175 * time.Millisecond)
	check(s, 1001, "", 2)
	check(s, 1002, "ROOM_NOT_FOUND", 3)
	check(fresh(), 1002, "ROOM_NOT_FOUND", 3)
	time.Sleep(time.Second)
	check(s, 1002, "ROOM_NOT_FOUND", 4)
	bad := c.client.Get(ctx, key).Val()
	for i, v := range []string{"bad", bad, strings.Replace(bad, `"ID":1001`, `"ID":1002`, 1)} {
		ttl := time.Second
		if i == 1 {
			ttl = 0
		}
		if err := c.client.Set(ctx, key, v, ttl).Err(); err != nil {
			t.Fatal("inject")
		}
		check(fresh(), 1001, "", 5+i)
	}
	for _, field := range []string{`"source":"l1"`, `"source":"l2"`, `"source":"database"`, `"reason":"invalid"`, `"elapsed_us":`} {
		if !strings.Contains(logs.String(), field) {
			t.Errorf("missing %s", field)
		}
	}
	if strings.Count(logs.String(), `"sql":1`) != calls {
		t.Fatal("SQL summary mismatch")
	}
}

func TestUnavailableIsNotMissingAC21(t *testing.T) {
	dsn, c := fixture(t)
	ctx := t.Context()
	db := testdb.Connect(t, dsn)
	r := testReader(t, dsn, c, &bytes.Buffer{})
	run := func(sql string) {
		if _, err := db.Exec(ctx, sql); err != nil {
			t.Fatal("fixture SQL failed")
		}
	}
	check := func() {
		if _, code := r.Get(ctx, 1001); code != unavailable {
			t.Fatal("wrong classification", code)
		}
		if c.client.Exists(ctx, c.key(1001)).Val() != 0 {
			t.Fatal("storage failure cached")
		}
	}
	run("alter table room_profiles rename to hidden")
	check()
	run("alter table hidden rename to room_profiles; update room_profiles set owner_id='B'")
	check()
	run("update room_profiles set owner_id='A'")
	if p, code := r.Get(ctx, 1001); code != "" || p != profile(1) {
		t.Fatal("failed to recover")
	}
}

func TestShutdownBlockedRedisAC22(t *testing.T) {
	dsn, _ := fixture(t)
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	cache := OpenCache("redis://"+l.Addr().String(), "shutdown", slog.New(slog.DiscardHandler))
	defer cache.Close()
	r := testReader(t, dsn, cache, &bytes.Buffer{})
	done := make(chan struct{})
	go func() { defer close(done); r.Get(t.Context(), 1001) }()
	l.(*net.TCPListener).SetDeadline(time.Now().Add(time.Second))
	conn, err := l.Accept()
	if err != nil {
		t.Fatal("Redis read not started")
	}
	defer conn.Close()
	r.Subscribe()
	start := time.Now()
	r.Close()
	<-done
	if time.Since(start) > time.Second {
		t.Fatal("pending Redis work outlived shutdown")
	}
}

func TestConfigAC19(t *testing.T) {
	log := slog.New(slog.DiscardHandler)
	for _, raw := range []string{"", "bogus", "http://127.0.0.1:88"} {
		if OpenCache(raw, "demo", log) != nil {
			t.Fatal("accepted invalid config")
		}
	}
	for _, ns := range []string{"", "a:b", "*"} {
		if OpenCache(os.Getenv("LIVEMESH_TEST_REDIS_URL"), ns, log) != nil {
			t.Fatal("accepted invalid scope")
		}
	}
}

func TestRedisRecoveryAC19AC21AC22(t *testing.T) {
	dsn, real := fixture(t)
	u, _ := url.Parse(os.Getenv("LIVEMESH_TEST_REDIS_URL"))
	target := u.Host
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	u.Host = l.Addr().String()
	cache := OpenCache(u.String(), strings.Split(real.prefix, ":")[0], slog.New(slog.DiscardHandler))
	defer cache.Close()
	var logs bytes.Buffer
	r := testReader(t, dsn, cache, &logs)
	// TCP connects, but the server does not respond.
	start := time.Now()
	if p, c := r.Get(t.Context(), 1001); c != "" || p != profile(1) || time.Since(start) > 2*time.Second {
		t.Fatal("blocked cache")
	}
	if !strings.Contains(logs.String(), "redis_unavailable") {
		t.Fatal("missing degradation")
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	if _, c := r.Get(t.Context(), 1002); c != "ROOM_NOT_FOUND" {
		t.Fatal("connection refused")
	}
	restored, err := net.Listen("tcp4", u.Host)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	go func() {
		for {
			conn, err := restored.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				upstream, err := net.DialTimeout("tcp4", target, time.Second)
				if err != nil {
					return
				}
				defer upstream.Close()
				go func() { io.Copy(upstream, conn); upstream.Close() }()
				io.Copy(conn, upstream)
			}()
		}
	}()
	for range 2 {
		r.local.mu.Lock()
		if node := r.local.items[1001]; node != nil {
			r.local.remove(node)
		}
		r.local.mu.Unlock()
		if p, c := r.Get(t.Context(), 1001); c != "" || p != profile(1) {
			t.Fatal("redis recovery")
		}
	}
	if !strings.Contains(logs.String(), `"source":"l2"`) {
		t.Fatal("no recovered hit")
	}
}
