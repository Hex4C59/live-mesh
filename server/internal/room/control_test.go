package room

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	pb "github.com/Hex4C59/live-mesh/generated/go/client/v1"
	"github.com/Hex4C59/live-mesh/server/internal/controlstore"
	"github.com/Hex4C59/live-mesh/server/internal/interaction"
)

type faultControlStore struct {
	*controlstore.MemoryStore
	commitStopErr atomic.Pointer[error]
	getCmdErr     atomic.Pointer[error]
	claimFalse    atomic.Bool
	claimErr      atomic.Pointer[error]
}

func newFaultStore(roomID uint64) *faultControlStore {
	return &faultControlStore{MemoryStore: controlstore.NewMemory(roomID)}
}

func (f *faultControlStore) CommitStopLive(ctx context.Context, req controlstore.StopLiveReq) (controlstore.StopLiveResp, error) {
	if p := f.commitStopErr.Load(); p != nil && *p != nil {
		return controlstore.StopLiveResp{}, *p
	}
	return f.MemoryStore.CommitStopLive(ctx, req)
}

func (f *faultControlStore) GetCommandResult(ctx context.Context, roomID uint64, userID, commandID string) (*controlstore.CommandResult, error) {
	if p := f.getCmdErr.Load(); p != nil && *p != nil {
		return nil, *p
	}
	return f.MemoryStore.GetCommandResult(ctx, roomID, userID, commandID)
}

func (f *faultControlStore) ClaimDispatch(ctx context.Context, roomID uint64, opID string) (bool, error) {
	if p := f.claimErr.Load(); p != nil && *p != nil {
		return false, *p
	}
	if f.claimFalse.Load() {
		return false, nil
	}
	return f.MemoryStore.ClaimDispatch(ctx, roomID, opID)
}

func newActorWithStore(store ControlStore) *Actor {
	profile := testProfile()
	a := newActor(profile, interaction.New(profile.ID, nil), store, controlstore.RoomState{RoomID: profile.ID})
	a.idle = make(chan chan struct{})
	go func() { a.run(); close(a.stopped) }()
	return a
}

func TestGetCommandResultStates(t *testing.T) {
	fs := newFaultStore(PresetID)
	a := newActorWithStore(fs)
	defer a.Close()

	host := &Peer{User: "A"}
	act(a, host, Join, "join", "")

	// COMMAND_NOT_FOUND
	missingID := testCommandID("A", "missing")
	res := act(a, host, QueryCommandResult, "q-missing", missingID)
	if res.Code != "COMMAND_NOT_FOUND" {
		t.Fatalf("expected COMMAND_NOT_FOUND, got %s", res.Code)
	}

	// ACCEPTED
	startCmdID := testCommandID("A", "start")
	startRes := a.Apply(host, Command{Action: Start, RoomID: PresetID, RequestID: "start", CommandID: startCmdID}, nil)
	if startRes.Operation.GetLiveId() != "L1" {
		t.Fatalf("unexpected start result: %+v", startRes)
	}
	gotAcc := act(a, host, QueryCommandResult, "q-start", startCmdID)
	if gotAcc.Code != "COMMAND_RESULT" || gotAcc.CommandResult.GetOutcome() != pb.CommandOutcome_COMMAND_ACCEPTED || gotAcc.CommandResult.GetOperation().GetLiveId() != "L1" {
		t.Fatalf("expected ACCEPTED command result for L1, got %+v", gotAcc)
	}

	// REJECTED (stopping non-existent live records business rejection)
	badStopID := testCommandID("A", "bad-stop")
	rej := a.Apply(host, Command{Action: Stop, RoomID: PresetID, RequestID: "bad-stop", CommandID: badStopID, Target: "L999"}, nil)
	if rej.Code != "LIVE_NOT_FOUND" {
		t.Fatalf("expected LIVE_NOT_FOUND, got %s", rej.Code)
	}
	gotRej := act(a, host, QueryCommandResult, "q-rej", badStopID)
	if gotRej.Code != "COMMAND_RESULT" || gotRej.CommandResult.GetOutcome() != pb.CommandOutcome_COMMAND_REJECTED || gotRej.CommandResult.GetErrorCode() != "LIVE_NOT_FOUND" {
		t.Fatalf("expected REJECTED LIVE_NOT_FOUND, got %+v", gotRej)
	}

	// RESULT_UNKNOWN when store returns ErrCommitUnknown
	unk := controlstore.ErrCommitUnknown
	fs.getCmdErr.Store(&unk)
	gotUnk := act(a, host, QueryCommandResult, "q-unk", startCmdID)
	if gotUnk.Code != "RESULT_UNKNOWN" {
		t.Fatalf("expected RESULT_UNKNOWN, got %s", gotUnk.Code)
	}
	fs.getCmdErr.Store(nil)
}

func TestStopLiveFaultIsolationAndReconcile(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fs := newFaultStore(PresetID)
		a := newActorWithStore(fs)
		defer a.Close()

		var updates []Update
		host := &Peer{User: "A", Notify: func(u Update) { updates = append(updates, u) }}
		act(a, host, Join, "join", "")
		pub := act(a, host, Start, "start", "")
		if pub.Operation.GetLiveId() != "L1" {
			t.Fatalf("start failed: %+v", pub)
		}
		takeJob(t, a)

		// Simulate DB outage during StopLive
		dbErr := controlstore.ErrControlUnavailable
		fs.commitStopErr.Store(&dbErr)
		stopCmdID := testCommandID("A", "stop-1")
		stopRes := a.Apply(host, Command{Action: Stop, RoomID: PresetID, RequestID: "stop-1", CommandID: stopCmdID, Target: "L1"}, nil)
		if stopRes.Code != "STOP_PENDING" {
			t.Fatalf("expected STOP_PENDING on DB error, got %s", stopRes.Code)
		}

		// QueryCommandResult for the pending stop reports COMMAND_STOP_PENDING
		if q := act(a, host, QueryCommandResult, "q-stop", stopCmdID); q.Code != "COMMAND_RESULT" || q.CommandResult.GetOutcome() != pb.CommandOutcome_COMMAND_STOP_PENDING {
			t.Fatalf("expected COMMAND_STOP_PENDING from GetCommandResult, got %+v", q)
		}

		// New StartLive must be blocked while STOP_PENDING is active
		if blocked := act(a, host, Start, "start-blocked", ""); blocked.Code != "ROOM_BUSY" {
			t.Fatalf("expected StartLive blocked with ROOM_BUSY, got %s", blocked.Code)
		}

		// Restore DB and let background reconcile finish stopping the live
		fs.commitStopErr.Store(nil)
		time.Sleep(time.Second)
		synctest.Wait()
		waitIdle(a)

		// Live should now be ENDED and RevokeLive dispatched
		if phase := act(a, host, Join, "check", "").Live.GetPhase(); phase != pb.LivePhase_ENDED {
			t.Fatalf("expected ENDED after reconcile, got %v", phase)
		}
		if j := takeJob(t, a); j.Action != RevokeLive || j.LiveID != "L1" {
			t.Fatalf("expected RevokeLive for L1, got %+v", j)
		}
	})
}

func TestStopLiveConflictClearsStopPending(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fs := newFaultStore(PresetID)
		a := newActorWithStore(fs)
		defer a.Close()

		host := &Peer{User: "A"}
		act(a, host, Join, "join", "")
		act(a, host, Start, "start", "")
		takeJob(t, a)

		// Fail initial stop to enter STOP_PENDING
		dbErr := controlstore.ErrControlUnavailable
		fs.commitStopErr.Store(&dbErr)
		stopRes := a.Apply(host, Command{Action: Stop, RoomID: PresetID, RequestID: "stop-conflict", CommandID: testCommandID("A", "stop-conflict"), Target: "L1"}, nil)
		if stopRes.Code != "STOP_PENDING" {
			t.Fatalf("expected STOP_PENDING, got %s", stopRes.Code)
		}

		// Now reconcile receives REQUEST_CONFLICT -> clears stopPending without ending live
		conflict := controlstore.ErrCommandConflict
		fs.commitStopErr.Store(&conflict)
		time.Sleep(time.Second)
		synctest.Wait()
		waitIdle(a)

		if phase := act(a, host, Join, "check", "").Live.GetPhase(); phase != pb.LivePhase_PREPARING {
			t.Fatalf("expected active PREPARING live after REQUEST_CONFLICT reconcile, got %v", phase)
		}
		if len(a.jobs) != 0 {
			t.Fatalf("unexpected revoke job dispatched on REQUEST_CONFLICT: %d", len(a.jobs))
		}
	})
}

func TestDispatchLeasePreventsMediaJob(t *testing.T) {
	t.Run("claim returns false", func(t *testing.T) {
		fs := newFaultStore(PresetID)
		fs.claimFalse.Store(true)
		a := newActorWithStore(fs)
		defer a.Close()

		host := &Peer{User: "A"}
		act(a, host, Join, "join", "")
		res := act(a, host, Start, "start", "")
		if res.Operation.GetLiveId() != "L1" {
			t.Fatalf("start failed: %+v", res)
		}
		waitIdle(a)
		select {
		case j := <-a.jobs:
			t.Fatalf("job leaked into a.jobs when ClaimDispatch returned false: %+v", j)
		case <-time.After(50 * time.Millisecond):
		}
	})

	t.Run("claim returns error", func(t *testing.T) {
		fs := newFaultStore(PresetID)
		err := errors.New("db down")
		fs.claimErr.Store(&err)
		a := newActorWithStore(fs)
		defer a.Close()

		host := &Peer{User: "A"}
		act(a, host, Join, "join", "")
		res := act(a, host, Start, "start", "")
		if res.Operation.GetLiveId() != "L1" {
			t.Fatalf("start failed: %+v", res)
		}
		waitIdle(a)
		select {
		case j := <-a.jobs:
			t.Fatalf("job leaked into a.jobs when ClaimDispatch returned error: %+v", j)
		case <-time.After(50 * time.Millisecond):
		}
	})
}
