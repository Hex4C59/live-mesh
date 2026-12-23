package room

import (
	"testing"
	"testing/synctest"
	"time"

	pb "github.com/Hex4C59/live-mesh/generated/go/client/v1"
)

func TestChatAccessAC02AC03AC04AC09AC12(t *testing.T) {
	f := newMicFixture(t, true)
	send := func(p *Peer, j uint64, k byte, want string) {
		t.Helper()
		id := make([]byte, 16)
		id[0] = k
		got := f.a.SendChat(p, PresetID, &pb.SendChat{LiveId: "L1", JoinedRevision: j, EventId: id, Text: "大家好！"})
		if got != want {
			t.Fatalf("%s join=%d got %s want %s", p.User, j, got, want)
		}
	}
	join := func(p *Peer) uint64 { return act(f.a, p, Join, "enter", "").Roster.Revision }
	j := join(f.b)
	job := takeJob(t, f.a)
	send(f.b, j, 1, "WATCH_REQUIRED")
	send(f.host, 1, 1, "CHAT_ACCEPTED")
	sendEvent(f.a, grantWatch(job))
	join(f.b)
	for n := byte(1); n <= 3; n++ {
		send(f.b, j, n, "CHAT_ACCEPTED")
	}
	f.a.Detach(f.b, Departure{LostAt: time.Now()})
	old := f.b
	f.b = f.peer("B")
	j2 := join(f.b)
	renew := takeJob(t, f.a)
	if renew.Action != RenewWatch {
		t.Fatal("expected renewal")
	}
	send(old, j2, 1, "NOT_IN_ROOM")
	send(f.b, j, 1, "STALE_MEMBERSHIP")
	send(f.b, j2, 1, "WATCH_REQUIRED")
	sendEvent(f.a, grantWatch(renew))
	join(f.b)
	send(f.b, j2, 1, "CHAT_DUPLICATE")
	send(f.b, j2, 4, "CHAT_RATE_LIMITED")
	f.watch(t, f.c)
	act(f.a, f.host, Leave, "bye", "")
	send(f.c, 5, 2, "CHAT_ACCEPTED")
	join(f.host)
	act(f.a, f.host, Stop, "end", "L1")
	send(f.b, j2, 1, "LIVE_NOT_ACTIVE")
}

func TestChatUnderPressureAC02AC09AC22(t *testing.T) {
	f := newMicFixture(t, false)
	p := f.b
	join := func() uint64 { return act(f.a, p, Join, "j", "").Roster.Revision }
	j := join()
	denied := grantWatch(takeJob(t, f.a))
	denied.Result = WatchDenied
	sendEvent(f.a, denied)
	join()
	m := &pb.SendChat{LiveId: "L1", JoinedRevision: j, EventId: make([]byte, 16), Text: "a"}
	if f.a.SendChat(p, PresetID, m) != "WATCH_REQUIRED" {
		t.Fatal("denied")
	}
	act(f.a, p, Leave, "bye", "")
	m.JoinedRevision = join()
	sendEvent(f.a, grantWatch(takeJob(t, f.a)))
	join()
	blocked, release := make(chan struct{}), make(chan struct{})
	go f.a.Apply(p, Command{Action: Join, RoomID: PresetID}, func(Result) { close(blocked); <-release })
	<-blocked
	var drained chan Result
	for len(f.a.commands) < cap(f.a.commands) {
		drained = make(chan Result, 1)
		f.a.commands <- command{peer: p, Command: Command{Action: Join, RoomID: PresetID}, done: drained}
	}
	code := f.a.SendChat(p, PresetID, m)
	likeCode := f.a.SendLike(p, PresetID, &pb.Like{LiveId: m.LiveId, JoinedRevision: m.JoinedRevision, EventId: m.EventId})
	busy := act(f.a, p, Join, "other", "")
	close(release)
	<-drained
	if likeCode != "LIKE_ACCEPTED" {
		t.Fatal(likeCode)
	}
	if code != "CHAT_ACCEPTED" || busy.Code != "ROOM_BUSY" {
		t.Fatal(code, busy)
	}
	act(f.a, p, Leave, "bye", "")
	if job := takeJob(t, f.a); job.Action != RevokeWatch {
		t.Fatalf("expected revoke: %v", job.Action)
	}
	m.JoinedRevision = join()
	job := takeJob(t, f.a)
	if job.Action != RequestWatch {
		t.Fatal(job.Action)
	}
	sendEvent(f.a, grantWatch(job))
	join()
	if f.a.SendChat(p, PresetID, m) != "CHAT_DUPLICATE" {
		t.Fatal("lost same-live event")
	}
	if act(f.a, f.host, Stop, "stop", "L1").Operation == nil {
		t.Fatal("stop")
	}
}

// Send as soon as a client can observe LIVE or the arrival of a new viewer.
func TestChatAtNotificationAC02AC11(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := controlledActor()
		defer a.Close()
		host, viewer := &Peer{User: "A"}, &Peer{User: "C"}
		seen := make(chan *pb.InteractionBatch, 2)
		viewer.Interactions.Deliver = func(b *pb.InteractionBatch, _ <-chan struct{}) { seen <- b }
		host.Notify = func(u Update) {
			var text string
			switch {
			case u.Live.GetPhase() == pb.LivePhase_LIVE:
				text = "开播"
			case len(u.Roster.GetMembers()) == 2:
				text = "欢迎"
			default:
				return
			}
			id := make([]byte, 16)
			copy(id, text)
			if code := a.SendChat(host, PresetID, &pb.SendChat{LiveId: "L1", JoinedRevision: 1, EventId: id, Text: text}); code != "CHAT_ACCEPTED" {
				t.Errorf("on %s: %s", text, code)
			}
		}
		pub := prepare(t, a, host)
		sendEvent(a, readyEvent(pub))
		act(a, viewer, Join, "viewer", "")
		time.Sleep(51 * time.Millisecond)
		synctest.Wait()
		select {
		case b := <-seen:
			if len(b.Chats) != 1 || b.Chats[0].Text != "欢迎" {
				t.Fatalf("wrong first batch: %v", b)
			}
		default:
			t.Fatal("viewer missed the greeting sent at roster notification")
		}
	})
}

func TestChatWaitsForLiveSnapshotAC11(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := controlledActor()
		defer a.Close()
		host := &Peer{User: "A"}
		delivered := make(chan struct{}, 1)
		host.Interactions.Deliver = func(*pb.InteractionBatch, <-chan struct{}) { delivered <- struct{}{} }
		notifying, resume := make(chan struct{}), make(chan struct{})
		host.Notify = func(u Update) {
			if u.Live.GetPhase() == pb.LivePhase_LIVE {
				close(notifying)
				<-resume
			}
		}
		pub := prepare(t, a, host)
		a.events <- readyEvent(pub)
		<-notifying
		code := a.SendChat(host, PresetID, &pb.SendChat{LiveId: "L1", JoinedRevision: 1, EventId: make([]byte, 16), Text: "开播"})
		time.Sleep(51 * time.Millisecond)
		synctest.Wait()
		early := len(delivered)
		close(resume)
		synctest.Wait()
		if early > 0 || code != "CHAT_ACCEPTED" || len(delivered) != 1 {
			t.Fatalf("snapshot pending: %d, result: %s, total deliveries: %d", early, code, len(delivered))
		}
	})
}
