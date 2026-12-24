package controlstore

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Store provides transactional PostgreSQL persistence for live control state.
// Its connection pool is independent from roomstore's profile reader.
type Store struct {
	pool    *pgxpool.Pool
	fenceMu sync.RWMutex
	fence   LeaseFence
}

// Open validates startup readiness and opens a dedicated control connection pool.
func Open(ctx context.Context, dsn string, roomID uint64) (*Store, RoomState, error) {
	if _, err := validateDSN(dsn); err != nil {
		return nil, RoomState{}, err
	}
	poolCfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, RoomState{}, ErrInvalidConfig
	}
	poolCfg.MaxConns = 4
	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		return nil, RoomState{}, ErrStorageUnavailable
	}
	st, err := checkStartupConn(ctx, pool, roomID)
	if err != nil {
		pool.Close()
		return nil, RoomState{}, err
	}
	return &Store{pool: pool}, st, nil
}

// OpenRaw opens a pool without running CheckStartup (used in tests after Init).
func OpenRaw(ctx context.Context, dsn string) (*Store, error) {
	if _, err := validateDSN(dsn); err != nil {
		return nil, err
	}
	poolCfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, ErrInvalidConfig
	}
	poolCfg.MaxConns = 4
	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		return nil, ErrStorageUnavailable
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, ErrStorageUnavailable
	}
	return &Store{pool: pool}, nil
}

func (s *Store) Close() {
	if s != nil && s.pool != nil {
		s.pool.Close()
	}
}

func (s *Store) Pool() *pgxpool.Pool { return s.pool }

// commitTx distinguishes a known rollback from an uncertain commit outcome
// (e.g., network drop after sending COMMIT).
func commitTx(ctx context.Context, tx pgx.Tx) error {
	if err := tx.Commit(ctx); err != nil {
		var pgErr *pgconn.PgError
		if errors.Is(err, pgx.ErrTxCommitRollback) || (errors.As(err, &pgErr) && pgErr.Severity == "ERROR") {
			return ErrControlUnavailable
		}
		return ErrCommitUnknown
	}
	return nil
}

func lockRoomControl(ctx context.Context, tx pgx.Tx, roomID uint64) (RoomState, error) {
	var st RoomState
	var rid, liveRev, liveSeq, watchSeq, micSeq int64
	var leaseActive bool
	err := tx.QueryRow(ctx, `SELECT room_id, control_version, active_live_id, live_revision, live_seq, watch_seq, mic_seq,
		owner_id, owner_epoch, lease_until, (lease_until > NOW())
		FROM room_controls WHERE room_id = $1 FOR UPDATE`, int64(roomID)).Scan(
		&rid, &st.ControlVersion, &st.ActiveLiveID, &liveRev, &liveSeq, &watchSeq, &micSeq,
		&st.OwnerID, &st.OwnerEpoch, &st.LeaseUntil, &leaseActive,
	)
	if errors.Is(err, pgx.ErrNoRows) || isUndefinedTable(err) || isUndefinedColumn(err) {
		return RoomState{}, ErrNotInitialized
	}
	if err != nil {
		return RoomState{}, ErrControlUnavailable
	}
	if fence := leaseFenceFromCtx(ctx); fence.OwnerID != "" {
		if st.OwnerID != fence.OwnerID || st.OwnerEpoch != fence.OwnerEpoch || !leaseActive {
			return RoomState{}, ErrLeaseLost
		}
	}
	st.RoomID = uint64(rid)
	st.LiveRevision = uint64(liveRev)
	st.LiveSeq = uint64(liveSeq)
	st.WatchSeq = uint64(watchSeq)
	st.MicSeq = uint64(micSeq)
	return st, nil
}

func updateRoomControl(ctx context.Context, tx pgx.Tx, st RoomState) error {
	if fence := leaseFenceFromCtx(ctx); fence.OwnerID != "" {
		tag, err := tx.Exec(ctx, `UPDATE room_controls
			SET control_version = $2, active_live_id = $3, live_revision = $4,
			    live_seq = $5, watch_seq = $6, mic_seq = $7
			WHERE room_id = $1 AND control_version = $8
			  AND owner_id = $9 AND owner_epoch = $10 AND lease_until > NOW()`,
			int64(st.RoomID), st.ControlVersion+1, st.ActiveLiveID, int64(st.LiveRevision),
			int64(st.LiveSeq), int64(st.WatchSeq), int64(st.MicSeq), st.ControlVersion,
			fence.OwnerID, fence.OwnerEpoch,
		)
		if err != nil {
			return ErrControlUnavailable
		}
		if tag.RowsAffected() != 1 {
			return ErrLeaseLost
		}
		return nil
	}
	tag, err := tx.Exec(ctx, `UPDATE room_controls
		SET control_version = $2, active_live_id = $3, live_revision = $4,
		    live_seq = $5, watch_seq = $6, mic_seq = $7
		WHERE room_id = $1 AND control_version = $8`,
		int64(st.RoomID), st.ControlVersion+1, st.ActiveLiveID, int64(st.LiveRevision),
		int64(st.LiveSeq), int64(st.WatchSeq), int64(st.MicSeq), st.ControlVersion,
	)
	if err != nil {
		return ErrControlUnavailable
	}
	if tag.RowsAffected() != 1 {
		return ErrVersionConflict
	}
	return nil
}

// LoadRoomState acquires a shared lock on room_controls so any in-flight write
// transaction on the primary commits or rolls back before returning.
func (s *Store) LoadRoomState(ctx context.Context, roomID uint64) (RoomState, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return RoomState{}, ErrControlUnavailable
	}
	defer tx.Rollback(ctx)
	var st RoomState
	var rid, liveRev, liveSeq, watchSeq, micSeq int64
	err = tx.QueryRow(ctx, `SELECT room_id, control_version, active_live_id, live_revision, live_seq, watch_seq, mic_seq,
		owner_id, owner_epoch, lease_until
		FROM room_controls WHERE room_id = $1 FOR SHARE`, int64(roomID)).Scan(
		&rid, &st.ControlVersion, &st.ActiveLiveID, &liveRev, &liveSeq, &watchSeq, &micSeq,
		&st.OwnerID, &st.OwnerEpoch, &st.LeaseUntil,
	)
	if errors.Is(err, pgx.ErrNoRows) || isUndefinedTable(err) || isUndefinedColumn(err) {
		return RoomState{}, ErrNotInitialized
	}
	if err != nil {
		return RoomState{}, ErrControlUnavailable
	}
	st.RoomID = uint64(rid)
	st.LiveRevision = uint64(liveRev)
	st.LiveSeq = uint64(liveSeq)
	st.WatchSeq = uint64(watchSeq)
	st.MicSeq = uint64(micSeq)
	return st, nil
}

func loadOperationTx(ctx context.Context, tx pgx.Tx, roomID uint64, opID string) (*OperationRecord, error) {
	if opID == "" {
		return nil, nil
	}
	var op OperationRecord
	var rid, gen int64
	var kind, status, disp string
	err := tx.QueryRow(ctx, `SELECT room_id, operation_id, live_id, kind, target_id, user_id, generation, status, dispatch_state, reason, deadline
		FROM control_operations WHERE room_id = $1 AND operation_id = $2`, int64(roomID), opID).Scan(
		&rid, &op.OperationID, &op.LiveID, &kind, &op.TargetID, &op.UserID, &gen, &status, &disp, &op.Reason, &op.Deadline,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, ErrControlUnavailable
	}
	op.RoomID = uint64(rid)
	op.Generation = uint64(gen)
	op.Kind = OpKind(kind)
	op.Status = OpStatus(status)
	op.DispatchState = DispatchState(disp)
	return &op, nil
}

func loadMicTx(ctx context.Context, tx pgx.Tx, roomID uint64, appID string) (*MicRecord, error) {
	if appID == "" {
		return nil, nil
	}
	var m MicRecord
	var rid, wgen, rev int64
	var st string
	var deadline *time.Time
	err := tx.QueryRow(ctx, `SELECT room_id, application_id, live_id, user_id, watch_id, watch_generation, revision, state, reason, deadline, revoke_op_id
		FROM mic_applications WHERE room_id = $1 AND application_id = $2`, int64(roomID), appID).Scan(
		&rid, &m.ApplicationID, &m.LiveID, &m.UserID, &m.WatchID, &wgen, &rev, &st, &m.Reason, &deadline, &m.RevokeOpID,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, ErrControlUnavailable
	}
	m.RoomID = uint64(rid)
	m.WatchGeneration = uint64(wgen)
	m.Revision = uint64(rev)
	m.State = MicState(st)
	if deadline != nil {
		m.Deadline = *deadline
	}
	if m.RevokeOpID != "" {
		revOp, err := loadOperationTx(ctx, tx, roomID, m.RevokeOpID)
		if err != nil {
			return nil, err
		}
		m.RevokeOp = revOp
	}
	return &m, nil
}

func loadLiveTx(ctx context.Context, tx pgx.Tx, roomID uint64, liveID string) (*LiveRecord, error) {
	if liveID == "" {
		return nil, nil
	}
	var l LiveRecord
	var rid, rev, seatRev int64
	var phase string
	err := tx.QueryRow(ctx, `SELECT room_id, live_id, phase, revision, start_op_id, stop_op_id, media_ref, seat_revision
		FROM live_broadcasts WHERE room_id = $1 AND live_id = $2`, int64(roomID), liveID).Scan(
		&rid, &l.LiveID, &phase, &rev, &l.StartOpID, &l.StopOpID, &l.MediaRef, &seatRev,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, ErrControlUnavailable
	}
	l.RoomID = uint64(rid)
	l.Phase = LivePhase(phase)
	l.Revision = uint64(rev)
	l.SeatRevision = uint64(seatRev)
	return &l, nil
}

func loadCommandTx(ctx context.Context, tx pgx.Tx, roomID uint64, userID, commandID string) (*CommandResult, error) {
	var cr CommandResult
	var rid int64
	var action, resLive, resOp, resApp string
	err := tx.QueryRow(ctx, `SELECT user_id, room_id, command_id, action, live_id, target_id, outcome, error_code, result_live_id, result_op_id, result_app_id
		FROM control_commands WHERE user_id = $1 AND room_id = $2 AND command_id = $3`, userID, int64(roomID), commandID).Scan(
		&cr.UserID, &rid, &cr.CommandID, &action, &cr.LiveID, &cr.TargetID, &cr.Outcome, &cr.ErrorCode, &resLive, &resOp, &resApp,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrCommandNotFound
	}
	if err != nil {
		return nil, ErrControlUnavailable
	}
	cr.RoomID = uint64(rid)
	cr.Action = CommandAction(action)
	if resOp != "" {
		op, err := loadOperationTx(ctx, tx, roomID, resOp)
		if err != nil {
			return nil, err
		}
		cr.Operation = op
	}
	if resApp != "" {
		m, err := loadMicTx(ctx, tx, roomID, resApp)
		if err != nil {
			return nil, err
		}
		cr.Mic = m
	}
	return &cr, nil
}

// GetCommandResult acquires FOR SHARE on room_controls before reading the
// command ledger so in-flight transactions resolve before COMMAND_NOT_FOUND
// can be reported (AC-45, AC-46, AC-47).
func (s *Store) GetCommandResult(ctx context.Context, roomID uint64, userID, commandID string) (*CommandResult, error) {
	if !ValidCommandID(commandID) {
		return nil, ErrCommandNotFound
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, ErrControlUnavailable
	}
	defer tx.Rollback(ctx)
	var ver int64
	if err := tx.QueryRow(ctx, `SELECT control_version FROM room_controls WHERE room_id = $1 FOR SHARE`, int64(roomID)).Scan(&ver); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotInitialized
		}
		return nil, ErrControlUnavailable
	}
	return loadCommandTx(ctx, tx, roomID, userID, commandID)
}

func (s *Store) GetOperation(ctx context.Context, roomID uint64, opID string) (*OperationRecord, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, ErrControlUnavailable
	}
	defer tx.Rollback(ctx)
	return loadOperationTx(ctx, tx, roomID, opID)
}

func (s *Store) GetLive(ctx context.Context, roomID uint64, liveID string) (*LiveRecord, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, ErrControlUnavailable
	}
	defer tx.Rollback(ctx)
	return loadLiveTx(ctx, tx, roomID, liveID)
}

func (s *Store) GetMic(ctx context.Context, roomID uint64, appID string) (*MicRecord, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, ErrControlUnavailable
	}
	defer tx.Rollback(ctx)
	return loadMicTx(ctx, tx, roomID, appID)
}

func (s *Store) GetWatch(ctx context.Context, roomID uint64, watchID string) (*WatchRecord, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, ErrControlUnavailable
	}
	defer tx.Rollback(ctx)
	var w WatchRecord
	var rid, gen, rev int64
	var st string
	var deadline *time.Time
	err = tx.QueryRow(ctx, `SELECT room_id, watch_id, live_id, user_id, generation, revision, state, reason, deadline, revoke_op_id
		FROM watch_grants WHERE room_id = $1 AND watch_id = $2`, int64(roomID), watchID).Scan(
		&rid, &w.WatchID, &w.LiveID, &w.UserID, &gen, &rev, &st, &w.Reason, &deadline, &w.RevokeOpID,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, ErrControlUnavailable
	}
	w.RoomID = uint64(rid)
	w.Generation = uint64(gen)
	w.Revision = uint64(rev)
	w.State = WatchState(st)
	if deadline != nil {
		w.Deadline = *deadline
	}
	if w.RevokeOpID != "" {
		op, err := loadOperationTx(ctx, tx, roomID, w.RevokeOpID)
		if err != nil {
			return nil, err
		}
		w.RevokeOp = op
	}
	return &w, nil
}

// ClaimDispatch atomically transitions an operation from INTENT to DISPATCHED.
// Only the caller that receives claimed=true may invoke the media adapter (AC-50).
func (s *Store) ClaimDispatch(ctx context.Context, roomID uint64, opID string) (bool, error) {
	ctx, tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)
	if err := checkFenceTx(ctx, tx, roomID); err != nil {
		return false, err
	}
	return claimDispatchTx(ctx, tx, roomID, opID)
}

func claimDispatchTx(ctx context.Context, tx pgx.Tx, roomID uint64, opID string) (bool, error) {
	tag, err := tx.Exec(ctx, `UPDATE control_operations
		SET dispatch_state = 'DISPATCHED'
		WHERE room_id = $1 AND operation_id = $2 AND dispatch_state = 'INTENT' AND status = 'PROCESSING'`,
		int64(roomID), opID)
	if err != nil {
		return false, ErrControlUnavailable
	}
	if err := commitTx(ctx, tx); err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

// MarkDispatchUncertain marks a dispatched operation as UNCERTAIN when the
// external outcome cannot be confirmed (AC-51).
func (s *Store) MarkDispatchUncertain(ctx context.Context, roomID uint64, opID string) error {
	ctx, tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err := checkFenceTx(ctx, tx, roomID); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE control_operations
		SET dispatch_state = 'UNCERTAIN'
		WHERE room_id = $1 AND operation_id = $2 AND status IN ('PROCESSING', 'PENDING')`,
		int64(roomID), opID)
	if err != nil {
		return ErrControlUnavailable
	}
	return commitTx(ctx, tx)
}
