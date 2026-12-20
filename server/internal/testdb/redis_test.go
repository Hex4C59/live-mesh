//go:build cachetest

package testdb

import (
	"testing"
	"time"
)

func TestRedisIsolationAC23(t *testing.T) {
	a, scope := Redis(t)
	ctx := t.Context()
	var other string
	key := scope + ":probe"
	if a.Set(ctx, key, "one", time.Minute).Err() != nil {
		t.Fatal("set failed")
	}
	t.Run("other", func(t *testing.T) {
		b, ns := Redis(t)
		other = ns + ":probe"
		if scope == ns || b.Set(ctx, other, "two", time.Minute).Err() != nil {
			t.Fatal("second namespace")
		}
	})
	if a.Exists(ctx, other).Val() != 0 || a.Get(ctx, key).Val() != "one" {
		t.Fatal("cleanup crossed namespace")
	}
}
