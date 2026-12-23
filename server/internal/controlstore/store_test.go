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
