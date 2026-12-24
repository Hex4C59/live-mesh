//go:build dbtest

package controlstore

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/Hex4C59/live-mesh/server/internal/testdb"
)

func TestSchemaV2UpgradeToV3AC53(t *testing.T) {
	ctx := t.Context()
	dsn := testdb.New(t)
	c := testdb.Connect(t, dsn)

	// Construct a v2 schema (without owner_id, owner_epoch, lease_until on room_controls).
	_, err := c.Exec(ctx, `
		CREATE TABLE room_profiles (
			room_id bigint PRIMARY KEY CHECK(room_id > 0),
			title text NOT NULL,
			owner_id text NOT NULL,
			profile_version bigint NOT NULL CHECK(profile_version > 0)
		);
		INSERT INTO room_profiles VALUES (1001, '周末直播', 'A', 2);
		CREATE TABLE room_controls (
			room_id bigint PRIMARY KEY REFERENCES room_profiles(room_id),
			control_version bigint NOT NULL DEFAULT 0 CHECK (control_version >= 0),
			active_live_id text NOT NULL DEFAULT '',
			live_revision bigint NOT NULL DEFAULT 0 CHECK (live_revision >= 0),
			live_seq bigint NOT NULL DEFAULT 0 CHECK (live_seq >= 0),
			watch_seq bigint NOT NULL DEFAULT 0 CHECK (watch_seq >= 0),
			mic_seq bigint NOT NULL DEFAULT 0 CHECK (mic_seq >= 0)
		);
		INSERT INTO room_controls (room_id, control_version, live_revision, live_seq) VALUES (1001, 4, 2, 1);
		CREATE TABLE live_broadcasts (
			room_id bigint NOT NULL REFERENCES room_controls(room_id),
			live_id text NOT NULL, phase text NOT NULL, revision bigint NOT NULL,
			start_op_id text NOT NULL, stop_op_id text NOT NULL DEFAULT '',
			media_ref text NOT NULL DEFAULT '', seat_revision bigint NOT NULL DEFAULT 0,
			created_at timestamptz NOT NULL DEFAULT now(), ended_at timestamptz,
			PRIMARY KEY (room_id, live_id)
		);
		INSERT INTO live_broadcasts (room_id, live_id, phase, revision, start_op_id, stop_op_id)
		VALUES (1001, 'L1', 'ENDED', 2, 'P1', 'S1');
		CREATE TABLE control_operations (
			room_id bigint NOT NULL REFERENCES room_controls(room_id),
			operation_id text NOT NULL, live_id text NOT NULL, kind text NOT NULL,
			target_id text NOT NULL DEFAULT '', user_id text NOT NULL DEFAULT '',
			generation bigint NOT NULL DEFAULT 0, status text NOT NULL,
			dispatch_state text NOT NULL, reason text NOT NULL DEFAULT '',
			deadline timestamptz NOT NULL, created_at timestamptz NOT NULL DEFAULT now(),
			PRIMARY KEY (room_id, operation_id)
		);
		CREATE TABLE watch_grants (
			room_id bigint NOT NULL REFERENCES room_controls(room_id),
			watch_id text NOT NULL, live_id text NOT NULL, user_id text NOT NULL,
			generation bigint NOT NULL, revision bigint NOT NULL, state text NOT NULL,
			reason text NOT NULL DEFAULT '', deadline timestamptz, revoke_op_id text NOT NULL DEFAULT '',
			PRIMARY KEY (room_id, watch_id)
		);
		CREATE TABLE mic_applications (
			room_id bigint NOT NULL REFERENCES room_controls(room_id),
			application_id text NOT NULL, live_id text NOT NULL, user_id text NOT NULL,
			watch_id text NOT NULL, watch_generation bigint NOT NULL, revision bigint NOT NULL,
			state text NOT NULL, reason text NOT NULL DEFAULT '', deadline timestamptz,
			revoke_op_id text NOT NULL DEFAULT '', PRIMARY KEY (room_id, application_id)
		);
		CREATE TABLE control_commands (
			user_id text NOT NULL, room_id bigint NOT NULL REFERENCES room_controls(room_id),
			command_id text NOT NULL, action text NOT NULL, live_id text NOT NULL DEFAULT '',
			target_id text NOT NULL DEFAULT '', outcome text NOT NULL, error_code text NOT NULL DEFAULT '',
			result_live_id text NOT NULL DEFAULT '', result_op_id text NOT NULL DEFAULT '',
			result_app_id text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now(),
			PRIMARY KEY (user_id, room_id, command_id)
		);
	`)
	if err != nil {
		t.Fatal(err)
	}

	// Un-upgraded v2 DB must report CONTROL_NOT_INITIALIZED.
	if _, err := CheckStartup(ctx, dsn, testRoomID); !errors.Is(err, ErrNotInitialized) {
		t.Fatalf("v2 DB expected CONTROL_NOT_INITIALIZED, got %v", err)
	}

	// Idempotent upgrade to v3 preserves existing counters and initializes lease columns.
	initTestDB(t, ctx, dsn)
	st, err := CheckStartup(ctx, dsn, testRoomID)
	if err != nil {
		t.Fatalf("post-v3 upgrade CheckStartup failed: %v", err)
	}
	if st.ControlVersion != 4 || st.LiveSeq != 1 || st.LiveRevision != 2 || st.OwnerID != "" || st.OwnerEpoch != 0 {
		t.Fatalf("unexpected state after v3 upgrade: %+v", st)
	}

	// Advance owner_epoch via lease acquisition, then re-run InitTx: owner_epoch must not regress.
	store, err := OpenRaw(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	lease, err := store.AcquireRoomLease(ctx, testRoomID, "inst-1", 5*time.Second)
	if err != nil || !lease.Acquired || lease.OwnerEpoch != 1 {
		t.Fatalf("acquire lease: %+v err=%v", lease, err)
	}
	initTestDB(t, ctx, dsn)
	st2, err := CheckStartup(ctx, dsn, testRoomID)
	if err != nil || st2.OwnerEpoch != 1 || st2.OwnerID != "inst-1" {
		t.Fatalf("repeat init regressed lease state: %+v err=%v", st2, err)
	}
}

func TestRoomLeaseAcquireRenewTakeoverAC75(t *testing.T) {
	ctx := t.Context()
	dsn := testdb.New(t)
	initTestDB(t, ctx, dsn)

	store, err := OpenRaw(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	// Concurrent acquisition by I1 and I2: exactly one wins with epoch=1.
	var wg sync.WaitGroup
	results := make([]LeaseInfo, 2)
	errs := make([]error, 2)
	owners := []string{"I1", "I2"}
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			results[idx], errs[idx] = store.AcquireRoomLease(ctx, testRoomID, owners[idx], 800*time.Millisecond)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("acquire[%d] err=%v", i, err)
		}
	}
	winners := 0
	var winner, loser string
	for i, res := range results {
		if res.Acquired {
			winners++
			winner = owners[i]
			if res.OwnerEpoch != 1 || res.OwnerID != winner {
				t.Fatalf("winner unexpected lease: %+v", res)
			}
		} else {
			loser = owners[i]
		}
	}
	if winners != 1 {
		t.Fatalf("expected exactly 1 winner, got %d (%+v)", winners, results)
	}

	// Winner renews; loser still cannot acquire while lease is active.
	if _, err := store.RenewRoomLease(ctx, testRoomID, winner, 1, 800*time.Millisecond); err != nil {
		t.Fatalf("winner renew failed: %v", err)
	}
	tryLoser, err := store.AcquireRoomLease(ctx, testRoomID, loser, 800*time.Millisecond)
	if err != nil || tryLoser.Acquired || tryLoser.OwnerID != winner || tryLoser.OwnerEpoch != 1 {
		t.Fatalf("loser should see active winner: %+v err=%v", tryLoser, err)
	}

	// Voluntary release preserves owner_epoch=1; loser takes over with epoch=2.
	if err := store.ReleaseRoomLease(ctx, testRoomID, winner, 1); err != nil {
		t.Fatalf("release failed: %v", err)
	}
	takeover, err := store.AcquireRoomLease(ctx, testRoomID, loser, 250*time.Millisecond)
	if err != nil || !takeover.Acquired || takeover.OwnerID != loser || takeover.OwnerEpoch != 2 {
		t.Fatalf("takeover after release: %+v err=%v", takeover, err)
	}

	// Old winner's renew with epoch=1 fails with ErrLeaseLost.
	if _, err := store.RenewRoomLease(ctx, testRoomID, winner, 1, 500*time.Millisecond); !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("stale renew expected ErrLeaseLost, got %v", err)
	}

	// Wait for loser's 250ms lease to expire; winner re-acquires with epoch=3.
	time.Sleep(350 * time.Millisecond)
	reacq, err := store.AcquireRoomLease(ctx, testRoomID, winner, 2*time.Second)
	if err != nil || !reacq.Acquired || reacq.OwnerID != winner || reacq.OwnerEpoch != 3 {
		t.Fatalf("re-acquire after expiry: %+v err=%v", reacq, err)
	}
}

func TestFencedWritesRejectStaleOwnerEpochAC76(t *testing.T) {
	ctx := t.Context()
	dsn := testdb.New(t)
	initTestDB(t, ctx, dsn)

	store, err := OpenRaw(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	// I1 acquires epoch=1 and starts L1.
	l1, err := store.AcquireRoomLease(ctx, testRoomID, "I1", 250*time.Millisecond)
	if err != nil || !l1.Acquired || l1.OwnerEpoch != 1 {
		t.Fatalf("I1 acquire: %+v err=%v", l1, err)
	}
	s1 := store.WithFence("I1", l1.OwnerEpoch)
	now := time.Now().UTC()
	sr, err := s1.CommitStartLive(ctx, StartLiveReq{
		RoomID: testRoomID, UserID: "A", CommandID: "11111111111111111111111111111111",
		ExpectedVersion: 0, Now: now, OpDeadline: now.Add(5 * time.Second),
	})
	if err != nil || !sr.CreatedNew || sr.Live.LiveID != "L1" {
		t.Fatalf("I1 StartLive: %+v err=%v", sr, err)
	}

	// Let I1's lease expire and let I2 take over with epoch=2.
	time.Sleep(350 * time.Millisecond)
	l2, err := store.AcquireRoomLease(ctx, testRoomID, "I2", 5*time.Second)
	if err != nil || !l2.Acquired || l2.OwnerEpoch != 2 {
		t.Fatalf("I2 takeover: %+v err=%v", l2, err)
	}
	s2 := store.WithFence("I2", l2.OwnerEpoch)

	// Stale I1 (epoch=1) attempts ClaimDispatch, CommitStopLive, RecordRevokeResult, and RecoverRoom -> ALL rejected with ErrLeaseLost.
	if claimed, err := s1.ClaimDispatch(ctx, testRoomID, sr.Operation.OperationID); !errors.Is(err, ErrLeaseLost) || claimed {
		t.Fatalf("stale ClaimDispatch expected ErrLeaseLost, got claimed=%v err=%v", claimed, err)
	}
	if _, err := s1.CommitStopLive(ctx, StopLiveReq{
		RoomID: testRoomID, UserID: "A", CommandID: "22222222222222222222222222222222",
		LiveID: "L1", ExpectedVersion: sr.ControlVersion, Now: now, OpDeadline: now.Add(5 * time.Second),
	}); !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("stale CommitStopLive expected ErrLeaseLost, got %v", err)
	}
	if _, err := s1.RecordRevokeResult(ctx, testRoomID, "S1", true, ""); !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("stale RecordRevokeResult expected ErrLeaseLost, got %v", err)
	}
	if _, err := s1.RecoverRoom(ctx, testRoomID, now); !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("stale RecoverRoom expected ErrLeaseLost, got %v", err)
	}

	// Verify DB was completely untouched by stale I1: control_version still sr.ControlVersion, P1 still INTENT.
	op, err := store.GetOperation(ctx, testRoomID, sr.Operation.OperationID)
	if err != nil || op == nil || op.DispatchState != DispatchIntent {
		t.Fatalf("stale I1 mutated op: %+v err=%v", op, err)
	}

	// Active I2 (epoch=2) recovers and stops L1 cleanly.
	snap, err := s2.RecoverRoom(ctx, testRoomID, now)
	if err != nil || snap.ActiveLive == nil || snap.ActiveLive.LiveID != "L1" {
		t.Fatalf("I2 RecoverRoom: %+v err=%v", snap, err)
	}
	stopRes, err := s2.CommitStopLive(ctx, StopLiveReq{
		RoomID: testRoomID, UserID: "A", CommandID: "22222222222222222222222222222222",
		LiveID: "L1", ExpectedVersion: snap.Room.ControlVersion, Now: now, OpDeadline: now.Add(5 * time.Second),
	})
	if err != nil || !stopRes.EndedNew || stopRes.Live.Phase != PhaseEnded {
		t.Fatalf("I2 CommitStopLive: %+v err=%v", stopRes, err)
	}
}
