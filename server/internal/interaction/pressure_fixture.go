//go:build sessiontest && cachetest

package interaction

import (
	"maps"
	"sync"
	"time"

	pb "github.com/Hex4C59/live-mesh/generated/go/client/v1"
)

// Insert a last recipient with an unfinished subscription handoff. The real
// recipients get the first batch. The next admission must wait in the FIFO.
// Call only with stable membership after the watch exchange has completed.
func (h *Hub) HoldChatFixture() func() {
	h.mu.Lock()
	next, live := maps.Clone(h.members), h.live
	h.mu.Unlock()
	gate := make(chan struct{})
	next["last"] = Member{Endpoint: &Endpoint{Deliver: func(*pb.InteractionBatch, <-chan struct{}) {}}, Joined: 4, Ready: gate}
	h.Update(live, next)
	return sync.OnceFunc(func() { close(gate) })
}

// Pause only sampling. All network deadlines and durations stay on real time.
func (h *Hub) PauseSamplingFixture(level uint32) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if level != h.pressure.level {
		return false
	}
	h.sampler.Stop()
	return true
}

func (h *Hub) PendingChatFixture() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.events.items)
}

func (h *Hub) PressureFixture() (uint32, time.Time) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.pressure.level, h.pressure.falling
}
