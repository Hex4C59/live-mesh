package gateway

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	pb "github.com/Hex4C59/live-mesh/generated/go/client/v1"
	"github.com/coder/websocket"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
)

func join(sid, nick string) *pb.Envelope {
	return &pb.Envelope{Version: 1, RequestId: "join-1", RoomId: 1001, SessionId: sid, Payload: &pb.Envelope_JoinRoom{JoinRoom: &pb.JoinRoom{Nickname: nick}}}
}
func leave(sid string) *pb.Envelope {
	return &pb.Envelope{Version: 1, RequestId: "leave-1", RoomId: 1001, SessionId: sid, Payload: &pb.Envelope_LeaveRoom{LeaveRoom: &pb.LeaveRoom{}}}
}

func roomRead(t *testing.T, c *websocket.Conn) *pb.Envelope {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	var e pb.Envelope
	kind, data, err := c.Read(ctx)
	if err != nil || kind != websocket.MessageBinary || proto.Unmarshal(data, &e) != nil || e.Version != 1 || e.RequestId == "" {
		t.Fatalf("missing room reply: %v", err)
	}
	return &e
}
func roomRequest(t *testing.T, c *websocket.Conn, e *pb.Envelope) *pb.Envelope {
	t.Helper()
	buf, err := proto.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	if err := c.Write(ctx, websocket.MessageBinary, buf); err != nil {
		t.Fatal(err)
	}
	r := roomRead(t, c)
	if r.RequestId != e.RequestId {
		t.Fatal("uncorrelated reply")
	}
	if r.GetError() != nil {
		if r.SessionId != "" || r.RoomId != 0 {
			t.Fatal("untrusted fields echoed")
		}
	} else if r.SessionId != e.SessionId || r.RoomId != e.RoomId {
		t.Fatal("wrong room or session")
	}
	return r
}

func TestHotJoinHintAC03AC04(t *testing.T) {
	_, url := serve(t)
	c := dial(t, url)
	id := exchange(t, c, login("bravo")).SessionId
	for range 10 {
		if roomRequest(t, c, join(id, "B")).GetJoined() == nil || roomRequest(t, c, leave(id)).GetLeft() == nil {
			t.Fatal("first ten visits")
		}
	}
	rejection := roomRequest(t, c, join(id, "B")).GetError()
	if rejection.GetCode() != "ROOM_BUSY" || rejection.GetRetryAfterMs() == 0 || rejection.GetRetryAfterMs() > 1000 {
		t.Fatalf("missing wait: %v", rejection)
	}
	checkPong(t, c, id)
}

func TestRoomFirstAC01(t *testing.T) {
	_, url := serve(t)
	a, b := dial(t, url), dial(t, url)
	as := exchange(t, a, login("alpha")).SessionId
	bs := exchange(t, b, login("bravo")).SessionId
	got := roomRequest(t, b, join(bs, "小林")).GetJoined()
	want := &pb.Joined{SelfUserId: "B", RoomTitle: "晚间直播", Roster: &pb.Roster{Revision: 1, Members: []*pb.Member{{UserId: "B", Nickname: "小林", Role: pb.Role_VIEWER}}}}
	if !proto.Equal(got, want) {
		t.Fatalf("unexpected viewer roster: %v", got)
	}
	checkPong(t, a, as)
}
func TestRoomAccessAC02AC03(t *testing.T) {
	_, url := serve(t)
	a := dial(t, url)
	as := exchange(t, a, login("alpha")).SessionId
	roomRequest(t, a, join(as, "owner"))
	for _, makeReq := range []func(string) *pb.Envelope{func(s string) *pb.Envelope { return join(s, "x") }, leave} {
		reject(t, dial(t, url), makeReq(""), "UNAUTHENTICATED")
		for _, bad := range []string{"", as} {
			c := dial(t, url)
			exchange(t, c, login("bravo"))
			reject(t, c, makeReq(bad), "INVALID_SESSION")
		}
		for _, bad := range []string{"room", "request"} {
			c := dial(t, url)
			sid := exchange(t, c, login("bravo")).SessionId
			req := makeReq(sid)
			if bad == "room" {
				req.RoomId = 0
			} else {
				req.RequestId = ""
			}
			buf, _ := proto.Marshal(req)
			if err := c.Write(t.Context(), websocket.MessageBinary, buf); err != nil {
				t.Fatal(err)
			}
			requireClosed(t, c)
		}
		unknown := makeReq(as)
		unknown.RoomId = 1002
		if roomRequest(t, a, unknown).GetError().GetCode() != "ROOM_NOT_FOUND" {
			t.Fatal("unknown room accepted")
		}
		checkPong(t, a, as)
	}
	if roomRequest(t, a, join(as, "new")).GetJoined().GetRoster().GetRevision() != 1 {
		t.Fatal("changed membership")
	}
}

func TestDisplayAC04AC05(t *testing.T) {
	_, url := serve(t)
	a, b := dial(t, url), dial(t, url)
	as := exchange(t, a, login("alpha")).SessionId
	bs := exchange(t, b, login("bravo")).SessionId
	for _, bad := range []string{strings.Repeat("x", 65), "a\nb", "a\u2028b", "a\x1bb"} {
		if roomRequest(t, b, join(bs, bad)).GetError().GetCode() != "INVALID_NICKNAME" {
			t.Fatal("unsafe nickname")
		}
	}
	owner := join(as, "主播")
	if roomRequest(t, a, owner).GetJoined().GetRoster().GetRevision() != 1 {
		t.Fatal("invalid name changed roster")
	}
	spoof := join(bs, "主播")
	spoof.GetJoinRoom().ProtoReflect().SetUnknown(protowire.AppendString(protowire.AppendTag(nil, 100, protowire.BytesType), "A"))
	m := roomRequest(t, b, spoof).GetJoined().GetRoster().GetMembers()
	if len(m) != 2 || m[0].UserId != "A" || m[1].UserId != "B" || m[0].Role != pb.Role_HOST || m[1].Role != pb.Role_VIEWER || m[0].Nickname != m[1].Nickname {
		t.Fatal("identity from display name")
	}
	for _, name := range []string{"", strings.Repeat("林", 21) + "x"} {
		_, u := serve(t)
		c := dial(t, u)
		s := exchange(t, c, login("bravo")).SessionId
		got := roomRequest(t, c, join(s, name)).GetJoined().GetRoster().GetMembers()
		if name == "" {
			name = "B"
		}
		if len(got) != 1 || got[0].Nickname != name {
			t.Error("nickname boundary")
		}
	}
}

func snapshot(t *testing.T, c *websocket.Conn, sid string) *pb.Roster {
	t.Helper()
	e := roomRead(t, c)
	if e.RoomId != 1001 || e.SessionId != sid || e.GetRoomSnapshot().GetRoster() == nil || e.RequestId != "room-event-"+strconv.FormatUint(e.GetRoomSnapshot().GetRoster().GetRevision(), 10) {
		t.Fatal("missing or misdirected push")
	}
	return e.GetRoomSnapshot().Roster
}
func TestRoomPushAC06AC07AC09AC10(t *testing.T) {
	s, url := serve(t)
	a, b := dial(t, url), dial(t, url)
	as := exchange(t, a, login("alpha")).SessionId
	bs := exchange(t, b, login("bravo")).SessionId
	roomRequest(t, b, join(bs, "小林"))
	both := roomRequest(t, a, join(as, "owner")).GetJoined().GetRoster()
	pushed := snapshot(t, b, bs)
	data, _ := proto.Marshal(pushed)
	for _, secret := range []string{"alpha", "bravo", as, bs} {
		if strings.Contains(string(data), secret) {
			t.Fatal("secret in roster")
		}
	}
	if !proto.Equal(pushed, both) || both.Revision != 2 {
		t.Fatal("different rosters")
	}
	again := join(bs, "changed")
	again.RequestId = "join-2"
	if !proto.Equal(roomRequest(t, b, again).GetJoined().GetRoster(), both) {
		t.Fatal("duplicate changed state")
	}
	checkPong(t, a, as)
	if roomRequest(t, a, leave(as)).GetLeft().GetRevision() != 3 {
		t.Fatal("exit revision")
	}
	remaining := snapshot(t, b, bs)
	if remaining.Revision != 3 || len(remaining.Members) != 1 || remaining.Members[0].Role != pb.Role_VIEWER {
		t.Fatal("host transfer")
	}
	checkActive(t, s, 2)
	checkPong(t, a, as)
	if roomRequest(t, a, leave(as)).GetLeft().GetRevision() != 3 {
		t.Fatal("duplicate leave")
	}
	if roomRequest(t, b, leave(bs)).GetLeft().GetRevision() != 4 {
		t.Fatal("last leave")
	}
	if roomRequest(t, a, join(as, "host")).GetJoined().GetRoster().GetRevision() != 5 {
		t.Fatal("empty room reset")
	}
}
