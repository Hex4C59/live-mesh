package ranking

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

type heatReadStub struct {
	HeatStore
	seen   chan []Identity
	resume chan struct{}
}

func (s *heatReadStub) ReadHeat(ctx context.Context, w *HeatWindow, ids []Identity, k int) ([]HeatEntry, error) {
	s.seen <- ids
	select {
	case <-s.resume:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if len(ids) == 0 {
		return nil, nil
	}
	return []HeatEntry{{ids[0].Room, ids[0].Live, 1}}, nil
}

func TestHeatOverlappingWindowsAC03AC05(t *testing.T) {
	s := New(nil, nil, slog.New(slog.DiscardHandler))
	defer s.Close()
	start := minute(time.Now())
	current := s.frame(start)
	current.initialized.Store(true)
	s.frame(start - minuteMS)
	if got := s.frame(start); got != current || !got.initialized.Load() {
		t.Fatal("late admission lost window initialization")
	}
}

func TestHeatChangeAC07AC08AC13(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &heatReadStub{seen: make(chan []Identity, 4), resume: make(chan struct{})}
		s := New(nil, r, slog.New(slog.DiscardHandler))
		defer s.Close()
		b := s.Start(1001, "L1")
		out := make(chan HeatSnapshot, 1)
		go func() {
			snap, err := s.Hot(t.Context(), 10)
			if err != nil {
				t.Error(err)
			}
			out <- snap
		}()
		if got := <-r.seen; len(got) != 1 || got[0] != b.ID {
			t.Fatal("wrong candidate")
		}
		b.End(time.Now())
		next := s.Start(1001, "L2")
		r.resume <- struct{}{}
		if got := <-r.seen; len(got) != 1 || got[0] != next.ID {
			t.Fatal("stale candidate")
		}
		time.Sleep(time.Minute)
		r.resume <- struct{}{}
		<-r.seen
		r.resume <- struct{}{}
		v := <-out
		if v.Start != minute(time.Now()) || len(v.Top) != 1 || v.Top[0].Live != "L2" {
			t.Fatal(v)
		}
		next.End(time.Now())
		close(r.resume)
		v, e := s.Hot(t.Context(), 10)
		if e != nil || len(v.Top) != 0 {
			t.Fatal("late score restored qualification")
		}
	})
}

type heatCapture struct {
	writes chan uint64
	hold   chan struct{}
	fail   bool
	calls  atomic.Int32
}

func (s *heatCapture) WriteHeat(ctx context.Context, w *HeatWindow, id Identity, seq, delta uint64) error {
	s.calls.Add(1)
	if s.hold != nil && id.Live == "L1" {
		select {
		case <-s.hold:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if s.fail {
		return ErrUnavailable
	}
	s.writes <- delta
	return nil
}
func (s *heatCapture) ReadHeat(context.Context, *HeatWindow, []Identity, int) ([]HeatEntry, error) {
	return nil, ErrUnavailable
}
func TestHeatBatchAC03AC16AC18(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := &recorder{batches: make(chan Batch, 16)}
		r := &heatCapture{writes: make(chan uint64, 16)}
		s := New(p, r, slog.New(slog.DiscardHandler))
		defer s.Close()
		b := s.Start(1001, "L1")
		b.Add("B", 1, time.Now())
		time.Sleep(199 * time.Millisecond)
		synctest.Wait()
		if len(r.writes) != 0 {
			t.Fatal("early")
		}
		time.Sleep(time.Millisecond)
		synctest.Wait()
		if len(r.writes) != 1 || <-r.writes != 1 {
			t.Fatal("missing 200ms heat batch")
		}
		for range 32 {
			b.Add("C", 1, time.Now())
		}
		synctest.Wait()
		if len(r.writes) != 1 || <-r.writes != 32 {
			t.Fatal("count")
		}
		time.Sleep(time.Until(time.Now().Truncate(time.Minute).Add(time.Minute)) - time.Millisecond)
		b.Add("B", 3, time.Now())
		time.Sleep(time.Millisecond)
		b.Add("C", 1, time.Now())
		synctest.Wait()
		if len(r.writes) != 1 || <-r.writes != 3 {
			t.Fatal("cut")
		}
		b.End(time.Now())
		synctest.Wait()
		if len(r.writes) != 1 || <-r.writes != 1 || b.Expected() != 37 {
			t.Fatal("tail")
		}
	})
}
func TestHeatWhenPersonalFullAC16AC17(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := &recorder{batches: make(chan Batch, 16), gate: make(chan struct{})}
		r := &heatCapture{writes: make(chan uint64, 16)}
		s := New(p, r, slog.New(slog.DiscardHandler))
		b := s.Start(1001, "L1")
		for range 161 {
			b.Add("B", 1, time.Now())
			synctest.Wait()
		}
		b.End(time.Now())
		synctest.Wait()
		if len(r.writes) != 6 || b.dropped.Load() != 1 || b.heat.dropped.Load() != 0 {
			t.Error("cross-target loss")
		}
		close(p.gate)
		synctest.Wait()
		s.Close()
	})
}

func TestHeatIndependentAC16AC17(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := &recorder{batches: make(chan Batch, 64)}
		r := &heatCapture{writes: make(chan uint64, 16), hold: make(chan struct{})}
		var buf bytes.Buffer
		s := New(p, r, slog.New(slog.NewTextHandler(&buf, nil)))
		b := s.Start(1001, "L1")
		for range 32 {
			b.Add("B", 1, time.Now())
			synctest.Wait()
		}
		for range 129 {
			b.Add("B", 1, time.Now())
			synctest.Wait()
		}
		b.End(time.Now())
		n := s.Start(1001, "L2")
		n.Add("C", 3, time.Now())
		n.End(time.Now())
		synctest.Wait()
		if len(r.writes) != 1 || <-r.writes != 3 || b.dropped.Load() != 0 || len(p.batches) != 7 {
			t.Error("previous window blocked current or personal")
		}
		close(r.hold)
		synctest.Wait()
		s.Close()
		if !strings.Contains(buf.String(), "heat_summary") || !strings.Contains(buf.String(), "dropped_points=1 ") {
			t.Error("no heat overflow summary")
		}
	})
}
func TestHeatRetryAC17AC18(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var buf bytes.Buffer
		r := &heatCapture{fail: true}
		s := New(nil, r, slog.New(slog.NewTextHandler(&buf, nil)))
		b := s.Start(1001, "L1")
		b.Add("B", 3, time.Now())
		b.End(time.Now())
		start := time.Now()
		synctest.Wait()
		time.Sleep(2 * time.Second)
		synctest.Wait()
		s.Close()
		if r.calls.Load() != 5 || time.Since(start) > 2*time.Second || !strings.Contains(buf.String(), "actual=unknown shortfall=unknown") || !strings.Contains(buf.String(), "unconfirmed_points=3") {
			t.Error("retry", r.calls.Load(), buf.String())
		}
	})
}
