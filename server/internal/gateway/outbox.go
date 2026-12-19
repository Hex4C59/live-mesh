package gateway

import (
	"context"
	"errors"

	pb "github.com/Hex4C59/live-mesh/generated/go/client/v1"
	"github.com/coder/websocket"
	"google.golang.org/protobuf/proto"
)

type delivery struct {
	message *pb.Envelope
	sent    chan struct{} // nil for unsolicited snapshots
}

type outbox struct {
	queue  chan delivery
	cancel context.CancelCauseFunc
	done   chan struct{}
}

// A slow consumer can only cancel its own connection. Never block the room.
func (o *outbox) enqueue(message *pb.Envelope, sent chan struct{}) {
	select {
	case o.queue <- delivery{message, sent}:
	default:
		o.cancel(errors.New("SLOW_CONSUMER"))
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
			write, finish := context.WithTimeout(ctx, writeWait)
			err = c.Write(write, websocket.MessageBinary, data)
			finish()
			if err != nil {
				o.cancel(errors.New("WRITE_FAILED"))
				return
			}
			if d.sent != nil {
				close(d.sent)
			}
		}
	}
}
