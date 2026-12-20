package interaction

import (
	"sync"
	"time"

	pb "github.com/Hex4C59/live-mesh/generated/go/client/v1"
)

// Each stream owns its deadline and sequence, even when both start at batch 1.
func (h *Hub) Run() {
	defer close(h.done)
	var workers sync.WaitGroup
	workers.Go(func() { h.aggregate(h.events, h.history, 50*time.Millisecond, 4, 768) })
	workers.Go(func() { h.aggregate(h.likes, h.likeHistory, 100*time.Millisecond, 10, 256) })
	workers.Wait()
}

func (h *Hub) aggregate(input <-chan event, history map[string][]record, batchWait time.Duration, maxCount, maxBytes int) {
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
		broadcast(live, seq, pending)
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
				empty := len(input) == 0
				h.mu.Unlock()
				if empty {
					flush()
				}
			}
		case e := <-input:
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
		if len(input) > 0 {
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

func broadcast(live string, seq uint64, events []event) {
	// A subscription, unlike a user ID, never spans leave/rejoin.
	type recipient struct {
		endpoint *Endpoint
		invalid  chan struct{}
	}
	batches := make(map[recipient]*pb.InteractionBatch)
	for _, e := range events {
		for _, m := range e.audience {
			if m.Deliver == nil {
				continue
			}
			// Admission can race the LIVE announcement. Do not enqueue a batch
			// before the corresponding control message. No socket or lock is held.
			if m.Ready != nil {
				select {
				case <-m.Ready:
				case <-m.invalid:
				}
			}
			key := recipient{m.Endpoint, m.invalid}
			b := batches[key]
			if b == nil {
				b = &pb.InteractionBatch{LiveId: live, JoinedRevision: m.Joined, BatchId: seq}
				batches[key] = b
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
	for key, b := range batches {
		select {
		case <-key.invalid:
			if b.Likes != nil {
				key.endpoint.LikesExpired.Add(1)
			} else {
				key.endpoint.Expired.Add(1)
			}
		default:
			key.endpoint.Deliver(b, key.invalid)
		}
	}
}

// The actor stops admission before shutting the worker down.
func (h *Hub) Close() {
	h.Update("", nil)
	h.ranks.Close()
	close(h.stop)
	<-h.done
	for len(h.likes) > 0 {
		<-h.likes
	}
	for len(h.events) > 0 {
		<-h.events
	}
}
