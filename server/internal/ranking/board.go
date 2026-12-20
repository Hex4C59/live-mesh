// Package ranking maintains per-broadcast, non-settlement viewer scores.
package ranking

import (
	"context"
	"crypto/rand"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"
)

type Identity struct {
	Room                  uint64
	Live, Instance, Owner string
	Started               int64
}

type Entry struct {
	User            string
	Score, Position uint64
}
type Snapshot struct {
	Total   uint64
	Top     []Entry
	Self    *Entry
	Version uint64
	AsOf    int64
}
type Batch struct {
	Seq   uint64
	AsOf  int64
	Delta map[string]uint64
}
type Store interface {
	Initialize(context.Context, Identity) error
	Apply(context.Context, Identity, Batch) error
	Read(context.Context, Identity, string, int) (Snapshot, error)
	Expire(context.Context, Identity, time.Time) error
}

var ErrUnavailable = errors.New("rank unavailable")

// Service owns bounded active and finishing writers. Only the room starts boards.
type Service struct {
	retiring chan struct{}
	mu       sync.Mutex
	active   map[uint64]Identity
	revision uint64
	heat     HeatStore
	run      string
	windows  map[int64]*HeatWindow
	ctx      context.Context
	cancel   context.CancelFunc
	workers  sync.WaitGroup
	slots    chan struct{}
	store    Store
	log      *slog.Logger
}

func New(store Store, heat HeatStore, log *slog.Logger) *Service {
	ctx, cancel := context.WithCancel(context.Background())
	return &Service{
		windows: make(map[int64]*HeatWindow), retiring: make(chan struct{}, 8),
		active: make(map[uint64]Identity), run: rand.Text(), heat: heat,
		ctx: ctx, cancel: cancel, slots: make(chan struct{}, 8), store: store, log: log,
	}
}

func (s *Service) Close() {
	if s != nil {
		stop := time.AfterFunc(time.Second, s.cancel)
		s.workers.Wait()
		stop.Stop()
		s.cancel()
	}
}

type point struct {
	user  string
	value uint64
	at    time.Time
}
type Board struct {
	heat                    *heatWriter
	ID                      Identity
	service                 *Service
	points                  chan point
	expected, dropped, lost atomic.Uint64
	ended                   time.Time // published by closing points
	initialized             atomic.Bool
	confirmed               uint64 // writer only
}

func (s *Service) Start(room uint64, live string) *Board {
	b := &Board{ID: Identity{Room: room, Live: live, Instance: rand.Text(), Owner: rand.Text(), Started: time.Now().UnixMilli()}}
	if s == nil {
		return b
	}
	b.service = s
	s.mu.Lock()
	s.active[room] = b.ID
	s.revision++
	s.mu.Unlock()
	if s.store == nil {
		return b
	}
	select {
	case s.slots <- struct{}{}:
		b.points = make(chan point, 128)
		s.workers.Go(func() { defer func() { <-s.slots }(); b.run(s.ctx) })
	default:
		// Never delay the room on a backlog of old broadcasts.
	}
	return b
}

func (b *Board) Expected() uint64 { return b.expected.Load() }

// The admission lock serializes Add and End. Neither calls the store.
func (b *Board) Add(user string, value uint64, now time.Time) {
	b.expected.Add(value)
	b.addHeat(value, now)
	select {
	case b.points <- point{user, value, now}:
	default:
		b.dropped.Add(value)
		b.lost.Add(1)
	}
}

func (b *Board) End(now time.Time) {
	if s := b.service; s != nil {
		s.mu.Lock()
		if s.active[b.ID.Room] == b.ID {
			delete(s.active, b.ID.Room)
			s.revision++
		}
		s.mu.Unlock()
	}
	b.heat.finish()
	b.ended = now
	if b.points != nil {
		close(b.points)
	}
}

func (b *Board) ensure(ctx context.Context) error {
	if b.points == nil {
		return ErrUnavailable
	}
	if b.initialized.Load() {
		return nil
	}
	if err := b.service.store.Initialize(ctx, b.ID); err != nil {
		return err
	}
	b.initialized.Store(true)
	return nil
}

func (b *Board) Read(ctx context.Context, user string, k int) (Snapshot, error) {
	if err := b.ensure(ctx); err != nil {
		return Snapshot{}, err
	}
	return b.service.store.Read(ctx, b.ID, user, k)
}

const window = 200 * time.Millisecond

// Retry exactly the same frozen batch. Never merge it with later submissions.
func retry(parent context.Context, fn func(context.Context) error) bool {
	limit, end := context.WithTimeout(parent, 2*time.Second)
	defer end()
	for n := 0; n < 5 && limit.Err() == nil; n++ {
		if n > 0 {
			select {
			case <-limit.Done():
				return false
			case <-time.After((100 * time.Millisecond) << (n - 1)):
			}
		}
		ctx, cancel := context.WithTimeout(limit, operationWait)
		err := fn(ctx)
		cancel()
		if err == nil {
			return true
		}
	}
	return false
}

func (b *Board) write(ctx context.Context, batch Batch, first time.Time) {
	ok := retry(ctx, func(call context.Context) error {
		if err := b.ensure(call); err != nil {
			return err
		}
		return b.service.store.Apply(call, b.ID, batch)
	})
	var points uint64
	for _, n := range batch.Delta {
		points += n
	}
	if ok {
		b.confirmed += points
	}
	b.service.log.Info("rank_batch", "room_id", b.ID.Room, "live_id", b.ID.Live, "instance", b.ID.Instance,
		"batch_id", batch.Seq, "points", points, "confirmed", ok, "elapsed_ms", time.Since(first).Milliseconds(), "dropped_points", b.dropped.Load())
}

func (b *Board) finish(ctx context.Context) {
	sealed := retry(ctx, func(call context.Context) error {
		if err := b.ensure(call); err != nil {
			return err
		}
		return b.service.store.Expire(call, b.ID, b.ended.Add(retention))
	})
	b.report(ctx, sealed)
}

func (b *Board) report(ctx context.Context, sealed bool) {
	var actual, short any = "unknown", "unknown"
	if ctx.Err() == nil && b.initialized.Load() {
		read, cancel := context.WithTimeout(ctx, operationWait)
		if a, e := b.service.store.Read(read, b.ID, "", 1); e == nil {
			actual = a.Total
			short = int64(b.Expected()) - int64(a.Total)
		}
		cancel()
	}
	// Admission has stopped. This also covers batches still queued at shutdown.
	expected, dropped := b.Expected(), b.dropped.Load()
	b.service.log.Info("rank_summary", "room_id", b.ID.Room, "live_id", b.ID.Live, "instance", b.ID.Instance,
		"expected", expected, "actual", actual, "shortfall", short,
		"dropped_events", b.lost.Load(), "dropped_points", dropped,
		"unconfirmed_points", expected-dropped-b.confirmed, "sealed", sealed, "confirmed_points", b.confirmed)
}

func (b *Board) run(ctx context.Context) {
	refresh := time.NewTicker(renewal)
	defer refresh.Stop()
	timer := time.NewTimer(window)
	timer.Stop()
	defer timer.Stop()
	var batch Batch
	var first time.Time
	count := 0
	flush := func() {
		if count == 0 {
			return
		}
		timer.Stop()
		batch.Seq++
		b.write(ctx, batch, first)
		batch.Delta = nil
		count = 0
	}
	for {
		select {
		case <-ctx.Done():
			b.report(ctx, false)
			return
		case <-refresh.C:
			if b.initialized.Load() && !retry(ctx, func(call context.Context) error { return b.service.store.Expire(call, b.ID, time.Time{}) }) {
				b.service.log.Warn("rank_renewal_failed", "room_id", b.ID.Room, "live_id", b.ID.Live)
			}
		case <-timer.C:
			if len(b.points) == 0 {
				flush()
			}
		case p, ok := <-b.points:
			if !ok {
				flush()
				b.finish(ctx)
				return
			}
			if count > 0 && p.at.Sub(first) >= window {
				flush()
			}
			if count == 0 {
				first = p.at
				batch.Delta = make(map[string]uint64)
			}
			batch.Delta[p.user] += p.value
			batch.AsOf = p.at.UnixMilli()
			count++
			if count == 32 {
				flush()
			} else {
				timer.Reset(time.Until(first.Add(window)))
			}
		}
	}
}
