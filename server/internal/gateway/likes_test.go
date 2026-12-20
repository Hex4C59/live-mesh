package gateway

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	pb "github.com/Hex4C59/live-mesh/generated/go/client/v1"
)

func likeRequest(sid string, joined uint64, n byte) *pb.Envelope {
	id := make([]byte, 16)
	id[0] = n
	return &pb.Envelope{Version: 1, SessionId: sid, RequestId: fmt.Sprintf("like-%d", n), RoomId: 1001,
		Payload: &pb.Envelope_Like{Like: &pb.Like{LiveId: "L1", JoinedRevision: joined, EventId: id}}}
}

func TestLikeSessionAC03AC04AC06(t *testing.T) {
	_, url := serve(t)
	reject(t, dial(t, url), likeRequest("", 1, 1), "UNAUTHENTICATED")
	b := dial(t, url)
	exchange(t, b, login("bravo"))
	reject(t, b, likeRequest("other", 1, 1), "INVALID_SESSION")
	a := dial(t, url)
	defer a.CloseNow()
	sid := exchange(t, a, login("alpha")).SessionId
	q := likeRequest(sid, 1, 1)
	check := func(want string) {
		t.Helper()
		if got := roomRequest(t, a, q).GetError().GetCode(); got != want {
			t.Fatalf("want %s, got %s", want, got)
		}
	}
	q.RoomId = 1002
	check("ROOM_NOT_FOUND")
	q.RoomId = 1001
	check("NOT_IN_ROOM")
	roomRequest(t, a, join(sid, "host"))
	check("LIVE_NOT_ACTIVE")
	q.GetLike().JoinedRevision = 2
	check("STALE_MEMBERSHIP")
	checkPong(t, a, sid)
}

func TestLikeDeliveryAC01AC04AC09AC15AC21AC22AC23(t *testing.T) { exerciseDelivery(t, true) }

func checkLikes(t *testing.T, v *virtualSocket, id uint64, delta uint32, total uint64) {
	t.Helper()
	select {
	case e := <-v.output:
		b := e.GetInteractionBatch()
		if e.RequestId != fmt.Sprintf("likes-%d", id) || e.SessionId != v.sid || e.RoomId != 1001 || b.GetLiveId() != "L1" || b.BatchId != id || b.GetLikes().GetDelta() != delta || b.Likes.Total != total || len(b.Chats) != 0 || len(b.Likes.ProtoReflect().GetUnknown()) != 0 {
			t.Fatal(e)
		}
	default:
		t.Fatal("no likes", id)
	}
}

func driveLikes(t *testing.T, mode string, a, b, c *virtualSocket) {
	if a.exchange(likeRequest(a.sid, 1, 1)).GetError().GetCode() != "VIEWER_REQUIRED" {
		t.Fatal("host")
	}
	accept := func(v *virtualSocket, j uint64, n byte, replay bool) {
		m := likeRequest(v.sid, j, n)
		m.GetLike().ProtoReflect().SetUnknown(append([]byte{0x52, 125}, make([]byte, 125)...))
		if replay {
			m.RequestId = "other"
		}
		e := v.exchange(m)
		r := e.GetInteractionAck()
		if e.RequestId != m.RequestId || e.SessionId != v.sid || e.RoomId != 1001 || r.GetKind() != pb.InteractionKind_INTERACTION_LIKE || r.Duplicate != replay || r.JoinedRevision != j || r.LiveId != "L1" || !bytes.Equal(r.EventId, m.GetLike().EventId) {
			t.Fatal(e)
		}
	}
	accept(b, 2, 1, false)
	accept(b, 2, 1, true)
	accept(b, 2, 2, false)
	accept(b, 2, 3, false)
	accept(c, 3, 1, false)
	accept(c, 3, 2, false)
	for k, delta := range []uint32{5, 3, 3, 1} {
		if k > 0 {
			for n := 0; n < int(delta); n++ {
				accept(b, 2, byte(3*k+1+n), false)
			}
		}
		time.Sleep(100 * time.Millisecond)
		synctest.Wait()
		viewers := []*virtualSocket{a, b}
		if mode == "idle" {
			viewers = append(viewers, c)
		}
		for _, v := range viewers {
			checkLikes(t, v, uint64(k+1), delta, []uint64{5, 8, 11, 12}[k])
		}
	}
	if b.exchange(likeRequest(b.sid, 2, 11)).GetError().GetCode() != "LIKE_RATE_LIMITED" {
		t.Fatal("like rate")
	}
}

func checkLikeTrace(t *testing.T, trace, mode string) {
	t.Helper()
	keys := []string{"LIKE_ACCEPTED", "LIKE_DUPLICATE", "LIKE_RATE_LIMITED", "like_batch", "batch_id=1"}
	if mode == "end" {
		keys = append(keys, "like_expired=2", "like_summary room_id=1001 live_id=L1 total=13", "user=B contribution=10", "user=C contribution=3")
		if strings.Count(trace, "result=LIKE_ACCEPTED ") != 13 {
			t.Error("admission count")
		}
	}
	if mode == "timeout" && strings.Count(trace, "result=LIKE_ACCEPTED ") != 13 {
		t.Error("missing admission when receipt failed")
	}
	if mode == "resume" {
		keys = append(keys, "like_dropped=1")
	}
	for _, k := range keys {
		if !strings.Contains(trace, k) {
			t.Errorf("missing %s", k)
		}
	}
}

func TestLikeBudgetAC05AC06(t *testing.T) { exerciseBudget(t, true, 1024) }

func TestLikeQueuesAC21(t *testing.T) {
	ctx, stop := context.WithCancelCause(t.Context())
	defer stop(nil)
	o := newOutbox(stop, slog.Default())
	for n := range 3 {
		for _, kind := range []string{"chat", "like"} {
			b := &pb.InteractionBatch{BatchId: uint64(n + 1)}
			if kind == "like" {
				b.Likes = &pb.LikeDelta{Delta: 1, Total: uint64(n + 1)}
			} else {
				b.Chats = []*pb.ChatMessage{{}}
			}
			o.push(&pb.Envelope{RequestId: kind, Payload: &pb.Envelope_InteractionBatch{InteractionBatch: b}}, nil)
		}
	}
	o.reply(&pb.Envelope{RequestId: "ack"}, nil)
	for range 16 {
		o.enqueue(&pb.Envelope{RequestId: "control"}, nil, nil)
	}
	if ctx.Err() != nil || cap(o.receipt.items) != 1 {
		t.Fatal("control or reply capacity")
	}
	o.enqueue(&pb.Envelope{}, nil, nil)
	if context.Cause(ctx) == nil || context.Cause(ctx).Error() != "SLOW_CONSUMER" {
		t.Fatal("control overflow")
	}
	for range 16 {
		d, ok := o.next()
		if !ok || d.message.RequestId != "control" {
			t.Fatal("priority")
		}
	}
	for _, want := range []string{"ack", "chat", "like", "chat", "like"} {
		d, ok := o.next()
		if !ok || d.message.RequestId != want || d.message.GetInteractionBatch().GetBatchId() > 2 {
			t.Fatal("wanted", want, d.message)
		}
	}
	if _, ok := o.next(); ok {
		t.Fatal("overflow")
	}
}
