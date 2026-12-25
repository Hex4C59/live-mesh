//go:build cachetest && dbtest

package admin

import (
	. "github.com/Hex4C59/live-mesh/server/internal/processtest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Hex4C59/live-mesh/server/internal/testdb"
)

func TestCommandCacheAC12AC13AC23(t *testing.T) {
	ctx := t.Context()
	dsn := testdb.New(t)
	c, ns := testdb.Redis(t)
	key := ns + ":room:v1:1001"
	raw := os.Getenv("LIVEMESH_TEST_REDIS_URL")
	cmd := func(addr string, ok bool, expected string, args ...string) {
		t.Helper()
		p := Maintenance(t, os.Args[0], dsn, args...)
		p.Env = append(p.Env, "LIVEMESH_REDIS_URL="+addr, "LIVEMESH_CACHE_NAMESPACE="+ns)
		out, err := p.CombinedOutput()
		ExpectResult(t, out, err, ok, expected)
		if strings.Contains(string(out), "redis://") || strings.Contains(string(out), "cache-pass") {
			t.Fatal("redis error leaked")
		}
	}
	cmd(raw, true, "CREATED", "init")
	if c.Get(ctx, key).Val() != "0000000000000000001" {
		t.Fatal("init did not invalidate")
	}
	if err := c.Del(ctx, key).Err(); err != nil {
		t.Fatal("fixture")
	}
	cmd(raw, true, "EXISTS", "init")
	cmd(raw, true, "UNCHANGED", "rename", "--expected-version", "1", "--title", "晚间直播")
	cmd(raw, false, "VERSION_CONFLICT", "rename", "--expected-version", "2", "--title", "test")
	if c.Exists(ctx, key).Val() != 0 {
		t.Fatal("no-op invalidated")
	}
	cmd(raw, true, "UPDATED version=2", "rename", "--expected-version", "1", "--title", "周末直播")
	if c.Get(ctx, key).Val() != "0000000000000000002" || c.PTTL(ctx, key).Val() < 30*time.Second {
		t.Fatal("new floor missing")
	}
	cmd("redis://:cache-pass@127.0.0.1:1", true, "CACHE_INVALIDATION_UNCONFIRMED", "rename", "--expected-version", "2", "--title", "新标题")
	cmd(raw, true, "version=3", "show")
}
