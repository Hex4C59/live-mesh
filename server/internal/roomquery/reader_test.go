package roomquery

import (
	"context"
	"errors"
	"log/slog"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Hex4C59/live-mesh/server/internal/room"
	"github.com/Hex4C59/live-mesh/server/internal/roomstore"
)

func profile(v int64) room.Profile {
	return room.Profile{ID: 1001, Title: "晚间直播", Owner: "A", Version: v}
}

func reader(t *testing.T) *Reader {
	t.Helper()
	r := New("", profile(1), nil, slog.New(slog.DiscardHandler))
	t.Cleanup(r.Close)
	return r
}

func TestLocalAC07AC08AC09(t *testing.T) {
	r := reader(t)
	now := time.Unix(42, 0)
	r.now = func() time.Time { return now }
	calls := 0
	r.load = func(_ context.Context, id uint64, _ func()) (room.Profile, error) {
		calls++
		if id == 1001 {
			return profile(1), nil
		}
		return room.Profile{}, roomstore.ErrNotFound
	}
	check := func(id uint64, want string, count int) {
		t.Helper()
		p, code := r.Get(t.Context(), id)
		if code != want || calls != count || want == "" && p != profile(1) {
			t.Fatalf("id=%d code=%s calls=%d", id, code, calls)
		}
	}
	check(1001, "", 1)
	check(1001, "", 1)
	check(1002, "ROOM_NOT_FOUND", 2)
	check(1002, "ROOM_NOT_FOUND", 2)
	now = now.Add(500 * time.Millisecond)
	check(1002, "ROOM_NOT_FOUND", 3)
	check(1001, "", 3)
	now = now.Add(1500 * time.Millisecond)
	check(1001, "", 4)
	for id := uint64(2000); id < 2300; id++ {
		r.local.put(entry{id: id, until: now.Add(time.Second)}, now)
	}
	if len(r.local.items) != 256 {
		t.Fatal("capacity")
	}
	if _, ok := r.local.get(1001, now); ok {
		t.Fatal("oldest not evicted")
	}
}

func TestNoNegativeOnErrorAC21(t *testing.T) {
	r := reader(t)
	attempt := 0
	r.load = func(context.Context, uint64, func()) (room.Profile, error) {
		attempt++
		if attempt == 1 {
			return room.Profile{}, errors.New("STORAGE_UNAVAILABLE")
		}
		return profile(1), nil
	}
	if _, code := r.Get(t.Context(), 1001); code != "PROFILE_UNAVAILABLE" {
		t.Fatal(code)
	}
	if p, code := r.Get(t.Context(), 1001); code != "" || p != profile(1) {
		t.Fatal("error cached")
	}
}

func TestCoalesceAC10AC11(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := reader(t)
		var calls atomic.Int32
		release := make(chan struct{})
		r.load = func(ctx context.Context, id uint64, _ func()) (room.Profile, error) {
			if id != 1001 {
				return room.Profile{}, roomstore.ErrNotFound
			}
			calls.Add(1)
			select {
			case <-release:
				return profile(1), nil
			case <-ctx.Done():
				return room.Profile{}, ctx.Err()
			}
		}
		one, cancel := context.WithCancel(t.Context())
		results := make(chan string, 3)
		lookup := func(ctx context.Context) { _, code := r.Get(ctx, 1001); results <- code }
		go lookup(one)
		synctest.Wait()
		go lookup(t.Context())
		synctest.Wait()
		cancel()
		synctest.Wait()
		if len(results) != 1 {
			t.Fatal("abandoned client still waiting")
		}
		<-results
		if _, code := r.Get(t.Context(), 1002); code != "ROOM_NOT_FOUND" {
			t.Fatal("mixed keys")
		}
		close(release)
		if code := <-results; code != "" || calls.Load() != 1 {
			t.Fatalf("shared query got %q calls=%d", code, calls.Load())
		}
	})
}

func TestAbsoluteDeadlineAC15(t *testing.T) {
	for _, limit := range []time.Duration{3 * time.Second, 30 * time.Second} {
		r := reader(t)
		origin := time.Unix(500, 0)
		now := origin.Add(limit - time.Millisecond)
		r.now = func() time.Time { return now }
		if !r.remember(entry{1001, profile(1), origin.Add(limit)}, now) {
			t.Fatal("refill")
		}
		if _, ok := r.local.get(1001, now); !ok {
			t.Fatal("early expiry")
		}
		if _, ok := r.local.get(1001, origin.Add(limit)); ok {
			t.Fatal("resurrected at deadline")
		}
	}
}

func TestOriginBudgetAC20(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := reader(t)
		var calls atomic.Int32
		r.load = func(ctx context.Context, id uint64, _ func()) (room.Profile, error) {
			calls.Add(1)
			<-ctx.Done()
			return room.Profile{}, ctx.Err()
		}
		done := make(chan string, 2)
		for id := uint64(1010); id < 1012; id++ {
			go func() { _, c := r.Get(t.Context(), id); done <- c }()
		}
		synctest.Wait()
		if _, code := r.Get(t.Context(), 1012); code != "ROOM_BUSY" || calls.Load() != 2 {
			t.Fatalf("concurrency code=%s calls=%d", code, calls.Load())
		}
		for range 2 {
			if <-done != "PROFILE_UNAVAILABLE" {
				t.Fatal("timeout")
			}
		}
		r.load = func(ctx context.Context, id uint64, _ func()) (room.Profile, error) {
			return room.Profile{}, errors.New("failed")
		}
		for range 8 {
			if _, c := r.Get(t.Context(), 2000); c != "PROFILE_UNAVAILABLE" {
				t.Fatal(c)
			}
		}
		if _, c := r.Get(t.Context(), 2001); c != "ROOM_BUSY" {
			t.Fatal("rate", c)
		}
		time.Sleep(time.Second)
		if _, c := r.Get(t.Context(), 2002); c != "PROFILE_UNAVAILABLE" {
			t.Fatal("recovery", c)
		}
	})
}
