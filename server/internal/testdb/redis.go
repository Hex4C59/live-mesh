//go:build cachetest

package testdb

import (
	"context"
	"crypto/rand"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

// Redis allocates a private key and channel prefix. Never flush the test instance.
func Redis(t *testing.T) (*redis.Client, string) {
	t.Helper()
	raw := os.Getenv("LIVEMESH_TEST_REDIS_URL")
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "redis" || u.Hostname() != "127.0.0.1" || u.Port() == "" || u.RawQuery != "" {
		t.Fatal("LIVEMESH_TEST_REDIS_URL must point to an isolated Redis on 127.0.0.1")
	}
	opts, err := redis.ParseURL(raw)
	if err != nil {
		t.Fatal("invalid test Redis URL")
	}
	opts.MaxRetries = -1
	c := redis.NewClient(opts)
	ns := "lm_" + rand.Text()
	t.Cleanup(func() {
		defer c.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		it := c.Scan(ctx, 0, ns+":*", 100).Iterator()
		var keys []string
		for it.Next(ctx) {
			keys = append(keys, it.Val())
		}
		if it.Err() != nil || len(keys) > 0 && c.Del(ctx, keys...).Err() != nil {
			t.Error("test cache cleanup failed")
		}
	})
	if c.Ping(t.Context()).Err() != nil {
		t.Fatal("cannot reach test Redis")
	}
	return c, ns
}
