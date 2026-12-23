package room

import (
	"testing"
	"testing/synctest"
	"time"

	pb "github.com/Hex4C59/live-mesh/generated/go/client/v1"
)

func TestLikeAccessAC02AC03AC10AC15(t *testing.T) {
	t.Run("preparing and wrong live", func(t *testing.T) {
		a := controlledActor()
		defer a.Close()
		pub := prepare(t, a, &Peer{User: "A"})
		viewer := &Peer{User: "B"}
		join := act(a, viewer, Join, "enter", "")
		if join.Live.GetPhase() != pb.LivePhase_PREPARING || join.LikeTotal != nil {
			t.Fatal(join)
		}
		m := &pb.Like{LiveId: "L1", JoinedRevision: join.Roster.Revision, EventId: make([]byte, 16)}
		if code := a.SendLike(viewer, PresetID, m); code != "LIVE_NOT_ACTIVE" {
			t.Fatal(code)
		}
		if _, code := a.Rank(viewer, PresetID, &pb.GetRoomRank{LiveId: "L1", JoinedRevision: m.JoinedRevision}); code != "LIVE_NOT_ACTIVE" {
			t.Fatal(code)
		}
		sendEvent(a, readyEvent(pub))
		if act(a, viewer, Join, "live", "").Live.GetPhase() != pb.LivePhase_LIVE {
			t.Fatal("not live")
		}
		sendEvent(a, grantWatch(takeJob(t, a)))
		r := act(a, viewer, Join, "repeat", "")
		if r.LikeTotal == nil || *r.LikeTotal != 0 {
			t.Fatal(r)
		}
		m.LiveId = "other"
		if code := a.SendLike(viewer, PresetID, m); code != "LIVE_NOT_ACTIVE" {
			t.Fatal(code)
		}
		m.LiveId = "L1"
		if code := a.SendLike(viewer, PresetID, m); code != "LIKE_ACCEPTED" {
			t.Fatal(code)
		}
	})
	f := newMicFixture(t, true)
	join := func(p *Peer) uint64 { return act(f.a, p, Join, "join", "").Roster.Revision }
	check := func(p *Peer, joined uint64, n byte, want string) {
		t.Helper()
		id := make([]byte, 16)
		id[0] = n
		got := f.a.SendLike(p, PresetID, &pb.Like{LiveId: "L1", JoinedRevision: joined, EventId: id})
		if got != want {
			t.Fatalf("%s join=%d got %s want %s", p.User, joined, got, want)
		}
	}
	j := join(f.b)
	job := takeJob(t, f.a)
	check(f.host, 1, 1, "VIEWER_REQUIRED")
	check(f.b, j, 1, "WATCH_REQUIRED")
	denied := grantWatch(job)
	denied.Result = WatchDenied
	sendEvent(f.a, denied)
	join(f.b)
	check(f.b, j, 1, "WATCH_REQUIRED")
	sendEvent(f.a, grantWatch(job))
	join(f.b)
	check(f.b, j, 1, "WATCH_REQUIRED")
	act(f.a, f.b, Leave, "bye", "")
	j = join(f.b)
	sendEvent(f.a, grantWatch(takeJob(t, f.a)))
	join(f.b)
	check(f.b, j, 1, "LIKE_ACCEPTED")
	f.a.Detach(f.b, Departure{LostAt: time.Now()})
	old := f.b
	f.b = f.peer("B")
	j2 := join(f.b)
	renew := takeJob(t, f.a)
	if renew.Action != RenewWatch {
		t.Fatal(renew.Action)
	}
	check(old, j, 1, "NOT_IN_ROOM")
	check(f.b, j, 1, "STALE_MEMBERSHIP")
	check(f.b, j2, 1, "WATCH_REQUIRED")
	sendEvent(f.a, grantWatch(renew))
	join(f.b)
	check(f.b, j2, 1, "LIKE_DUPLICATE")
	act(f.a, f.host, Leave, "bye", "")
	check(f.b, j2, 2, "LIKE_ACCEPTED")
	join(f.host)
	act(f.a, f.host, Stop, "stop", "L1")
	check(f.b, j2, 3, "LIVE_NOT_ACTIVE")
}

func TestLikeJoinAC14AC15AC16(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newMicFixture(t, true)
		f.watch(t, f.b)
		click := func(k byte) {
			id := make([]byte, 16)
			id[0] = k
			req := &pb.Like{LiveId: "L1", JoinedRevision: 2, EventId: id}
			if code := f.a.SendLike(f.b, PresetID, req); code != "LIKE_ACCEPTED" {
				t.Fatal(code)
			}
		}
		click(1)
		click(2)
		seen := make(chan *pb.InteractionBatch, 3)
		f.c.Interactions.Deliver = func(b *pb.InteractionBatch, _ <-chan struct{}) { seen <- b }
		pause, resume := make(chan *uint64, 1), make(chan struct{})
		done := make(chan Result, 1)
		go func() {
			done <- f.a.Apply(f.c, Command{Action: Join, RoomID: PresetID}, func(r Result) { pause <- r.LikeTotal; <-resume })
		}()
		base := <-pause
		click(3)
		time.Sleep(101 * time.Millisecond)
		synctest.Wait()
		early := len(seen)
		close(resume)
		<-done
		synctest.Wait()
		if base == nil || *base != 2 || early != 0 || len(seen) != 1 {
			t.Fatalf("base=%v early=%d delivered=%d", base, early, len(seen))
		}
		b := <-seen
		if b.GetLikes().GetDelta() != 1 || b.GetLikes().GetTotal() != 3 || b.JoinedRevision != 3 {
			t.Fatal(b)
		}
		again := act(f.a, f.c, Join, "repeat", "")
		if again.LikeTotal == nil || *again.LikeTotal != 3 || again.Changed {
			t.Fatal(again)
		}
		click(4)
		act(f.a, f.c, Leave, "bye", "")
		joined := act(f.a, f.c, Join, "new", "")
		if joined.LikeTotal == nil || *joined.LikeTotal != 4 {
			t.Fatal(joined)
		}
		time.Sleep(101 * time.Millisecond)
		synctest.Wait()
		if len(seen) != 0 {
			t.Fatal("replayed old likes")
		}
	})
}
func TestRankMembershipAC04AC07AC11(t *testing.T) {
	f := newMicFixture(t, true)
	a := f.a
	join := act(a, f.b, Join, "enter", "")
	read := func(p *Peer, n uint64) uint64 {
		t.Helper()
		ac, code := a.interactions.Rank(p.User, &p.Interactions, PresetID, "L1", n)
		if code != "" {
			t.Fatal(code)
		}
		return ac.Board.Expected()
	}
	if read(f.b, join.Roster.Revision) != 0 {
		t.Fatal("observer")
	}
	sendEvent(a, grantWatch(takeJob(t, a)))
	act(a, f.b, Join, "repeat", "")
	m := &pb.Like{JoinedRevision: 2, LiveId: "L1", EventId: make([]byte, 16)}
	if a.SendLike(f.b, PresetID, m) != "LIKE_ACCEPTED" {
		t.Fatal("like")
	}
	act(a, f.b, Leave, "bye", "")
	if read(f.host, 1) != 1 {
		t.Fatal("score lost on leave")
	}
	if takeJob(t, a).Action != RevokeWatch {
		t.Fatal("watch not revoked")
	}
	f.watch(t, f.b)
	n := act(a, f.b, Join, "repeat", "").Roster.Revision
	if _, code := a.Rank(f.b, PresetID, &pb.GetRoomRank{LiveId: "L1", JoinedRevision: 2}); code != "STALE_MEMBERSHIP" {
		t.Fatal(code)
	}
	sendEvent(a, micGrant(f.reserve(t)))
	if f.seatView().GetUserId() != "B" {
		t.Fatal("guest")
	}
	chat := &pb.SendChat{LiveId: "L1", JoinedRevision: n, Text: "guest", EventId: make([]byte, 16)}
	if a.SendChat(f.b, PresetID, chat) != "CHAT_ACCEPTED" || read(f.b, n) != 4 {
		t.Fatal("lost score on mic")
	}
	act(a, f.host, Stop, "end", "L1")
	if _, code := a.interactions.Rank("A", &f.host.Interactions, PresetID, "L1", 1); code != "LIVE_NOT_ACTIVE" {
		t.Fatal(code)
	}
}
