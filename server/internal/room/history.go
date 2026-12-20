package room

import (
	"time"

	pb "github.com/Hex4C59/live-mesh/generated/go/client/v1"
)

const historyLimit = 128

type retained struct {
	until time.Time
	event *pb.ControlEvent
}

type history struct {
	seq   uint64
	ring  [historyLimit]retained
	count uint64
}

func (h *history) nextExpiry() time.Time {
	if h.count == 0 {
		return time.Time{}
	}
	return h.ring[(h.seq-h.count)%historyLimit].until
}

func (h *history) expire(now time.Time) {
	for h.count != 0 && !now.Before(h.nextExpiry()) {
		h.ring[(h.seq-h.count)%historyLimit] = retained{}
		h.count--
	}
}

// The actor publishes immutable values. The typed oneof intentionally cannot
// retain a private envelope, request ID, media reference or credential.
func (h *history) record(now time.Time, e *pb.ControlEvent) uint64 {
	h.expire(now)
	e.EventSeq = h.seq + 1
	h.ring[h.seq%historyLimit] = retained{now.Add(30 * time.Second), e}
	h.seq++
	h.count = min(historyLimit, h.count+1)
	return h.seq
}

func (h *history) recovery(now time.Time, c *pb.ResumeCursor, live *pb.LiveSnapshot) *pb.Recovery {
	h.expire(now)
	result := &pb.Recovery{Mode: pb.Recovery_SNAPSHOT}
	if c == nil || live.GetPhase() != pb.LivePhase_LIVE || c.LiveId != live.LiveId || c.EventSeq >= h.seq || c.EventSeq < h.seq-h.count {
		return result
	}
	batch := &pb.EventBatch{}
	for i := c.EventSeq; i < h.seq; i++ {
		e := h.ring[i%historyLimit].event
		if e == nil || e.EventSeq != i+1 || e.GetLive() != nil && e.GetLive().LiveId != c.LiveId {
			return result
		}
		batch.Events = append(batch.Events, e)
	}
	return &pb.Recovery{Mode: pb.Recovery_REPLAY, Batch: batch}
}
