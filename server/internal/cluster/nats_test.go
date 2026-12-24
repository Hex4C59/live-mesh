package cluster

import (
	"context"
	"io"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Hex4C59/live-mesh/server/internal/controlstore"
)

type dynamicLeaseReader struct {
	info atomic.Value // controlstore.LeaseInfo
}

func (d *dynamicLeaseReader) GetRoomLease(ctx context.Context, roomID uint64) (controlstore.LeaseInfo, error) {
	return d.info.Load().(controlstore.LeaseInfo), nil
}

func TestNATSForwardingAndNotOwnerRefreshAC80(t *testing.T) {
	ns, err := StartInProcessNATS()
	if err != nil {
		t.Fatalf("start in-process nats: %v", err)
	}
	defer ns.Shutdown()

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	bus1, err := DialInProcess(ns, "I1", log)
	if err != nil {
		t.Fatal(err)
	}
	defer bus1.Close()
	bus2, err := DialInProcess(ns, "I2", log)
	if err != nil {
		t.Fatal(err)
	}
	defer bus2.Close()

	leases := &dynamicLeaseReader{}
	leases.info.Store(controlstore.LeaseInfo{
		RoomID:     1001,
		OwnerID:    "I1",
		OwnerEpoch: 1,
		LeaseUntil: time.Now().UTC().Add(10 * time.Second),
		Active:     true,
	})
	router := NewRoomRouter(nil, leases, 5*time.Second)

	// I1 initially answers commands as epoch=1, then returns NOT_OWNER once I2 takes over.
	var i1Fenced atomic.Bool
	sub1, err := bus1.SubscribeRoomCommands(1001, func(req CommandRequest) CommandResponse {
		if i1Fenced.Load() {
			return CommandResponse{NotOwner: true, CurrentOwner: "I2", CurrentEpoch: 2}
		}
		return CommandResponse{OK: true, Payload: []byte("handled-by-I1:" + req.RequestID)}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer sub1.Unsubscribe()

	sub2, err := bus2.SubscribeRoomCommands(1001, func(req CommandRequest) CommandResponse {
		return CommandResponse{OK: true, Payload: []byte("handled-by-I2:" + req.RequestID)}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer sub2.Unsubscribe()

	// Forward from I2 -> I1 succeeds.
	resp, err := bus2.ForwardCommand(t.Context(), router, CommandRequest{
		RequestID: "req-1", RoomID: 1001, UserID: "B", GatewayID: "I2", SessionID: "s2", Kind: "JOIN",
	})
	if err != nil || !resp.OK || string(resp.Payload) != "handled-by-I1:req-1" {
		t.Fatalf("forward to I1: resp=%+v err=%v", resp, err)
	}

	// Simulate failover: I1 is fenced and Postgres now points to I2 epoch=2.
	i1Fenced.Store(true)
	leases.info.Store(controlstore.LeaseInfo{
		RoomID:     1001,
		OwnerID:    "I2",
		OwnerEpoch: 2,
		LeaseUntil: time.Now().UTC().Add(10 * time.Second),
		Active:     true,
	})
	resp2, err := bus2.ForwardCommand(t.Context(), router, CommandRequest{
		RequestID: "req-2", RoomID: 1001, UserID: "B", GatewayID: "I2", SessionID: "s2", Kind: "JOIN",
	})
	if err != nil || !resp2.OK || string(resp2.Payload) != "handled-by-I2:req-2" {
		t.Fatalf("forward after failover to I2: resp=%+v err=%v", resp2, err)
	}
}

func TestNATSEventCursorAndDirectIsolationAC81(t *testing.T) {
	ns, err := StartInProcessNATS()
	if err != nil {
		t.Fatalf("start in-process nats: %v", err)
	}
	defer ns.Shutdown()

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	bus1, err := DialInProcess(ns, "I1", log)
	if err != nil {
		t.Fatal(err)
	}
	defer bus1.Close()
	bus2, err := DialInProcess(ns, "I2", log)
	if err != nil {
		t.Fatal(err)
	}
	defer bus2.Close()

	// 1. Verify EventCursor stale-epoch rejection, duplicate drop, and seq/epoch gap detection.
	var cur EventCursor
	if got := cur.Accept(2, 1); got != EventOK {
		t.Fatalf("first event expected EventOK, got %v", got)
	}
	if got := cur.Accept(1, 99); got != EventStaleEpoch {
		t.Fatalf("stale epoch expected EventStaleEpoch, got %v", got)
	}
	if got := cur.Accept(2, 1); got != EventDuplicate {
		t.Fatalf("duplicate seq expected EventDuplicate, got %v", got)
	}
	if got := cur.Accept(2, 2); got != EventOK {
		t.Fatalf("next seq expected EventOK, got %v", got)
	}
	if got := cur.Accept(2, 4); got != EventGap {
		t.Fatalf("seq gap 2->4 expected EventGap, got %v", got)
	}
	if got := cur.Accept(3, 1); got != EventGap {
		t.Fatalf("epoch change 2->3 expected EventGap, got %v", got)
	}

	// 2. Verify private direct messages to I1 are never delivered to I2.
	gotI1 := make(chan DirectMessage, 1)
	gotI2 := make(chan DirectMessage, 1)
	sub1, err := bus1.SubscribeDirect(func(dm DirectMessage) { gotI1 <- dm })
	if err != nil {
		t.Fatal(err)
	}
	defer sub1.Unsubscribe()
	sub2, err := bus2.SubscribeDirect(func(dm DirectMessage) { gotI2 <- dm })
	if err != nil {
		t.Fatal(err)
	}
	defer sub2.Unsubscribe()

	if err := bus2.PublishDirect(DirectMessage{
		RoomID: 1001, OwnerID: "I2", OwnerEpoch: 2, GatewayID: "I1", SessionID: "sess-A", UserID: "A",
		Kind: "ENVELOPE", Payload: []byte("private-access-A"),
	}); err != nil {
		t.Fatal(err)
	}
	_ = bus2.Flush()

	select {
	case dm := <-gotI1:
		if dm.UserID != "A" || string(dm.Payload) != "private-access-A" {
			t.Fatalf("unexpected direct message on I1: %+v", dm)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for direct message on I1")
	}

	select {
	case leaked := <-gotI2:
		t.Fatalf("private message for I1 leaked to I2: %+v", leaked)
	case <-time.After(150 * time.Millisecond):
	}
}
