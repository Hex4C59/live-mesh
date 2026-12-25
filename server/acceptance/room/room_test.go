//go:build sessiontest

package room

import (
	"context"
	"encoding/json"
	. "github.com/Hex4C59/live-mesh/server/internal/processtest"
	"strings"
	"testing"
	"time"

	pb "github.com/Hex4C59/live-mesh/generated/go/client/v1"
	"github.com/coder/websocket"
	"google.golang.org/protobuf/proto"
)

func TestRoomConsoleAC01AC06AC07AC09AC10AC11AC17(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	url, stop := StartServer(t, ctx)
	defer stop()
	a := StartConsole(t, ctx, url, TestToken)
	b := StartConsole(t, ctx, url, SecondToken)
	b.Send(t, "join 1001 小林")
	b.Expect(t, "JOINED room-1", "room=1001", "revision=1 count=1", "晚间直播", "self=B", "B VIEWER", "小林")
	a.Send(t, "join 1001 阿明")
	both := []string{"revision=2 count=2", "A HOST", "B VIEWER", "阿明", "小林"}
	a.Expect(t, "JOINED room-1", both...)
	b.Expect(t, "SNAPSHOT ", both...)
	b.Send(t, "join 1001 换名")
	b.Expect(t, "JOINED room-2", both...)
	a.Send(t, "leave 1002")
	a.Expect(t, "REJECTED ROOM_NOT_FOUND room-2")
	a.Send(t, "leave 1001")
	a.Expect(t, "LEFT room-3", "revision=3")
	b.Expect(t, "SNAPSHOT ", "revision=3 count=1", "B VIEWER")
	a.Send(t, "leave 1001")
	a.Expect(t, "LEFT room-4", "revision=3")
	b.Send(t, "leave 1001")
	b.Expect(t, "LEFT room-3", "revision=4")
	a.Send(t, "join 1001")
	a.Expect(t, "JOINED room-5", "revision=5 count=1", "A HOST")
	b.Send(t, "join 1001 小林")
	b.Expect(t, "JOINED room-4", "revision=6 count=2")
	a.Expect(t, "SNAPSHOT ", "revision=6 count=2")
	if err := b.Cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	b.Cmd.Wait()
	a.Expect(t, "SNAPSHOT ", "revision=7 count=1", "A HOST")
	again := StartConsole(t, ctx, url, SecondToken)
	again.Send(t, "join 1001 小林")
	again.Expect(t, "JOINED room-1", "revision=8 count=2")
	a.Expect(t, "SNAPSHOT ", "revision=8 count=2")
	again.Quit(t)
	a.Expect(t, "SNAPSHOT ", "revision=9 count=1")
	a.Quit(t)
	logs := stop()
	type record struct {
		Connection uint64
		Request    string `json:"request_id"`
		Result     string
		Room       uint64 `json:"room_id"`
		Revision   uint64
		Members    *int
		Sessions   int
	}
	var seen []record
	for _, line := range strings.Split(strings.TrimSpace(logs), "\n") {
		var event record
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			t.Fatal(err)
		}
		seen = append(seen, event)
	}
	for _, want := range []struct {
		conn          uint64
		id, code      string
		room, version uint64
		members       int
	}{
		{2, "room-1", "JOINED", 1001, 1, 1},
		{1, "room-1", "JOINED", 1001, 2, 2},
		{2, "room-2", "JOINED", 1001, 2, 2},
		{1, "room-2", "ROOM_NOT_FOUND", 1002, 0, -1},
		{1, "room-3", "LEFT", 1001, 3, 1},
		{1, "room-4", "LEFT", 1001, 3, 1},
		{2, "room-3", "LEFT", 1001, 4, 0},
		{2, "", "DISCONNECTED", 1001, 7, 1},
		{3, "room-1", "JOINED", 1001, 8, 2},
		{3, "", "CLOSED", 1001, 9, 1},
		{0, "", "STOPPED", 0, 0, 0},
	} {
		found := false
		for _, e := range seen {
			if e.Connection == want.conn && e.Request == want.id && e.Result == want.code && e.Room == want.room && e.Revision == want.version {
				found = want.members < 0 || (e.Members != nil && *e.Members == want.members)
				if e.Result == "LEFT" && e.Sessions != 2 {
					t.Error("leave dropped session")
				}
				break
			}
		}
		if !found {
			t.Errorf("missing log fields %+v", want)
		}
	}
	if strings.Contains(logs, "小林") || strings.Contains(logs, "阿明") || strings.Contains(logs, "换名") || strings.Contains(logs, "session_id") {
		t.Fatal("raw nickname logged")
	}
}

func TestRoomPeerAC14AC15AC18AC19(t *testing.T) {
	for _, mode := range []string{"mismatch", "pending", "interleaved"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(t.Context(), 14*time.Second)
			defer cancel()
			url, done := PeerServer(t, ctx, func(ctx context.Context, c *websocket.Conn, hello *pb.Envelope) {
				if err := Send(ctx, c, hello); err != nil {
					t.Error(err)
					return
				}
				var waiting *pb.Envelope
				joins := 0
				for {
					_, data, err := c.Read(ctx)
					if err != nil {
						return
					}
					var req pb.Envelope
					if proto.Unmarshal(data, &req) != nil || req.SessionId != hello.SessionId {
						t.Error("invalid request")
						return
					}
					res := &pb.Envelope{Version: 1, SessionId: hello.SessionId, RequestId: req.RequestId, RoomId: req.RoomId}
					switch {
					case req.GetAckEvents() != nil:
						if req.GetAckEvents().EventSeq != 2 {
							t.Error("wrong ack")
						}
						continue
					case req.GetPing() != nil:
						if waiting != nil {
							Send(ctx, c, waiting)
							roster := waiting.GetJoined().Roster
							// A duplicate snapshot ahead of Pong must produce no extra output.
							Send(ctx, c, &pb.Envelope{Version: 1, RequestId: "room-event-2", EventSeq: 2, RoomId: 1001, SessionId: hello.SessionId, Payload: &pb.Envelope_RoomSnapshot{RoomSnapshot: &pb.RoomSnapshot{Roster: roster}}})
							waiting = nil
						}
						res.Payload = &pb.Envelope_Pong{Pong: &pb.Pong{}}
					case req.GetJoinRoom() != nil:
						joins++
						if mode == "interleaved" && joins == 1 {
							res = &pb.Envelope{Version: 1, RequestId: req.RequestId, Payload: &pb.Envelope_Error{Error: &pb.Error{Code: "ROOM_BUSY"}}}
							break
						}
						if mode == "pending" && joins == 1 {
							continue
						}
						res.EventSeq = 2
						res.Payload = &pb.Envelope_Joined{Joined: &pb.Joined{SelfUserId: "A", RoomTitle: "晚间直播", Roster: &pb.Roster{Revision: 2, Members: []*pb.Member{{UserId: "A", Role: pb.Role_HOST, Nickname: "host"}}}}}
						switch mode {
						case "mismatch":
							res.RequestId = "wrong"
						case "interleaved":
							waiting = res
							continue
						default:
							t.Error("duplicate join transmitted")
							return
						}
					default:
						t.Error("unexpected command while pending")
						return
					}
					if err := Send(ctx, c, res); err != nil {
						t.Error(err)
						return
					}
				}
			})
			p := StartConsole(t, ctx, url, TestToken)
			if mode != "mismatch" {
				time.Sleep(time.Second)
			} // Ping at 5 s falls within the pending request.
			p.Send(t, "join 1001")
			want := "CORRELATION_MISMATCH"
			switch mode {
			case "pending":
				p.Send(t, "leave 1001")
				p.Expect(t, "REJECTED ROOM_REQUEST_PENDING")
				p.Expect(t, "PONG ping-1")
				want = "ROOM_REQUEST_TIMEOUT"
			case "interleaved":
				p.Expect(t, "REJECTED ROOM_BUSY room-1")
				p.Send(t, "join 1001")
				p.Expect(t, "JOINED room-2", "revision=2 count=1")
				p.Expect(t, "PONG ping-1")
				p.Quit(t)
			}
			if mode != "interleaved" {
				for range p.Lines {
					t.Error("unexpected client success")
				}
				if p.Cmd.Wait() == nil || strings.TrimSpace(p.Stderr.String()) != "DISCONNECTED "+want {
					t.Errorf("expected %s", want)
				}
			}
			select {
			case <-done:
			case <-ctx.Done():
				t.Error("peer still running")
			}
		})
	}
}

// Keep A on the product client while B sends room traffic without Ping.
func TestRoomTimeoutAC12(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	url, stop := StartServer(t, ctx)
	defer stop()
	a := StartConsole(t, ctx, url, TestToken)
	a.Send(t, "join 1001")
	a.Expect(t, "JOINED room-1", "count=1")
	b, _, err := websocket.Dial(ctx, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer b.CloseNow()
	exchange := func(e *pb.Envelope) *pb.Envelope {
		t.Helper()
		if err := Send(ctx, b, e); err != nil {
			t.Fatal(err)
		}
		_, data, err := b.Read(ctx)
		var r pb.Envelope
		if err != nil || proto.Unmarshal(data, &r) != nil || r.RequestId != e.RequestId {
			t.Fatal("unexpected reply")
		}
		return &r
	}
	req := &pb.Envelope{Version: 1, RequestId: "login", Payload: &pb.Envelope_Connect{Connect: &pb.Connect{Credential: SecondToken}}}
	sid := exchange(req).SessionId
	if sid == "" {
		t.Fatal("missing session")
	}
	req.SessionId = sid
	req.RequestId = "keepalive"
	req.Payload = &pb.Envelope_Ping{Ping: &pb.Ping{}}
	if exchange(req).GetPong() == nil {
		t.Fatal("no initial pong")
	}
	req.RequestId = "enter"
	req.RoomId = 1001
	req.Payload = &pb.Envelope_JoinRoom{JoinRoom: &pb.JoinRoom{}}
	if exchange(req).GetJoined().GetRoster().GetRevision() != 2 {
		t.Fatal("missing member")
	}
	a.Expect(t, "SNAPSHOT room-event-2", "count=2")
	a.Expect(t, "PONG ping-1")
	a.Expect(t, "PONG ping-2")
	req.RequestId = "repeat"
	if exchange(req).GetJoined().GetRoster().GetRevision() != 2 {
		t.Fatal("duplicate changed state")
	}
	a.Expect(t, "SNAPSHOT room-event-3", "count=1", "A HOST")
	a.Send(t, "leave 1001")
	a.Expect(t, "LEFT room-2", "revision=4")
	a.Quit(t)
	logs := stop()
	if !strings.Contains(logs, `"result":"HEARTBEAT_TIMEOUT"`) || !strings.Contains(logs, `"room_id":1001,"revision":3,"members":1`) || strings.Contains(logs, sid) {
		t.Fatal("missing or unsafe timeout diagnostics")
	}
}
