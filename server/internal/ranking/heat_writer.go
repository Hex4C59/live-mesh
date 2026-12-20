package ranking

import (
	"context"
	"time"
)

type heatPoint struct {
	value uint64
	at    time.Time
}

// One current writer per active binding. Closing admission never waits on a
// store. At most eight previous writers can continue retrying in the background.
func (w *heatWriter) finish() {
	if w == nil || w.input == nil {
		return
	}
	select {
	case w.service.retiring <- struct{}{}:
		w.retired = true
	default:
		w.cancel()
	}
	close(w.input)
}

func (w *heatWriter) run(ctx context.Context) {
	defer w.cancel()
	timer := time.NewTimer(window)
	defer timer.Stop()
	timer.Stop()
	cut := time.UnixMilli(w.start + minuteMS)
	var first time.Time
	var seq, delta, confirmed uint64
	count := 0
	flush := func() {
		if count == 0 {
			return
		}
		timer.Stop()
		seq++
		ok := retry(ctx, func(call context.Context) error {
			return w.service.heat.WriteHeat(call, w.frame, w.id, seq, delta)
		})
		if ok {
			confirmed += delta
		}
		w.service.log.Info("heat_batch", "room_id", w.id.Room, "live_id", w.id.Live, "instance", w.id.Instance,
			"start_ms", w.start, "batch_id", seq, "points", delta, "confirmed", ok, "elapsed_ms", time.Since(first).Milliseconds())
		count, delta = 0, 0
	}
	running := true
	for running {
		select {
		case <-timer.C:
			if len(w.input) == 0 {
				flush()
			}
			continue
		case p, ok := <-w.input:
			if !ok {
				running = false
				continue
			}
			if ctx.Err() != nil {
				continue
			}
			if count > 0 && p.at.Sub(first) >= window {
				flush()
			}
			if count == 0 {
				first = p.at
			}
			delta += p.value
			count++
			if count == 32 {
				flush()
			} else {
				timer.Reset(min(time.Until(first.Add(window)), time.Until(cut)))
			}
		}
	}
	flush()
	if w.retired {
		defer func() { <-w.service.retiring }()
	}
	w.report(ctx, confirmed)
}

func (w *heatWriter) report(ctx context.Context, confirmed uint64) {
	expected, dropped := w.expected.Load(), w.dropped.Load()
	var actual, short any = "unknown", "unknown"
	if ctx.Err() == nil {
		call, cancel := context.WithTimeout(ctx, operationWait)
		rows, err := w.service.heat.ReadHeat(call, w.frame, []Identity{w.id}, 1)
		cancel()
		if err == nil {
			var score uint64
			if len(rows) > 0 {
				score = rows[0].Score
			}
			actual, short = score, int64(expected)-int64(score)
			if score > expected {
				w.service.log.Warn("heat_overcount", "room_id", w.id.Room, "live_id", w.id.Live, "start_ms", w.start)
			}
		}
	}
	w.service.log.Info("heat_summary", "room_id", w.id.Room, "live_id", w.id.Live, "instance", w.id.Instance, "start_ms", w.start,
		"expected", expected, "actual", actual, "shortfall", short, "confirmed_points", confirmed, "dropped_events", w.lost.Load(),
		"dropped_points", dropped, "unconfirmed_points", expected-dropped-confirmed)
}
