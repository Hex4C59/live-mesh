//go:build sessiontest

package main

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	pb "github.com/Hex4C59/live-mesh/generated/go/client/v1"
	"github.com/Hex4C59/live-mesh/server/internal/testdb"
	"github.com/coder/websocket"
	"google.golang.org/protobuf/proto"
)

func TestQueryWindowsAC01AC04AC08AC16(t *testing.T) {
	dsn := serviceDatabase(t)
	url, stop := startWithProfile(t, t.Context(), dsn, false)
	a := startConsole(t, t.Context(), url, testToken)
	b := startConsole(t, t.Context(), url, secondToken)
	a.send(t, "join 1001")
	a.expect(t, "JOINED", "revision=1 count=1")
	for _, arg := range []string{"", "0", "-3", "18446744073709551616", "1001 name"} {
		b.send(t, "get-room "+arg)
		b.expect(t, "COMMANDS", "get-room")
	}
	for i := 1; i <= 6; i++ {
		if i == 3 {
			b.send(t, "join 1001")
			b.expect(t, "JOINED", "revision=2")
			a.expect(t, "SNAPSHOT", "revision=2")
		}
		if i == 5 {
			b.send(t, "leave 1001")
			b.expect(t, "LEFT", "revision=3")
			a.expect(t, "SNAPSHOT", "revision=3")
		}
		b.send(t, "get-room 1001")
		b.expect(t, "ROOM_PROFILE profile-"+strconv.Itoa(i)+" room=1001", "晚间直播", "owner=A profile_version=1")
	}
	for _, n := range []string{"1002", "18446744073709551615"} {
		b.send(t, "get-room "+n)
		b.expect(t, "REJECTED ROOM_NOT_FOUND")
	}
	a.quit(t)
	b.quit(t)
	if strings.Count(stop(), `"result":"ROOM_PROFILE"`) != 6 {
		t.Fatal("unexpected lookup count")
	}
}

func TestSeparateViewAC16(t *testing.T) {
	dsn := serviceDatabase(t)
	url, stop := startWithProfile(t, t.Context(), dsn, false)
	defer stop()
	b := startConsole(t, t.Context(), url, secondToken)
	if _, err := testdb.Connect(t, dsn).Exec(t.Context(), "UPDATE room_profiles SET title='新的标题',profile_version=2"); err != nil {
		t.Fatal("fixture")
	}
	b.send(t, "get-room 1001")
	b.expect(t, "ROOM_PROFILE", "新的标题", "profile_version=2")
	b.send(t, "join 1001")
	b.expect(t, "JOINED", "晚间直播", "B VIEWER")
	b.send(t, "get-room 1001")
	b.expect(t, "ROOM_PROFILE", "新的标题")
	b.send(t, "start")
	b.expect(t, "REJECTED HOST_REQUIRED")
}

func TestQueryLateReplyAC06(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 14*time.Second)
	defer cancel()
	url, done := peerServer(t, ctx, func(ctx context.Context, c *websocket.Conn, hello *pb.Envelope) {
		if err := send(ctx, c, hello); err != nil {
			t.Error(err)
			return
		}
		var old *pb.Envelope
		for {
			_, data, err := c.Read(ctx)
			if err != nil {
				return
			}
			var e pb.Envelope
			if proto.Unmarshal(data, &e) != nil || e.SessionId != hello.SessionId {
				t.Error("invalid request")
				return
			}
			switch {
			case e.GetPing() != nil:
				e.Payload = &pb.Envelope_Pong{Pong: &pb.Pong{}}
			case e.GetGetRoom() != nil:
				e.Payload = &pb.Envelope_RoomProfile{RoomProfile: &pb.RoomProfile{RoomTitle: "first", OwnerId: "A", ProfileVersion: 1}}
				if old == nil {
					old = &e
					continue
				}
				if err := send(ctx, c, old); err != nil {
					t.Error(err)
					return
				}
				e.GetRoomProfile().RoomTitle = "second"
			default:
				t.Error("unexpected query payload")
				return
			}
			if err := send(ctx, c, &e); err != nil {
				t.Error(err)
				return
			}
		}
	})
	b := startConsole(t, ctx, url, testToken)
	b.send(t, "get-room 1001")
	b.expect(t, "REJECTED PROFILE_QUERY_TIMEOUT")
	b.send(t, "get-room 1001")
	b.expect(t, "ROOM_PROFILE profile-2", "second")
	b.quit(t)
	<-done
}
