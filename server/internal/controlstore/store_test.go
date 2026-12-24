//go:build dbtest

package controlstore

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/Hex4C59/live-mesh/server/internal/testdb"
)

const testRoomID uint64 = 1001

func initTestDB(t *testing.T, ctx context.Context, dsn string) {
	t.Helper()
	c := testdb.Connect(t, dsn)
	tx, err := c.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `CREATE TABLE IF NOT EXISTS room_profiles (
		room_id bigint PRIMARY KEY CHECK(room_id > 0),
		title text NOT NULL,
		owner_id text NOT NULL,
		profile_version bigint NOT NULL CHECK(profile_version > 0)
	)`); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO room_profiles (room_id, title, owner_id, profile_version)
	VALUES ($1, '晚间直播', 'A', 1) ON CONFLICT (room_id) DO NOTHING`, testRoomID); err != nil {
		t.Fatal(err)
	}
	if err := InitTx(ctx, tx, testRoomID); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestInitUpgradeAndIdempotencyAC53(t *testing.T) {
	ctx := t.Context()

	// 1. Empty DB -> CheckStartup fails with CONTROL_NOT_INITIALIZED; Init creates all tables.
	dsnEmpty := testdb.New(t)
	if _, err := CheckStartup(ctx, dsnEmpty, testRoomID); !errors.Is(err, ErrNotInitialized) {
		t.Fatalf("empty DB expected CONTROL_NOT_INITIALIZED, got %v", err)
	}
	initTestDB(t, ctx, dsnEmpty)
	st, err := CheckStartup(ctx, dsnEmpty, testRoomID)
	if err != nil || st.ControlVersion != 0 || st.LiveSeq != 0 {
		t.Fatalf("post-init startup check: st=%+v err=%v", st, err)
	}

	// 2. Old DB (only room_profiles, already renamed to "周末直播" v2) -> direct CheckStartup fails,
	//    then InitTx twice upgrades idempotently while preserving profile & counters.
	dsnOld := testdb.New(t)
	c := testdb.Connect(t, dsnOld)
	_, err = c.Exec(ctx, `CREATE TABLE room_profiles (
		room_id bigint PRIMARY KEY CHECK(room_id > 0),
		title text NOT NULL,
		owner_id text NOT NULL,
		profile_version bigint NOT NULL CHECK(profile_version > 0)
	)`)
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.Exec(ctx, `INSERT INTO room_profiles VALUES (1001, '周末直播', 'A', 2)`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := CheckStartup(ctx, dsnOld, testRoomID); !errors.Is(err, ErrNotInitialized) {
		t.Fatalf("old DB expected CONTROL_NOT_INITIALIZED, got %v", err)
	}
	initTestDB(t, ctx, dsnOld)

	var title, owner string
	var pver int64
	if err := c.QueryRow(ctx, `SELECT title, owner_id, profile_version FROM room_profiles WHERE room_id = 1001`).Scan(&title, &owner, &pver); err != nil {
		t.Fatal(err)
	}
	if title != "周末直播" || owner != "A" || pver != 2 {
		t.Fatalf("old DB profile modified: title=%q owner=%q version=%d", title, owner, pver)
	}

	// Advance live_seq via a settled live, then re-run InitTx and verify counters preserved.
	store, st, err := Open(ctx, dsnOld, testRoomID)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	now := time.Now().UTC()
	sr, err := store.CommitStartLive(ctx, StartLiveReq{
		RoomID: testRoomID, UserID: "A", CommandID: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		ExpectedVersion: st.ControlVersion, Now: now, OpDeadline: now.Add(5 * time.Second),
	})
	if err != nil || !sr.CreatedNew || sr.Live.LiveID != "L1" {
		t.Fatalf("start live: %+v err=%v", sr, err)
	}
	stopRes, err := store.CommitStopLive(ctx, StopLiveReq{
		RoomID: testRoomID, UserID: "A", CommandID: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", LiveID: "L1",
		ExpectedVersion: sr.ControlVersion, Now: now, OpDeadline: now.Add(5 * time.Second),
	})
	if err != nil || !stopRes.EndedNew {
		t.Fatalf("stop live: %+v err=%v", stopRes, err)
	}
	if ok, err := store.RecordRevokeResult(ctx, testRoomID, stopRes.Operation.OperationID, true, ""); err != nil || !ok {
		t.Fatalf("settle revoke: ok=%v err=%v", ok, err)
	}
	// Second InitTx must not reset counters or profile.
	initTestDB(t, ctx, dsnOld)
	st2, err := CheckStartup(ctx, dsnOld, testRoomID)
	if err != nil || st2.LiveSeq != 1 || st2.LiveRevision != 2 || st2.ControlVersion != stopRes.ControlVersion {
		t.Fatalf("counters after repeat init: %+v err=%v", st2, err)
	}

	// 3. Mid-upgrade rollback leaves zero partial control tables.
	dsnRollback := testdb.New(t)
	c2 := testdb.Connect(t, dsnRollback)
	_, err = c2.Exec(ctx, `CREATE TABLE room_profiles (
		room_id bigint PRIMARY KEY CHECK(room_id > 0),
		title text NOT NULL, owner_id text NOT NULL, profile_version bigint NOT NULL CHECK(profile_version > 0)
	)`)
	if err != nil {
		t.Fatal(err)
	}
	_, err = c2.Exec(ctx, `INSERT INTO room_profiles VALUES (1001, '晚间直播', 'A', 1)`)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := c2.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := InitTx(ctx, tx, testRoomID); err != nil {
		t.Fatal(err)
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := CheckStartup(ctx, dsnRollback, testRoomID); !errors.Is(err, ErrNotInitialized) {
		t.Fatalf("post-rollback expected CONTROL_NOT_INITIALIZED, got %v", err)
	}
}

func TestStartupCheckStatesAC54(t *testing.T) {
	ctx := t.Context()
	dsn := testdb.New(t)
	initTestDB(t, ctx, dsn)
	store, st, err := Open(ctx, dsn, testRoomID)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	now := time.Now().UTC()
	// PREPARING -> CONTROL_RECOVERY_REQUIRED
	sr, err := store.CommitStartLive(ctx, StartLiveReq{
		RoomID: testRoomID, UserID: "A", CommandID: "00000000000000000000000000000001",
		ExpectedVersion: st.ControlVersion, Now: now, OpDeadline: now.Add(5 * time.Second),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := CheckStartup(ctx, dsn, testRoomID); !errors.Is(err, ErrRecoveryRequired) {
		t.Fatalf("PREPARING expected CONTROL_RECOVERY_REQUIRED, got %v", err)
	}

	// LIVE -> CONTROL_RECOVERY_REQUIRED
	v, ok, err := store.RecordPublishGranted(ctx, testRoomID, sr.ControlVersion, "L1", "P1", "ref-1")
	if err != nil || !ok {
		t.Fatalf("grant: v=%d ok=%v err=%v", v, ok, err)
	}
	v, _, ok, err = store.RecordPublishReady(ctx, testRoomID, v, "L1", "P1", "ref-1")
	if err != nil || !ok {
		t.Fatalf("ready: v=%d ok=%v err=%v", v, ok, err)
	}
	if _, err := CheckStartup(ctx, dsn, testRoomID); !errors.Is(err, ErrRecoveryRequired) {
		t.Fatalf("LIVE expected CONTROL_RECOVERY_REQUIRED, got %v", err)
	}

	// ENDED with unsettled S1 -> CONTROL_RECOVERY_REQUIRED
	_, err = store.CommitStopLive(ctx, StopLiveReq{
		RoomID: testRoomID, UserID: "A", CommandID: "00000000000000000000000000000002", LiveID: "L1",
		ExpectedVersion: v, Now: now, OpDeadline: now.Add(5 * time.Second),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := CheckStartup(ctx, dsn, testRoomID); !errors.Is(err, ErrRecoveryRequired) {
		t.Fatalf("unsettled S1 expected CONTROL_RECOVERY_REQUIRED, got %v", err)
	}

	// Settled S1 -> ready!
	if ok, err := store.RecordRevokeResult(ctx, testRoomID, "S1", true, ""); err != nil || !ok {
		t.Fatalf("settle S1: ok=%v err=%v", ok, err)
	}
	if _, err := CheckStartup(ctx, dsn, testRoomID); err != nil {
		t.Fatalf("settled DB expected nil, got %v", err)
	}

	// Corrupted counter (live_seq < existing L1) -> INVALID_CONTROL_STATE
	c := testdb.Connect(t, dsn)
	if _, err := c.Exec(ctx, `UPDATE room_controls SET live_seq = 0 WHERE room_id = 1001`); err != nil {
		t.Fatal(err)
	}
	if _, err := CheckStartup(ctx, dsn, testRoomID); !errors.Is(err, ErrInvalidState) {
		t.Fatalf("corrupted counter expected INVALID_CONTROL_STATE, got %v", err)
	}
}

func TestVersionConflictAndConcurrentCommandAC43AC44(t *testing.T) {
	ctx := t.Context()
	dsn := testdb.New(t)
	initTestDB(t, ctx, dsn)
	store, st, err := Open(ctx, dsn, testRoomID)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	now := time.Now().UTC()
	cmdID := "11111111111111111111111111111111"
	var wg sync.WaitGroup
	results := make([]StartLiveResp, 2)
	errs := make([]error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			results[idx], errs[idx] = store.CommitStartLive(ctx, StartLiveReq{
				RoomID: testRoomID, UserID: "A", CommandID: cmdID,
				ExpectedVersion: st.ControlVersion, Now: now, OpDeadline: now.Add(5 * time.Second),
			})
		}(i)
	}
	wg.Wait()
	createdCount := 0
	for i := 0; i < 2; i++ {
		if errs[i] != nil {
			t.Fatalf("goroutine %d error: %v", i, errs[i])
		}
		if results[i].Live.LiveID != "L1" || results[i].Operation.OperationID != "P1" {
			t.Fatalf("goroutine %d unexpected result: %+v", i, results[i])
		}
		if results[i].CreatedNew {
			createdCount++
		}
	}
	if createdCount != 1 {
		t.Fatalf("expected exactly 1 creator, got %d", createdCount)
	}

	// Stale expected_version with a DIFFERENT command_id must return ErrVersionConflict.
	_, err = store.CommitStartLive(ctx, StartLiveReq{
		RoomID: testRoomID, UserID: "A", CommandID: "22222222222222222222222222222222",
		ExpectedVersion: 0, Now: now, OpDeadline: now.Add(5 * time.Second),
	})
	if !errors.Is(err, ErrVersionConflict) {
		t.Fatalf("stale version expected ErrVersionConflict, got %v", err)
	}

	// Same command_id with conflicting action (StopLive) must return ErrCommandConflict.
	_, err = store.CommitStopLive(ctx, StopLiveReq{
		RoomID: testRoomID, UserID: "A", CommandID: cmdID, LiveID: "L1",
		ExpectedVersion: 1, Now: now, OpDeadline: now.Add(5 * time.Second),
	})
	if !errors.Is(err, ErrCommandConflict) {
		t.Fatalf("conflicting action expected ErrCommandConflict, got %v", err)
	}
}

func TestCommandVerifyWaitsForInFlightTxAC45(t *testing.T) {
	ctx := t.Context()
	dsn := testdb.New(t)
	initTestDB(t, ctx, dsn)
	store, _, err := Open(ctx, dsn, testRoomID)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	holder := testdb.Connect(t, dsn)
	tx, err := holder.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	var v int64
	if err := tx.QueryRow(ctx, `SELECT control_version FROM room_controls WHERE room_id = 1001 FOR UPDATE`).Scan(&v); err != nil {
		t.Fatal(err)
	}

	shortCtx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	_, err = store.GetCommandResult(shortCtx, testRoomID, "A", "33333333333333333333333333333333")
	if errors.Is(err, ErrCommandNotFound) {
		t.Fatalf("GetCommandResult prematurely reported COMMAND_NOT_FOUND while tx was in flight")
	}
	if !errors.Is(err, ErrControlUnavailable) {
		t.Fatalf("expected ErrControlUnavailable while blocked, got %v", err)
	}
}

func TestRecoverRoomStatesAC54AC64AC66AC67AC68AC69(t *testing.T) {
	ctx := t.Context()
	now := time.Now().UTC()

	// 1. Uninitialized DB -> ErrNotInitialized (AC-67).
	dsnEmpty := testdb.New(t)
	if _, _, err := OpenAndRecover(ctx, dsnEmpty, testRoomID, now); !errors.Is(err, ErrNotInitialized) {
		t.Fatalf("empty DB expected ErrNotInitialized, got %v", err)
	}

	// 2. PREPARING with DISPATCHED P1 -> recovers L1 PREPARING, P1 PENDING/UNCERTAIN (AC-64).
	dsnPrep := testdb.New(t)
	initTestDB(t, ctx, dsnPrep)
	stPrep, snapInit, err := OpenAndRecover(ctx, dsnPrep, testRoomID, now)
	if err != nil {
		t.Fatal(err)
	}
	sr, err := stPrep.CommitStartLive(ctx, StartLiveReq{
		RoomID: testRoomID, UserID: "A", CommandID: "11111111111111111111111111111111",
		ExpectedVersion: snapInit.Room.ControlVersion, Now: now, OpDeadline: now.Add(5 * time.Second),
	})
	if err != nil {
		t.Fatal(err)
	}
	if claimed, err := stPrep.ClaimDispatch(ctx, testRoomID, sr.Operation.OperationID); err != nil || !claimed {
		t.Fatalf("claim P1: %v %v", claimed, err)
	}
	stPrep.Close()

	stPrep2, snapPrep, err := OpenAndRecover(ctx, dsnPrep, testRoomID, now.Add(2*time.Second))
	if err != nil {
		t.Fatalf("recover preparing: %v", err)
	}
	defer stPrep2.Close()
	if snapPrep.ActiveLive == nil || snapPrep.ActiveLive.LiveID != "L1" || snapPrep.ActiveLive.Phase != PhasePreparing {
		t.Fatalf("expected active L1 PREPARING, got %+v", snapPrep.ActiveLive)
	}
	if len(snapPrep.PendingRevokes) != 0 {
		t.Fatalf("expected 0 pending revokes, got %+v", snapPrep.PendingRevokes)
	}
	p1, err := stPrep2.GetOperation(ctx, testRoomID, "P1")
	if err != nil || p1 == nil || p1.Status != StatusPending || p1.DispatchState != DispatchUncertain {
		t.Fatalf("expected P1 PENDING/UNCERTAIN, got %+v err=%v", p1, err)
	}

	// 3. LIVE with GRANTED watch W1 and ACTIVE mic Q1 -> converges both and queues INTENT revokes (AC-65, AC-68, AC-69).
	v, ok, err := stPrep2.RecordPublishGranted(ctx, testRoomID, snapPrep.Room.ControlVersion, "L1", "P1", "ref-L1")
	if err != nil || !ok {
		t.Fatalf("publish granted: %v %v %v", v, ok, err)
	}
	v, _, ok, err = stPrep2.RecordPublishReady(ctx, testRoomID, v, "L1", "P1", "ref-L1")
	if err != nil || !ok {
		t.Fatalf("publish ready: %v %v %v", v, ok, err)
	}
	wr, err := stPrep2.CommitWatchRequest(ctx, WatchRequestReq{
		RoomID: testRoomID, LiveID: "L1", UserID: "B", ExpectedVersion: v, OpDeadline: now.Add(5 * time.Second),
	})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = stPrep2.ClaimDispatch(ctx, testRoomID, wr.Operation.OperationID)
	wg, err := stPrep2.CommitWatchGranted(ctx, testRoomID, wr.ControlVersion, wr.Watch.WatchID, "L1", 1)
	if err != nil {
		t.Fatal(err)
	}
	ma, err := stPrep2.CommitApplyMic(ctx, ApplyMicReq{
		RoomID: testRoomID, UserID: "B", CommandID: "22222222222222222222222222222222",
		LiveID: "L1", WatchID: "W1", WatchGeneration: 1, ExpectedVersion: wg.ControlVersion, ApprovalDue: now.Add(30 * time.Second),
	})
	if err != nil {
		t.Fatal(err)
	}
	md, err := stPrep2.CommitDecideMic(ctx, DecideMicReq{
		RoomID: testRoomID, UserID: "A", CommandID: "33333333333333333333333333333333",
		LiveID: "L1", ApplicationID: ma.Mic.ApplicationID, Approve: true,
		ExpectedVersion: ma.ControlVersion, Now: now, OpDeadline: now.Add(5 * time.Second),
	})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = stPrep2.ClaimDispatch(ctx, testRoomID, md.Operation.OperationID)
	mg, err := stPrep2.CommitMicGranted(ctx, testRoomID, md.ControlVersion, ma.Mic.ApplicationID, "L1")
	if err != nil {
		t.Fatal(err)
	}
	stPrep2.Close()

	stLive, snapLive, err := OpenAndRecover(ctx, dsnPrep, testRoomID, now.Add(3*time.Second))
	if err != nil {
		t.Fatalf("recover live: %v", err)
	}
	defer stLive.Close()
	if snapLive.ActiveLive == nil || snapLive.ActiveLive.LiveID != "L1" || snapLive.ActiveLive.Phase != PhaseLive || snapLive.ActiveLive.MediaRef != "ref-L1" {
		t.Fatalf("expected active L1 LIVE ref-L1, got %+v", snapLive.ActiveLive)
	}
	if snapLive.ActiveLive.SeatRevision <= mg.SeatRevision {
		t.Fatalf("expected seat_revision > %d, got %d", mg.SeatRevision, snapLive.ActiveLive.SeatRevision)
	}
	if len(snapLive.PendingRevokes) != 2 {
		t.Fatalf("expected 2 pending revokes, got %+v", snapLive.PendingRevokes)
	}

	// 4. ENDED with unsettled S1 (INTENT -> dispatched -> UNCERTAIN) (AC-66).
	stopRes, err := stLive.CommitStopLive(ctx, StopLiveReq{
		RoomID: testRoomID, UserID: "A", CommandID: "44444444444444444444444444444444", LiveID: "L1",
		ExpectedVersion: snapLive.Room.ControlVersion, Now: now.Add(4 * time.Second), OpDeadline: now.Add(9 * time.Second),
	})
	if err != nil || !stopRes.EndedNew {
		t.Fatalf("stop live: %+v err=%v", stopRes, err)
	}
	stLive.Close()

	stEnd1, snapEnd1, err := OpenAndRecover(ctx, dsnPrep, testRoomID, now.Add(5*time.Second))
	if err != nil {
		t.Fatalf("recover ended INTENT: %v", err)
	}
	if snapEnd1.ActiveLive != nil || snapEnd1.LatestLive == nil || snapEnd1.LatestLive.LiveID != "L1" {
		t.Fatalf("expected LatestLive L1 ENDED, got active=%+v latest=%+v", snapEnd1.ActiveLive, snapEnd1.LatestLive)
	}
	foundS1 := false
	for _, op := range snapEnd1.PendingRevokes {
		if op.OperationID == stopRes.Operation.OperationID {
			foundS1 = true
		}
	}
	if !foundS1 {
		t.Fatalf("expected S1 in PendingRevokes, got %+v", snapEnd1.PendingRevokes)
	}
	if claimed, err := stEnd1.ClaimDispatch(ctx, testRoomID, stopRes.Operation.OperationID); err != nil || !claimed {
		t.Fatalf("claim S1: %v %v", claimed, err)
	}
	stEnd1.Close()

	stEnd2, snapEnd2, err := OpenAndRecover(ctx, dsnPrep, testRoomID, now.Add(6*time.Second))
	if err != nil {
		t.Fatalf("recover ended DISPATCHED: %v", err)
	}
	defer stEnd2.Close()
	for _, op := range snapEnd2.PendingRevokes {
		if op.OperationID == stopRes.Operation.OperationID {
			t.Fatalf("already-dispatched S1 must not be in PendingRevokes")
		}
	}
	s1, err := stEnd2.GetOperation(ctx, testRoomID, stopRes.Operation.OperationID)
	if err != nil || s1 == nil || s1.Status != StatusPending || s1.DispatchState != DispatchUncertain {
		t.Fatalf("expected S1 PENDING/UNCERTAIN, got %+v err=%v", s1, err)
	}

	// 5. Corrupted state (active_live_id pointing to ENDED live) -> ErrInvalidState (AC-67).
	c := testdb.Connect(t, dsnPrep)
	if _, err := c.Exec(ctx, `UPDATE room_controls SET active_live_id = 'L1' WHERE room_id = 1001`); err != nil {
		t.Fatal(err)
	}
	if _, _, err := OpenAndRecover(ctx, dsnPrep, testRoomID, now.Add(7*time.Second)); !errors.Is(err, ErrInvalidState) {
		t.Fatalf("corrupted DB expected ErrInvalidState, got %v", err)
	}
}
