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

type outbox struct {
	control     chan delivery
	receipt     chan delivery
	batches     chan delivery
	wake        chan struct{}
	cancel      context.CancelCauseFunc
	done        chan struct{}
	preferBatch bool // writer only
	dropped     atomic.Uint64
	expired     atomic.Uint64
	log         *slog.Logger
}

func newOutbox(cancel context.CancelCauseFunc, log *slog.Logger) *outbox {
	return &outbox{
		control: make(chan delivery, 16), receipt: make(chan delivery, 1),
		batches: make(chan delivery, 2), wake: make(chan struct{}, 1),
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

func (o *outbox) push(message *pb.Envelope, invalid <-chan struct{}) {
	select {
	case <-invalid:
		o.expired.Add(1)
		return
	default:
	}
	select {
	case o.batches <- delivery{message: message, invalid: invalid}:
		o.signal()
	default:
		o.dropped.Add(1)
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
	if o.preferBatch {
		select {
		case d := <-o.batches:
			o.preferBatch = false
			return d, true
		default:
		}
	}
	select {
	case d := <-o.receipt:
		o.preferBatch = true
		return d, true
	default:
	}
	select {
	case d := <-o.batches:
		o.preferBatch = false
		return d, true
	default:
		return delivery{}, false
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
		data, err := proto.Marshal(d.message)
		if err != nil {
			o.cancel(errors.New("ENCODE_FAILED"))
			return
		}
		batch := d.message.GetInteractionBatch()
		select {
		case <-d.invalid:
			if batch != nil {
				o.log.Info("chat_skip", "live_id", batch.LiveId, "batch_id", batch.BatchId,
					"reason", "subscription_ended", "chat_expired", o.expired.Add(1))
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
			o.log.Info("chat_batch", "live_id", batch.LiveId, "batch_id", batch.BatchId, "messages", len(batch.Chats), "chat_dropped", o.dropped.Load())
		}
	}
}
