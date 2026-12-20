package interaction

import (
	"time"

	pb "github.com/Hex4C59/live-mesh/generated/go/client/v1"
)

const (
	batchWait = 50 * time.Millisecond
	maxCount  = 4
	maxBytes  = 768
)

// Run is the sole sequencer. Network writes are owned by each recipient.
func (h *Hub) Run() {
	defer close(h.done)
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
				flush()
			}
		case e := <-h.events:
			if live != e.live {
				flush()
				live, seq = e.live, 0
			}
			if len(pending) > 0 && (e.at.Sub(pending[0].at) >= batchWait || size+len(e.message.Text) > maxBytes) {
				flush()
			}
			pending = append(pending, e)
			size += len(e.message.Text)
			if len(pending) == maxCount || size == maxBytes {
				flush()
			}
		}
		if len(pending) > 0 {
			timer.Reset(time.Until(pending[0].at.Add(batchWait)))
		} else if next := h.expiry(); !next.IsZero() {
			timer.Reset(time.Until(next))
		} else {
			timer.Stop()
		}
	}
}

// Expire retained text even when the room goes quiet.
func (h *Hub) expiry() time.Time {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.prune(time.Now())
	var next time.Time
	for _, records := range h.history {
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
			b.Chats = append(b.Chats, e.message)
		}
	}
	for key, b := range batches {
		select {
		case <-key.invalid:
			key.endpoint.Expired.Add(1)
		default:
			key.endpoint.Deliver(b, key.invalid)
		}
	}
}

// The actor stops admission before shutting the worker down.
func (h *Hub) Close() {
	h.Update("", nil)
	close(h.stop)
	<-h.done
	for len(h.events) > 0 {
		<-h.events
	}
}
