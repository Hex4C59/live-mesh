package controlstore

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestMemoryRecoverPreparingLiveAndEndedAC64AC66AC68AC69(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)

	// Case 1 (AC-64): PREPARING with DISPATCHED P1 -> recovers L1 in PREPARING, P1 PENDING/UNCERTAIN, no auto-publish.
	m1 := NewMemory(1001)
	sr, err := m1.CommitStartLive(ctx, StartLiveReq{
		RoomID: 1001, UserID: "A", CommandID: "11111111111111111111111111111111",
		ExpectedVersion: 0, Now: now, OpDeadline: now.Add(5 * time.Second),
	})
	if err != nil {
		t.Fatal(err)
	}
	claimed, err := m1.ClaimDispatch(ctx, 1001, sr.Operation.OperationID)
	if err != nil || !claimed {
		t.Fatalf("claim publish: claimed=%v err=%v", claimed, err)
	}
	snap1, err := m1.RecoverRoom(ctx, 1001, now.Add(2*time.Second))
	if err != nil {
		t.Fatalf("recover preparing: %v", err)
	}
	if snap1.ActiveLive == nil || snap1.ActiveLive.LiveID != "L1" || snap1.ActiveLive.Phase != PhasePreparing {
		t.Fatalf("expected active L1 PREPARING, got %+v", snap1.ActiveLive)
	}
	if len(snap1.PendingRevokes) != 0 {
		t.Fatalf("expected 0 pending revokes, got %+v", snap1.PendingRevokes)
	}
	op1, err := m1.GetOperation(ctx, 1001, "P1")
	if err != nil || op1 == nil || op1.Status != StatusPending || op1.DispatchState != DispatchUncertain {
		t.Fatalf("expected P1 PENDING/UNCERTAIN, got %+v err=%v", op1, err)
	}

	// Case 2 (AC-65, AC-68, AC-69): LIVE with GRANTED watch W1 and ACTIVE mic Q1 ->
	// recovers L1 LIVE, expires W1 (registers REVOKE_WATCH INTENT), ends Q1 (increments seat_revision, registers REVOKE_MIC INTENT).
	m2 := NewMemory(1001)
	sr2, err := m2.CommitStartLive(ctx, StartLiveReq{
		RoomID: 1001, UserID: "A", CommandID: "22222222222222222222222222222222",
		ExpectedVersion: 0, Now: now, OpDeadline: now.Add(5 * time.Second),
	})
	if err != nil {
		t.Fatal(err)
	}
	v, ok, err := m2.RecordPublishGranted(ctx, 1001, sr2.ControlVersion, "L1", "P1", "ref-L1")
	if err != nil || !ok {
		t.Fatalf("publish granted: v=%d ok=%v err=%v", v, ok, err)
	}
	v, _, ok, err = m2.RecordPublishReady(ctx, 1001, v, "L1", "P1", "ref-L1")
	if err != nil || !ok {
		t.Fatalf("publish ready: v=%d ok=%v err=%v", v, ok, err)
	}
	wr, err := m2.CommitWatchRequest(ctx, WatchRequestReq{
		RoomID: 1001, LiveID: "L1", UserID: "B", ExpectedVersion: v, OpDeadline: now.Add(5 * time.Second),
	})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = m2.ClaimDispatch(ctx, 1001, wr.Operation.OperationID)
	wg, err := m2.CommitWatchGranted(ctx, 1001, wr.ControlVersion, wr.Watch.WatchID, "L1", 1)
	if err != nil {
		t.Fatal(err)
	}
	ma, err := m2.CommitApplyMic(ctx, ApplyMicReq{
		RoomID: 1001, UserID: "B", CommandID: "33333333333333333333333333333333",
		LiveID: "L1", WatchID: "W1", WatchGeneration: 1, ExpectedVersion: wg.ControlVersion, ApprovalDue: now.Add(30 * time.Second),
	})
	if err != nil {
		t.Fatal(err)
	}
	md, err := m2.CommitDecideMic(ctx, DecideMicReq{
		RoomID: 1001, UserID: "A", CommandID: "44444444444444444444444444444444",
		LiveID: "L1", ApplicationID: ma.Mic.ApplicationID, Approve: true,
		ExpectedVersion: ma.ControlVersion, Now: now, OpDeadline: now.Add(5 * time.Second),
	})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = m2.ClaimDispatch(ctx, 1001, md.Operation.OperationID)
	mg, err := m2.CommitMicGranted(ctx, 1001, md.ControlVersion, ma.Mic.ApplicationID, "L1")
	if err != nil {
		t.Fatal(err)
	}

	snap2, err := m2.RecoverRoom(ctx, 1001, now.Add(3*time.Second))
	if err != nil {
		t.Fatalf("recover live: %v", err)
	}
	if snap2.ActiveLive == nil || snap2.ActiveLive.LiveID != "L1" || snap2.ActiveLive.Phase != PhaseLive || snap2.ActiveLive.MediaRef != "ref-L1" {
		t.Fatalf("expected active L1 LIVE ref-L1, got %+v", snap2.ActiveLive)
	}
	if snap2.ActiveLive.SeatRevision <= mg.SeatRevision {
		t.Fatalf("expected seat_revision to advance past %d, got %d", mg.SeatRevision, snap2.ActiveLive.SeatRevision)
	}
	w1, err := m2.GetWatch(ctx, 1001, "W1")
	if err != nil || w1 == nil || w1.State != WatchExpired || w1.RevokeOpID == "" {
		t.Fatalf("expected W1 EXPIRED with revoke op, got %+v err=%v", w1, err)
	}
	q1, err := m2.GetMic(ctx, 1001, "Q1")
	if err != nil || q1 == nil || q1.State != MicEnded || q1.RevokeOpID == "" {
		t.Fatalf("expected Q1 ENDED with revoke op, got %+v err=%v", q1, err)
	}
	if len(snap2.PendingRevokes) != 2 {
		t.Fatalf("expected 2 pending INTENT revokes (watch+mic), got %d: %+v", len(snap2.PendingRevokes), snap2.PendingRevokes)
	}

	// Case 3 (AC-66): ENDED with unsettled S1 (INTENT vs DISPATCHED).
	m3 := NewMemory(1001)
	sr3, _ := m3.CommitStartLive(ctx, StartLiveReq{
		RoomID: 1001, UserID: "A", CommandID: "55555555555555555555555555555555",
		ExpectedVersion: 0, Now: now, OpDeadline: now.Add(5 * time.Second),
	})
	st3, err := m3.CommitStopLive(ctx, StopLiveReq{
		RoomID: 1001, UserID: "A", CommandID: "66666666666666666666666666666666", LiveID: "L1",
		ExpectedVersion: sr3.ControlVersion, Now: now, OpDeadline: now.Add(5 * time.Second),
	})
	if err != nil {
		t.Fatal(err)
	}
	// S1 still INTENT -> should appear in PendingRevokes.
	snap3, err := m3.RecoverRoom(ctx, 1001, now.Add(1*time.Second))
	if err != nil {
		t.Fatalf("recover ended INTENT: %v", err)
	}
	if snap3.ActiveLive != nil || snap3.LatestLive == nil || snap3.LatestLive.LiveID != "L1" || snap3.LatestLive.Phase != PhaseEnded {
		t.Fatalf("expected LatestLive L1 ENDED, got active=%+v latest=%+v", snap3.ActiveLive, snap3.LatestLive)
	}
	if len(snap3.PendingRevokes) != 1 || snap3.PendingRevokes[0].OperationID != st3.Operation.OperationID {
		t.Fatalf("expected S1 in PendingRevokes, got %+v", snap3.PendingRevokes)
	}
	// Now claim dispatch on S1 and recover again -> S1 must NOT be in PendingRevokes and must be PENDING/UNCERTAIN.
	if claimed, err := m3.ClaimDispatch(ctx, 1001, st3.Operation.OperationID); err != nil || !claimed {
		t.Fatalf("claim S1: %v %v", claimed, err)
	}
	snap4, err := m3.RecoverRoom(ctx, 1001, now.Add(2*time.Second))
	if err != nil {
		t.Fatalf("recover ended DISPATCHED: %v", err)
	}
	if len(snap4.PendingRevokes) != 0 {
		t.Fatalf("expected 0 PendingRevokes for already-dispatched S1, got %+v", snap4.PendingRevokes)
	}
	s1, _ := m3.GetOperation(ctx, 1001, st3.Operation.OperationID)
	if s1 == nil || s1.Status != StatusPending || s1.DispatchState != DispatchUncertain {
		t.Fatalf("expected S1 PENDING/UNCERTAIN, got %+v", s1)
	}

	// Uninitialized room returns ErrNotInitialized.
	if _, err := m3.RecoverRoom(ctx, 9999, now); !errors.Is(err, ErrNotInitialized) {
		t.Fatalf("expected ErrNotInitialized, got %v", err)
	}
}
