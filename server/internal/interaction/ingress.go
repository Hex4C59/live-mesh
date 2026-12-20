package interaction

import "time"

// All mutations and observations are serialized by Hub.mu. Wake signals
// coalesce. Only the FIFO holds events and determines their age.
type ingress struct {
	items                       []event
	wake                        chan struct{}
	bytes, peakBytes, peakCount int
	maxWait                     time.Duration
	full, limited, cleared      uint64
}

func newIngress(n int) *ingress {
	return &ingress{items: make([]event, 0, n), wake: make(chan struct{}, 1)}
}

func (q *ingress) signal() {
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

func (q *ingress) push(e event) bool {
	if len(q.items) == cap(q.items) {
		q.full++
		return false
	}
	q.items = append(q.items, e)
	q.bytes += e.size
	q.peakCount = max(q.peakCount, len(q.items))
	q.peakBytes = max(q.peakBytes, q.bytes)
	q.signal()
	return true
}

func (q *ingress) age(now time.Time) time.Duration {
	if len(q.items) == 0 {
		return 0
	}
	return max(0, now.Sub(q.items[0].at))
}

func (q *ingress) pop(now time.Time) (event, bool) {
	if len(q.items) == 0 {
		return event{}, false
	}
	e := q.items[0]
	q.maxWait = max(q.maxWait, q.age(now))
	q.bytes -= e.size
	copy(q.items, q.items[1:])
	q.items[len(q.items)-1] = event{}
	q.items = q.items[:len(q.items)-1]
	if len(q.items) > 0 {
		q.signal()
	}
	return e, true
}

func (q *ingress) reset(now time.Time) {
	q.maxWait = max(q.maxWait, q.age(now))
	q.cleared += uint64(len(q.items))
	clear(q.items)
	q.items = q.items[:0]
	q.bytes = 0
}
