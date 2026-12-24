package controlstore

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

var controlTables = []string{
	"room_controls",
	"live_broadcasts",
	"control_operations",
	"watch_grants",
	"mic_applications",
	"control_commands",
}

const schemaDDL = `
CREATE TABLE IF NOT EXISTS room_controls (
	room_id bigint PRIMARY KEY REFERENCES room_profiles(room_id),
	control_version bigint NOT NULL DEFAULT 0 CHECK (control_version >= 0),
	active_live_id text NOT NULL DEFAULT '',
	live_revision bigint NOT NULL DEFAULT 0 CHECK (live_revision >= 0),
	live_seq bigint NOT NULL DEFAULT 0 CHECK (live_seq >= 0),
	watch_seq bigint NOT NULL DEFAULT 0 CHECK (watch_seq >= 0),
	mic_seq bigint NOT NULL DEFAULT 0 CHECK (mic_seq >= 0),
	owner_id text NOT NULL DEFAULT '',
	owner_epoch bigint NOT NULL DEFAULT 0 CHECK (owner_epoch >= 0),
	lease_until timestamptz NOT NULL DEFAULT TIMESTAMPTZ 'epoch'
);

ALTER TABLE room_controls ADD COLUMN IF NOT EXISTS owner_id text NOT NULL DEFAULT '';
ALTER TABLE room_controls ADD COLUMN IF NOT EXISTS owner_epoch bigint NOT NULL DEFAULT 0 CHECK (owner_epoch >= 0);
ALTER TABLE room_controls ADD COLUMN IF NOT EXISTS lease_until timestamptz NOT NULL DEFAULT TIMESTAMPTZ 'epoch';

CREATE TABLE IF NOT EXISTS live_broadcasts (
	room_id bigint NOT NULL REFERENCES room_controls(room_id),
	live_id text NOT NULL CHECK (live_id <> ''),
	phase text NOT NULL CHECK (phase IN ('PREPARING', 'LIVE', 'ENDED')),
	revision bigint NOT NULL CHECK (revision > 0),
	start_op_id text NOT NULL CHECK (start_op_id <> ''),
	stop_op_id text NOT NULL DEFAULT '',
	media_ref text NOT NULL DEFAULT '',
	seat_revision bigint NOT NULL DEFAULT 0 CHECK (seat_revision >= 0),
	created_at timestamptz NOT NULL DEFAULT now(),
	ended_at timestamptz,
	PRIMARY KEY (room_id, live_id)
);

CREATE UNIQUE INDEX IF NOT EXISTS live_broadcasts_one_active
	ON live_broadcasts (room_id)
	WHERE phase IN ('PREPARING', 'LIVE');

CREATE TABLE IF NOT EXISTS control_operations (
	room_id bigint NOT NULL REFERENCES room_controls(room_id),
	operation_id text NOT NULL CHECK (operation_id <> ''),
	live_id text NOT NULL CHECK (live_id <> ''),
	kind text NOT NULL CHECK (kind IN ('PUBLISH', 'REVOKE_LIVE', 'REQUEST_WATCH', 'RENEW_WATCH', 'REVOKE_WATCH', 'REQUEST_MIC', 'REVOKE_MIC')),
	target_id text NOT NULL DEFAULT '',
	user_id text NOT NULL DEFAULT '',
	generation bigint NOT NULL DEFAULT 0 CHECK (generation >= 0),
	status text NOT NULL CHECK (status IN ('PROCESSING', 'PENDING', 'SUCCEEDED', 'FAILED', 'CANCELLED')),
	dispatch_state text NOT NULL CHECK (dispatch_state IN ('INTENT', 'DISPATCHED', 'CONFIRMED', 'UNCERTAIN')),
	reason text NOT NULL DEFAULT '',
	deadline timestamptz NOT NULL,
	created_at timestamptz NOT NULL DEFAULT now(),
	PRIMARY KEY (room_id, operation_id)
);

CREATE INDEX IF NOT EXISTS control_operations_unsettled
	ON control_operations (room_id, status, dispatch_state);

CREATE TABLE IF NOT EXISTS watch_grants (
	room_id bigint NOT NULL REFERENCES room_controls(room_id),
	watch_id text NOT NULL CHECK (watch_id <> ''),
	live_id text NOT NULL CHECK (live_id <> ''),
	user_id text NOT NULL CHECK (user_id <> ''),
	generation bigint NOT NULL CHECK (generation > 0),
	revision bigint NOT NULL CHECK (revision > 0),
	state text NOT NULL CHECK (state IN ('REQUESTING', 'GRANTED', 'RECOVERABLE', 'RENEWING', 'FAILED', 'CANCELLED', 'EXPIRED')),
	reason text NOT NULL DEFAULT '',
	deadline timestamptz,
	revoke_op_id text NOT NULL DEFAULT '',
	PRIMARY KEY (room_id, watch_id)
);

CREATE UNIQUE INDEX IF NOT EXISTS watch_grants_one_active_per_user
	ON watch_grants (room_id, live_id, user_id)
	WHERE state IN ('REQUESTING', 'GRANTED', 'RECOVERABLE', 'RENEWING');

CREATE TABLE IF NOT EXISTS mic_applications (
	room_id bigint NOT NULL REFERENCES room_controls(room_id),
	application_id text NOT NULL CHECK (application_id <> ''),
	live_id text NOT NULL CHECK (live_id <> ''),
	user_id text NOT NULL CHECK (user_id <> ''),
	watch_id text NOT NULL CHECK (watch_id <> ''),
	watch_generation bigint NOT NULL CHECK (watch_generation > 0),
	revision bigint NOT NULL CHECK (revision > 0),
	state text NOT NULL CHECK (state IN ('WAITING', 'RESERVED', 'ACTIVE', 'ENDED')),
	reason text NOT NULL DEFAULT '',
	deadline timestamptz,
	revoke_op_id text NOT NULL DEFAULT '',
	PRIMARY KEY (room_id, application_id)
);

CREATE UNIQUE INDEX IF NOT EXISTS mic_applications_one_seat
	ON mic_applications (room_id, live_id)
	WHERE state IN ('RESERVED', 'ACTIVE');

CREATE UNIQUE INDEX IF NOT EXISTS mic_applications_one_active_per_user
	ON mic_applications (room_id, live_id, user_id)
	WHERE state IN ('WAITING', 'RESERVED', 'ACTIVE');

CREATE TABLE IF NOT EXISTS control_commands (
	user_id text NOT NULL CHECK (user_id <> ''),
	room_id bigint NOT NULL REFERENCES room_controls(room_id),
	command_id text NOT NULL CHECK (command_id ~ '^[0-9a-f]{32}$'),
	action text NOT NULL CHECK (action IN ('START_LIVE', 'STOP_LIVE', 'APPLY_MIC', 'APPROVE_MIC', 'REJECT_MIC', 'LEAVE_MIC')),
	live_id text NOT NULL DEFAULT '',
	target_id text NOT NULL DEFAULT '',
	outcome text NOT NULL CHECK (outcome IN ('ACCEPTED', 'REJECTED')),
	error_code text NOT NULL DEFAULT '',
	result_live_id text NOT NULL DEFAULT '',
	result_op_id text NOT NULL DEFAULT '',
	result_app_id text NOT NULL DEFAULT '',
	created_at timestamptz NOT NULL DEFAULT now(),
	PRIMARY KEY (user_id, room_id, command_id)
);
`

// InitTx creates or upgrades the control tables and ensures the preset room
// control row exists inside the caller's transaction (idempotent).
func InitTx(ctx context.Context, tx pgx.Tx, roomID uint64) error {
	if _, err := tx.Exec(ctx, schemaDDL); err != nil {
		return ErrStorageUnavailable
	}
	if _, err := tx.Exec(ctx, `INSERT INTO room_controls (room_id) VALUES ($1) ON CONFLICT (room_id) DO NOTHING`, int64(roomID)); err != nil {
		return ErrStorageUnavailable
	}
	return nil
}

func validateDSN(dsn string) (*pgx.ConnConfig, error) {
	u, err := url.Parse(dsn)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") || u.Hostname() == "" || len(u.Path) < 2 || u.Fragment != "" {
		return nil, ErrInvalidConfig
	}
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		return nil, ErrInvalidConfig
	}
	return cfg, nil
}

func isUndefinedTable(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "42P01"
}

func isUndefinedColumn(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "42703"
}

// CheckStartup performs a strictly read-only verification of control tables,
// structural integrity, and settled state before server readiness.
func CheckStartup(ctx context.Context, dsn string, roomID uint64) (RoomState, error) {
	cfg, err := validateDSN(dsn)
	if err != nil {
		return RoomState{}, err
	}
	c, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return RoomState{}, ErrStorageUnavailable
	}
	defer c.Close(ctx)
	return checkStartupConn(ctx, c, roomID)
}

func checkStartupConn(ctx context.Context, q interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
	QueryRow(context.Context, string, ...any) pgx.Row
}, roomID uint64) (RoomState, error) {
	// 1. Verify all 6 control tables exist in the active search_path.
	for _, table := range controlTables {
		var reg *string
		if err := q.QueryRow(ctx, `SELECT to_regclass($1)::text`, table).Scan(&reg); err != nil {
			return RoomState{}, ErrStorageUnavailable
		}
		if reg == nil || *reg == "" {
			return RoomState{}, ErrNotInitialized
		}
	}

	// 2. Read room_controls header (including Schema v3 lease columns).
	var st RoomState
	var rid, liveRev, liveSeq, watchSeq, micSeq int64
	err := q.QueryRow(ctx, `SELECT room_id, control_version, active_live_id, live_revision, live_seq, watch_seq, mic_seq, owner_id, owner_epoch, lease_until
		FROM room_controls WHERE room_id = $1`, int64(roomID)).Scan(
		&rid, &st.ControlVersion, &st.ActiveLiveID, &liveRev, &liveSeq, &watchSeq, &micSeq, &st.OwnerID, &st.OwnerEpoch, &st.LeaseUntil,
	)
	if errors.Is(err, pgx.ErrNoRows) || isUndefinedTable(err) || isUndefinedColumn(err) {
		return RoomState{}, ErrNotInitialized
	}
	if err != nil {
		return RoomState{}, ErrStorageUnavailable
	}
	if rid != int64(roomID) || st.ControlVersion < 0 || liveRev < 0 || liveSeq < 0 || watchSeq < 0 || micSeq < 0 || st.OwnerEpoch < 0 {
		return RoomState{}, ErrInvalidState
	}
	st.RoomID = uint64(rid)
	st.LiveRevision = uint64(liveRev)
	st.LiveSeq = uint64(liveSeq)
	st.WatchSeq = uint64(watchSeq)
	st.MicSeq = uint64(micSeq)

	// 3. Validate broadcasts against counters and active_live_id.
	rows, err := q.Query(ctx, `SELECT live_id, phase, revision, start_op_id, stop_op_id FROM live_broadcasts WHERE room_id = $1`, int64(roomID))
	if err != nil {
		return RoomState{}, ErrStorageUnavailable
	}
	var activeLives []string
	var maxLiveRev uint64
	var maxLiveSeq uint64
	liveExists := make(map[string]LivePhase)
	for rows.Next() {
		var lid, phase, startOp, stopOp string
		var rev int64
		if err := rows.Scan(&lid, &phase, &rev, &startOp, &stopOp); err != nil {
			rows.Close()
			return RoomState{}, ErrStorageUnavailable
		}
		if rev <= 0 || startOp == "" {
			rows.Close()
			return RoomState{}, ErrInvalidState
		}
		n, ok := parsePrefixedSeq(lid, "L")
		if !ok {
			rows.Close()
			return RoomState{}, ErrInvalidState
		}
		if n > maxLiveSeq {
			maxLiveSeq = n
		}
		if uint64(rev) > maxLiveRev {
			maxLiveRev = uint64(rev)
		}
		lp := LivePhase(phase)
		liveExists[lid] = lp
		if lp == PhasePreparing || lp == PhaseLive {
			activeLives = append(activeLives, lid)
		} else if lp != PhaseEnded {
			rows.Close()
			return RoomState{}, ErrInvalidState
		}
	}
	if err := rows.Err(); err != nil {
		return RoomState{}, ErrStorageUnavailable
	}
	if maxLiveSeq > st.LiveSeq || maxLiveRev > st.LiveRevision {
		return RoomState{}, ErrInvalidState
	}
	if len(activeLives) > 1 {
		return RoomState{}, ErrInvalidState
	}
	if len(activeLives) == 1 && st.ActiveLiveID != activeLives[0] {
		return RoomState{}, ErrInvalidState
	}
	if len(activeLives) == 0 && st.ActiveLiveID != "" {
		return RoomState{}, ErrInvalidState
	}

	// 4. Validate watches against watch_seq and active live consistency.
	wRows, err := q.Query(ctx, `SELECT watch_id, live_id, state FROM watch_grants WHERE room_id = $1`, int64(roomID))
	if err != nil {
		return RoomState{}, ErrStorageUnavailable
	}
	var maxWatchSeq uint64
	var hasActiveWatch bool
	for wRows.Next() {
		var wid, lid, ws string
		if err := wRows.Scan(&wid, &lid, &ws); err != nil {
			wRows.Close()
			return RoomState{}, ErrStorageUnavailable
		}
		n, ok := parsePrefixedSeq(wid, "W")
		if !ok {
			wRows.Close()
			return RoomState{}, ErrInvalidState
		}
		if n > maxWatchSeq {
			maxWatchSeq = n
		}
		lp, ok := liveExists[lid]
		if !ok {
			wRows.Close()
			return RoomState{}, ErrInvalidState
		}
		switch WatchState(ws) {
		case WatchRequesting, WatchGranted, WatchRecoverable, WatchRenewing:
			if lp == PhaseEnded {
				wRows.Close()
				return RoomState{}, ErrInvalidState
			}
			hasActiveWatch = true
		}
	}
	if err := wRows.Err(); err != nil {
		return RoomState{}, ErrStorageUnavailable
	}
	if maxWatchSeq > st.WatchSeq {
		return RoomState{}, ErrInvalidState
	}

	// 5. Validate mic applications against mic_seq and active live consistency.
	mRows, err := q.Query(ctx, `SELECT application_id, live_id, state FROM mic_applications WHERE room_id = $1`, int64(roomID))
	if err != nil {
		return RoomState{}, ErrStorageUnavailable
	}
	var maxMicSeq uint64
	var hasActiveMic bool
	for mRows.Next() {
		var aid, lid, ms string
		if err := mRows.Scan(&aid, &lid, &ms); err != nil {
			mRows.Close()
			return RoomState{}, ErrStorageUnavailable
		}
		n, ok := parsePrefixedSeq(aid, "Q")
		if !ok {
			mRows.Close()
			return RoomState{}, ErrInvalidState
		}
		if n > maxMicSeq {
			maxMicSeq = n
		}
		lp, ok := liveExists[lid]
		if !ok {
			mRows.Close()
			return RoomState{}, ErrInvalidState
		}
		switch MicState(ms) {
		case MicWaiting, MicReserved, MicActive:
			if lp == PhaseEnded {
				mRows.Close()
				return RoomState{}, ErrInvalidState
			}
			hasActiveMic = true
		}
	}
	if err := mRows.Err(); err != nil {
		return RoomState{}, ErrStorageUnavailable
	}
	if maxMicSeq > st.MicSeq {
		return RoomState{}, ErrInvalidState
	}

	// 6. Validate operations: check referential integrity and unsettled work.
	oRows, err := q.Query(ctx, `SELECT operation_id, live_id, status, dispatch_state FROM control_operations WHERE room_id = $1`, int64(roomID))
	if err != nil {
		return RoomState{}, ErrStorageUnavailable
	}
	var hasUnsettledOp bool
	for oRows.Next() {
		var oid, lid, status, disp string
		if err := oRows.Scan(&oid, &lid, &status, &disp); err != nil {
			oRows.Close()
			return RoomState{}, ErrStorageUnavailable
		}
		if _, ok := liveExists[lid]; !ok {
			oRows.Close()
			return RoomState{}, ErrInvalidState
		}
		switch OpStatus(status) {
		case StatusProcessing, StatusPending:
			hasUnsettledOp = true
		case StatusSucceeded, StatusFailed, StatusCancelled:
			if DispatchState(disp) == DispatchUncertain {
				hasUnsettledOp = true
			}
		default:
			oRows.Close()
			return RoomState{}, ErrInvalidState
		}
	}
	if err := oRows.Err(); err != nil {
		return RoomState{}, ErrStorageUnavailable
	}

	// 7. Block startup if any active live or unsettled media/control work exists.
	if len(activeLives) > 0 || hasUnsettledOp || hasActiveWatch || hasActiveMic {
		return RoomState{}, ErrRecoveryRequired
	}
	return st, nil
}

func parsePrefixedSeq(id, prefix string) (uint64, bool) {
	if !strings.HasPrefix(id, prefix) || len(id) <= len(prefix) {
		return 0, false
	}
	n, err := strconv.ParseUint(id[len(prefix):], 10, 64)
	if err != nil || n == 0 {
		return 0, false
	}
	if fmt.Sprintf("%s%d", prefix, n) != id {
		return 0, false
	}
	return n, true
}
