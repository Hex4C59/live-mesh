package interaction

import (
	"time"

	pb "github.com/Hex4C59/live-mesh/generated/go/client/v1"
)

const (
	normal uint32 = iota
	coolRank
	pauseLikes
	pauseChat
)

type BoardKind uint8

const (
	Personal BoardKind = iota
	Heat
)

type reader struct {
	user  string
	board BoardKind
}

type pressure struct {
	reads           map[reader]time.Time
	level           uint32
	revision        uint64
	rising, falling time.Time
}

type water int

const (
	low water = iota
	medium
	high
)

func (q *ingress) water(now time.Time) water {
	age := q.age(now)
	if len(q.items) >= 16 || age >= 200*time.Millisecond {
		return high
	}
	if len(q.items) <= 8 && age <= 100*time.Millisecond {
		return low
	}
	return medium
}

func held(start *time.Time, ok bool, now time.Time, delay time.Duration) bool {
	if !ok {
		*start = time.Time{}
		return false
	}
	if start.IsZero() {
		*start = now
	}
	return now.Sub(*start) >= delay
}

func (p *pressure) sample(now time.Time, chat, likes water) bool {
	up := chat == high || (likes == high && p.level < pauseLikes)
	down := chat == low && (likes == low || p.level == pauseChat)
	switch {
	case held(&p.rising, up && p.level < pauseChat, now, 300*time.Millisecond):
		p.level++
	case held(&p.falling, down && p.level > normal, now, time.Second):
		p.level--
	default:
		return false
	}
	// This sample can start, but cannot complete, the next interval.
	p.rising, p.falling = time.Time{}, time.Time{}
	if up && (chat == high || p.level < pauseLikes) {
		p.rising = now
	}
	if down && chat == low && likes == low {
		p.falling = now
	}
	if p.level == normal {
		p.reads = nil
	}
	p.revision++
	return true
}

// ReadDelay is called only after authentication, eligibility, K and pending
// request checks. An obsolete personal read must not charge a new broadcast.
func (h *Hub) ReadDelay(user string, kind BoardKind, invalid <-chan struct{}) time.Duration {
	h.mu.Lock()
	defer h.mu.Unlock()
	select {
	case <-invalid:
		return 0
	default:
	}
	p := &h.pressure
	if p.level == normal {
		return 0
	}
	if p.reads == nil {
		p.reads = make(map[reader]time.Time)
	}
	key := reader{user, kind}
	now := time.Now()
	if prev, ok := p.reads[key]; ok && now.Sub(prev) < time.Second {
		return time.Second - now.Sub(prev)
	}
	p.reads[key] = now
	return 0
}

// Start a sampler on live changes only. While offline no periodic work runs.
func (h *Hub) monitor() {
	var tick <-chan time.Time
	h.mu.Lock()
	h.sampler = time.NewTicker(50 * time.Millisecond)
	h.sampler.Stop()
	h.mu.Unlock()
	defer h.sampler.Stop()
	for {
		select {
		case <-h.stop:
			return
		case <-h.liveChanged:
			h.mu.Lock()
			if h.live != "" {
				h.sampler.Reset(50 * time.Millisecond)
				tick = h.sampler.C
			} else {
				h.sampler.Stop()
				tick = nil
			}
			h.mu.Unlock()
		case <-h.joined:
			h.publish(false)
		case <-tick:
			h.mu.Lock()
			now := time.Now()
			changed := h.live != "" && h.pressure.sample(now, h.events.water(now), h.likes.water(now))
			if changed {
				h.transitions[h.pressure.level]++
			}
			h.mu.Unlock()
			if changed {
				h.publish(true)
			}
		}
	}
}

// Snapshot only immutable subscription state. Join/Live controls must enter
// the outbox before the status that refers to them.
func (h *Hub) publish(transition bool) {
	h.mu.Lock()
	members, live, level, rev := h.members, h.live, h.pressure.level, h.pressure.revision
	h.mu.Unlock()
	if live == "" || rev == 0 || (!transition && level == normal) {
		return
	}
	for _, m := range members {
		if m.NotifyPressure == nil {
			continue
		}
		if m.Ready != nil {
			select {
			case <-m.Ready:
			case <-m.invalid:
				continue
			case <-h.stop:
				return
			}
		}
		m.NotifyPressure(&pb.DegradationChanged{LiveId: live, JoinedRevision: m.Joined, Revision: rev, Level: new(level)}, m.invalid)
	}
}
