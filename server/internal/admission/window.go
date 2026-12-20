// Package admission tracks short bursts. The caller serializes checks and
// records so that several budgets can be charged together or not at all.
package admission

import "time"

type Window struct{ recent []time.Time }

// Delay expires attempts at the exact one-second boundary.
func (w *Window) Delay(now time.Time, limit int) time.Duration {
	n := 0
	for n < len(w.recent) && now.Sub(w.recent[n]) >= time.Second {
		n++
	}
	if n > 0 {
		w.recent = w.recent[:copy(w.recent, w.recent[n:])]
	}
	if len(w.recent) < limit {
		return 0
	}
	return w.recent[0].Add(time.Second).Sub(now)
}

func (w *Window) Record(now time.Time) { w.recent = append(w.recent, now) }
