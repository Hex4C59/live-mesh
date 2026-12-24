package room

import (
	"context"
	"sync"
	"testing"
	"time"

	pb "github.com/Hex4C59/live-mesh/generated/go/client/v1"
	"github.com/Hex4C59/live-mesh/server/internal/controlstore"
	"github.com/Hex4C59/live-mesh/server/internal/interaction"
)

type controllableMedia struct {
	mu       sync.Mutex
	rtc      bool
	seeded   map[string]string
	jobs     []MediaJob
	eventsCh chan<- MediaEvent
	readyCh  chan struct{}
	once     sync.Once
}

func newControllableMedia(rtc bool) *controllableMedia {
	return &controllableMedia{
		rtc:     rtc,
		seeded:  make(map[string]string),
		readyCh: make(chan struct{}),
	}
}

func (m *controllableMedia) SupportsRTC() bool { return m.rtc }

func (m *controllableMedia) WithSeededLive(liveID, mediaRef string) Media {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.seeded[liveID] = mediaRef
	return m
}

func (m *controllableMedia) Run(ctx context.Context, jobs <-chan MediaJob, events chan<- MediaEvent) {
	m.mu.Lock()
	m.eventsCh = events
	m.mu.Unlock()
	m.once.Do(func() { close(m.readyCh) })
	for {
		select {
		case <-ctx.Done():
			return
		case j := <-jobs:
			m.mu.Lock()
			m.jobs = append(m.jobs, j)
			m.mu.Unlock()
		}
	}
}

func (m *controllableMedia) emit(e MediaEvent) {
	<-m.readyCh
	m.eventsCh <- e
}

func (m *controllableMedia) snapshotJobs() []MediaJob {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := make([]MediaJob, len(m.jobs))
	copy(cp, m.jobs)
	return cp
}

func (m *controllableMedia) waitJobCount(t *testing.T, want int) []MediaJob {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		jobs := m.snapshotJobs()
		if len(jobs) >= want {
			return jobs
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %d media jobs, got %d: %+v", want, len(m.snapshotJobs()), m.snapshotJobs())
	return nil
}

func TestActorRecoveryPreparingLateReadyAC64AC70AC74(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC()
	store := controlstore.NewMemory(PresetID)

	sr, err := store.CommitStartLive(ctx, controlstore.StartLiveReq{
		RoomID: PresetID, UserID: "A", CommandID: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		ExpectedVersion: 0, Now: now, OpDeadline: now.Add(5 * time.Second),
	})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = store.ClaimDispatch(ctx, PresetID, "P1")
	_, _, err = store.RecordPublishGranted(ctx, PresetID, sr.ControlVersion, "L1", "P1", "ref-L1")
	if err != nil {
		t.Fatal(err)
	}

	snap, err := store.RecoverRoom(ctx, PresetID, now.Add(2*time.Second))
	if err != nil {
		t.Fatal(err)
	}

	media := newControllableMedia(false)
	hub := interaction.New(PresetID, nil)
	a := NewWithRecovery(Profile{ID: PresetID, Title: "晚间直播", Owner: "A", Version: 1}, media, hub, func() time.Time { return now.Add(2 * time.Second) }, store, snap)
	defer a.Close()

	// Seeded media_ref must be passed without issuing any Publish call.
	<-media.readyCh
	if got := media.seeded["L1"]; got != "ref-L1" {
		t.Fatalf("expected seeded ref-L1, got %q", got)
	}
	if jobs := media.snapshotJobs(); len(jobs) != 0 {
		t.Fatalf("expected 0 jobs on startup, got %+v", jobs)
	}

	var mu sync.Mutex
	var gotAccess bool
	var lastLive *pb.LiveSnapshot
	peerA := &Peer{User: "A", Notify: func(u Update) {
		mu.Lock()
		defer mu.Unlock()
		if u.Access != nil {
			gotAccess = true
		}
		if u.Live != nil {
			lastLive = u.Live
		}
	}}
	res := a.Apply(peerA, Command{Action: Join, RoomID: PresetID, RequestID: "j1", Nickname: "A"}, nil)
	if res.Code != "JOINED" || res.Live == nil || res.Live.LiveId != "L1" || res.Live.Phase != pb.LivePhase_PREPARING {
		t.Fatalf("expected JOINED with L1 PREPARING, got %+v", res)
	}

	// Wrong media_ref Ready must be ignored (AC-70).
	media.emit(MediaEvent{
		Job:       MediaJob{RoomID: PresetID, LiveID: "L1", OperationID: "P1", PublishID: "P1", Revision: 1, Action: Publish},
		Result:    Ready,
		Reference: "wrong-ref",
	})
	waitIdle(a)
	opRes := a.Apply(peerA, Command{Action: Query, RoomID: PresetID, RequestID: "q1", Target: "P1"}, nil)
	if opRes.Operation == nil || opRes.Operation.Status != pb.OperationState_PENDING {
		t.Fatalf("expected P1 still PENDING after wrong ref, got %+v", opRes)
	}

	// Matching late Ready advances L1 to LIVE without re-delivering PublishAccess (AC-64, AC-74).
	media.emit(MediaEvent{
		Job:       MediaJob{RoomID: PresetID, LiveID: "L1", OperationID: "P1", PublishID: "P1", Revision: 1, Action: Publish},
		Result:    Ready,
		Reference: "ref-L1",
	})
	var opRes2 Result
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		opRes2 = a.Apply(peerA, Command{Action: Query, RoomID: PresetID, RequestID: "q2", Target: "P1"}, nil)
		if opRes2.Operation != nil && opRes2.Operation.Status == pb.OperationState_SUCCEEDED {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if opRes2.Operation == nil || opRes2.Operation.Status != pb.OperationState_SUCCEEDED {
		t.Fatalf("expected P1 SUCCEEDED after matching Ready, got %+v", opRes2)
	}
	mu.Lock()
	if gotAccess {
		t.Fatalf("must not re-deliver private PublishAccess after restart")
	}
	if lastLive == nil || lastLive.LiveId != "L1" || lastLive.Phase != pb.LivePhase_LIVE {
		t.Fatalf("expected LIVE broadcast update, got %+v", lastLive)
	}
	mu.Unlock()
}

func TestActorRecoveryLiveAndPendingRevokesAC65AC68AC69(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC()
	store := controlstore.NewMemory(PresetID)

	sr, _ := store.CommitStartLive(ctx, controlstore.StartLiveReq{
		RoomID: PresetID, UserID: "A", CommandID: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		ExpectedVersion: 0, Now: now, OpDeadline: now.Add(5 * time.Second),
	})
	v, _, _ := store.RecordPublishGranted(ctx, PresetID, sr.ControlVersion, "L1", "P1", "ref-L1")
	v, _, _, _ = store.RecordPublishReady(ctx, PresetID, v, "L1", "P1", "ref-L1")
	wr, _ := store.CommitWatchRequest(ctx, controlstore.WatchRequestReq{
		RoomID: PresetID, LiveID: "L1", UserID: "B", ExpectedVersion: v, OpDeadline: now.Add(5 * time.Second),
	})
	_, _ = store.ClaimDispatch(ctx, PresetID, wr.Operation.OperationID)
	wg, _ := store.CommitWatchGranted(ctx, PresetID, wr.ControlVersion, "W1", "L1", 1)

	snap, err := store.RecoverRoom(ctx, PresetID, now.Add(3*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if snap.Room.ControlVersion <= wg.ControlVersion {
		t.Fatalf("expected control_version to advance on convergence")
	}

	media := newControllableMedia(true)
	hub := interaction.New(PresetID, nil)
	a := NewWithRecovery(Profile{ID: PresetID, Title: "晚间直播", Owner: "A", Version: 1}, media, hub, func() time.Time { return now.Add(3 * time.Second) }, store, snap)
	defer a.Close()

	// Expect the recovered INTENT REVOKE_WATCH (R1) to be dispatched once.
	jobs := media.waitJobCount(t, 1)
	if jobs[0].Action != RevokeWatch || jobs[0].WatchID != "W1" || jobs[0].OperationID != "R1" {
		t.Fatalf("expected REVOKE_WATCH R1, got %+v", jobs[0])
	}
	media.emit(MediaEvent{Job: jobs[0], Result: Revoked})
	var w1 *controlstore.WatchRecord
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		w1, _ = store.GetWatch(ctx, PresetID, "W1")
		if w1 != nil && w1.RevokeOp != nil && w1.RevokeOp.Status == controlstore.StatusSucceeded {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if w1 == nil || w1.RevokeOp == nil || w1.RevokeOp.Status != controlstore.StatusSucceeded {
		t.Fatalf("expected W1 revoke SUCCEEDED in store, got %+v", w1)
	}

	// B joins recovered LIVE -> sees L1 LIVE, empty members before B, and gets a new W2 watch request.
	peerB := &Peer{User: "B"}
	resB := a.Apply(peerB, Command{Action: Join, RoomID: PresetID, RequestID: "jb1", Nickname: "B"}, nil)
	if resB.Code != "JOINED" || resB.Live == nil || resB.Live.LiveId != "L1" || resB.Live.Phase != pb.LivePhase_LIVE {
		t.Fatalf("expected JOINED with L1 LIVE, got %+v", resB)
	}
	if len(resB.Roster.Members) != 1 || resB.Roster.Members[0].UserId != "B" {
		t.Fatalf("expected only B in roster (no ghost members), got %+v", resB.Roster.Members)
	}
	jobs2 := media.waitJobCount(t, 2)
	if jobs2[1].Action != RequestWatch || jobs2[1].WatchID != "W2" || jobs2[1].Reference != "ref-L1" {
		t.Fatalf("expected fresh W2 RequestWatch with ref-L1, got %+v", jobs2[1])
	}
}

func TestActorRecoveryEndedUnsettledRevokeAC66(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC()
	store := controlstore.NewMemory(PresetID)

	sr, _ := store.CommitStartLive(ctx, controlstore.StartLiveReq{
		RoomID: PresetID, UserID: "A", CommandID: "cccccccccccccccccccccccccccccccc",
		ExpectedVersion: 0, Now: now, OpDeadline: now.Add(5 * time.Second),
	})
	st, _ := store.CommitStopLive(ctx, controlstore.StopLiveReq{
		RoomID: PresetID, UserID: "A", CommandID: "dddddddddddddddddddddddddddddddd", LiveID: "L1",
		ExpectedVersion: sr.ControlVersion, Now: now, OpDeadline: now.Add(5 * time.Second),
	})
	_, _ = store.ClaimDispatch(ctx, PresetID, st.Operation.OperationID)

	snap, err := store.RecoverRoom(ctx, PresetID, now.Add(2*time.Second))
	if err != nil {
		t.Fatal(err)
	}

	media := newControllableMedia(false)
	hub := interaction.New(PresetID, nil)
	a := NewWithRecovery(Profile{ID: PresetID, Title: "晚间直播", Owner: "A", Version: 1}, media, hub, func() time.Time { return now.Add(2 * time.Second) }, store, snap)
	defer a.Close()

	<-media.readyCh
	if jobs := media.snapshotJobs(); len(jobs) != 0 {
		t.Fatalf("already-dispatched S1 must not be re-dispatched, got %+v", jobs)
	}

	peerA := &Peer{User: "A"}
	resA := a.Apply(peerA, Command{Action: Join, RoomID: PresetID, RequestID: "ja1", Nickname: "A"}, nil)
	if resA.Code != "JOINED" || resA.Live == nil || resA.Live.LiveId != "L1" || resA.Live.Phase != pb.LivePhase_ENDED {
		t.Fatalf("expected JOINED with L1 ENDED, got %+v", resA)
	}

	// A starts L2 immediately while S1 is still PENDING.
	resStart := a.Apply(peerA, Command{Action: Start, RoomID: PresetID, RequestID: "st2", CommandID: "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"}, nil)
	if resStart.Code != "OPERATION" || resStart.Operation == nil || resStart.Operation.LiveId != "L2" {
		t.Fatalf("expected L2 start, got %+v", resStart)
	}
	media.waitJobCount(t, 1)

	// Late Revoked for S1 updates S1 to SUCCEEDED without disturbing L2.
	media.emit(MediaEvent{
		Job:    MediaJob{RoomID: PresetID, LiveID: "L1", OperationID: "S1", PublishID: "P1", Revision: st.Live.Revision, Action: RevokeLive},
		Result: Revoked,
	})
	var opS1 Result
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		opS1 = a.Apply(peerA, Command{Action: Query, RoomID: PresetID, RequestID: "qs1", Target: "S1"}, nil)
		if opS1.Operation != nil && opS1.Operation.Status == pb.OperationState_SUCCEEDED {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if opS1.Operation == nil || opS1.Operation.Status != pb.OperationState_SUCCEEDED {
		t.Fatalf("expected S1 SUCCEEDED after late Revoked, got %+v", opS1)
	}
	opP2 := a.Apply(peerA, Command{Action: Query, RoomID: PresetID, RequestID: "qp2", Target: "P2"}, nil)
	if opP2.Operation == nil || opP2.Operation.LiveId != "L2" || opP2.Operation.Status != pb.OperationState_PROCESSING {
		t.Fatalf("expected L2 P2 unaffected, got %+v", opP2)
	}
}
