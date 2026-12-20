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
		a.events <- readyEvent(pub)
		if act(a, viewer, Join, "live", "").Live.GetPhase() != pb.LivePhase_LIVE {
			t.Fatal("not live")
		}
		a.events <- grantWatch(takeJob(t, a))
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
	f.a.events <- denied
	join(f.b)
	check(f.b, j, 1, "WATCH_REQUIRED")
	f.a.events <- grantWatch(job)
	join(f.b)
	check(f.b, j, 1, "WATCH_REQUIRED")
	act(f.a, f.b, Leave, "bye", "")
	j = join(f.b)
	f.a.events <- grantWatch(takeJob(t, f.a))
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
	f.a.events <- grantWatch(renew)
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
