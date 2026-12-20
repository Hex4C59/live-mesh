//go:build cachetest

package ranking

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/Hex4C59/live-mesh/server/internal/testdb"
	"github.com/redis/go-redis/v9"
)

func realStore(t *testing.T) (*Redis, Identity, *redis.Client) {
	t.Helper()
	c, ns := testdb.Redis(t)
	r := Open(os.Getenv("LIVEMESH_TEST_REDIS_URL"), ns, slog.New(slog.DiscardHandler))
	if r == nil {
		t.Fatal("missing rank store")
	}
	t.Cleanup(r.Close)
	id := Identity{Room: 1001, Live: "L1", Instance: "one", Owner: "token", Started: time.Now().UnixMilli()}
	if err := r.Initialize(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	return r, id, c
}

func TestRankRedisAC05AC06AC09AC10AC11(t *testing.T) {
	r, id, c := realStore(t)
	ctx := t.Context()
	a, err := r.Read(ctx, id, "B", 10)
	if err != nil || a.Self != nil || len(a.Top) != 0 || a.Version != 0 || a.AsOf != id.Started {
		t.Fatal("empty", a, err)
	}
	// Reproduce double application by an unguarded client after losing the first reply.
	key := r.keys(id)[0] + ":control"
	for range 2 {
		if c.ZIncrBy(ctx, key, 5, "B").Err() != nil {
			t.Fatal("control")
		}
	}
	if c.ZScore(ctx, key, "B").Val() != 10 {
		t.Fatal("missing control")
	}
	first := Batch{1, id.Started, map[string]uint64{"C": 5, "B": 5}}
	if err = r.Apply(ctx, id, first); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if err := r.Apply(ctx, id, first); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	check := func() error {
		a, err := r.Read(ctx, id, "C", 1)
		if err != nil || len(a.Top) != 1 || a.Self == nil {
			return errors.New("missing")
		}
		if a.Version == 1 && a.Top[0] == (Entry{"B", 5, 1}) && *a.Self == (Entry{"C", 5, 2}) && a.AsOf == id.Started {
			return nil
		}
		if a.Version == 3 && a.Top[0] == (Entry{"C", 7, 1}) && *a.Self == a.Top[0] && a.AsOf == id.Started+1 {
			return nil
		}
		return errors.New("mixed snapshot")
	}
	if err = check(); err != nil {
		t.Fatal(err)
	}
	wg.Go(func() {
		if e := r.Apply(ctx, id, Batch{3, id.Started + 1, map[string]uint64{"B": 1, "C": 2}}); e != nil {
			t.Error(e)
		}
	})
	for range 16 {
		if err = check(); err != nil {
			t.Fatal(err)
		}
	}
	wg.Wait()
	if err = r.Apply(ctx, id, first); err != nil {
		t.Fatal(err)
	}
	a, err = r.Read(ctx, id, "A", 50)
	if err != nil || a.Self != nil || a.Version != 3 || len(a.Top) != 2 || a.Top[0].Score != 7 || a.Top[1].Score != 6 {
		t.Fatal(a, err)
	}
}

func TestRankReplayAC09(t *testing.T) {
	r, id, _ := realStore(t)
	ctx := t.Context()
	b := Batch{1, id.Started, map[string]uint64{"B": 4, "C": 1}}
	if r.Apply(ctx, id, b) != nil {
		t.Fatal("lost first response")
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if r.Apply(ctx, id, b) != nil {
				t.Error("retry")
			}
		})
	}
	wg.Wait()
	if r.Apply(ctx, id, Batch{2, id.Started + 1, map[string]uint64{"C": 2}}) != nil || r.Apply(ctx, id, b) != nil {
		t.Fatal("out-of-order replay")
	}
	a, err := r.Read(ctx, id, "C", 1)
	if err != nil || a.Version != 2 || a.AsOf != id.Started+1 || a.Total != 7 || len(a.Top) != 1 || a.Top[0] != (Entry{"B", 4, 1}) || a.Self == nil || *a.Self != (Entry{"C", 3, 2}) {
		t.Fatal(a, err)
	}
}

func TestRankRedisBadStateAC09AC18AC20(t *testing.T) {
	for _, mode := range []string{"missing", "dirty", "type", "member", "partial", "precision", "collision"} {
		t.Run(mode, func(t *testing.T) {
			r, id, c := realStore(t)
			ctx := t.Context()
			keys := r.keys(id)
			if err := r.Apply(ctx, id, Batch{1, id.Started, map[string]uint64{"B": 1}}); err != nil {
				t.Fatal(err)
			}
			if mode == "collision" {
				id.Owner = "other"
				if r.Initialize(ctx, id) == nil {
					t.Fatal("reused identity")
				}
			} else if mode == "precision" {
				if r.Apply(ctx, id, Batch{2, id.Started, map[string]uint64{"B": 1, "C": 1 << 53}}) == nil {
					t.Fatal("overflow")
				}
				a, err := r.Read(ctx, id, "B", 10)
				if err != nil || a.Version != 1 || a.Self == nil || a.Self.Score != 1 {
					t.Fatal("partial write")
				}
				return
			} else {
				switch mode {
				case "missing":
					c.Del(ctx, keys[1])
				case "dirty":
					c.HSet(ctx, keys[1], "state", "writing")
				case "type":
					c.Set(ctx, keys[0], "bad", time.Minute)
				case "member":
					c.ZAdd(ctx, keys[0], redis.Z{Member: "A", Score: -7})
				case "partial":
					c.Del(ctx, keys[0])
				}
			}
			if _, err := r.Read(ctx, id, "B", 5); err == nil {
				t.Fatal("fabricated scores")
			}
			if err := r.Apply(ctx, id, Batch{2, id.Started, map[string]uint64{"B": 1}}); err == nil {
				t.Fatal("bad write")
			}
		})
	}
}

func TestRankExpiryAC11AC12AC13(t *testing.T) {
	r, id, c := realStore(t)
	ctx := t.Context()
	if retention != 24*time.Hour || orphanTTL != 48*time.Hour || renewal != time.Hour {
		t.Fatal("defaults")
	}
	batch := Batch{1, id.Started, map[string]uint64{"B": 5}}
	if err := r.Apply(ctx, id, batch); err != nil {
		t.Fatal(err)
	}
	newID := id
	newID.Instance = "two"
	if r.Initialize(ctx, newID) != nil {
		t.Fatal("restart")
	}
	if a, e := r.Read(ctx, newID, "B", 1); e != nil || len(a.Top) != 0 {
		t.Fatal("inherited")
	}
	for _, key := range r.keys(id) {
		c.PExpire(ctx, key, time.Minute)
	}
	if err := r.Expire(ctx, id, time.Time{}); err != nil {
		t.Fatal(err)
	}
	for _, key := range r.keys(id) {
		if c.PTTL(ctx, key).Val() < 47*time.Hour {
			t.Fatal("did not renew")
		}
	}
	end := time.Now().Add(500 * time.Millisecond)
	if r.Expire(ctx, id, end) != nil || r.Apply(ctx, id, batch) != nil || r.Expire(ctx, id, end.Add(time.Hour)) != nil {
		t.Fatal("seal")
	}
	for _, key := range r.keys(id) {
		if ttl := c.PTTL(ctx, key).Val(); ttl <= 0 || ttl > time.Second {
			t.Fatal("extended", ttl)
		}
	}
	time.Sleep(650 * time.Millisecond)
	if c.Exists(ctx, r.keys(id)...).Val() != 0 || r.Apply(ctx, id, batch) == nil || c.Exists(ctx, r.keys(id)...).Val() != 0 {
		t.Fatal("rebuilt")
	}
}

type lostAck struct {
	*Redis
	once  sync.Once
	calls int
}

func (s *lostAck) Apply(ctx context.Context, id Identity, b Batch) error {
	s.calls++
	err := s.Redis.Apply(ctx, id, b)
	s.once.Do(func() {
		if err == nil {
			err = context.DeadlineExceeded
		}
	})
	return err
}

func TestRankLostConfirmationAC09AC21(t *testing.T) {
	r, _, _ := realStore(t)
	w := &lostAck{Redis: r}
	s := New(w, nil, slog.New(slog.DiscardHandler))
	b := s.Start(1001, "L1")
	b.Add("B", 3, time.Now())
	b.End(time.Now())
	s.Close()
	a, e := r.Read(t.Context(), b.ID, "B", 1)
	if e != nil || a.Total != 3 || w.calls != 2 || a.Version != 1 || !b.initialized.Load() {
		t.Fatal("lost ack", a, e)
	}
}
