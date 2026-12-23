package room

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	pb "github.com/Hex4C59/live-mesh/generated/go/client/v1"
	"google.golang.org/protobuf/proto"
)

func testCommandID(user, reqID string) string {
	sum := sha256.Sum256([]byte(user + ":" + reqID))
	return hex.EncodeToString(sum[:16])
}

func act(a *Actor, p *Peer, action Action, id, target string) Result {
	cmd := Command{Action: action, RoomID: PresetID, RequestID: id, Target: target}
	if action == Start || action == Stop || action == ApplyMic || action == ApproveMic || action == RejectMic || action == LeaveMic {
		cmd.CommandID = testCommandID(p.User, id)
	}
	return a.Apply(p, cmd, nil)
}

func TestLiveAdmissionAC01AC03AC19(t *testing.T) {
	a := controlledActor()
	defer a.Close()
	var out []Update
	host := &Peer{User: "A", Notify: func(u Update) { out = append(out, u) }}
	viewer := &Peer{User: "B"}
	if act(a, host, Start, "h", "").Code != "NOT_IN_ROOM" {
		t.Fatal("not in room")
	}
	act(a, viewer, Join, "v", "")
	if act(a, viewer, Start, "v1", "").Code != "HOST_REQUIRED" {
		t.Fatal("not owner")
	}
	r := act(a, host, Join, "j", "")
	if r.Live != nil || len(out) != 0 {
		t.Fatal("side effect from rejected command")
	}
	var before int
	result := a.Apply(host, Command{Action: Start, RoomID: PresetID, RequestID: "one", CommandID: testCommandID(host.User, "one")}, func(r Result) { before = len(out) })
	waitIdle(a)
	if result.Operation.GetLiveId() == "" || before != 0 || len(out) != 1 || out[0].Live.GetPhase() != pb.LivePhase_PREPARING {
		t.Fatal("no ordered start receipt and snapshot")
	}
	again := act(a, viewer, Join, "again", "")
	if !proto.Equal(again.Live, out[0].Live) || again.Roster.Revision != r.Roster.Revision {
		t.Fatal("start changed roster or missing snapshot")
	}
}

func TestLiveReplayAC04AC05(t *testing.T) {
	a := controlledActor()
	defer a.Close()
	host := &Peer{User: "A"}
	act(a, host, Join, "join", "")
	var ops [2]*pb.OperationStatus
	gate := make(chan struct{})
	var wg sync.WaitGroup
	for i, id := range []string{"one", "two"} {
		wg.Go(func() { <-gate; ops[i] = act(a, host, Start, id, "").Operation })
	}
	close(gate)
	wg.Wait()
	if ops[0].GetLiveId() == "" || !proto.Equal(ops[0], ops[1]) {
		t.Fatal("parallel starts did not converge")
	}
	if act(a, host, Stop, "one", ops[0].LiveId).Code != "REQUEST_CONFLICT" {
		t.Fatal("no conflict")
	}
}

func TestLiveControlAC05AC10AC11AC13AC15(t *testing.T) {
	a := controlledActor()
	defer a.Close()
	host := &Peer{User: "A"}
	act(a, host, Join, "j", "")
	for _, tc := range []struct {
		kind         Action
		target, want string
	}{
		{Query, "none", "OPERATION_NOT_FOUND"}, {Stop, "none", "LIVE_NOT_FOUND"},
	} {
		if got := act(a, host, tc.kind, "x", tc.target).Code; got != tc.want {
			t.Errorf("got %s want %s", got, tc.want)
		}
	}
	first := act(a, host, Start, "one", "").Operation
	stop := act(a, host, Stop, "two", first.LiveId).Operation
	if stop.GetKind() != pb.OperationKind_STOP {
		t.Fatal("no stop receipt")
	}
	if act(a, host, Query, "check", first.OperationId).Operation.GetStatus() != pb.OperationState_CANCELLED {
		t.Fatal("preparation not cancelled")
	}
	if !proto.Equal(stop, act(a, host, Stop, "three", first.LiveId).Operation) {
		t.Fatal("duplicate stop")
	}
	if act(a, host, Start, "one", "").Operation.GetStatus() != pb.OperationState_CANCELLED {
		t.Fatal("replayed start creates new live")
	}
	second := act(a, host, Start, "new", "").Operation
	if second.GetLiveId() == "" || second.LiveId == first.LiveId {
		t.Fatal("restart blocked")
	}
	if !proto.Equal(stop, act(a, host, Stop, "late", first.LiveId).Operation) {
		t.Fatal("lost old stop")
	}
	if !proto.Equal(second, act(a, host, Start, "new2", "").Operation) {
		t.Fatal("wrong live stopped")
	}
}

func TestLiveDeadlinesAC09AC12(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := controlledActor()
		defer a.Close()
		host := &Peer{User: "A"}
		act(a, host, Join, "j", "")
		for _, kind := range []Action{Start, Stop} {
			r := act(a, host, kind, fmt.Sprint(kind), "L1").Operation
			if r.GetStatus() != pb.OperationState_PROCESSING {
				t.Fatal("no receipt")
			}
			time.Sleep(4999 * time.Millisecond)
			if act(a, host, Query, "check1"+fmt.Sprint(kind), r.OperationId).Operation.GetStatus() != pb.OperationState_PROCESSING {
				t.Fatal("early timeout")
			}
			time.Sleep(time.Millisecond)
			if act(a, host, Query, "check2"+fmt.Sprint(kind), r.OperationId).Operation.GetStatus() != pb.OperationState_PENDING {
				t.Fatal("timeout not pending")
			}
		}
	})
}

func controlledActor() *Actor {
	a := newTestActor()
	a.idle = make(chan chan struct{})
	go func() { a.run(); close(a.stopped) }()
	return a
}

func waitIdle(a *Actor) {
	if a.idle == nil {
		return
	}
	ch := make(chan struct{})
	a.idle <- ch
	<-ch
}

func sendEvent(a *Actor, e MediaEvent) {
	a.events <- e
	waitIdle(a)
}

func waitJobs(t *testing.T, a *Actor, want int) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for len(a.jobs) < want && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
}

func takeJob(t *testing.T, a *Actor) MediaJob {
	t.Helper()
	select {
	case j := <-a.jobs:
		return j
	case <-time.After(time.Second):
		t.Fatal("no media request")
		return MediaJob{}
	}
}

func TestLiveEventsAC04AC06AC07AC14(t *testing.T) {
	a := controlledActor()
	defer a.Close()
	host := &Peer{User: "A"}
	viewer := &Peer{User: "B"}
	act(a, host, Join, "j", "")
	act(a, viewer, Join, "j", "")
	// Events are recorded by the actor. Read them after the next synchronous command.
	var mine, theirs []Update
	host.Notify = func(u Update) { mine = append(mine, u) }
	viewer.Notify = func(u Update) { theirs = append(theirs, u) }
	one := act(a, host, Start, "one", "").Operation
	act(a, host, Start, "two", "")
	job := takeJob(t, a)
	if len(a.jobs) != 0 || job.OperationID != one.OperationId {
		t.Fatal("duplicate publish")
	}
	grant := MediaEvent{Job: job, Result: Granted, Reference: "ref", Access: "private"}
	ready := MediaEvent{Job: job, Result: Ready, Reference: "ref"}
	sendEvent(a, ready)
	sendEvent(a, grant)
	sendEvent(a, grant)
	for i := range 5 {
		bad := ready
		switch i {
		case 0:
			bad.Job.RoomID++
		case 1:
			bad.Job.LiveID = "L8"
		case 2:
			bad.Job.OperationID = "P2"
		case 3:
			bad.Job.Revision++
		case 4:
			bad.Reference = "other"
		}
		sendEvent(a, bad)
	}
	if act(a, host, Query, "op1", job.OperationID).Operation.GetStatus() != pb.OperationState_PROCESSING || len(mine) != 2 || len(theirs) != 1 || mine[1].Access.GetAccess() != "private" || theirs[0].Access != nil {
		t.Fatal("grant or wrong callback advanced live, or private access leaked")
	}
	sendEvent(a, ready)
	sendEvent(a, ready)
	if act(a, host, Query, "op2", job.OperationID).Operation.GetStatus() != pb.OperationState_SUCCEEDED || len(mine) != 3 || len(theirs) != 3 || theirs[2].Watch.GetStatus().GetState() != pb.WatchState_WATCH_REQUESTING || theirs[1].Live.GetPhase() != pb.LivePhase_LIVE {
		t.Fatal("bad readiness")
	}
	if takeJob(t, a).Action != RequestWatch {
		t.Fatal("no viewer application")
	}
	if act(a, host, Start, "again", "").Operation.GetStatus() != pb.OperationState_SUCCEEDED || len(a.jobs) != 0 {
		t.Fatal("published twice")
	}
	stop := act(a, host, Stop, "stop", one.LiveId).Operation
	closed := takeJob(t, a)
	if closed.Action != RevokeLive || closed.PublishID != job.OperationID {
		t.Fatal("wrong revoke target")
	}
	if again := act(a, host, Stop, "stop-again", one.LiveId); !proto.Equal(stop, again.Operation) {
		t.Fatal("stop didn't reuse pending revoke")
	}
	replay := act(a, host, Start, "one", "").Operation
	if replay.GetOperationId() != one.OperationId || replay.GetStatus() != pb.OperationState_SUCCEEDED || len(a.jobs) != 0 {
		t.Fatal("repeat command submitted a new media job")
	}
	view := act(a, viewer, Join, "read", "")
	if view.Live.GetPhase() != pb.LivePhase_ENDED || view.Roster.Revision != 2 || len(view.Roster.Members) != 2 || len(theirs) != 4 || len(mine) != 4 {
		t.Fatal("duplicate end or changed membership")
	}
	next := act(a, host, Start, "new", "").Operation
	takeJob(t, a)
	sendEvent(a, ready)
	sendEvent(a, grant)
	sendEvent(a, MediaEvent{Job: closed, Result: Revoked})
	if act(a, host, Query, "op3", stop.OperationId).Operation.GetStatus() != pb.OperationState_SUCCEEDED {
		t.Fatal("lost old receipt")
	}
	current := act(a, host, Join, "view", "").Live
	if current.GetLiveId() != next.LiveId || current.Phase != pb.LivePhase_PREPARING || current.Revision != 4 || len(theirs) != 5 || len(mine) != 5 {
		t.Fatal("old results affected next broadcast")
	}
}

func TestLiveDeniedAC08AC12AC15(t *testing.T) {
	a := controlledActor()
	defer a.Close()
	host := &Peer{User: "A"}
	act(a, host, Join, "j", "")
	op := act(a, host, Start, "one", "").Operation
	sendEvent(a, MediaEvent{Job: takeJob(t, a), Result: PublishDenied})
	if act(a, host, Query, "q", op.OperationId).Operation.GetReason() != "PUBLISH_DENIED" || act(a, host, Join, "view", "").Live.GetPhase() != pb.LivePhase_ENDED {
		t.Fatal("not rejected")
	}
	next := act(a, host, Start, "two", "").Operation
	if next.LiveId == op.LiveId || act(a, host, Stop, "old", op.LiveId).Code != "LIVE_ENDED" {
		t.Fatal("refused broadcast still active")
	}
	takeJob(t, a)
	stop := act(a, host, Stop, "s", next.LiveId).Operation
	job := takeJob(t, a)
	sendEvent(a, MediaEvent{Job: job, Result: RevokeDenied})
	sendEvent(a, MediaEvent{Job: job, Result: Revoked})
	if act(a, host, Query, "q2", stop.OperationId).Operation.GetReason() != "REVOKE_DENIED" {
		t.Fatal("false success")
	}
	if act(a, host, Start, "restart", "").Operation.GetLiveId() == next.LiveId {
		t.Fatal("failed revoke blocks restart")
	}
}

func TestLiveLateResultsAC09AC10AC12AC13(t *testing.T) {
	for _, delayed := range []string{"grant", "ready", "cancel-before-grant", "cancel-before-ready"} {
		t.Run(delayed, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				a := controlledActor()
				defer a.Close()
				var private int
				host := &Peer{User: "A", Notify: func(u Update) {
					if u.Access != nil {
						private++
					}
				}}
				act(a, host, Join, "j", "")
				op := act(a, host, Start, "start", "").Operation
				job := takeJob(t, a)
				grant := MediaEvent{Job: job, Result: Granted, Reference: "live-ref", Access: "private-value"}
				ready := MediaEvent{Job: job, Result: Ready, Reference: "live-ref"}
				time.Sleep(4 * time.Second)
				granted := delayed == "ready" || delayed == "cancel-before-ready"
				if granted {
					sendEvent(a, grant)
				}
				time.Sleep(time.Second)
				if act(a, host, Query, "q", op.OperationId).Operation.GetStatus() != pb.OperationState_PENDING {
					t.Fatal("grant renewed deadline")
				}
				cancelled := delayed == "cancel-before-grant" || delayed == "cancel-before-ready"
				if !cancelled {
					if !granted {
						sendEvent(a, grant)
					}
					sendEvent(a, ready)
					if act(a, host, Query, "q2", op.OperationId).Operation.GetStatus() != pb.OperationState_SUCCEEDED || private != 1 {
						t.Fatal("late success not applied")
					}
				}
				stop := act(a, host, Stop, "stop", op.LiveId).Operation
				revoke := takeJob(t, a)
				if revoke.Action != RevokeLive || revoke.PublishID != op.OperationId {
					t.Fatal("revoke missing")
				}
				before := private
				sendEvent(a, grant)
				sendEvent(a, ready)
				old := act(a, host, Query, "q3", op.OperationId).Operation
				if private != before || cancelled != (old.Status == pb.OperationState_CANCELLED) {
					t.Fatal("issued after cancellation")
				}
				time.Sleep(5 * time.Second)
				if act(a, host, Query, "pending", stop.OperationId).Operation.GetStatus() != pb.OperationState_PENDING {
					t.Fatal("no pending revoke")
				}
				next := act(a, host, Start, "new", "").Operation
				nextJob := takeJob(t, a)
				sendEvent(a, MediaEvent{Job: nextJob, Result: Granted, Reference: "next", Access: "secret2"})
				sendEvent(a, MediaEvent{Job: nextJob, Result: Ready, Reference: "next"})
				sendEvent(a, grant)
				sendEvent(a, ready)
				sendEvent(a, MediaEvent{Job: revoke, Result: Revoked})
				if act(a, host, Query, "late", stop.OperationId).Operation.GetStatus() != pb.OperationState_SUCCEEDED {
					t.Fatal("lost late revoke")
				}
				live := act(a, host, Join, "read", "").Live
				if live.GetLiveId() != next.LiveId || live.Phase != pb.LivePhase_LIVE || private != before+1 {
					t.Fatal("late result contaminated the new live")
				}
			})
		})
	}
}

func TestLiveReturnAC16AC17AC18(t *testing.T) {
	for _, way := range []string{"absent", "same-session", "new-session", "empty"} {
		t.Run(way, func(t *testing.T) {
			a := controlledActor()
			defer a.Close()
			var private int
			notify := func(u Update) {
				if u.Access != nil {
					private++
				}
			}
			host := &Peer{User: "A", Notify: notify}
			viewer := &Peer{User: "B", Notify: notify}
			act(a, host, Join, "j", "")
			if way != "empty" {
				act(a, viewer, Join, "v", "")
			}
			op := act(a, host, Start, "first", "").Operation
			job := takeJob(t, a)
			old := host
			if way == "new-session" || way == "empty" {
				a.Detach(old, Departure{})
				host = &Peer{User: "A", Notify: notify}
				if act(a, old, Stop, "ignored", op.LiveId).Code != "INVALID_SESSION" {
					t.Fatal("retired session")
				}
			} else {
				act(a, host, Leave, "left", "")
			}
			if act(a, host, Stop, "notjoined", op.LiveId).Code != "NOT_IN_ROOM" {
				t.Fatal("outside room can stop")
			}
			if way != "absent" {
				if act(a, host, Join, "back", "").Live.GetLiveId() != op.LiveId {
					t.Fatal("lost preparation")
				}
			}
			sendEvent(a, MediaEvent{Job: job, Result: Granted, Reference: "ref", Access: "private"})
			sendEvent(a, MediaEvent{Job: job, Result: Ready, Reference: "ref"})
			if old != host {
				a.Detach(old, Departure{})
			}
			if way != "empty" && act(a, viewer, Join, "view", "").Live.GetPhase() != pb.LivePhase_LIVE {
				t.Fatal("viewer missed live")
			}
			if act(a, host, Join, "again", "").Live.GetPhase() != pb.LivePhase_LIVE || private != 0 {
				t.Fatal("wrong state or access forwarded across memberships")
			}
			if act(a, host, Query, "op", op.OperationId).Operation.GetStatus() != pb.OperationState_SUCCEEDED {
				t.Fatal("no management after return")
			}
			if act(a, host, Stop, "final", op.LiveId).Operation.GetKind() != pb.OperationKind_STOP {
				t.Fatal("cannot stop after return")
			}
		})
	}
}

func TestLiveReservedStopAC22(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := newTestActor()
		a.commands = make(chan command, 1)
		a.jobs = make(chan MediaJob, 2)
		go func() { a.run(); close(a.stopped) }()
		defer a.Close()
		host := &Peer{User: "A"}
		act(a, host, Join, "join", "")
		act(a, host, Start, "start", "")

		// Hold the actor inside a test callback and fill the ordinary queue.
		release := make(chan struct{})
		var wg sync.WaitGroup
		wg.Go(func() { a.Apply(host, Command{Action: Join, RoomID: PresetID}, func(Result) { <-release }) })
		synctest.Wait()
		var query, stop Result
		wg.Go(func() { query = act(a, host, Query, "lookup", "P1") })
		synctest.Wait()
		busy := act(a, host, Start, "busy", "")
		wg.Go(func() { stop = act(a, host, Stop, "stop", "L1") })
		synctest.Wait()
		queued := len(a.commands) == 1 && len(a.stops) == 1
		close(release)
		wg.Wait()
		if !queued || busy.Code != "ROOM_BUSY" || query.Operation.GetOperationId() != "P1" || stop.Operation.GetOperationId() != "S1" {
			t.Fatal("ordinary saturation blocked reserved stop")
		}
		// The worker has consumed nothing. It must see exactly one grant job and one revoke.
		synctest.Wait()
		if len(a.jobs) != 2 || act(a, host, Start, "busy", "").Code != "ROOM_BUSY" {
			t.Fatal("job admission failed")
		}
		if takeJob(t, a).OperationID != "P1" || act(a, host, Start, "busy", "").Code != "ROOM_BUSY" {
			t.Fatal("no revoke capacity reserved")
		}
		if takeJob(t, a).OperationID != "S1" {
			t.Fatal("missing revoke")
		}
		current := act(a, host, Join, "read", "")
		if current.Live.GetPhase() != pb.LivePhase_ENDED || current.Live.Revision != 2 || len(a.jobs) != 0 {
			t.Fatal("busy command applied later")
		}
		if act(a, host, Start, "busy", "").Operation.GetLiveId() != "L2" {
			t.Fatal("failed command recorded as accepted")
		}
	})
}
