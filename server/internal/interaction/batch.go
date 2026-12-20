package interaction

import (
	"cmp"
	"slices"
	"sync"
	"time"

	pb "github.com/Hex4C59/live-mesh/generated/go/client/v1"
)

// Each stream owns its deadline and sequence, even when both start at batch 1.
func (h *Hub) Run() {
	defer close(h.done)
	var workers sync.WaitGroup
	workers.Go(h.monitor)
	workers.Go(func() { h.aggregate(h.events, h.history, 50*time.Millisecond, 4, 768) })
	workers.Go(func() { h.aggregate(h.likes, h.likeHistory, 100*time.Millisecond, 10, 256) })
	workers.Wait()
}

func (h *Hub) aggregate(input *ingress, history map[string][]record, batchWait time.Duration, maxCount, maxBytes int) {
	timer := time.NewTimer(batchWait)
	timer.Stop()
	defer timer.Stop()
	var live string
	var seq uint64
	var pending []event
	size := 0
	flush := func() {
		if len(pending) == 0 {
			return
		}
		seq++
		counts := &h.chatBatches
		if pending[0].message == nil {
			counts = &h.likeBatches
		}
		counts.batches++
		counts.merged += uint64(len(pending) - 1)
		remaining := prepareBroadcast(live, seq, pending)
		for len(remaining) > 0 {
			remaining = remaining.round(h.stop)
			if len(remaining) > 0 {
				// Yield this stream between quanta. No next batch can overtake it.
				timer.Reset(0)
				select {
				case <-h.stop:
					return
				case <-timer.C:
				}
			}
		}
		clear(pending)
		pending = pending[:0]
		size = 0
	}
	for {
		select {
		case <-h.stop:
			return
		case now := <-timer.C:
			if len(pending) > 0 && !now.Before(pending[0].at.Add(batchWait)) {
				// Admission timestamps, not the scheduling order of two ready
				// channels, partition the stream. Finish any earlier admission
				// and let queued events delimit the batch before flushing.
				h.mu.Lock()
				empty := len(input.items) == 0
				h.mu.Unlock()
				if empty {
					flush()
				}
			}
		case <-input.wake:
			h.mu.Lock()
			e, ok := input.pop(time.Now())
			h.mu.Unlock()
			if !ok {
				continue
			}
			if live != e.live {
				flush()
				live, seq = e.live, 0
			}
			if len(pending) > 0 && (e.at.Sub(pending[0].at) >= batchWait || size+e.size > maxBytes) {
				flush()
			}
			pending = append(pending, e)
			size += e.size
			if len(pending) == maxCount || size == maxBytes {
				flush()
			}
		}
		h.mu.Lock()
		queued := len(input.items) > 0
		h.mu.Unlock()
		if queued {
			timer.Stop()
		} else if len(pending) > 0 {
			timer.Reset(time.Until(pending[0].at.Add(batchWait)))
		} else if next := h.expiry(history); !next.IsZero() {
			timer.Reset(time.Until(next))
		} else {
			timer.Stop()
		}
	}
}

// Expire retained text even when the room goes quiet.
func (h *Hub) expiry(history map[string][]record) time.Time {
	h.mu.Lock()
	defer h.mu.Unlock()
	prune(history, time.Now())
	var next time.Time
	for _, records := range history {
		at := records[0].at.Add(retention)
		if next.IsZero() || at.Before(next) {
			next = at
		}
	}
	return next
}

type recipient struct {
	user   string
	member Member
	batch  *pb.InteractionBatch
}

type fanout []recipient

func prepareBroadcast(live string, seq uint64, events []event) fanout {
	// Subscription identity changes on leave and on every live boundary.
	bySubscription := make(map[chan struct{}]*pb.InteractionBatch)
	var deliveries fanout
	for _, e := range events {
		for user, m := range e.audience {
			if m.Deliver == nil {
				continue
			}
			b := bySubscription[m.invalid]
			if b == nil {
				b = &pb.InteractionBatch{LiveId: live, JoinedRevision: m.Joined, BatchId: seq}
				bySubscription[m.invalid] = b
				deliveries = append(deliveries, recipient{user, m, b})
			}
			if e.message != nil {
				b.Chats = append(b.Chats, e.message)
			} else {
				if b.Likes == nil {
					b.Likes = &pb.LikeDelta{}
				}
				b.Likes.Delta++
				b.Likes.Total = e.total
			}
		}
	}
	slices.SortFunc(deliveries, func(a, b recipient) int { return cmp.Compare(a.user, b.user) })
	return deliveries
}

func (f fanout) round(stop <-chan struct{}) fanout {
	n := min(len(f), 2)
	for _, r := range f[:n] {
		m := r.member
		if m.Ready != nil {
			select {
			case <-m.Ready:
			case <-m.invalid:
			case <-stop:
				return nil
			}
		}
		select {
		case <-stop:
			return nil
		default:
		}
		select {
		case <-m.invalid:
			if r.batch.Likes != nil {
				m.LikesExpired.Add(1)
			} else {
				m.Expired.Add(1)
			}
		default:
			m.Deliver(r.batch, m.invalid)
		}
	}
	return f[n:]
}

// The actor stops admission before shutting the worker down.
func (h *Hub) Close() {
	h.Update("", nil)
	h.ranks.Close()
	close(h.stop)
	<-h.done
}
