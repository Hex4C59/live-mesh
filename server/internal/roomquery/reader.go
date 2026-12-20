// Package roomquery serves public metadata independently of the active room.
package roomquery

import (
	"container/list"
	"context"
	"errors"
	"log/slog"
	"math"
	"math/rand/v2"
	"os"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Hex4C59/live-mesh/server/internal/room"
	"github.com/Hex4C59/live-mesh/server/internal/roomstore"
	"golang.org/x/sync/singleflight"
)

type Reader struct {
	budget    budget
	ctx       context.Context
	cancel    context.CancelFunc
	group     singleflight.Group
	lifecycle sync.Mutex
	jobs      sync.WaitGroup
	serial    atomic.Uint64
	now       func() time.Time
	local     localCache
	cache     *Cache
	load      func(context.Context, uint64, func()) (room.Profile, error)
	log       *slog.Logger
}

func New(dsn string, start room.Profile, cache *Cache, log *slog.Logger) *Reader {
	ctx, cancel := context.WithCancel(context.Background())
	return &Reader{
		ctx: ctx, cancel: cancel, now: time.Now, cache: cache, log: log.With("pid", os.Getpid()),
		local: localCache{items: make(map[uint64]*list.Element), floor: start.Version, known: start},
		load: func(ctx context.Context, id uint64, sql func()) (room.Profile, error) {
			return roomstore.Load(ctx, dsn, id, sql)
		},
	}
}

func (r *Reader) Close() {
	r.lifecycle.Lock()
	r.cancel()
	r.lifecycle.Unlock()
	r.jobs.Wait()
}

type result struct {
	p      room.Profile
	code   string
	flight uint64
}

const unavailable = "PROFILE_UNAVAILABLE"

func (r *Reader) Get(ctx context.Context, id uint64) (room.Profile, string) {
	start := r.now()
	if id > math.MaxInt64 {
		return room.Profile{}, "ROOM_NOT_FOUND"
	}
	if e, ok := r.local.get(id, start); ok {
		r.log.Info("profile read", "room_id", id, "source", "l1", "negative", e.profile.Version == 0, "elapsed_us", r.now().Sub(start).Microseconds())
		return e.result()
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	// The callback belongs to the shared task. Only the original caller sets leader.
	leader := false
	done := r.group.DoChan(strconv.FormatUint(id, 10), func() (any, error) {
		leader = true
		r.lifecycle.Lock()
		if r.ctx.Err() != nil {
			r.lifecycle.Unlock()
			return result{code: unavailable}, nil
		}
		r.jobs.Add(1)
		r.lifecycle.Unlock()
		defer r.jobs.Done()
		n := r.serial.Add(1)
		p, code := r.read(id, n)
		return result{p, code, n}, nil
	})
	select {
	case <-ctx.Done():
		return room.Profile{}, unavailable
	case got := <-done:
		res := got.Val.(result)
		if !leader {
			r.log.Info("profile wait", "room_id", id, "flight", res.flight, "elapsed_us", r.now().Sub(start).Microseconds())
		}
		return res.p, res.code
	}
}

func (r *Reader) remember(e entry, start time.Time) bool {
	ttl := time.Second + rand.N(time.Second)
	if e.profile.Version == 0 {
		ttl = 500 * time.Millisecond
	}
	if maxUntil := start.Add(ttl); maxUntil.Before(e.until) {
		e.until = maxUntil
	}
	return r.local.put(e, r.now())
}

func (r *Reader) read(id, flight uint64) (p room.Profile, code string) {
	start := r.now()
	ctx, cancel := context.WithTimeout(r.ctx, 2*time.Second)
	defer cancel()
	source, reason, fill := "l1", "recheck", ""
	active, sql := 0, 0
	defer func() {
		r.log.Info("profile read", "flight", flight, "room_id", id, "source", source, "reason", reason,
			"fill", fill, "sql", sql, "active", active, "negative", code == "ROOM_NOT_FOUND", "result", code, "elapsed_us", r.now().Sub(start).Microseconds())
	}()
	if e, ok := r.local.get(id, start); ok {
		return e.result()
	}
	prev := r.cache.fetch(ctx, id, start)
	reason = prev.reason
	r.local.advance(prev.floor)
	if reason == "hit" {
		if prev.entry.until.After(r.now()) && r.remember(prev.entry, start) {
			source = "l2"
			return prev.entry.result()
		}
		reason = "stale"
	}
	dbStart := r.now()
	var limit string
	active, limit = r.budget.acquire(dbStart)
	if limit != "" {
		source, reason = "rejected", limit
		return room.Profile{}, "ROOM_BUSY"
	}
	source = "database"
	db, cancelDB := context.WithTimeout(ctx, 1500*time.Millisecond)
	p, err := r.load(db, id, func() { sql++ })
	expired := db.Err() != nil
	cancelDB()
	r.budget.release()
	ttl := 24*time.Second + rand.N(6*time.Second)
	switch {
	case expired:
		reason = "timeout"
		return room.Profile{}, unavailable
	case errors.Is(err, roomstore.ErrNotFound):
		ttl = time.Second
	case err != nil:
		reason = storageReason(err)
		return room.Profile{}, unavailable
	case !p.Valid() || p.ID != id:
		reason = "invalid_profile"
		return room.Profile{}, unavailable
	}
	e := entry{id: id, profile: p, until: dbStart.Add(ttl)}
	if !r.local.accepts(e) {
		reason = "stale"
		return room.Profile{}, unavailable
	}
	if e.until.After(r.now()) {
		fill = r.cache.store(ctx, prev, e)
		if fill == "changed" {
			latest := r.cache.fetch(ctx, id, r.now())
			r.local.advance(latest.floor)
			if latest.reason != "hit" || !latest.entry.until.After(r.now()) || latest.entry.profile.Version < p.Version {
				return room.Profile{}, unavailable
			}
			e = latest.entry
		}
	}
	if !r.remember(e, dbStart) {
		return room.Profile{}, unavailable
	}
	return e.result()
}

func storageReason(err error) string {
	switch err.Error() {
	case "PROFILE_NOT_INITIALIZED", "INVALID_PROFILE", "INVALID_DATABASE_CONFIG":
		return err.Error()
	default:
		return "storage_unavailable"
	}
}
