package ranking

import (
	"context"
	"sync/atomic"
	"time"
)

type HeatEntry struct {
	Room  uint64
	Live  string
	Score uint64
}
type HeatSnapshot struct {
	Start, AsOf int64
	Top         []HeatEntry
}

type HeatStore interface {
	WriteHeat(context.Context, *HeatWindow, Identity, uint64, uint64) error
	ReadHeat(context.Context, *HeatWindow, []Identity, int) ([]HeatEntry, error)
}

type HeatWindow struct {
	Run          string
	Start, until int64
	initialized  atomic.Bool
}

func newHeatWindow(run string, start int64) *HeatWindow {
	return &HeatWindow{Run: run, Start: start, until: start + minuteMS + 120000}
}

const minuteMS = int64(60000)

func minute(t time.Time) int64 { return t.Truncate(time.Minute).UnixMilli() }

// Per-instance, per-minute input. A heat submission never carries a user ID.
type heatWriter struct {
	start         int64
	expected      atomic.Uint64
	dropped, lost atomic.Uint64
	service       *Service
	frame         *HeatWindow
	id            Identity
	input         chan heatPoint
	cancel        context.CancelFunc
	retired       bool
}

// HeatExpected is read on the admission path under the same lock as Add.
func (b *Board) HeatExpected(at time.Time) uint64 {
	if b.heat == nil || b.heat.start != minute(at) {
		return 0
	}
	return b.heat.expected.Load()
}

func (b *Board) addHeat(value uint64, at time.Time) {
	start := minute(at)
	if b.heat == nil || b.heat.start != start {
		b.heat.finish()
		b.heat = &heatWriter{start: start, id: b.ID}
		if s := b.service; s != nil && s.heat != nil {
			s.mu.Lock()
			w := b.heat
			w.service, w.frame = s, s.frame(start)
			s.mu.Unlock()
			w.input = make(chan heatPoint, 128)
			ctx, cancel := context.WithCancel(s.ctx)
			w.cancel = cancel
			s.workers.Go(func() { w.run(ctx) })
		}
	}
	w := b.heat
	w.expected.Add(value)
	if w.input != nil {
		select {
		case w.input <- heatPoint{value, at}:
		default:
			w.lost.Add(1)
			w.dropped.Add(value)
		}
	}
}

// Caller holds s.mu. A minute is shared by all live bindings in this run.
func (s *Service) frame(start int64) *HeatWindow {
	if w := s.windows[start]; w != nil {
		return w
	}
	for key, w := range s.windows {
		if w.until <= start {
			delete(s.windows, key)
		}
	}
	w := newHeatWindow(s.run, start)
	s.windows[start] = w
	return w
}

// No storage call holds the roster lock. Re-read if a live transition or a
// minute boundary invalidated the candidate set during the request.
func (s *Service) Hot(ctx context.Context, k int) (HeatSnapshot, error) {
	if s == nil || s.heat == nil || k < 1 || k > 50 {
		return HeatSnapshot{}, ErrUnavailable
	}
	for ctx.Err() == nil {
		s.mu.Lock()
		win, rev := s.frame(minute(time.Now())), s.revision
		ids := make([]Identity, 0, len(s.active))
		for _, id := range s.active {
			ids = append(ids, id)
		}
		s.mu.Unlock()
		rows, err := s.heat.ReadHeat(ctx, win, ids, k)
		s.mu.Lock()
		now := time.Now()
		same := rev == s.revision && minute(now) == win.Start
		s.mu.Unlock()
		if !same {
			continue
		}
		if err != nil || ctx.Err() != nil {
			break
		}
		return HeatSnapshot{Start: win.Start, AsOf: now.UnixMilli(), Top: rows}, nil
	}
	return HeatSnapshot{}, ErrUnavailable
}
