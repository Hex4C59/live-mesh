package gateway

import (
	"context"
	"errors"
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
	queue  chan delivery
	cancel context.CancelCauseFunc
	done   chan struct{}
}

// A slow consumer can only cancel its own connection. Never block the room.
func (o *outbox) enqueue(message *pb.Envelope, sent chan struct{}, invalid <-chan struct{}) {
	select {
	case o.queue <- delivery{invalid: invalid, message: message, sent: sent}:
	default:
		o.cancel(transportLoss{"SLOW_CONSUMER", time.Now()})
	}
}

func (o *outbox) writeLoop(ctx context.Context, c socket) {
	defer close(o.done)
	for {
		select {
		case <-ctx.Done():
			return
		case d := <-o.queue:
			if ctx.Err() != nil {
				return
			}
			data, err := proto.Marshal(d.message)
			if err != nil {
				o.cancel(errors.New("ENCODE_FAILED"))
				return
			}
			select {
			case <-d.invalid:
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
		}
	}
}
