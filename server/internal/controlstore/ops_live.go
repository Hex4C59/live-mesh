package controlstore

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
)

func (s *Store) CommitStartLive(ctx context.Context, req StartLiveReq) (StartLiveResp, error) {
	ctx, tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return StartLiveResp{}, err
	}
	defer tx.Rollback(ctx)
	return commitStartLiveTx(ctx, tx, req)
}

func commitStartLiveTx(ctx context.Context, tx pgx.Tx, req StartLiveReq) (StartLiveResp, error) {
	if !ValidCommandID(req.CommandID) {
		return StartLiveResp{}, ErrCommandConflict
	}
	st, err := lockRoomControl(ctx, tx, req.RoomID)
	if err != nil {
		return StartLiveResp{}, err
	}
	// Check idempotent command ledger first (even if control_version moved,
	// a replayed command_id returns its original decision without bumping version).
	if prev, err := loadCommandTx(ctx, tx, req.RoomID, req.UserID, req.CommandID); err == nil {
		if prev.Action != ActionStartLive || prev.LiveID != "" || prev.TargetID != "" {
			return StartLiveResp{}, ErrCommandConflict
		}
		if prev.Outcome == "REJECTED" {
			return StartLiveResp{ControlVersion: st.ControlVersion, Replayed: true, ErrorCode: prev.ErrorCode}, nil
		}
		if prev.Operation == nil {
			return StartLiveResp{}, ErrInvalidState
		}
		live, err := loadLiveTx(ctx, tx, req.RoomID, prev.Operation.LiveID)
		if err != nil || live == nil {
			return StartLiveResp{}, ErrInvalidState
		}
		return StartLiveResp{
			ControlVersion: st.ControlVersion,
			Replayed:       true,
			Live:           *live,
			Operation:      *prev.Operation,
		}, nil
	} else if !errors.Is(err, ErrCommandNotFound) {
		return StartLiveResp{}, err
	}

	if st.ControlVersion != req.ExpectedVersion {
		return StartLiveResp{}, ErrVersionConflict
	}

	// If an active live already exists (PREPARING or LIVE), AC-04 requires
	// returning the existing broadcast and its original Start operation.
	if st.ActiveLiveID != "" {
		live, err := loadLiveTx(ctx, tx, req.RoomID, st.ActiveLiveID)
		if err != nil || live == nil {
			return StartLiveResp{}, ErrInvalidState
		}
		op, err := loadOperationTx(ctx, tx, req.RoomID, live.StartOpID)
		if err != nil || op == nil {
			return StartLiveResp{}, ErrInvalidState
		}
		_, err = tx.Exec(ctx, `INSERT INTO control_commands
			(user_id, room_id, command_id, action, live_id, target_id, outcome, error_code, result_live_id, result_op_id, result_app_id)
			VALUES ($1, $2, $3, $4, '', '', 'ACCEPTED', '', $5, $6, '')`,
			req.UserID, int64(req.RoomID), req.CommandID, string(ActionStartLive), live.LiveID, op.OperationID)
		if err != nil {
			return StartLiveResp{}, ErrControlUnavailable
		}
		if err := updateRoomControl(ctx, tx, st); err != nil {
			return StartLiveResp{}, err
		}
		if err := commitTx(ctx, tx); err != nil {
			return StartLiveResp{}, err
		}
		return StartLiveResp{
			ControlVersion: st.ControlVersion + 1,
			CreatedNew:     false,
			Live:           *live,
			Operation:      *op,
		}, nil
	}

	// Allocate new broadcast ID, publish op ID, and increment room live_revision.
	st.LiveSeq++
	st.LiveRevision++
	seq := strconv.FormatUint(st.LiveSeq, 10)
	liveID := "L" + seq
	pubID := "P" + seq
	st.ActiveLiveID = liveID

	live := LiveRecord{
		RoomID:    req.RoomID,
		LiveID:    liveID,
		Phase:     PhasePreparing,
		Revision:  st.LiveRevision,
		StartOpID: pubID,
	}
	op := OperationRecord{
		RoomID:        req.RoomID,
		OperationID:   pubID,
		LiveID:        liveID,
		Kind:          OpPublish,
		TargetID:      pubID,
		UserID:        req.UserID,
		Status:        StatusProcessing,
		DispatchState: DispatchIntent,
		Deadline:      req.OpDeadline,
	}

	if _, err := tx.Exec(ctx, `INSERT INTO live_broadcasts
		(room_id, live_id, phase, revision, start_op_id, stop_op_id, media_ref, seat_revision)
		VALUES ($1, $2, 'PREPARING', $3, $4, '', '', 0)`,
		int64(req.RoomID), liveID, int64(live.Revision), pubID); err != nil {
		return StartLiveResp{}, ErrControlUnavailable
	}
	if _, err := tx.Exec(ctx, `INSERT INTO control_operations
		(room_id, operation_id, live_id, kind, target_id, user_id, generation, status, dispatch_state, reason, deadline)
		VALUES ($1, $2, $3, 'PUBLISH', $4, $5, 0, 'PROCESSING', 'INTENT', '', $6)`,
		int64(req.RoomID), pubID, liveID, pubID, req.UserID, req.OpDeadline); err != nil {
		return StartLiveResp{}, ErrControlUnavailable
	}
	if _, err := tx.Exec(ctx, `INSERT INTO control_commands
		(user_id, room_id, command_id, action, live_id, target_id, outcome, error_code, result_live_id, result_op_id, result_app_id)
		VALUES ($1, $2, $3, $4, '', '', 'ACCEPTED', '', $5, $6, '')`,
		req.UserID, int64(req.RoomID), req.CommandID, string(ActionStartLive), liveID, pubID); err != nil {
		return StartLiveResp{}, ErrControlUnavailable
	}
	if err := updateRoomControl(ctx, tx, st); err != nil {
		return StartLiveResp{}, err
	}
	if err := commitTx(ctx, tx); err != nil {
		return StartLiveResp{}, err
	}
	return StartLiveResp{
		ControlVersion: st.ControlVersion + 1,
		CreatedNew:     true,
		Live:           live,
		Operation:      op,
	}, nil
}

func (s *Store) CommitStopLive(ctx context.Context, req StopLiveReq) (StopLiveResp, error) {
	ctx, tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return StopLiveResp{}, err
	}
	defer tx.Rollback(ctx)
	return commitStopLiveTx(ctx, tx, req)
}

func commitStopLiveTx(ctx context.Context, tx pgx.Tx, req StopLiveReq) (StopLiveResp, error) {
	if !ValidCommandID(req.CommandID) {
		return StopLiveResp{}, ErrCommandConflict
	}
	st, err := lockRoomControl(ctx, tx, req.RoomID)
	if err != nil {
		return StopLiveResp{}, err
	}
	if prev, err := loadCommandTx(ctx, tx, req.RoomID, req.UserID, req.CommandID); err == nil {
		if prev.Action != ActionStopLive || prev.LiveID != req.LiveID || prev.TargetID != "" {
			return StopLiveResp{}, ErrCommandConflict
		}
		if prev.Outcome == "REJECTED" {
			return StopLiveResp{ControlVersion: st.ControlVersion, Replayed: true, ErrorCode: prev.ErrorCode}, nil
		}
		if prev.Operation == nil {
			return StopLiveResp{}, ErrInvalidState
		}
		live, err := loadLiveTx(ctx, tx, req.RoomID, prev.Operation.LiveID)
		if err != nil || live == nil {
			return StopLiveResp{}, ErrInvalidState
		}
		return StopLiveResp{
			ControlVersion: st.ControlVersion,
			Replayed:       true,
			Live:           *live,
			Operation:      *prev.Operation,
		}, nil
	} else if !errors.Is(err, ErrCommandNotFound) {
		return StopLiveResp{}, err
	}

	if st.ControlVersion != req.ExpectedVersion {
		return StopLiveResp{}, ErrVersionConflict
	}

	target, err := loadLiveTx(ctx, tx, req.RoomID, req.LiveID)
	if err != nil {
		return StopLiveResp{}, err
	}
	if target == nil {
		if _, err := tx.Exec(ctx, `INSERT INTO control_commands
			(user_id, room_id, command_id, action, live_id, target_id, outcome, error_code, result_live_id, result_op_id, result_app_id)
			VALUES ($1, $2, $3, $4, $5, '', 'REJECTED', 'LIVE_NOT_FOUND', '', '', '')`,
			req.UserID, int64(req.RoomID), req.CommandID, string(ActionStopLive), req.LiveID); err != nil {
			return StopLiveResp{}, ErrControlUnavailable
		}
		if err := updateRoomControl(ctx, tx, st); err != nil {
			return StopLiveResp{}, err
		}
		if err := commitTx(ctx, tx); err != nil {
			return StopLiveResp{}, err
		}
		return StopLiveResp{ControlVersion: st.ControlVersion + 1, ErrorCode: "LIVE_NOT_FOUND"}, nil
	}

	// If already stopped with a stop_op_id, return the existing stop operation (idempotent).
	if target.StopOpID != "" {
		op, err := loadOperationTx(ctx, tx, req.RoomID, target.StopOpID)
		if err != nil || op == nil {
			return StopLiveResp{}, ErrInvalidState
		}
		if _, err := tx.Exec(ctx, `INSERT INTO control_commands
			(user_id, room_id, command_id, action, live_id, target_id, outcome, error_code, result_live_id, result_op_id, result_app_id)
			VALUES ($1, $2, $3, $4, $5, '', 'ACCEPTED', '', $5, $6, '')`,
			req.UserID, int64(req.RoomID), req.CommandID, string(ActionStopLive), target.LiveID, op.OperationID); err != nil {
			return StopLiveResp{}, ErrControlUnavailable
		}
		if err := updateRoomControl(ctx, tx, st); err != nil {
			return StopLiveResp{}, err
		}
		if err := commitTx(ctx, tx); err != nil {
			return StopLiveResp{}, err
		}
		return StopLiveResp{ControlVersion: st.ControlVersion + 1, Live: *target, Operation: *op}, nil
	}

	if target.Phase == PhaseEnded || st.ActiveLiveID != target.LiveID {
		if _, err := tx.Exec(ctx, `INSERT INTO control_commands
			(user_id, room_id, command_id, action, live_id, target_id, outcome, error_code, result_live_id, result_op_id, result_app_id)
			VALUES ($1, $2, $3, $4, $5, '', 'REJECTED', 'LIVE_ENDED', '', '', '')`,
			req.UserID, int64(req.RoomID), req.CommandID, string(ActionStopLive), req.LiveID); err != nil {
			return StopLiveResp{}, ErrControlUnavailable
		}
		if err := updateRoomControl(ctx, tx, st); err != nil {
			return StopLiveResp{}, err
		}
		if err := commitTx(ctx, tx); err != nil {
			return StopLiveResp{}, err
		}
		return StopLiveResp{ControlVersion: st.ControlVersion + 1, ErrorCode: "LIVE_ENDED"}, nil
	}

	// Atomically end the broadcast, cancel PREPARING publish op if applicable,
	// expire watches, end mics, insert S<n> REVOKE_LIVE intent, and record command.
	seq := target.LiveID[1:]
	stopID := "S" + seq
	st.LiveRevision++
	st.ActiveLiveID = ""

	if target.Phase == PhasePreparing {
		if _, err := tx.Exec(ctx, `UPDATE control_operations
			SET status = 'CANCELLED', dispatch_state = CASE WHEN dispatch_state = 'INTENT' THEN 'CONFIRMED' ELSE dispatch_state END
			WHERE room_id = $1 AND operation_id = $2 AND status IN ('PROCESSING', 'PENDING')`,
			int64(req.RoomID), target.StartOpID); err != nil {
			return StopLiveResp{}, ErrControlUnavailable
		}
	}

	if _, err := tx.Exec(ctx, `UPDATE live_broadcasts
		SET phase = 'ENDED', revision = $3, stop_op_id = $4, media_ref = '', ended_at = $5
		WHERE room_id = $1 AND live_id = $2`,
		int64(req.RoomID), target.LiveID, int64(st.LiveRevision), stopID, req.Now); err != nil {
		return StopLiveResp{}, ErrControlUnavailable
	}

	if _, err := tx.Exec(ctx, `UPDATE watch_grants
		SET state = 'EXPIRED', reason = '', deadline = NULL, revision = revision + 1, revoke_op_id = $3
		WHERE room_id = $1 AND live_id = $2 AND state IN ('REQUESTING', 'GRANTED', 'RECOVERABLE', 'RENEWING')`,
		int64(req.RoomID), target.LiveID, stopID); err != nil {
		return StopLiveResp{}, ErrControlUnavailable
	}

	if _, err := tx.Exec(ctx, `UPDATE mic_applications
		SET state = 'ENDED', reason = 'LIVE_ENDED', deadline = NULL, revision = revision + 1,
		    revoke_op_id = CASE WHEN state IN ('RESERVED', 'ACTIVE') THEN $3 ELSE revoke_op_id END
		WHERE room_id = $1 AND live_id = $2 AND state IN ('WAITING', 'RESERVED', 'ACTIVE')`,
		int64(req.RoomID), target.LiveID, stopID); err != nil {
		return StopLiveResp{}, ErrControlUnavailable
	}

	// Cancel any pending per-watch/per-mic request ops superseded by whole-live revoke.
	if _, err := tx.Exec(ctx, `UPDATE control_operations
		SET status = 'CANCELLED', dispatch_state = CASE WHEN dispatch_state = 'INTENT' THEN 'CONFIRMED' ELSE dispatch_state END
		WHERE room_id = $1 AND live_id = $2 AND kind IN ('REQUEST_WATCH', 'RENEW_WATCH', 'REQUEST_MIC') AND status IN ('PROCESSING', 'PENDING')`,
		int64(req.RoomID), target.LiveID); err != nil {
		return StopLiveResp{}, ErrControlUnavailable
	}

	op := OperationRecord{
		RoomID:        req.RoomID,
		OperationID:   stopID,
		LiveID:        target.LiveID,
		Kind:          OpRevokeLive,
		TargetID:      target.StartOpID,
		UserID:        req.UserID,
		Status:        StatusProcessing,
		DispatchState: DispatchIntent,
		Deadline:      req.OpDeadline,
	}
	if _, err := tx.Exec(ctx, `INSERT INTO control_operations
		(room_id, operation_id, live_id, kind, target_id, user_id, generation, status, dispatch_state, reason, deadline)
		VALUES ($1, $2, $3, 'REVOKE_LIVE', $4, $5, 0, 'PROCESSING', 'INTENT', '', $6)`,
		int64(req.RoomID), stopID, target.LiveID, target.StartOpID, req.UserID, req.OpDeadline); err != nil {
		return StopLiveResp{}, ErrControlUnavailable
	}

	if _, err := tx.Exec(ctx, `INSERT INTO control_commands
		(user_id, room_id, command_id, action, live_id, target_id, outcome, error_code, result_live_id, result_op_id, result_app_id)
		VALUES ($1, $2, $3, $4, $5, '', 'ACCEPTED', '', $5, $6, '')`,
		req.UserID, int64(req.RoomID), req.CommandID, string(ActionStopLive), target.LiveID, stopID); err != nil {
		return StopLiveResp{}, ErrControlUnavailable
	}

	if err := updateRoomControl(ctx, tx, st); err != nil {
		return StopLiveResp{}, err
	}
	if err := commitTx(ctx, tx); err != nil {
		return StopLiveResp{}, err
	}

	target.Phase = PhaseEnded
	target.Revision = st.LiveRevision
	target.StopOpID = stopID
	target.MediaRef = ""
	return StopLiveResp{
		ControlVersion: st.ControlVersion + 1,
		EndedNew:       true,
		Live:           *target,
		Operation:      op,
	}, nil
}

// RecordPublishGranted persists only the opaque media reference (never private access).
func (s *Store) RecordPublishGranted(ctx context.Context, roomID uint64, expectedVersion int64, liveID, opID, mediaRef string) (int64, bool, error) {
	ctx, tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return 0, false, err
	}
	defer tx.Rollback(ctx)
	st, err := lockRoomControl(ctx, tx, roomID)
	if err != nil {
		return 0, false, err
	}
	if st.ControlVersion != expectedVersion {
		return st.ControlVersion, false, ErrVersionConflict
	}
	live, err := loadLiveTx(ctx, tx, roomID, liveID)
	if err != nil {
		return 0, false, err
	}
	op, err := loadOperationTx(ctx, tx, roomID, opID)
	if err != nil {
		return 0, false, err
	}
	if live == nil || op == nil || live.Phase != PhasePreparing || live.MediaRef != "" ||
		(op.Status != StatusProcessing && op.Status != StatusPending) {
		return st.ControlVersion, false, nil
	}
	if _, err := tx.Exec(ctx, `UPDATE live_broadcasts SET media_ref = $3 WHERE room_id = $1 AND live_id = $2`,
		int64(roomID), liveID, mediaRef); err != nil {
		return 0, false, ErrControlUnavailable
	}
	if err := updateRoomControl(ctx, tx, st); err != nil {
		return 0, false, err
	}
	if err := commitTx(ctx, tx); err != nil {
		return 0, false, err
	}
	return st.ControlVersion + 1, true, nil
}

// RecordPublishReady atomically transitions PREPARING -> LIVE and P<n> -> SUCCEEDED.
func (s *Store) RecordPublishReady(ctx context.Context, roomID uint64, expectedVersion int64, liveID, opID, mediaRef string) (int64, uint64, bool, error) {
	ctx, tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return 0, 0, false, err
	}
	defer tx.Rollback(ctx)
	st, err := lockRoomControl(ctx, tx, roomID)
	if err != nil {
		return 0, 0, false, err
	}
	if st.ControlVersion != expectedVersion {
		return st.ControlVersion, 0, false, ErrVersionConflict
	}
	live, err := loadLiveTx(ctx, tx, roomID, liveID)
	if err != nil {
		return 0, 0, false, err
	}
	op, err := loadOperationTx(ctx, tx, roomID, opID)
	if err != nil {
		return 0, 0, false, err
	}
	if live == nil || op == nil || live.Phase != PhasePreparing || live.MediaRef == "" || live.MediaRef != mediaRef ||
		(op.Status != StatusProcessing && op.Status != StatusPending) {
		return st.ControlVersion, 0, false, nil
	}
	st.LiveRevision++
	if _, err := tx.Exec(ctx, `UPDATE live_broadcasts SET phase = 'LIVE', revision = $3, seat_revision = 1 WHERE room_id = $1 AND live_id = $2`,
		int64(roomID), liveID, int64(st.LiveRevision)); err != nil {
		return 0, 0, false, ErrControlUnavailable
	}
	if _, err := tx.Exec(ctx, `UPDATE control_operations SET status = 'SUCCEEDED', dispatch_state = 'CONFIRMED' WHERE room_id = $1 AND operation_id = $2`,
		int64(roomID), opID); err != nil {
		return 0, 0, false, ErrControlUnavailable
	}
	if err := updateRoomControl(ctx, tx, st); err != nil {
		return 0, 0, false, err
	}
	if err := commitTx(ctx, tx); err != nil {
		return 0, 0, false, err
	}
	return st.ControlVersion + 1, st.LiveRevision, true, nil
}

// RecordPublishDenied atomically transitions PREPARING -> ENDED and P<n> -> FAILED.
func (s *Store) RecordPublishDenied(ctx context.Context, roomID uint64, expectedVersion int64, liveID, opID string, now time.Time) (int64, uint64, bool, error) {
	ctx, tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return 0, 0, false, err
	}
	defer tx.Rollback(ctx)
	st, err := lockRoomControl(ctx, tx, roomID)
	if err != nil {
		return 0, 0, false, err
	}
	if st.ControlVersion != expectedVersion {
		return st.ControlVersion, 0, false, ErrVersionConflict
	}
	live, err := loadLiveTx(ctx, tx, roomID, liveID)
	if err != nil {
		return 0, 0, false, err
	}
	op, err := loadOperationTx(ctx, tx, roomID, opID)
	if err != nil {
		return 0, 0, false, err
	}
	if live == nil || op == nil || live.Phase != PhasePreparing || live.MediaRef != "" ||
		(op.Status != StatusProcessing && op.Status != StatusPending) {
		return st.ControlVersion, 0, false, nil
	}
	st.LiveRevision++
	st.ActiveLiveID = ""
	if _, err := tx.Exec(ctx, `UPDATE live_broadcasts SET phase = 'ENDED', revision = $3, ended_at = $4 WHERE room_id = $1 AND live_id = $2`,
		int64(roomID), liveID, int64(st.LiveRevision), now); err != nil {
		return 0, 0, false, ErrControlUnavailable
	}
	if _, err := tx.Exec(ctx, `UPDATE control_operations SET status = 'FAILED', dispatch_state = 'CONFIRMED', reason = 'PUBLISH_DENIED' WHERE room_id = $1 AND operation_id = $2`,
		int64(roomID), opID); err != nil {
		return 0, 0, false, ErrControlUnavailable
	}
	if err := updateRoomControl(ctx, tx, st); err != nil {
		return 0, 0, false, err
	}
	if err := commitTx(ctx, tx); err != nil {
		return 0, 0, false, err
	}
	return st.ControlVersion + 1, st.LiveRevision, true, nil
}

// RecordRevokeResult updates a pending/processing revoke operation to SUCCEEDED or FAILED.
// Terminal states are never overwritten (AC-51).
func (s *Store) RecordRevokeResult(ctx context.Context, roomID uint64, opID string, succeeded bool, reason string) (bool, error) {
	ctx, tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)
	if err := checkFenceTx(ctx, tx, roomID); err != nil {
		return false, err
	}
	status := StatusSucceeded
	if !succeeded {
		status = StatusFailed
	}
	tag, err := tx.Exec(ctx, `UPDATE control_operations
		SET status = $3, dispatch_state = 'CONFIRMED', reason = $4
		WHERE room_id = $1 AND operation_id = $2
		  AND kind IN ('REVOKE_LIVE', 'REVOKE_WATCH', 'REVOKE_MIC')
		  AND status IN ('PROCESSING', 'PENDING')`,
		int64(roomID), opID, string(status), reason)
	if err != nil {
		return false, ErrControlUnavailable
	}
	if err := commitTx(ctx, tx); err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}
