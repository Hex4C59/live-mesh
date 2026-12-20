package gateway

import (
	"context"
	"errors"
	"log/slog"
	"sync/atomic"
	"time"

	pb "github.com/Hex4C59/live-mesh/generated/go/client/v1"
	"github.com/coder/websocket"
	"google.golang.org/protobuf/proto"
)

type transportLoss struct {
	reason string
	at     time.Time
}

func (l transportLoss) Error() string { return l.reason }

type delivery struct {
	invalid <-chan struct{}
	message *pb.Envelope
	sent    chan struct{} // nil for unsolicited snapshots
}

type batchQueue struct {
	queue            chan delivery
	dropped, expired atomic.Uint64
}
type outbox struct {
	control     chan delivery
	receipt     chan delivery
	chat, likes batchQueue
	wake        chan struct{}
	cancel      context.CancelCauseFunc
	done        chan struct{}
	turn        int // writer only
	log         *slog.Logger
}

func newOutbox(cancel context.CancelCauseFunc, log *slog.Logger) *outbox {
	return &outbox{
		control: make(chan delivery, 16), receipt: make(chan delivery, 1),
		chat: batchQueue{queue: make(chan delivery, 2)}, likes: batchQueue{queue: make(chan delivery, 2)}, wake: make(chan struct{}, 1),
		cancel: cancel, done: make(chan struct{}), log: log,
	}
}

func (o *outbox) signal() {
	select {
	case o.wake <- struct{}{}:
	default:
	}
}

// The room and batch worker never wait on a socket or on each other.
func (o *outbox) enqueue(message *pb.Envelope, sent chan struct{}, invalid <-chan struct{}) {
	d := delivery{invalid: invalid, message: message, sent: sent}
	select {
	case o.control <- d:
		o.signal()
	default:
		o.cancel(transportLoss{"SLOW_CONSUMER", time.Now()})
	}
}

// The connection's reader waits for this private reply before reading again.
func (o *outbox) reply(message *pb.Envelope, sent chan struct{}) {
	o.receipt <- delivery{message: message, sent: sent}
	o.signal()
}

func (o *outbox) stream(b *pb.InteractionBatch) (*batchQueue, string) {
	if b.GetLikes() != nil {
		return &o.likes, "like"
	}
	return &o.chat, "chat"
}

func (o *outbox) push(message *pb.Envelope, invalid <-chan struct{}) {
	q, _ := o.stream(message.GetInteractionBatch())
	select {
	case <-invalid:
		q.expired.Add(1)
		return
	default:
	}
	select {
	case q.queue <- delivery{message: message, invalid: invalid}:
		o.signal()
	default:
		q.dropped.Add(1)
	}
}

// Always poll control first. A coalescing wake-up only signals new work,
// so the blocking select never chooses randomly between priority levels.
func (o *outbox) next() (delivery, bool) {
	select {
	case d := <-o.control:
		return d, true
	default:
	}
	channels := [...]chan delivery{o.receipt, o.chat.queue, o.likes.queue}
	for n := range channels {
		i := (o.turn + n) % len(channels)
		select {
		case d := <-channels[i]:
			o.turn = (i + 1) % len(channels)
			return d, true
		default:
		}
	}
	return delivery{}, false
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
		data, err := proto.Marshal(d.message)
		if err != nil {
			o.cancel(errors.New("ENCODE_FAILED"))
			return
		}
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
		err = c.Write(write, websocket.MessageBinary, data)
		finish()
		if err != nil {
			o.cancel(transportLoss{"WRITE_FAILED", time.Now()})
			return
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
