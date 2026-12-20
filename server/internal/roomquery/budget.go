package roomquery

import (
	"sync"
	"time"
)

// Keep the eight latest starts even if every connection failed immediately.
type budget struct {
	mu           sync.Mutex
	starts       [8]time.Time
	next, active int
}

func (b *budget) acquire(now time.Time) (int, string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.active >= 2 {
		return b.active, "concurrency"
	}
	if t := b.starts[b.next]; !t.IsZero() && now.Sub(t) < time.Second {
		return b.active, "rate"
	}
	b.starts[b.next] = now
	b.next = (b.next + 1) % len(b.starts)
	b.active++
	return b.active, ""
}

func (b *budget) release() {
	b.mu.Lock()
	b.active--
	b.mu.Unlock()
}
