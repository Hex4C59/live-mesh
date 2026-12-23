package controlstore

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
)

func watchOpID(watchID string, generation uint64) string {
	if generation <= 1 {
		return watchID
	}
	return fmt.Sprintf("%s-G%d", watchID, generation)
}

func loadWatchTx(ctx context.Context, tx pgx.Tx, roomID uint64, watchID string) (*WatchRecord, error) {
	var w WatchRecord
	var rid, gen, rev int64
	var st string
	var deadline *time.Time
	err := tx.QueryRow(ctx, `SELECT room_id, watch_id, live_id, user_id, generation, revision, state, reason, deadline, revoke_op_id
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

func (s *Store) CommitWatchRequest(ctx context.Context, req WatchRequestReq) (WatchMutationResp, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return WatchMutationResp{}, ErrControlUnavailable
	}
	defer tx.Rollback(ctx)
	st, err := lockRoomControl(ctx, tx, req.RoomID)
	if err != nil {
		return WatchMutationResp{}, err
	}
	if st.ControlVersion != req.ExpectedVersion {
		return WatchMutationResp{}, ErrVersionConflict
	}
	live, err := loadLiveTx(ctx, tx, req.RoomID, req.LiveID)
	if err != nil {
		return WatchMutationResp{}, err
	}
	if live == nil || live.Phase != PhaseLive || live.MediaRef == "" || st.ActiveLiveID != req.LiveID {
		return WatchMutationResp{ControlVersion: st.ControlVersion, ErrorCode: "LIVE_NOT_ACTIVE"}, nil
	}
	st.WatchSeq++
	wid := "W" + strconv.FormatUint(st.WatchSeq, 10)
	opID := watchOpID(wid, 1)
	w := WatchRecord{
		RoomID:     req.RoomID,
		WatchID:    wid,
		LiveID:     req.LiveID,
		UserID:     req.UserID,
		Generation: 1,
		Revision:   1,
		State:      WatchRequesting,
		Deadline:   req.OpDeadline,
	}
	op := OperationRecord{
		RoomID:        req.RoomID,
		OperationID:   opID,
		LiveID:        req.LiveID,
		Kind:          OpRequestWatch,
		TargetID:      wid,
		UserID:        req.UserID,
		Generation:    1,
		Status:        StatusProcessing,
		DispatchState: DispatchIntent,
		Deadline:      req.OpDeadline,
	}
	if _, err := tx.Exec(ctx, `INSERT INTO watch_grants
		(room_id, watch_id, live_id, user_id, generation, revision, state, reason, deadline, revoke_op_id)
		VALUES ($1, $2, $3, $4, 1, 1, 'REQUESTING', '', $5, '')`,
		int64(req.RoomID), wid, req.LiveID, req.UserID, req.OpDeadline); err != nil {
		return WatchMutationResp{}, ErrControlUnavailable
	}
	if _, err := tx.Exec(ctx, `INSERT INTO control_operations
		(room_id, operation_id, live_id, kind, target_id, user_id, generation, status, dispatch_state, reason, deadline)
		VALUES ($1, $2, $3, 'REQUEST_WATCH', $4, $5, 1, 'PROCESSING', 'INTENT', '', $6)`,
		int64(req.RoomID), opID, req.LiveID, wid, req.UserID, req.OpDeadline); err != nil {
		return WatchMutationResp{}, ErrControlUnavailable
	}
	if err := updateRoomControl(ctx, tx, st); err != nil {
		return WatchMutationResp{}, err
	}
	if err := commitTx(ctx, tx); err != nil {
		return WatchMutationResp{}, err
	}
	return WatchMutationResp{ControlVersion: st.ControlVersion + 1, Watch: w, Operation: &op}, nil
}

func (s *Store) CommitWatchRenew(ctx context.Context, req WatchRenewReq) (WatchMutationResp, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return WatchMutationResp{}, ErrControlUnavailable
	}
	defer tx.Rollback(ctx)
	st, err := lockRoomControl(ctx, tx, req.RoomID)
	if err != nil {
		return WatchMutationResp{}, err
	}
	if st.ControlVersion != req.ExpectedVersion {
		return WatchMutationResp{}, ErrVersionConflict
	}
	live, err := loadLiveTx(ctx, tx, req.RoomID, req.LiveID)
	if err != nil {
		return WatchMutationResp{}, err
	}
	if live == nil || live.Phase != PhaseLive || st.ActiveLiveID != req.LiveID {
		return WatchMutationResp{ControlVersion: st.ControlVersion, ErrorCode: "LIVE_NOT_ACTIVE"}, nil
	}
	w, err := loadWatchTx(ctx, tx, req.RoomID, req.WatchID)
	if err != nil {
		return WatchMutationResp{}, err
	}
	if w == nil || w.UserID != req.UserID || w.LiveID != req.LiveID || w.State != WatchRecoverable || (!w.Deadline.IsZero() && !req.Now.Before(w.Deadline)) {
		return WatchMutationResp{ControlVersion: st.ControlVersion, ErrorCode: "WATCH_EXPIRED"}, nil
	}
	w.Generation++
	w.Revision++
	w.State = WatchRenewing
	w.Deadline = req.OpDeadline
	opID := watchOpID(w.WatchID, w.Generation)
	op := OperationRecord{
		RoomID:        req.RoomID,
		OperationID:   opID,
		LiveID:        w.LiveID,
		Kind:          OpRenewWatch,
		TargetID:      w.WatchID,
		UserID:        w.UserID,
		Generation:    w.Generation,
		Status:        StatusProcessing,
		DispatchState: DispatchIntent,
		Deadline:      req.OpDeadline,
	}
	if _, err := tx.Exec(ctx, `UPDATE watch_grants
		SET generation = $3, revision = $4, state = 'RENEWING', deadline = $5
		WHERE room_id = $1 AND watch_id = $2`,
		int64(req.RoomID), w.WatchID, int64(w.Generation), int64(w.Revision), req.OpDeadline); err != nil {
		return WatchMutationResp{}, ErrControlUnavailable
	}
	if _, err := tx.Exec(ctx, `INSERT INTO control_operations
		(room_id, operation_id, live_id, kind, target_id, user_id, generation, status, dispatch_state, reason, deadline)
		VALUES ($1, $2, $3, 'RENEW_WATCH', $4, $5, $6, 'PROCESSING', 'INTENT', '', $7)`,
		int64(req.RoomID), opID, w.LiveID, w.WatchID, w.UserID, int64(w.Generation), req.OpDeadline); err != nil {
		return WatchMutationResp{}, ErrControlUnavailable
	}
	if err := updateRoomControl(ctx, tx, st); err != nil {
		return WatchMutationResp{}, err
	}
	if err := commitTx(ctx, tx); err != nil {
		return WatchMutationResp{}, err
	}
	return WatchMutationResp{ControlVersion: st.ControlVersion + 1, Watch: *w, Operation: &op}, nil
}

func (s *Store) CommitWatchGranted(ctx context.Context, roomID uint64, expectedVersion int64, watchID, liveID string, generation uint64) (WatchMutationResp, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return WatchMutationResp{}, ErrControlUnavailable
	}
	defer tx.Rollback(ctx)
	st, err := lockRoomControl(ctx, tx, roomID)
	if err != nil {
		return WatchMutationResp{}, err
	}
	if st.ControlVersion != expectedVersion {
		return WatchMutationResp{}, ErrVersionConflict
	}
	w, err := loadWatchTx(ctx, tx, roomID, watchID)
	if err != nil {
		return WatchMutationResp{}, err
	}
	if w == nil || w.LiveID != liveID || w.Generation != generation ||
		(w.State != WatchRequesting && w.State != WatchRenewing) || st.ActiveLiveID != liveID {
		return WatchMutationResp{ControlVersion: st.ControlVersion, ErrorCode: "STALE"}, nil
	}
	w.State = WatchGranted
	w.Revision++
	w.Deadline = time.Time{}
	opID := watchOpID(w.WatchID, w.Generation)
	if _, err := tx.Exec(ctx, `UPDATE watch_grants SET state = 'GRANTED', revision = $3, deadline = NULL WHERE room_id = $1 AND watch_id = $2`,
		int64(roomID), watchID, int64(w.Revision)); err != nil {
		return WatchMutationResp{}, ErrControlUnavailable
	}
	if _, err := tx.Exec(ctx, `UPDATE control_operations SET status = 'SUCCEEDED', dispatch_state = 'CONFIRMED' WHERE room_id = $1 AND operation_id = $2`,
		int64(roomID), opID); err != nil {
		return WatchMutationResp{}, ErrControlUnavailable
	}
	if err := updateRoomControl(ctx, tx, st); err != nil {
		return WatchMutationResp{}, err
	}
	if err := commitTx(ctx, tx); err != nil {
		return WatchMutationResp{}, err
	}
	return WatchMutationResp{ControlVersion: st.ControlVersion + 1, Watch: *w}, nil
}

func (s *Store) CommitWatchRecoverable(ctx context.Context, roomID uint64, expectedVersion int64, watchID string, deadline time.Time) (WatchMutationResp, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return WatchMutationResp{}, ErrControlUnavailable
	}
	defer tx.Rollback(ctx)
	st, err := lockRoomControl(ctx, tx, roomID)
	if err != nil {
		return WatchMutationResp{}, err
	}
	if st.ControlVersion != expectedVersion {
		return WatchMutationResp{}, ErrVersionConflict
	}
	w, err := loadWatchTx(ctx, tx, roomID, watchID)
	if err != nil {
		return WatchMutationResp{}, err
	}
	if w == nil || w.State != WatchGranted {
		return WatchMutationResp{ControlVersion: st.ControlVersion, ErrorCode: "STALE"}, nil
	}
	w.State = WatchRecoverable
	w.Revision++
	w.Deadline = deadline
	if _, err := tx.Exec(ctx, `UPDATE watch_grants SET state = 'RECOVERABLE', revision = $3, deadline = $4 WHERE room_id = $1 AND watch_id = $2`,
		int64(roomID), watchID, int64(w.Revision), deadline); err != nil {
		return WatchMutationResp{}, ErrControlUnavailable
	}
	if err := updateRoomControl(ctx, tx, st); err != nil {
		return WatchMutationResp{}, err
	}
	if err := commitTx(ctx, tx); err != nil {
		return WatchMutationResp{}, err
	}
	return WatchMutationResp{ControlVersion: st.ControlVersion + 1, Watch: *w}, nil
}

func (s *Store) CommitWatchEnd(ctx context.Context, req WatchEndReq) (WatchMutationResp, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return WatchMutationResp{}, ErrControlUnavailable
	}
	defer tx.Rollback(ctx)
	st, err := lockRoomControl(ctx, tx, req.RoomID)
	if err != nil {
		return WatchMutationResp{}, err
	}
	if st.ControlVersion != req.ExpectedVersion {
		return WatchMutationResp{}, ErrVersionConflict
	}
	w, err := loadWatchTx(ctx, tx, req.RoomID, req.WatchID)
	if err != nil {
		return WatchMutationResp{}, err
	}
	if w == nil || (w.State != WatchRequesting && w.State != WatchGranted && w.State != WatchRecoverable && w.State != WatchRenewing) {
		return WatchMutationResp{ControlVersion: st.ControlVersion, ErrorCode: "STALE"}, nil
	}
	// Mark any in-flight request/renew op as terminal.
	curOpID := watchOpID(w.WatchID, w.Generation)
	if req.State == WatchFailed {
		if _, err := tx.Exec(ctx, `UPDATE control_operations SET status = 'FAILED', dispatch_state = 'CONFIRMED', reason = $3
			WHERE room_id = $1 AND operation_id = $2 AND status IN ('PROCESSING', 'PENDING')`,
			int64(req.RoomID), curOpID, req.Reason); err != nil {
			return WatchMutationResp{}, ErrControlUnavailable
		}
	} else {
		if _, err := tx.Exec(ctx, `UPDATE control_operations SET status = 'CANCELLED',
			dispatch_state = CASE WHEN dispatch_state = 'INTENT' THEN 'CONFIRMED' ELSE dispatch_state END
			WHERE room_id = $1 AND operation_id = $2 AND status IN ('PROCESSING', 'PENDING')`,
			int64(req.RoomID), curOpID); err != nil {
			return WatchMutationResp{}, ErrControlUnavailable
		}
	}

	w.State = req.State
	w.Reason = req.Reason
	w.Revision++
	w.Deadline = time.Time{}

	var revOp *OperationRecord
	if req.Revoke {
		revID := "R" + w.WatchID[1:]
		w.RevokeOpID = revID
		revOp = &OperationRecord{
			RoomID:        req.RoomID,
			OperationID:   revID,
			LiveID:        w.LiveID,
			Kind:          OpRevokeWatch,
			TargetID:      w.WatchID,
			UserID:        w.UserID,
			Generation:    w.Generation,
			Status:        StatusProcessing,
			DispatchState: DispatchIntent,
			Deadline:      req.OpDeadline,
		}
		if _, err := tx.Exec(ctx, `INSERT INTO control_operations
			(room_id, operation_id, live_id, kind, target_id, user_id, generation, status, dispatch_state, reason, deadline)
			VALUES ($1, $2, $3, 'REVOKE_WATCH', $4, $5, $6, 'PROCESSING', 'INTENT', '', $7)
			ON CONFLICT (room_id, operation_id) DO NOTHING`,
			int64(req.RoomID), revID, w.LiveID, w.WatchID, w.UserID, int64(w.Generation), req.OpDeadline); err != nil {
			return WatchMutationResp{}, ErrControlUnavailable
		}
	}

	if _, err := tx.Exec(ctx, `UPDATE watch_grants
		SET state = $3, reason = $4, revision = $5, deadline = NULL, revoke_op_id = $6
		WHERE room_id = $1 AND watch_id = $2`,
		int64(req.RoomID), w.WatchID, string(w.State), w.Reason, int64(w.Revision), w.RevokeOpID); err != nil {
		return WatchMutationResp{}, ErrControlUnavailable
	}
	if err := updateRoomControl(ctx, tx, st); err != nil {
		return WatchMutationResp{}, err
	}
	if err := commitTx(ctx, tx); err != nil {
		return WatchMutationResp{}, err
	}
	w.RevokeOp = revOp
	return WatchMutationResp{ControlVersion: st.ControlVersion + 1, Watch: *w, Operation: revOp}, nil
}
