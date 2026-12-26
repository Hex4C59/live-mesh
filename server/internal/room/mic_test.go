package room

import (
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	pb "github.com/Hex4C59/live-mesh/generated/go/client/v1"
)

type micFixture struct {
	a          *Actor
	host, b, c *Peer
	rtc        atomic.Bool
	mu         sync.Mutex
	updates    map[string][]Update
}

func (f *micFixture) peer(user string) *Peer {
	return &Peer{User: user, Notify: func(u Update) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.updates[user] = append(f.updates[user], u)
	}}
}

func (f *micFixture) events(user string) []Update {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Update(nil), f.updates[user]...)
}

func newMicFixture(t *testing.T, enabled bool) *micFixture {
	t.Helper()
	f := &micFixture{a: newTestActor(), updates: map[string][]Update{}}
	f.rtc.Store(enabled)
	f.a.supportsRTC = f.rtc.Load
	go func() { f.a.run(); close(f.a.stopped) }()
	t.Cleanup(func() { f.a.Close() })
	f.host = f.peer("A")
	f.b = f.peer("B")
	f.c = f.peer("C")
	pub := prepare(t, f.a, f.host)
	sendEvent(f.a, readyEvent(pub))
	waitIdle(f.a)
	return f
}

func (f *micFixture) watch(t *testing.T, p *Peer) {
	act(f.a, p, Join, "join", "")
	sendEvent(f.a, grantWatch(takeJob(t, f.a)))
	waitIdle(f.a)
	act(f.a, p, Join, "again", "")
}

func (f *micFixture) mic(p *Peer, action Action, id, q string) Result {
	cmd := Command{Action: action, RequestID: id, RoomID: PresetID, LiveID: "L1", Target: q}
	if action == ApplyMic || action == ApproveMic || action == RejectMic || action == LeaveMic {
		cmd.CommandID = testCommandID(p.User, id)
	}
	return f.a.Apply(p, cmd, nil)
}

func TestMicEligibilityAC02AC03(t *testing.T) {
	f := newMicFixture(t, false)
	test := func(p *Peer, key, want string) {
		t.Helper()
		if got := f.mic(p, ApplyMic, key, ""); got.Code != want || got.Mic != nil {
			t.Fatalf("want %s got %+v", want, got)
		}
	}
	test(f.b, "outside", "NOT_IN_ROOM")
	test(f.host, "host", "VIEWER_REQUIRED")
	act(f.a, f.b, Join, "j", "")
	test(f.b, "waiting", "WATCH_REQUIRED")
	job := takeJob(t, f.a)
	sendEvent(f.a, grantWatch(job))
	test(f.b, "off", "RTC_UNSUPPORTED")
	if act(f.a, f.b, QueryWatch, "watch", job.WatchID).Watch.GetState() != pb.WatchState_WATCH_GRANTED || len(f.a.jobs) > 0 {
		t.Fatal("watch affected")
	}
	act(f.a, f.host, Stop, "end", "L1")
	test(f.b, "late", "LIVE_NOT_ACTIVE")
}

func TestMicApplyAC01(t *testing.T) {
	f := newMicFixture(t, true)
	f.watch(t, f.b)
	f.watch(t, f.c)
	before := len(f.events("C"))
	r := f.mic(f.b, ApplyMic, "first", "")
	if r.Mic.GetApplicationId() != "Q1" || r.Mic.GetState() != pb.MicState_MIC_WAITING || len(f.a.jobs) > 0 || len(f.events("C")) != before {
		t.Fatalf("apply %+v", r)
	}
	messages := f.events("A")
	if q := messages[len(messages)-1].Requested; q.GetStatus().GetApplicationId() != "Q1" || q.GetJoinedRevision() != 1 {
		t.Fatal("missing private notice")
	}
}

func TestMicDecisionAC06AC07(t *testing.T) {
	for _, reject := range []bool{true, false} {
		f := newMicFixture(t, true)
		f.watch(t, f.b)
		f.watch(t, f.c)
		f.mic(f.b, ApplyMic, "apply", "")
		for _, op := range []Action{ApproveMic, RejectMic, LeaveMic} {
			if r := f.mic(f.c, op, "bad", "Q1"); r.Mic != nil || r.Code == "MIC_STATUS" {
				t.Fatal("C saw details")
			}
		}
		if r := f.a.Apply(f.host, Command{Action: ApproveMic, RoomID: PresetID, LiveID: "wrong", Target: "Q1", RequestID: "bad", CommandID: testCommandID(f.host.User, "bad")}, nil); r.Mic != nil {
			t.Fatal("wrong live")
		}
		p, op, reason := f.b, LeaveMic, "WITHDRAWN"
		if reject {
			p, op, reason = f.host, RejectMic, "REJECTED"
		}
		r := f.mic(p, op, "end", "Q1")
		if r.Mic.GetReason() != reason || r.Mic.GetState() != pb.MicState_MIC_ENDED {
			t.Fatalf("end %+v", r)
		}
		if late := f.mic(f.host, ApproveMic, "late", "Q1"); late.Code != "MIC_CLOSED" || len(f.a.jobs) != 0 {
			t.Fatal("stale decision")
		}
		if f.mic(f.b, ApplyMic, "next", "").Mic.GetApplicationId() != "Q2" {
			t.Fatal("cannot reapply")
		}
	}
}

func TestMicExpiryAC08(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newMicFixture(t, true)

		f.watch(t, f.b)
		f.mic(f.b, ApplyMic, "apply", "")
		n := len(f.events("B"))
		time.Sleep(30*time.Second - time.Nanosecond)
		synctest.Wait()
		if len(f.events("B")) != n {
			t.Fatal("expired early")
		}
		time.Sleep(time.Nanosecond)
		synctest.Wait()
		if len(f.events("B")) != n+1 || f.events("B")[n].Updated.GetStatus().GetReason() != "APPROVAL_TIMEOUT" {
			t.Fatal("did not expire while idle")
		}
		if f.mic(f.host, ApproveMic, "a", "Q1").Code != "MIC_CLOSED" {
			t.Fatal("accepted at deadline")
		}
	})
}

func TestMicReplayAC09(t *testing.T) {
	f := newMicFixture(t, true)
	f.watch(t, f.b)
	f.mic(f.b, ApplyMic, "one", "")
	n := len(f.events("A"))
	if f.mic(f.b, ApplyMic, "one", "").Mic.GetApplicationId() != "Q1" || len(f.events("A")) != n {
		t.Fatal("not idempotent")
	}
	if f.mic(f.b, ApplyMic, "two", "").Code != "MIC_EXISTS" {
		t.Fatal("duplicate")
	}
	f.mic(f.host, RejectMic, "decide", "Q1")
	if f.mic(f.host, ApproveMic, "decide", "Q1").Code != "REQUEST_CONFLICT" || act(f.a, f.host, Start, "decide", "").Code != "REQUEST_CONFLICT" {
		t.Fatal("request collision")
	}
	if f.mic(f.host, RejectMic, "decide", "Q1").Mic.GetReason() != "REJECTED" {
		t.Fatal("missing receipt")
	}
}

func TestMicLastSeatAC10AC11(t *testing.T) {
	for _, first := range []string{"Q1", "Q2", ""} {
		f := newMicFixture(t, true)
		f.watch(t, f.b)
		f.watch(t, f.c)
		f.mic(f.b, ApplyMic, "b", "")
		f.mic(f.c, ApplyMic, "c", "")
		results := make(chan Result, 2)
		approve := func(id string) { results <- f.mic(f.host, ApproveMic, "decide"+id, id) }
		if first == "" {
			go approve("Q1")
			go approve("Q2")
		} else if first == "Q1" {
			approve("Q1")
			approve("Q2")
		} else {
			approve("Q2")
			approve("Q1")
		}
		r1, r2 := <-results, <-results
		if r2.Mic.GetState() == pb.MicState_MIC_RESERVED {
			r1, r2 = r2, r1
		}
		waitJobs(t, f.a, 1)
		if r1.Mic.GetState() != pb.MicState_MIC_RESERVED || r2.Mic.GetReason() != "MIC_FULL" || len(f.a.jobs) != 1 {
			t.Fatalf("overbooked or missing grant: %+v %+v", r1, r2)
		}
		if first != "" && r1.Mic.ApplicationId != first {
			t.Fatal("wrong winner")
		}
		if f.mic(f.host, ApproveMic, "decide"+r1.Mic.ApplicationId, r1.Mic.ApplicationId).Mic.GetState() != pb.MicState_MIC_RESERVED || len(f.a.jobs) != 1 {
			t.Fatal("retried grant")
		}
		if f.mic(f.host, RejectMic, "reverse", r1.Mic.ApplicationId).Code != "MIC_CLOSED" {
			t.Fatal("decision reversed")
		}
	}
	f := newMicFixture(t, true)
	f.watch(t, f.b)
	f.mic(f.b, ApplyMic, "apply", "")
	f.rtc.Store(false)
	if f.mic(f.host, ApproveMic, "a", "Q1").Mic.GetReason() != "RTC_UNSUPPORTED" || len(f.a.jobs) != 0 {
		t.Fatal("capability not rechecked")
	}
}

func TestMicReserveCapacityAC28(t *testing.T) {
	f := newMicFixture(t, true)
	f.watch(t, f.b)
	f.mic(f.b, ApplyMic, "b", "")
	for len(f.a.jobs) < cap(f.a.jobs)-3 {
		f.a.jobs <- MediaJob{}
	}
	if f.mic(f.host, ApproveMic, "a", "Q1").Mic.GetReason() != "MIC_BUSY" {
		t.Fatal("consumed cleanup slot")
	}
	act(f.a, f.b, Leave, "leave", "")
	act(f.a, f.host, Stop, "stop", "L1")
	waitJobs(t, f.a, cap(f.a.jobs)-1)
	if len(f.a.jobs) != cap(f.a.jobs)-1 {
		t.Fatal("missing cleanup")
	}
}

func (f *micFixture) reserve(t *testing.T) MediaJob {
	t.Helper()
	if f.mic(f.b, ApplyMic, "apply", "").Mic.GetState() != pb.MicState_MIC_WAITING {
		t.Fatal("not waiting")
	}
	if f.mic(f.host, ApproveMic, "yes", "Q1").Mic.GetState() != pb.MicState_MIC_RESERVED {
		t.Fatal("not reserved")
	}
	return takeJob(t, f.a)
}

func micGrant(j MediaJob) MediaEvent {
	return MediaEvent{Job: j, Result: Granted, Reference: j.Reference,
		Access: "mic-private", SubscribeAccess: "mic-subscribe"}
}

func (f *micFixture) seatView() *pb.MicChanged { return act(f.a, f.host, Join, "same", "").Seat }

func TestMicConfirmAC12AC21AC23(t *testing.T) {
	f := newMicFixture(t, true)
	f.watch(t, f.b)
	f.watch(t, f.c)
	j := f.reserve(t)
	wrong := micGrant(j)
	wrong.Job.LiveID = "old"
	sendEvent(f.a, wrong)
	wrong = micGrant(j)
	wrong.Access = ""
	sendEvent(f.a, wrong)
	if v := f.seatView(); v.GetUserId() != "" || v.GetRevision() != 1 {
		t.Fatal("missing initial empty seat")
	}
	sendEvent(f.a, micGrant(j))
	sendEvent(f.a, micGrant(j))
	if v := f.seatView(); v.GetUserId() != "B" || v.Revision != 2 {
		t.Fatal("missing active guest")
	}
	for _, id := range []string{"A", "B", "C"} {
		broadcasts, grants, subscribes := 0, 0, 0
		for _, u := range f.events(id) {
			if u.Seat != nil {
				broadcasts++
			}
			if u.Updated.GetAccess() != "" {
				grants++
				if u.Invalid == nil || u.Updated.Access != "mic-private" || u.Updated.SubscribeAccess != "" {
					t.Fatal("invalid guest delivery")
				}
			}
			if u.Updated.GetSubscribeAccess() != "" {
				if broadcasts != 1 || u.Seq != 0 || u.Updated.Status.GetState() != pb.MicState_MIC_ACTIVE || u.Updated.Status.GetUserId() != "B" {
					t.Fatal("host needs the matching public seat before the private subscription")
				}
				subscribes++
				if u.Invalid == nil || u.Updated.SubscribeAccess != "mic-subscribe" || u.Updated.Access != "" {
					t.Fatal("invalid host subscribe delivery")
				}
			}
		}
		wantGrants, wantSubscribes := 0, 0
		if id == "B" {
			wantGrants = 1
		}
		if id == "A" {
			wantSubscribes = 1
		}
		if broadcasts != 1 || grants != wantGrants || subscribes != wantSubscribes {
			t.Fatalf("%s broadcasts=%d grants=%d subscribes=%d", id, broadcasts, grants, subscribes)
		}
	}
}

func TestMicDeniedAC13(t *testing.T) {
	f := newMicFixture(t, true)
	f.watch(t, f.b)
	f.watch(t, f.c)
	j := f.reserve(t)
	if f.mic(f.c, ApplyMic, "try", "").Code != "MIC_FULL" {
		t.Fatal("no hold")
	}
	sendEvent(f.a, MediaEvent{Job: j, Result: MicDenied, Reference: j.Reference})
	if f.mic(f.c, ApplyMic, "next", "").Mic.GetApplicationId() != "Q2" || len(f.a.jobs) > 0 || f.seatView().Revision != 1 {
		t.Fatal("denial stuck")
	}
}

func TestMicDeadlineAC14(t *testing.T) {
	for _, delay := range []time.Duration{5*time.Second - time.Nanosecond, 5 * time.Second, 6 * time.Second} {
		synctest.Test(t, func(t *testing.T) {
			f := newMicFixture(t, true)
			f.watch(t, f.b)
			j := f.reserve(t)
			time.Sleep(delay)
			sendEvent(f.a, micGrant(j))
			v := f.seatView()
			if delay < 5*time.Second {
				if v.GetUserId() != "B" {
					t.Fatal("early timeout")
				}
				return
			}
			if v.GetRevision() != 1 || takeJob(t, f.a).Action != RevokeMic || len(f.a.jobs) > 0 {
				t.Fatal("late result restored grant")
			}
			if f.mic(f.b, ApplyMic, "again", "").Mic.GetApplicationId() != "Q2" {
				t.Fatal("seat stuck")
			}
		})
	}
}

func TestMicDeliveryAC15AC27(t *testing.T) {
	f := newMicFixture(t, true)
	f.watch(t, f.b)
	f.watch(t, f.c)
	j := f.reserve(t)
	sendEvent(f.a, micGrant(j))
	f.seatView()
	var watch, mic <-chan struct{}
	for _, u := range f.events("B") {
		if u.Watch.GetAccess() != "" {
			watch = u.Invalid
		}
		if u.Updated.GetAccess() != "" {
			mic = u.Invalid
		}
	}
	if watch == nil || mic == nil {
		t.Fatal("missing delivery")
	}
	select {
	case <-watch:
		t.Fatal("grant cancelled watch")
	case <-mic:
		t.Fatal("invalid grant")
	default:
	}
	r := f.mic(f.b, LeaveMic, "bye", "Q1")
	if r.Mic.GetReason() != "LEFT" {
		t.Fatal("did not leave")
	}
	select {
	case <-mic:
	default:
		t.Fatal("stale mic queued")
	}
	select {
	case <-watch:
		t.Fatal("watch cancelled")
	default:
	}
}

func TestMicLeaveAC09AC15(t *testing.T) {
	for _, active := range []bool{true, false} {
		f := newMicFixture(t, true)
		f.watch(t, f.b)
		j := f.reserve(t)
		revision := uint64(1)
		if active {
			sendEvent(f.a, micGrant(j))
			revision = 3
		}
		for range 2 {
			if r := f.mic(f.host, LeaveMic, "remove", "Q1"); r.Mic.GetReason() != "REMOVED" {
				t.Fatalf("remove %+v", r)
			}
		}
		sendEvent(f.a, micGrant(j))
		if seat := f.seatView(); seat.UserId != "" || seat.Revision != revision || takeJob(t, f.a).Action != RevokeMic || len(f.a.jobs) != 0 {
			t.Fatal("release effects")
		}
	}
}

func TestMicDisconnectAC16(t *testing.T) {
	for _, phase := range []string{"waiting", "reserved", "active"} {
		for _, lost := range []bool{true, false} {
			f := newMicFixture(t, true)
			f.watch(t, f.b)
			f.watch(t, f.c)
			if phase == "waiting" {
				f.mic(f.b, ApplyMic, "b", "")
			} else {
				j := f.reserve(t)
				if phase == "active" {
					sendEvent(f.a, micGrant(j))
				}
			}
			var exit Departure
			if lost {
				exit.LostAt = time.Now()
			}
			f.a.Detach(f.b, exit)
			waitIdle(f.a)
			wantMic, wantWatch := phase != "waiting", !lost
			wantCount := 0
			if wantMic {
				wantCount++
			}
			if wantWatch {
				wantCount++
			}
			var gotMic, gotWatch bool
			for range wantCount {
				switch takeJob(t, f.a).Action {
				case RevokeMic:
					gotMic = true
				case RevokeWatch:
					gotWatch = true
				}
			}
			if gotMic != wantMic || gotWatch != wantWatch {
				t.Fatalf("wrong cleanup: mic=%v(want %v) watch=%v(want %v)", gotMic, wantMic, gotWatch, wantWatch)
			}
			if f.mic(f.c, ApplyMic, "c", "").Mic.GetApplicationId() != "Q2" || f.mic(f.host, ApproveMic, "allow", "Q2").Mic.GetState() != pb.MicState_MIC_RESERVED {
				t.Fatal("C blocked")
			}
			sendEvent(f.a, micGrant(takeJob(t, f.a)))
			back := f.peer("B")
			act(f.a, back, Join, "join", "")
			w := takeJob(t, f.a)
			if (w.Action == RenewWatch) != lost {
				t.Fatal("watch recovery")
			}
			if f.mic(back, ApplyMic, "early", "").Code != "WATCH_REQUIRED" {
				t.Fatal("no renewed watch")
			}
			sendEvent(f.a, grantWatch(w))
			f.a.Detach(f.b, exit)
			if f.mic(back, ApplyMic, "again", "").Code != "MIC_FULL" || f.seatView().GetUserId() != "C" {
				t.Fatal("restored wrong guest")
			}
			f.mic(f.c, LeaveMic, "leave", "Q2")
			if f.mic(back, ApplyMic, "fresh", "").Mic.GetApplicationId() != "Q3" {
				t.Fatal("missing fresh application")
			}
		}
	}
}

func TestMicHostAwayAC17(t *testing.T) {
	for _, active := range []bool{false, true} {
		f := newMicFixture(t, true)
		f.watch(t, f.b)
		f.watch(t, f.c)
		f.mic(f.c, ApplyMic, "waiting", "")
		f.mic(f.b, ApplyMic, "apply", "")
		f.mic(f.host, ApproveMic, "yes", "Q2")
		j := takeJob(t, f.a)
		if active {
			sendEvent(f.a, micGrant(j))
		}
		act(f.a, f.host, Leave, "out", "")
		if f.mic(f.c, ApplyMic, "again", "").Code != "HOST_ABSENT" {
			t.Fatal("accepted while absent")
		}
		sendEvent(f.a, micGrant(j))
		r := act(f.a, f.host, Join, "back", "")
		if (r.Seat.GetUserId() == "B") != active || r.Live.GetPhase() != pb.LivePhase_LIVE || f.mic(f.host, ApproveMic, "old", "Q1").Code != "MIC_CLOSED" {
			t.Fatal("wrong absence behavior")
		}
		if active {
			list := f.events("A")
			if x := list[len(list)-1].Updated; x.GetStatus().GetApplicationId() != "Q2" || x.Access != "" || x.SubscribeAccess != "" || x.JoinedRevision != r.Roster.Revision {
				t.Fatal("missing management state")
			}
		}
	}
}

func TestMicStopAC18(t *testing.T) {
	for _, confirmed := range []bool{true, false} {
		f := newMicFixture(t, true)
		f.watch(t, f.b)
		j := f.reserve(t)
		if confirmed {
			sendEvent(f.a, micGrant(j))
		}
		for range 2 {
			act(f.a, f.host, Stop, "stop", "L1")
		}
		if takeJob(t, f.a).Action != RevokeLive || len(f.a.jobs) != 0 {
			t.Fatal("expected one shared revoke")
		}
		act(f.a, f.host, Start, "start2", "")
		pub := takeJob(t, f.a)
		sendEvent(f.a, MediaEvent{Job: pub, Result: Granted, Reference: "stream", Access: "publish"})
		sendEvent(f.a, readyEvent(pub))
		f.seatView()
		sendEvent(f.a, grantWatch(takeJob(t, f.a)))
		sendEvent(f.a, micGrant(j))
		if seat := f.seatView(); seat.LiveId != "L2" || seat.UserId != "" || seat.Revision != 1 {
			t.Fatal("old seat")
		}
		r := f.a.Apply(f.b, Command{Action: ApplyMic, RoomID: PresetID, LiveID: "L2", RequestID: "next", CommandID: testCommandID(f.b.User, "next")}, nil)
		if r.Mic.GetApplicationId() != "Q2" {
			t.Fatal("old application survived")
		}
	}
}

func TestMicHistoryAC19AC20(t *testing.T) {
	for _, whole := range []bool{false, true} {
		for _, deny := range []bool{false, true} {
			synctest.Test(t, func(t *testing.T) {
				f := newMicFixture(t, true)
				f.watch(t, f.b)
				f.watch(t, f.c)
				j := f.reserve(t)
				sendEvent(f.a, micGrant(j))
				if whole {
					act(f.a, f.host, Stop, "stop", "L1")
				} else {
					f.mic(f.b, LeaveMic, "left", "Q1")
				}
				r := takeJob(t, f.a)
				query := func(p *Peer) *pb.MicStatus { return act(f.a, p, QueryMic, "lookup", "Q1").Mic }
				if query(f.c) != nil || act(f.a, f.c, QueryMic, "other", "missing").Code != "MIC_NOT_FOUND" {
					t.Fatal("history leaked")
				}
				if !whole {
					f.mic(f.b, ApplyMic, "next", "")
				}
				if query(f.b).GetRevoke() != pb.OperationState_PROCESSING {
					t.Fatal("no processing result")
				}
				if deny {
					sendEvent(f.a, MediaEvent{Job: r, Result: RevokeDenied})
				}
				time.Sleep(5 * time.Second)
				pending, final := pb.OperationState_PENDING, pb.OperationState_SUCCEEDED
				if deny {
					pending, final = pb.OperationState_FAILED, pb.OperationState_FAILED
				}
				if query(f.host).GetRevoke() != pending {
					t.Fatal("wrong pending result")
				}
				sendEvent(f.a, MediaEvent{Job: r, Result: Revoked})
				if q := query(f.b); q.GetRevoke() != final || q.State != pb.MicState_MIC_ENDED || deny != (q.RevokeReason == "REVOKE_DENIED") {
					t.Fatal("wrong final result")
				}
				if !whole && act(f.a, f.b, QueryMic, "current", "Q2").Mic.GetState() != pb.MicState_MIC_WAITING {
					t.Fatal("overwrote new record")
				}
			})
		}
	}
}

func TestMicEligibilityChangesAC02AC08AC11(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newMicFixture(t, true)
		act(f.a, f.b, Join, "join", "")
		j := takeJob(t, f.a)
		sendEvent(f.a, MediaEvent{Job: j, Reference: j.Reference, Result: WatchDenied})
		if f.mic(f.b, ApplyMic, "denied", "").Code != "WATCH_REQUIRED" {
			t.Fatal("denied watch admitted")
		}
		act(f.a, f.b, Leave, "leave", "")
		f.watch(t, f.b)
		f.mic(f.b, ApplyMic, "first", "")
		act(f.a, f.b, Leave, "exit", "")
		if takeJob(t, f.a).Action != RevokeWatch || f.mic(f.host, ApproveMic, "stale", "Q1").Code != "MIC_CLOSED" {
			t.Fatal("approved departed viewer")
		}
		f.watch(t, f.b)
		f.mic(f.b, ApplyMic, "again", "")
		time.Sleep(30*time.Second - time.Nanosecond)
		if f.mic(f.host, ApproveMic, "on-time", "Q2").Mic.GetState() != pb.MicState_MIC_RESERVED {
			t.Fatal("closed before deadline")
		}
	})
}

func TestMicOldResultsAC18AC20(t *testing.T) {
	f := newMicFixture(t, true)
	f.watch(t, f.b)
	f.watch(t, f.c)
	j := f.reserve(t)
	sendEvent(f.a, micGrant(j))
	f.mic(f.b, LeaveMic, "exit", "Q1")
	old := takeJob(t, f.a)
	f.mic(f.b, ApplyMic, "one", "")
	f.mic(f.c, ApplyMic, "two", "")
	f.mic(f.host, ApproveMic, "approve", "Q2")
	stale := takeJob(t, f.a)
	act(f.a, f.host, Stop, "shut", "L1")
	stop := takeJob(t, f.a)
	if len(f.a.jobs) != 0 || stop.Action != RevokeLive {
		t.Fatal("unexpected revoke")
	}
	act(f.a, f.host, Start, "new", "")
	pub := takeJob(t, f.a)
	sendEvent(f.a, MediaEvent{Job: pub, Result: Granted, Reference: "stream", Access: "secret"})
	sendEvent(f.a, readyEvent(pub))
	f.seatView()
	for range 2 {
		sendEvent(f.a, grantWatch(takeJob(t, f.a)))
	}
	f.a.Apply(f.c, Command{Action: ApplyMic, RoomID: PresetID, LiveID: "L2", RequestID: "again", CommandID: testCommandID(f.c.User, "again")}, nil)
	f.a.Apply(f.host, Command{Action: ApproveMic, RoomID: PresetID, LiveID: "L2", Target: "Q4", RequestID: "other", CommandID: testCommandID(f.host.User, "other")}, nil)
	sendEvent(f.a, micGrant(takeJob(t, f.a)))
	sendEvent(f.a, micGrant(stale))
	sendEvent(f.a, MediaEvent{Job: stop, Result: RevokeDenied})
	sendEvent(f.a, MediaEvent{Job: old, Result: Revoked})
	if f.mic(f.host, LeaveMic, "stale-remove", "Q2").Code != "MIC_CLOSED" {
		t.Fatal("removed new guest")
	}
	if f.mic(f.host, ApproveMic, "stale-approve", "Q3").Code != "MIC_CLOSED" {
		t.Fatal("still waiting")
	}
	if act(f.a, f.b, QueryMic, "old", "Q1").Mic.GetRevoke() != pb.OperationState_SUCCEEDED || act(f.a, f.b, QueryMic, "stopped", "Q2").Mic.GetRevoke() != pb.OperationState_FAILED {
		t.Fatal("revocations not isolated")
	}
	if v := f.seatView(); v.GetLiveId() != "L2" || v.GetUserId() != "C" || v.Revision != 2 {
		t.Fatal("wrong new seat")
	}
}
