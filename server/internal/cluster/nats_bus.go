package cluster

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"sync"
	"time"

	"github.com/nats-io/nats.go"
)

var (
	ErrBusUnavailable = errors.New("CLUSTER_BUS_UNAVAILABLE")
	ErrForwardTimeout = errors.New("CLUSTER_FORWARD_TIMEOUT")
	ErrNotOwner       = errors.New("NOT_ROOM_OWNER")
)

const defaultForwardTimeout = 2 * time.Second

// CommandRequest is the NATS Request-Reply envelope forwarded from a gateway
// to the current room owner (AC-80).
type CommandRequest struct {
	RequestID   string `json:"request_id"`
	CommandID   string `json:"command_id,omitempty"`
	RoomID      uint64 `json:"room_id"`
	UserID      string `json:"user_id"`
	GatewayID   string `json:"gateway_id"`
	SessionID   string `json:"session_id"`
	TargetEpoch int64  `json:"target_epoch"`
	Kind        string `json:"kind"`
	Payload     []byte `json:"payload,omitempty"`
	TraceParent string `json:"trace_parent,omitempty"`
}

// CommandResponse is returned by the room owner over NATS Request-Reply.
type CommandResponse struct {
	OK           bool   `json:"ok"`
	NotOwner     bool   `json:"not_owner,omitempty"`
	CurrentOwner string `json:"current_owner,omitempty"`
	CurrentEpoch int64  `json:"current_epoch,omitempty"`
	ErrorCode    string `json:"error_code,omitempty"`
	Payload      []byte `json:"payload,omitempty"`
}

// RoomEvent is published by the room owner to all subscribed gateways (AC-81).
type RoomEvent struct {
	RoomID     uint64 `json:"room_id"`
	OwnerID    string `json:"owner_id"`
	OwnerEpoch int64  `json:"owner_epoch"`
	EventSeq   uint64 `json:"event_seq"`
	RequestID  string `json:"request_id,omitempty"`
	CommandID  string `json:"command_id,omitempty"`
	Kind       string `json:"kind"`
	Payload    []byte `json:"payload,omitempty"`
}

// DirectMessage delivers private control payloads (such as watch/publish access
// or user-specific mic updates) strictly to one target gateway/session (AC-80, AC-81).
type DirectMessage struct {
	RoomID     uint64 `json:"room_id"`
	OwnerID    string `json:"owner_id"`
	OwnerEpoch int64  `json:"owner_epoch"`
	GatewayID  string `json:"gateway_id"`
	SessionID  string `json:"session_id"`
	UserID     string `json:"user_id"`
	RequestID  string `json:"request_id,omitempty"`
	Kind       string `json:"kind"`
	Payload    []byte `json:"payload,omitempty"`
}

// Bus wraps a NATS connection for directed inter-instance routing and fanout.
type Bus struct {
	conn       *nats.Conn
	instanceID string
	log        *slog.Logger
}

// DialBus connects to NATS without logging credentials or raw DSNs.
func DialBus(natsURL, instanceID string, log *slog.Logger) (*Bus, error) {
	if natsURL == "" || instanceID == "" {
		return nil, ErrBusUnavailable
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	nc, err := nats.Connect(natsURL,
		nats.Name("livemesh-"+instanceID),
		nats.Timeout(2*time.Second),
		nats.ReconnectWait(200*time.Millisecond),
		nats.MaxReconnects(10),
	)
	if err != nil {
		log.Warn("cluster_bus_connect_failed", "instance_id", instanceID)
		return nil, ErrBusUnavailable
	}
	return &Bus{conn: nc, instanceID: instanceID, log: log}, nil
}

// DialInProcess connects directly to an embedded NATS server in memory without
// opening loopback TCP sockets (used by offline unit tests).
func DialInProcess(provider nats.InProcessConnProvider, instanceID string, log *slog.Logger) (*Bus, error) {
	if provider == nil || instanceID == "" {
		return nil, ErrBusUnavailable
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	nc, err := nats.Connect(nats.DefaultURL,
		nats.InProcessServer(provider),
		nats.Name("livemesh-"+instanceID),
	)
	if err != nil {
		log.Warn("cluster_bus_inprocess_connect_failed", "instance_id", instanceID)
		return nil, ErrBusUnavailable
	}
	return &Bus{conn: nc, instanceID: instanceID, log: log}, nil
}

func (b *Bus) InstanceID() string {
	if b == nil {
		return ""
	}
	return b.instanceID
}

func (b *Bus) Close() {
	if b != nil && b.conn != nil {
		b.conn.Drain()
		b.conn.Close()
	}
}

func (b *Bus) Flush() error {
	if b == nil || b.conn == nil {
		return ErrBusUnavailable
	}
	return b.conn.Flush()
}

func RoomCommandSubject(roomID uint64, ownerID string) string {
	return fmt.Sprintf("livemesh.room.%d.cmd.%s", roomID, ownerID)
}

func RoomEventsSubject(roomID uint64) string {
	return "livemesh.room." + strconv.FormatUint(roomID, 10) + ".events"
}

func GatewayDirectSubject(gatewayID string) string {
	return "livemesh.gw." + gatewayID + ".direct"
}

// SubscribeRoomCommands registers the owner-side command handler for roomID.
func (b *Bus) SubscribeRoomCommands(roomID uint64, handler func(CommandRequest) CommandResponse) (*nats.Subscription, error) {
	if b == nil || b.conn == nil {
		return nil, ErrBusUnavailable
	}
	sub, err := b.conn.Subscribe(RoomCommandSubject(roomID, b.instanceID), func(msg *nats.Msg) {
		var req CommandRequest
		if err := json.Unmarshal(msg.Data, &req); err != nil {
			resp, _ := json.Marshal(CommandResponse{OK: false, ErrorCode: "INVALID_CLUSTER_REQUEST"})
			_ = msg.Respond(resp)
			return
		}
		res := handler(req)
		raw, err := json.Marshal(res)
		if err != nil {
			raw, _ = json.Marshal(CommandResponse{OK: false, ErrorCode: "INTERNAL_ERROR"})
		}
		_ = msg.Respond(raw)
	})
	if err != nil {
		return nil, ErrBusUnavailable
	}
	_ = b.conn.Flush()
	return sub, nil
}

// SendCommand sends a directed command request to a specific owner instance.
func (b *Bus) SendCommand(ctx context.Context, ownerID string, req CommandRequest) (CommandResponse, error) {
	if b == nil || b.conn == nil {
		return CommandResponse{}, ErrBusUnavailable
	}
	raw, err := json.Marshal(req)
	if err != nil {
		return CommandResponse{}, err
	}
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, defaultForwardTimeout)
		defer cancel()
	}
	msg, err := b.conn.RequestWithContext(ctx, RoomCommandSubject(req.RoomID, ownerID), raw)
	if err != nil {
		if errors.Is(err, nats.ErrNoResponders) {
			return CommandResponse{NotOwner: true}, ErrNotOwner
		}
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, nats.ErrTimeout) {
			return CommandResponse{}, ErrForwardTimeout
		}
		return CommandResponse{}, ErrBusUnavailable
	}
	var resp CommandResponse
	if err := json.Unmarshal(msg.Data, &resp); err != nil {
		return CommandResponse{}, ErrBusUnavailable
	}
	return resp, nil
}

// ForwardCommand resolves the room owner via router, forwards req over NATS,
// and on NOT_OWNER / no-responders invalidates the stale Redis route and retries once (AC-80).
func (b *Bus) ForwardCommand(ctx context.Context, router *RoomRouter, req CommandRequest) (CommandResponse, error) {
	if router == nil {
		return CommandResponse{}, ErrNoRoomOwner
	}
	route, _, err := router.LookupOwner(ctx, req.RoomID)
	if err != nil {
		return CommandResponse{}, err
	}
	req.TargetEpoch = route.OwnerEpoch
	resp, err := b.SendCommand(ctx, route.OwnerID, req)
	if err == nil && !resp.NotOwner {
		return resp, nil
	}
	if !resp.NotOwner && !errors.Is(err, ErrNotOwner) {
		return resp, err
	}
	// Refresh authoritative owner from PostgreSQL and retry once.
	staleEpoch := route.OwnerEpoch
	if resp.CurrentEpoch > staleEpoch {
		staleEpoch = resp.CurrentEpoch - 1
	}
	refreshed, err := router.InvalidateAndLookup(ctx, req.RoomID, staleEpoch)
	if err != nil {
		return CommandResponse{}, err
	}
	req.TargetEpoch = refreshed.OwnerEpoch
	return b.SendCommand(ctx, refreshed.OwnerID, req)
}

// PublishRoomEvent broadcasts a room event tagged with owner_epoch and event_seq.
func (b *Bus) PublishRoomEvent(ev RoomEvent) error {
	if b == nil || b.conn == nil {
		return ErrBusUnavailable
	}
	raw, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	if err := b.conn.Publish(RoomEventsSubject(ev.RoomID), raw); err != nil {
		return ErrBusUnavailable
	}
	return nil
}

// SubscribeRoomEvents subscribes a gateway to room public events.
func (b *Bus) SubscribeRoomEvents(roomID uint64, handler func(RoomEvent)) (*nats.Subscription, error) {
	if b == nil || b.conn == nil {
		return nil, ErrBusUnavailable
	}
	sub, err := b.conn.Subscribe(RoomEventsSubject(roomID), func(msg *nats.Msg) {
		var ev RoomEvent
		if err := json.Unmarshal(msg.Data, &ev); err != nil {
			return
		}
		handler(ev)
	})
	if err != nil {
		return nil, ErrBusUnavailable
	}
	_ = b.conn.Flush()
	return sub, nil
}

// PublishDirect sends a private message to a specific gateway instance.
func (b *Bus) PublishDirect(dm DirectMessage) error {
	if b == nil || b.conn == nil || dm.GatewayID == "" {
		return ErrBusUnavailable
	}
	raw, err := json.Marshal(dm)
	if err != nil {
		return err
	}
	if err := b.conn.Publish(GatewayDirectSubject(dm.GatewayID), raw); err != nil {
		return ErrBusUnavailable
	}
	return nil
}

// SubscribeDirect subscribes this gateway to its private direct-message subject.
func (b *Bus) SubscribeDirect(handler func(DirectMessage)) (*nats.Subscription, error) {
	if b == nil || b.conn == nil {
		return nil, ErrBusUnavailable
	}
	sub, err := b.conn.Subscribe(GatewayDirectSubject(b.instanceID), func(msg *nats.Msg) {
		var dm DirectMessage
		if err := json.Unmarshal(msg.Data, &dm); err != nil {
			return
		}
		handler(dm)
	})
	if err != nil {
		return nil, ErrBusUnavailable
	}
	_ = b.conn.Flush()
	return sub, nil
}

// EventAcceptStatus classifies an incoming RoomEvent on a gateway (AC-81).
type EventAcceptStatus int

const (
	EventOK EventAcceptStatus = iota
	EventStaleEpoch
	EventDuplicate
	EventGap
)

// EventCursor tracks (owner_epoch, last_seq) for a gateway room subscription
// so stale-epoch events are dropped and sequence gaps trigger snapshot sync.
type EventCursor struct {
	mu    sync.Mutex
	epoch int64
	seq   uint64
}

func (c *EventCursor) Reset(epoch int64, seq uint64) {
	c.mu.Lock()
	c.epoch = epoch
	c.seq = seq
	c.mu.Unlock()
}

func (c *EventCursor) Accept(epoch int64, seq uint64) EventAcceptStatus {
	c.mu.Lock()
	defer c.mu.Unlock()
	if epoch <= 0 {
		return EventStaleEpoch
	}
	if c.epoch > 0 && epoch < c.epoch {
		return EventStaleEpoch
	}
	if c.epoch == 0 {
		c.epoch = epoch
		c.seq = seq
		return EventOK
	}
	if epoch > c.epoch {
		// Owner failover occurred; gateway must resync snapshot.
		c.epoch = epoch
		c.seq = seq
		return EventGap
	}
	// Same epoch.
	if seq == 0 {
		return EventOK
	}
	if c.seq > 0 && seq <= c.seq {
		return EventDuplicate
	}
	if c.seq > 0 && seq > c.seq+1 {
		c.seq = seq
		return EventGap
	}
	c.seq = seq
	return EventOK
}
