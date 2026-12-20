//go:build cachetest

package roomquery

import (
	"bytes"
	"context"
	"log/slog"
	"math"
	"testing"
	"time"

	"github.com/Hex4C59/live-mesh/server/internal/room"
	"github.com/Hex4C59/live-mesh/server/internal/roomstore"
)

func TestNotificationAC12AC13(t *testing.T) {
	dsn, c := fixture(t)
	ctx := t.Context()
	var log bytes.Buffer
	r := testReader(t, dsn, c, &log)
	r.Subscribe()
	limit := time.Now().Add(time.Second)
	for c.client.PubSubNumSub(ctx, c.channel()).Val()[c.channel()] != 1 {
		if time.Now().After(limit) {
			t.Fatal("subscription not ready")
		}
		time.Sleep(time.Millisecond)
	}
	if p, _ := r.Get(ctx, 1001); p.Version != 1 {
		t.Fatal("initial profile")
	}
	change, err := roomstore.Rename(ctx, dsn, 1, "周末直播")
	if err != nil || !c.Invalidate(ctx, change.Version) {
		t.Fatal("notify")
	}
	limit = time.Now().Add(500 * time.Millisecond)
	for {
		r.local.mu.Lock()
		v := r.local.floor
		r.local.mu.Unlock()
		if v == 2 {
			break
		}
		if time.Now().After(limit) {
			t.Fatal("notification not received")
		}
		time.Sleep(time.Millisecond)
	}
	if p, _ := r.Get(ctx, 1001); p.Version != 2 || p.Title != "周末直播" {
		t.Fatal("old value")
	}
	if !c.Invalidate(ctx, 1) || !c.Invalidate(ctx, 2) {
		t.Fatal("duplicate notification")
	}
	if got := c.fetch(ctx, 1001, time.Now()); got.entry.profile.Version != 2 {
		t.Fatal("new value deleted")
	}
}

func TestFloorOutlivesPayloadAC14(t *testing.T) {
	_, c := fixture(t)
	ctx := t.Context()
	if !c.Invalidate(ctx, 2) {
		t.Fatal("invalidate")
	}
	start := time.Now()
	floor := c.fetch(ctx, 1001, start)
	fresh := entry{id: 1001, profile: profile(2), until: start.Add(20 * time.Second)}
	if c.store(ctx, floor, fresh) != "stored" {
		t.Fatal("fill")
	}
	if ttl := c.client.PTTL(ctx, c.key(1001)).Val(); ttl < 31*time.Second {
		t.Fatalf("lost floor ttl %v", ttl)
	}
	if got := c.fetch(ctx, 1001, start); got.entry.profile != fresh.profile {
		t.Fatal("valid value rejected")
	}
	if got := c.fetch(ctx, 1001, fresh.until); got.reason == "hit" || got.floor != 2 {
		t.Fatal("expired value or lost floor")
	}
}

func TestStaleWindowAC15(t *testing.T) {
	for _, tc := range []struct {
		name       string
		invalidate bool
		limit      time.Duration
	}{{"lost-notification", true, 3 * time.Second}, {"lost-invalidation", false, 30 * time.Second}} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dsn, c := fixture(t)
			ctx := t.Context()
			// Leave this reader unsubscribed to simulate a lost notification.
			r := testReader(t, dsn, c, &bytes.Buffer{})
			if p, _ := r.Get(ctx, 1001); p.Version != 1 {
				t.Fatal("initial read")
			}
			if _, err := roomstore.Rename(ctx, dsn, 1, "周末直播"); err != nil {
				t.Fatal(err)
			}
			committed := time.Now()
			if tc.invalidate && !c.Invalidate(ctx, 2) {
				t.Fatal("invalidation")
			}
			var lastOld time.Duration
			for {
				at := time.Since(committed)
				p, code := r.Get(ctx, 1001)
				if code != "" {
					t.Fatal(code)
				}
				if p.Version == 2 {
					t.Logf("commit=%s last-old=%s first-new=%s", committed.Format(time.RFC3339Nano), lastOld, time.Since(committed))
					if p.Title != "周末直播" || lastOld == 0 {
						t.Fatal("expected both versions")
					}
					break
				}
				if p.Version != 1 || at >= tc.limit {
					t.Fatal("stale past limit", at)
				}
				lastOld = at
				time.Sleep(80 * time.Millisecond)
			}
		})
	}
}

func TestLateFillAC14(t *testing.T) {
	dsn, c := fixture(t)
	ctx := t.Context()
	for _, v := range []int64{1, 9007199254740993, math.MaxInt64 - 1} {
		for _, withNew := range []bool{false, true} {
			for _, missing := range []bool{false, true} {
				if err := c.client.Del(ctx, c.key(1001)).Err(); err != nil {
					t.Fatal("clear")
				}
				start := profile(v)
				if missing {
					start = room.Profile{}
				}
				r := New(dsn, start, c, slog.New(slog.DiscardHandler))
				entered, release := make(chan struct{}), make(chan struct{})
				r.load = func(context.Context, uint64, func()) (room.Profile, error) {
					close(entered)
					<-release
					if missing {
						return room.Profile{}, roomstore.ErrNotFound
					}
					return profile(v), nil
				}
				done := make(chan room.Profile, 1)
				go func() { p, _ := r.Get(ctx, 1001); done <- p }()
				select {
				case <-entered:
				case <-time.After(time.Second):
					t.Fatal("read not started")
				}
				if !c.Invalidate(ctx, v+1) {
					t.Fatal("invalidation failed")
				}
				fence := c.fetch(ctx, 1001, time.Now())
				if fence.floor != v+1 {
					t.Fatal("version lost")
				}
				if withNew {
					fresh := entry{1001, profile(v + 1), time.Now().Add(20 * time.Second)}
					if c.store(ctx, fence, fresh) != "stored" {
						t.Fatal("fill")
					}
				}
				close(release)
				if got := <-done; got.Version != 0 && got.Version != v+1 {
					t.Fatal("stale response")
				}
				if old, ok := r.local.get(1001, time.Now()); ok && old.profile.Version != v+1 {
					t.Fatal("stale L1")
				}
				current := c.fetch(ctx, 1001, time.Now())
				if withNew && current.entry.profile.Version != v+1 || !withNew && current.floor != v+1 {
					t.Fatal("stale L2")
				}
				// The tombstone must also protect a new read that sees it before reading a lagging source.
				if !withNew {
					old := entry{id: 1001, profile: start, until: time.Now().Add(time.Second)}
					if c.store(ctx, current, old) == "stored" {
						t.Fatal("version floor ignored")
					}
				}
				r.Close()
			}
		}
	}
}
