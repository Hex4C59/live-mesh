package gateway

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	pb "github.com/Hex4C59/live-mesh/generated/go/client/v1"
	"github.com/Hex4C59/live-mesh/server/internal/room"
	"github.com/coder/websocket"
	"google.golang.org/protobuf/proto"
)

func query(sid string, id uint64) *pb.Envelope {
	return &pb.Envelope{Version: 1, SessionId: sid, RoomId: id, RequestId: "profile-1", Payload: &pb.Envelope_GetRoom{GetRoom: &pb.GetRoom{}}}
}

func TestQueryAccessAC03AC04AC08AC16(t *testing.T) {
	s, url := serve(t)
	var reads atomic.Int32
	s.query = func(ctx context.Context, id uint64) (room.Profile, string) {
		reads.Add(1)
		if id != 1001 {
			return room.Profile{}, "ROOM_NOT_FOUND"
		}
		p := testProfile()
		p.Version = 2
		p.Title = "周末直播"
		return p, ""
	}
	a := dial(t, url)
	sid := exchange(t, a, login("alpha")).SessionId
	reject(t, dial(t, url), query("", 1001), "UNAUTHENTICATED")
	for _, other := range []string{"", sid} {
		b := dial(t, url)
		exchange(t, b, login("bravo"))
		reject(t, b, query(other, 1001), "INVALID_SESSION")
	}
	c := dial(t, url)
	cs := exchange(t, c, login("bravo")).SessionId
	wire, _ := proto.Marshal(query(cs, 0))
	if c.Write(t.Context(), websocket.MessageBinary, wire) != nil {
		t.Fatal("send")
	}
	if _, _, err := c.Read(t.Context()); err == nil || reads.Load() != 0 {
		t.Fatal("invalid query reached reader")
	}
	for _, id := range []uint64{1002, ^uint64(0)} {
		if roomRequest(t, a, query(sid, id)).GetError().GetCode() != "ROOM_NOT_FOUND" {
			t.Fatal("missing")
		}
	}
	if roomRequest(t, a, query(sid, 1001)).GetRoomProfile().GetProfileVersion() != 2 {
		t.Fatal("query version")
	}
	if roomRequest(t, a, join(sid, "")).GetJoined().GetRoomTitle() != "晚间直播" {
		t.Fatal("snapshot changed")
	}
	checkPong(t, a, sid)
}

func TestBlockedQueryAC06AC10(t *testing.T) {
	s, url := serve(t)
	entered := make(chan struct{})
	released := make(chan struct{})
	s.query = func(ctx context.Context, id uint64) (room.Profile, string) {
		close(entered)
		<-ctx.Done()
		close(released)
		return testProfile(), ""
	}
	a := dial(t, url)
	sid := exchange(t, a, login("alpha")).SessionId
	wire, _ := proto.Marshal(query(sid, 1001))
	if a.Write(t.Context(), websocket.MessageBinary, wire) != nil {
		t.Fatal("send")
	}
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("no query")
	}
	checkPong(t, a, sid)
	q := query(sid, 1001)
	q.RequestId = "profile-2"
	if roomRequest(t, a, q).GetError().GetCode() != "ROOM_BUSY" {
		t.Fatal("pending request")
	}
	a.CloseNow()
	select {
	case <-released:
	case <-time.After(time.Second):
		t.Fatal("query still waiting")
	}
}
