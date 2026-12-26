package gateway

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	pb "github.com/Hex4C59/live-mesh/generated/go/client/v1"
	"github.com/Hex4C59/live-mesh/server/internal/observability"
	"github.com/coder/websocket"
	"google.golang.org/protobuf/proto"
)

type transportLoss struct {
	reason string
	at     time.Time
}

func (l transportLoss) Error() string { return l.reason }

type delivery struct {
	queued     time.Time
	size       int
	invalid    <-chan struct{}
	message    *pb.Envelope
	sent       chan struct{} // nil for unsolicited snapshots
	remoteHost bool          // direct message to the host via another gateway
}

type deliveryQueue struct {
	items                                         []delivery
	bytes, budget                                 int
	dropped, expired                              atomic.Uint64
	peakCount, peakBytes, full, overBytes, tooOld int
	maxWait                                       time.Duration
}

func newQueue(count, budget int) deliveryQueue {
	return deliveryQueue{items: make([]delivery, 0, count), budget: budget}
}

func (q *deliveryQueue) take() delivery {
	d := q.items[0]
	q.maxWait = max(q.maxWait, time.Since(d.queued))
	q.bytes -= d.size
	q.items = slices.Delete(q.items, 0, 1)
	return d
}

func (q *deliveryQueue) offer(d delivery) bool {
	if q.budget > 0 {
		// A departed subscription must not consume capacity after rejoin.
		for len(q.items) > 0 && ended(q.items[0].invalid) {
			q.take()
			q.expired.Add(1)
		}
		if ended(d.invalid) {
			q.expired.Add(1)
			return false
		}
		if d.size+q.bytes > q.budget {
			q.overBytes++
			q.dropped.Add(1)
			return false
		}
		if len(q.items) > 0 && d.queued.Sub(q.items[0].queued) >= 500*time.Millisecond {
			q.tooOld++
			q.dropped.Add(1)
			return false
		}
	}
	if len(q.items) == cap(q.items) {
		q.full++
		q.dropped.Add(1)
		return false
	}
	q.items = append(q.items, d)
	q.bytes += d.size
	q.peakCount = max(q.peakCount, len(q.items))
	q.peakBytes = max(q.peakBytes, q.bytes)
	return true
}

func ended(invalid <-chan struct{}) bool {
	select {
	case <-invalid:
		return true
	default:
		return false
	}
}

// The room's cancellation channel cannot cross NATS. Keep only the identity
// and cancellation signal of the current remote seat, never the grant itself.
type remoteMicDelivery struct {
	live, guest, application string
	invalid                  chan struct{}
}

type outbox struct {
	remoteMic                             *remoteMicDelivery
	progress                              *subscription
	mu                                    sync.Mutex
	control, receipt, chat, likes, notice deliveryQueue
	noticeSub                             <-chan struct{}
	noticeVersion                         uint64
	wake                                  chan struct{}
	cancel                                context.CancelCauseFunc
	done                                  chan struct{}
	turn                                  int    // writer only
	marshalBuf                            []byte // writer only: reused across proto.MarshalAppend (M4 single-variable tuning)
	log                                   *slog.Logger
	obs                                   *observability.Metrics
}

func newOutbox(cancel context.CancelCauseFunc, log *slog.Logger) *outbox {
	return &outbox{progress: &subscription{},
		notice: newQueue(1, 0), control: newQueue(16, 0), receipt: newQueue(1, 0),
		chat: newQueue(2, 4096), likes: newQueue(2, 1024), wake: make(chan struct{}, 1),
		cancel: cancel, done: make(chan struct{}), log: log,
	}
}

func (o *outbox) signal() {
	select {
	case o.wake <- struct{}{}:
	default:
	}
}

// Only bounded queue operations share this lock. Never hold it during I/O.
func (o *outbox) send(q *deliveryQueue, d delivery) bool {
	d.size = proto.Size(d.message)
	o.mu.Lock()
	if q == &o.control && !o.trackRemoteMic(&d) {
		o.mu.Unlock()
		return true // intentionally ignored, not a full queue
	}
	d.queued = time.Now()
	ok := q.offer(d)
	o.mu.Unlock()
	if ok {
		o.signal()
	}
	return ok
}

// Called under o.mu. Only a new seat announcement to the remote host can
// arm a grant; rejoin snapshots and status-only updates never do so.
func (o *outbox) trackRemoteMic(d *delivery) bool {
	m := d.message
	u := m.GetMicUpdated()
	status := u.GetStatus()
	if u.GetSubscribeAccess() != "" && d.invalid == nil {
		seat := o.remoteMic
		if seat == nil || seat.invalid != nil || seat.live != status.GetLiveId() || seat.guest != status.GetUserId() {
			return false
		}
		seat.application = status.ApplicationId
		seat.invalid = make(chan struct{})
		d.invalid = seat.invalid
	}
	change := m.GetMicChanged()
	if prev := o.remoteMic; prev != nil {
		live := m.GetLiveSnapshot()
		if change != nil || m.GetLeft() != nil ||
			(live != nil && (live.LiveId != prev.live || live.Phase == pb.LivePhase_ENDED)) ||
			(status.GetState() == pb.MicState_MIC_ENDED && status.LiveId == prev.live && status.ApplicationId == prev.application) {
			if prev.invalid != nil {
				close(prev.invalid)
			}
			o.remoteMic = nil
		}
	}
	if d.remoteHost && change.GetUserId() != "" {
		o.remoteMic = &remoteMicDelivery{live: change.LiveId, guest: change.UserId}
	}
	return true
}

func (o *outbox) enqueue(message *pb.Envelope, sent chan struct{}, invalid <-chan struct{}) {
	o.enqueueControl(delivery{invalid: invalid, message: message, sent: sent})
}

func (o *outbox) enqueueControl(d delivery) {
	if !o.send(&o.control, d) {
		o.obs.IncSlowConsumerDisconnect("control_queue_full")
		o.cancel(transportLoss{"SLOW_CONSUMER", time.Now()})
	}
}

// A single reader always waits for the previous receipt before sending again.
func (o *outbox) reply(message *pb.Envelope, sent chan struct{}) {
	if !o.send(&o.receipt, delivery{message: message, sent: sent}) {
		o.cancel(errors.New("RECEIPT_INVARIANT_FAILED"))
	}
}

func (o *outbox) stream(b *pb.InteractionBatch) (*deliveryQueue, string) {
	if b.GetLikes() != nil {
		return &o.likes, "like"
	}
	return &o.chat, "chat"
}

func (o *outbox) push(message *pb.Envelope, invalid <-chan struct{}) {
	q, _ := o.stream(message.GetInteractionBatch())
	o.send(q, delivery{message: message, invalid: invalid})
}

// Replace only a pending status. Ordinary control replies retain all 16 slots.
func (o *outbox) status(message *pb.Envelope, invalid <-chan struct{}) {
	d := delivery{invalid: invalid, message: message, size: proto.Size(message)}
	rev := message.GetDegradationChanged().Revision
	o.mu.Lock()
	defer o.mu.Unlock()
	if ended(invalid) || (o.noticeSub == invalid && rev <= o.noticeVersion) {
		return
	}
	o.noticeSub, o.noticeVersion = invalid, rev
	if len(o.notice.items) != 0 {
		o.notice.take()
		o.notice.expired.Add(1)
	}
	d.queued = time.Now()
	o.notice.offer(d)
	o.signal()
}

func (o *outbox) next() (delivery, bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if len(o.control.items) > 0 {
		return o.control.take(), true
	}
	queues := [...]*deliveryQueue{&o.receipt, &o.chat, &o.likes, &o.notice}
	for n := range queues {
		i := (o.turn + n) % len(queues)
		if len(queues[i].items) > 0 {
			o.turn = (i + 1) % len(queues)
			return queues[i].take(), true
		}
	}
	return delivery{}, false
}

// Called after disconnect, once the reader, writer and command callbacks are done.
func (o *outbox) report() {
	for name, q := range map[string]*deliveryQueue{"control": &o.control, "receipt": &o.receipt, "chat": &o.chat, "like": &o.likes, "status": &o.notice} {
		o.mu.Lock()
		discarded := len(q.items)
		for len(q.items) > 0 {
			q.take()
		}
		fields := []any{"queue", name, "peak_count", q.peakCount, "peak_bytes", q.peakBytes,
			"max_wait_ms", q.maxWait.Milliseconds(), "drop_count", q.full, "drop_bytes", q.overBytes,
			"drop_age", q.tooOld, "expired", q.expired.Load(), "cleanup", discarded, "remaining", len(q.items), "remaining_bytes", q.bytes}
		o.mu.Unlock()
		o.log.Info("delivery_summary", fields...)
	}
}

func (o *outbox) writeLoop(ctx context.Context, c socket) {
	defer close(o.done)
	for ctx.Err() == nil {
		d, ok := o.next()
		if !ok {
			select {
			case <-ctx.Done():
				return
			case <-o.wake:
				continue
			}
		}
		if cap(o.marshalBuf) > 65536 {
			o.marshalBuf = nil
		}
		data, err := proto.MarshalOptions{}.MarshalAppend(o.marshalBuf[:0], d.message)
		if err != nil {
			o.cancel(errors.New("ENCODE_FAILED"))
			return
		}
		o.marshalBuf = data
		batch := d.message.GetInteractionBatch()
		select {
		case <-d.invalid:
			if batch != nil {
				q, kind := o.stream(batch)
				o.log.Info(kind+"_skip", "live_id", batch.LiveId, "batch_id", batch.BatchId,
					"reason", "subscription_ended", kind+"_expired", q.expired.Add(1))
			}
			continue
		default:
		}
		write, finish := context.WithTimeout(ctx, writeWait)
		o.progress.begin(d.message.EventSeq)
		err = c.Write(write, websocket.MessageBinary, data)
		timedOut := errors.Is(write.Err(), context.DeadlineExceeded)
		finish()
		o.progress.finish(d.message, err == nil && !timedOut)
		if err != nil || timedOut {
			o.cancel(transportLoss{"WRITE_FAILED", time.Now()})
			if timedOut {
				o.obs.IncSlowConsumerDisconnect("write_timeout")
				o.log.Info("slow_connection", "reason", "write_timeout")
			}
			return
		}
		if o.obs != nil {
			ch := "control"
			if batch != nil {
				if batch.Likes != nil {
					ch = "like"
				} else {
					ch = "chat"
				}
			}
			o.obs.AddBytesSent(ch, len(data))
		}
		if d.sent != nil {
			close(d.sent)
		}
		if batch != nil {
			q, kind := o.stream(batch)
			n := len(batch.Chats)
			if batch.Likes != nil {
				n = int(batch.Likes.Delta)
			}
			o.log.Info(kind+"_batch", "live_id", batch.LiveId, "batch_id", batch.BatchId, "messages", n, kind+"_dropped", q.dropped.Load())
		}
	}
}
