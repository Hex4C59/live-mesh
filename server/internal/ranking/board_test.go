package ranking

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

type recorder struct {
	batches chan Batch
	gate    chan struct{}
}

func (r *recorder) Initialize(context.Context, Identity) error { return nil }

func (r *recorder) Apply(ctx context.Context, id Identity, b Batch) error {
	if r.gate != nil {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-r.gate:
		}
	}
	r.batches <- b
	return nil
}

func (r *recorder) Read(context.Context, Identity, string, int) (Snapshot, error) {
	return Snapshot{}, nil
}

func (r *recorder) Expire(context.Context, Identity, time.Time) error { return nil }

func TestRankBatchAC04AC11AC19AC21(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &recorder{batches: make(chan Batch, 20)}
		s := New(r, nil, slog.New(slog.DiscardHandler))
		defer s.Close()
		b := s.Start(1001, "L1")
		b.Add("B", 3, time.Now())
		time.Sleep(199 * time.Millisecond)
		b.Add("C", 1, time.Now())
		synctest.Wait()
		if len(r.batches) > 0 {
			t.Fatal("early")
		}
		time.Sleep(time.Millisecond)
		synctest.Wait()
		if len(r.batches) != 1 {
			t.Fatal("missing batch")
		}
		first := <-r.batches
		if first.Seq != 1 || first.Delta["B"] != 3 || first.Delta["C"] != 1 {
			t.Fatal(first)
		}
		for range 32 {
			b.Add("B", 1, time.Now())
		}
		synctest.Wait()
		if len(r.batches) != 1 || (<-r.batches).Delta["B"] != 32 {
			t.Fatal("size")
		}
		b.Add("C", 1, time.Now())
		b.End(time.Now())
		synctest.Wait()
		if len(r.batches) != 1 || (<-r.batches).Seq != 3 {
			t.Fatal("tail")
		}
	})
}

func TestRankShutdownSummaryAC21AC22(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var log bytes.Buffer
		r := &recorder{batches: make(chan Batch, 1), gate: make(chan struct{})}
		s := New(r, nil, slog.New(slog.NewTextHandler(&log, nil)))
		b := s.Start(1001, "L1")
		for range 64 {
			b.Add("B", 1, time.Now())
		}
		b.End(time.Now())
		synctest.Wait()
		s.Close()
		if !strings.Contains(log.String(), "unconfirmed_points=64") || !strings.Contains(log.String(), "actual=unknown shortfall=unknown") {
			t.Fatal("missing in-flight shutdown diagnostics", log.String())
		}
	})
}

func TestRankFullAC21(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &recorder{batches: make(chan Batch, 20), gate: make(chan struct{})}
		s := New(r, nil, slog.New(slog.DiscardHandler))
		defer s.Close()
		b := s.Start(1001, "L1")
		for range 32 {
			b.Add("B", 1, time.Now())
		}
		synctest.Wait()
		for range 129 {
			b.Add("B", 3, time.Now())
		}
		if b.dropped.Load() != 3 || b.Expected() != 419 {
			t.Fatal("capacity")
		}
		close(r.gate)
		synctest.Wait()
		b.End(time.Now())
		synctest.Wait()
		if len(r.batches) != 5 {
			t.Fatal("unexpected deferred score")
		}
	})
}

type outage struct {
	calls  []time.Time
	expiry []time.Time
	fail   int
	total  uint64
}

func (*outage) Initialize(context.Context, Identity) error { return nil }

func (r *outage) Expire(_ context.Context, _ Identity, at time.Time) error {
	r.expiry = append(r.expiry, at)
	return nil
}

func (r *outage) Apply(_ context.Context, _ Identity, b Batch) error {
	r.calls = append(r.calls, time.Now())
	if len(r.calls) <= r.fail {
		return ErrUnavailable
	}
	for _, n := range b.Delta {
		r.total += n
	}
	return nil
}

func (r *outage) Read(context.Context, Identity, string, int) (Snapshot, error) {
	return Snapshot{Total: r.total}, nil
}

func TestRankRecoveryAC13AC19AC21AC22(t *testing.T) {
	for _, fail := range []int{2, 5} {
		synctest.Test(t, func(t *testing.T) {
			var buf bytes.Buffer
			r := &outage{fail: fail}
			s := New(r, nil, slog.New(slog.NewTextHandler(&buf, nil)))
			defer s.Close()
			b := s.Start(1001, "L1")
			b.Add("B", 3, time.Now())
			time.Sleep(2300 * time.Millisecond)
			synctest.Wait()
			if len(r.calls) != min(5, fail+1) {
				t.Fatal("attempts", len(r.calls))
			}
			for j := 1; j < len(r.calls); j++ {
				if r.calls[j].Sub(r.calls[j-1]) != 100*time.Millisecond<<(j-1) {
					t.Fatal("backoff")
				}
			}
			b.Add("C", 1, time.Now())
			time.Sleep(time.Second)
			synctest.Wait()
			if fail == 5 && r.total != 1 || fail == 2 && r.total != 4 {
				t.Fatal(r.total)
			}
			time.Sleep(25 * time.Hour)
			synctest.Wait()
			if len(r.expiry) < 25 || !r.expiry[0].IsZero() {
				t.Fatal("renewal")
			}
			at := time.Now()
			b.End(at)
			synctest.Wait()
			if !r.expiry[len(r.expiry)-1].Equal(at.Add(24 * time.Hour)) {
				t.Fatal("seal")
			}
			if fail == 5 && (!strings.Contains(buf.String(), "shortfall=3") || !strings.Contains(buf.String(), "unconfirmed_points=3")) {
				t.Fatal(buf.String())
			}
		})
	}
}

func TestRankBlockedShutdownAC21AC22(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &recorder{batches: make(chan Batch, 1), gate: make(chan struct{})}
		s := New(r, nil, slog.New(slog.DiscardHandler))
		b := s.Start(1001, "L1")
		b.Add("B", 3, time.Now())
		b.End(time.Now())
		synctest.Wait()
		next := s.Start(1001, "L2")
		next.End(time.Now())
		synctest.Wait()
		if len(s.slots) != 1 {
			t.Fatal("new broadcast stuck behind old")
		}
		start := time.Now()
		s.Close()
		if time.Since(start) >= 5*time.Second || len(s.slots) != 0 {
			t.Fatal("unfinished")
		}
	})
}
