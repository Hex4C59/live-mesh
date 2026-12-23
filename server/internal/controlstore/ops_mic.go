package controlstore

import (
	"context"
	"errors"
	"strconv"
	"time"
)

func (s *Store) CommitApplyMic(ctx context.Context, req ApplyMicReq) (MicMutationResp, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return MicMutationResp{}, ErrControlUnavailable
	}
	defer tx.Rollback(ctx)
	if !ValidCommandID(req.CommandID) {
		return MicMutationResp{}, ErrCommandConflict
	}
	st, err := lockRoomControl(ctx, tx, req.RoomID)
	if err != nil {
		return MicMutationResp{}, err
	}
	if prev, err := loadCommandTx(ctx, tx, req.RoomID, req.UserID, req.CommandID); err == nil {
		if prev.Action != ActionApplyMic || prev.LiveID != req.LiveID || prev.TargetID != "" {
			return MicMutationResp{}, ErrCommandConflict
		}
		if prev.Outcome == "REJECTED" {
			return MicMutationResp{ControlVersion: st.ControlVersion, Replayed: true, ErrorCode: prev.ErrorCode}, nil
		}
		if prev.Mic == nil {
			return MicMutationResp{}, ErrInvalidState
		}
		return MicMutationResp{ControlVersion: st.ControlVersion, Replayed: true, Mic: *prev.Mic}, nil
	} else if !errors.Is(err, ErrCommandNotFound) {
		return MicMutationResp{}, err
	}
	if st.ControlVersion != req.ExpectedVersion {
		return MicMutationResp{}, ErrVersionConflict
	}

	reject := func(code string) (MicMutationResp, error) {
		if _, err := tx.Exec(ctx, `INSERT INTO control_commands
			(user_id, room_id, command_id, action, live_id, target_id, outcome, error_code, result_live_id, result_op_id, result_app_id)
			VALUES ($1, $2, $3, 'APPLY_MIC', $4, '', 'REJECTED', $5, '', '', '')`,
			req.UserID, int64(req.RoomID), req.CommandID, req.LiveID, code); err != nil {
			return MicMutationResp{}, ErrControlUnavailable
		}
		if err := updateRoomControl(ctx, tx, st); err != nil {
			return MicMutationResp{}, err
		}
		if err := commitTx(ctx, tx); err != nil {
			return MicMutationResp{}, err
		}
		return MicMutationResp{ControlVersion: st.ControlVersion + 1, ErrorCode: code}, nil
	}

	live, err := loadLiveTx(ctx, tx, req.RoomID, req.LiveID)
	if err != nil {
		return MicMutationResp{}, err
	}
	if live == nil || live.Phase != PhaseLive || st.ActiveLiveID != req.LiveID {
		return reject("LIVE_NOT_ACTIVE")
	}
	var seatCount int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM mic_applications WHERE room_id = $1 AND live_id = $2 AND state IN ('RESERVED', 'ACTIVE')`,
		int64(req.RoomID), req.LiveID).Scan(&seatCount); err != nil {
		return MicMutationResp{}, ErrControlUnavailable
	}
	if seatCount > 0 {
		return reject("MIC_FULL")
	}
	var userCount int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM mic_applications WHERE room_id = $1 AND live_id = $2 AND user_id = $3 AND state IN ('WAITING', 'RESERVED', 'ACTIVE')`,
		int64(req.RoomID), req.LiveID, req.UserID).Scan(&userCount); err != nil {
		return MicMutationResp{}, ErrControlUnavailable
	}
	if userCount > 0 {
		return reject("MIC_EXISTS")
	}

	st.MicSeq++
	appID := "Q" + strconv.FormatUint(st.MicSeq, 10)
	m := MicRecord{
		RoomID:          req.RoomID,
		ApplicationID:   appID,
		LiveID:          req.LiveID,
		UserID:          req.UserID,
		WatchID:         req.WatchID,
		WatchGeneration: req.WatchGeneration,
		Revision:        1,
		State:           MicWaiting,
		Deadline:        req.ApprovalDue,
	}
	if _, err := tx.Exec(ctx, `INSERT INTO mic_applications
		(room_id, application_id, live_id, user_id, watch_id, watch_generation, revision, state, reason, deadline, revoke_op_id)
		VALUES ($1, $2, $3, $4, $5, $6, 1, 'WAITING', '', $7, '')`,
		int64(req.RoomID), appID, req.LiveID, req.UserID, req.WatchID, int64(req.WatchGeneration), req.ApprovalDue); err != nil {
		return MicMutationResp{}, ErrControlUnavailable
	}
	if _, err := tx.Exec(ctx, `INSERT INTO control_commands
		(user_id, room_id, command_id, action, live_id, target_id, outcome, error_code, result_live_id, result_op_id, result_app_id)
		VALUES ($1, $2, $3, 'APPLY_MIC', $4, '', 'ACCEPTED', '', $4, '', $5)`,
		req.UserID, int64(req.RoomID), req.CommandID, req.LiveID, appID); err != nil {
		return MicMutationResp{}, ErrControlUnavailable
	}
	if err := updateRoomControl(ctx, tx, st); err != nil {
		return MicMutationResp{}, err
	}
	if err := commitTx(ctx, tx); err != nil {
		return MicMutationResp{}, err
	}
	return MicMutationResp{ControlVersion: st.ControlVersion + 1, Mic: m}, nil
}

func (s *Store) CommitDecideMic(ctx context.Context, req DecideMicReq) (MicMutationResp, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return MicMutationResp{}, ErrControlUnavailable
	}
	defer tx.Rollback(ctx)
	if !ValidCommandID(req.CommandID) {
		return MicMutationResp{}, ErrCommandConflict
	}
	action := ActionRejectMic
	if req.Approve {
		action = ActionApproveMic
	}
	st, err := lockRoomControl(ctx, tx, req.RoomID)
	if err != nil {
		return MicMutationResp{}, err
	}
	if prev, err := loadCommandTx(ctx, tx, req.RoomID, req.UserID, req.CommandID); err == nil {
		if prev.Action != action || prev.LiveID != req.LiveID || prev.TargetID != req.ApplicationID {
			return MicMutationResp{}, ErrCommandConflict
		}
		if prev.Outcome == "REJECTED" {
			return MicMutationResp{ControlVersion: st.ControlVersion, Replayed: true, ErrorCode: prev.ErrorCode}, nil
		}
		if prev.Mic == nil {
			return MicMutationResp{}, ErrInvalidState
		}
		return MicMutationResp{ControlVersion: st.ControlVersion, Replayed: true, Mic: *prev.Mic}, nil
	} else if !errors.Is(err, ErrCommandNotFound) {
		return MicMutationResp{}, err
	}
	if st.ControlVersion != req.ExpectedVersion {
		return MicMutationResp{}, ErrVersionConflict
	}

	reject := func(code string) (MicMutationResp, error) {
		if _, err := tx.Exec(ctx, `INSERT INTO control_commands
			(user_id, room_id, command_id, action, live_id, target_id, outcome, error_code, result_live_id, result_op_id, result_app_id)
			VALUES ($1, $2, $3, $4, $5, $6, 'REJECTED', $7, '', '', '')`,
			req.UserID, int64(req.RoomID), req.CommandID, string(action), req.LiveID, req.ApplicationID, code); err != nil {
			return MicMutationResp{}, ErrControlUnavailable
		}
		if err := updateRoomControl(ctx, tx, st); err != nil {
			return MicMutationResp{}, err
		}
		if err := commitTx(ctx, tx); err != nil {
			return MicMutationResp{}, err
		}
		return MicMutationResp{ControlVersion: st.ControlVersion + 1, ErrorCode: code}, nil
	}

	m, err := loadMicTx(ctx, tx, req.RoomID, req.ApplicationID)
	if err != nil {
		return MicMutationResp{}, err
	}
	if m == nil || m.LiveID != req.LiveID {
		return reject("MIC_NOT_FOUND")
	}
	if m.State != MicWaiting {
		return reject("MIC_CLOSED")
	}

	if !req.Approve {
		m.State = MicEnded
		m.Reason = "REJECTED"
		m.Deadline = time.Time{}
		m.Revision++
		if _, err := tx.Exec(ctx, `UPDATE mic_applications SET state = 'ENDED', reason = 'REJECTED', deadline = NULL, revision = $3
			WHERE room_id = $1 AND application_id = $2`,
			int64(req.RoomID), m.ApplicationID, int64(m.Revision)); err != nil {
			return MicMutationResp{}, ErrControlUnavailable
		}
		if _, err := tx.Exec(ctx, `INSERT INTO control_commands
			(user_id, room_id, command_id, action, live_id, target_id, outcome, error_code, result_live_id, result_op_id, result_app_id)
			VALUES ($1, $2, $3, 'REJECT_MIC', $4, $5, 'ACCEPTED', '', $4, '', $5)`,
			req.UserID, int64(req.RoomID), req.CommandID, req.LiveID, m.ApplicationID); err != nil {
			return MicMutationResp{}, ErrControlUnavailable
		}
		if err := updateRoomControl(ctx, tx, st); err != nil {
			return MicMutationResp{}, err
		}
		if err := commitTx(ctx, tx); err != nil {
			return MicMutationResp{}, err
		}
		return MicMutationResp{ControlVersion: st.ControlVersion + 1, Mic: *m}, nil
	}

	// Approve path: verify approval deadline, seat uniqueness, and optional pre-checked eligibility.
	failReason := req.RejectCode
	if failReason == "" && !m.Deadline.IsZero() && !req.Now.Before(m.Deadline) {
		failReason = "APPROVAL_TIMEOUT"
	}
	if failReason == "" {
		var seatCount int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM mic_applications WHERE room_id = $1 AND live_id = $2 AND state IN ('RESERVED', 'ACTIVE')`,
			int64(req.RoomID), req.LiveID).Scan(&seatCount); err != nil {
			return MicMutationResp{}, ErrControlUnavailable
		}
		if seatCount > 0 {
			failReason = "MIC_FULL"
		}
	}
	if failReason != "" {
		m.State = MicEnded
		m.Reason = failReason
		m.Deadline = time.Time{}
		m.Revision++
		if _, err := tx.Exec(ctx, `UPDATE mic_applications SET state = 'ENDED', reason = $3, deadline = NULL, revision = $4
			WHERE room_id = $1 AND application_id = $2`,
			int64(req.RoomID), m.ApplicationID, failReason, int64(m.Revision)); err != nil {
			return MicMutationResp{}, ErrControlUnavailable
		}
		if _, err := tx.Exec(ctx, `INSERT INTO control_commands
			(user_id, room_id, command_id, action, live_id, target_id, outcome, error_code, result_live_id, result_op_id, result_app_id)
			VALUES ($1, $2, $3, 'APPROVE_MIC', $4, $5, 'ACCEPTED', '', $4, '', $5)`,
			req.UserID, int64(req.RoomID), req.CommandID, req.LiveID, m.ApplicationID); err != nil {
			return MicMutationResp{}, ErrControlUnavailable
		}
		if err := updateRoomControl(ctx, tx, st); err != nil {
			return MicMutationResp{}, err
		}
		if err := commitTx(ctx, tx); err != nil {
			return MicMutationResp{}, err
		}
		return MicMutationResp{ControlVersion: st.ControlVersion + 1, Mic: *m}, nil
	}

	// Reserve the single guest seat and record REQUEST_MIC intent.
	m.State = MicReserved
	m.Deadline = req.OpDeadline
	m.Revision++
	op := OperationRecord{
		RoomID:        req.RoomID,
		OperationID:   m.ApplicationID,
		LiveID:        m.LiveID,
		Kind:          OpRequestMic,
		TargetID:      m.ApplicationID,
		UserID:        m.UserID,
		Generation:    m.WatchGeneration,
		Status:        StatusProcessing,
		DispatchState: DispatchIntent,
		Deadline:      req.OpDeadline,
	}
	if _, err := tx.Exec(ctx, `UPDATE mic_applications SET state = 'RESERVED', deadline = $3, revision = $4
		WHERE room_id = $1 AND application_id = $2`,
		int64(req.RoomID), m.ApplicationID, req.OpDeadline, int64(m.Revision)); err != nil {
		return MicMutationResp{}, ErrControlUnavailable
	}
	if _, err := tx.Exec(ctx, `INSERT INTO control_operations
		(room_id, operation_id, live_id, kind, target_id, user_id, generation, status, dispatch_state, reason, deadline)
		VALUES ($1, $2, $3, 'REQUEST_MIC', $4, $5, $6, 'PROCESSING', 'INTENT', '', $7)`,
		int64(req.RoomID), op.OperationID, op.LiveID, op.TargetID, op.UserID, int64(op.Generation), req.OpDeadline); err != nil {
		return MicMutationResp{}, ErrControlUnavailable
	}
	if _, err := tx.Exec(ctx, `INSERT INTO control_commands
		(user_id, room_id, command_id, action, live_id, target_id, outcome, error_code, result_live_id, result_op_id, result_app_id)
		VALUES ($1, $2, $3, 'APPROVE_MIC', $4, $5, 'ACCEPTED', '', $4, $5, $5)`,
		req.UserID, int64(req.RoomID), req.CommandID, req.LiveID, m.ApplicationID); err != nil {
		return MicMutationResp{}, ErrControlUnavailable
	}
	if err := updateRoomControl(ctx, tx, st); err != nil {
		return MicMutationResp{}, err
	}
	if err := commitTx(ctx, tx); err != nil {
		return MicMutationResp{}, err
	}
	return MicMutationResp{ControlVersion: st.ControlVersion + 1, Mic: *m, Operation: &op}, nil
}

func (s *Store) CommitLeaveMic(ctx context.Context, req LeaveMicReq) (MicMutationResp, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return MicMutationResp{}, ErrControlUnavailable
	}
	defer tx.Rollback(ctx)
	if !ValidCommandID(req.CommandID) {
		return MicMutationResp{}, ErrCommandConflict
	}
	st, err := lockRoomControl(ctx, tx, req.RoomID)
	if err != nil {
		return MicMutationResp{}, err
	}
	if prev, err := loadCommandTx(ctx, tx, req.RoomID, req.UserID, req.CommandID); err == nil {
		if prev.Action != ActionLeaveMic || prev.LiveID != req.LiveID || prev.TargetID != req.ApplicationID {
			return MicMutationResp{}, ErrCommandConflict
		}
		if prev.Outcome == "REJECTED" {
			return MicMutationResp{ControlVersion: st.ControlVersion, Replayed: true, ErrorCode: prev.ErrorCode}, nil
		}
		if prev.Mic == nil {
			return MicMutationResp{}, ErrInvalidState
		}
		return MicMutationResp{ControlVersion: st.ControlVersion, Replayed: true, Mic: *prev.Mic}, nil
	} else if !errors.Is(err, ErrCommandNotFound) {
		return MicMutationResp{}, err
	}
	if st.ControlVersion != req.ExpectedVersion {
		return MicMutationResp{}, ErrVersionConflict
	}

	reject := func(code string) (MicMutationResp, error) {
		if _, err := tx.Exec(ctx, `INSERT INTO control_commands
			(user_id, room_id, command_id, action, live_id, target_id, outcome, error_code, result_live_id, result_op_id, result_app_id)
			VALUES ($1, $2, $3, 'LEAVE_MIC', $4, $5, 'REJECTED', $6, '', '', '')`,
			req.UserID, int64(req.RoomID), req.CommandID, req.LiveID, req.ApplicationID, code); err != nil {
			return MicMutationResp{}, ErrControlUnavailable
		}
		if err := updateRoomControl(ctx, tx, st); err != nil {
			return MicMutationResp{}, err
		}
		if err := commitTx(ctx, tx); err != nil {
			return MicMutationResp{}, err
		}
		return MicMutationResp{ControlVersion: st.ControlVersion + 1, ErrorCode: code}, nil
	}

	m, err := loadMicTx(ctx, tx, req.RoomID, req.ApplicationID)
	if err != nil {
		return MicMutationResp{}, err
	}
	if m == nil || m.LiveID != req.LiveID || (!req.IsHost && m.UserID != req.UserID) {
		return reject("MIC_NOT_FOUND")
	}
	if m.State == MicEnded {
		return reject("MIC_CLOSED")
	}
	reason := "LEFT"
	if m.State == MicWaiting {
		if req.IsHost {
			return reject("VIEWER_REQUIRED")
		}
		reason = "WITHDRAWN"
	} else if req.IsHost {
		reason = "REMOVED"
	}

	wasActive := m.State == MicActive
	needRevoke := m.State == MicReserved || m.State == MicActive
	var seatRev uint64
	var revOp *OperationRecord
	if needRevoke {
		if _, err := tx.Exec(ctx, `UPDATE control_operations SET status = 'CANCELLED',
			dispatch_state = CASE WHEN dispatch_state = 'INTENT' THEN 'CONFIRMED' ELSE dispatch_state END
			WHERE room_id = $1 AND operation_id = $2 AND status IN ('PROCESSING', 'PENDING')`,
			int64(req.RoomID), m.ApplicationID); err != nil {
			return MicMutationResp{}, ErrControlUnavailable
		}
		revID := "R" + m.ApplicationID
		m.RevokeOpID = revID
		revOp = &OperationRecord{
			RoomID:        req.RoomID,
			OperationID:   revID,
			LiveID:        m.LiveID,
			Kind:          OpRevokeMic,
			TargetID:      m.ApplicationID,
			UserID:        m.UserID,
			Generation:    m.WatchGeneration,
			Status:        StatusProcessing,
			DispatchState: DispatchIntent,
			Deadline:      req.OpDeadline,
		}
		if _, err := tx.Exec(ctx, `INSERT INTO control_operations
			(room_id, operation_id, live_id, kind, target_id, user_id, generation, status, dispatch_state, reason, deadline)
			VALUES ($1, $2, $3, 'REVOKE_MIC', $4, $5, $6, 'PROCESSING', 'INTENT', '', $7)
			ON CONFLICT (room_id, operation_id) DO NOTHING`,
			int64(req.RoomID), revID, m.LiveID, m.ApplicationID, m.UserID, int64(m.WatchGeneration), req.OpDeadline); err != nil {
			return MicMutationResp{}, ErrControlUnavailable
		}
	}
	if wasActive {
		var sr int64
		if err := tx.QueryRow(ctx, `UPDATE live_broadcasts SET seat_revision = seat_revision + 1
			WHERE room_id = $1 AND live_id = $2 RETURNING seat_revision`,
			int64(req.RoomID), m.LiveID).Scan(&sr); err != nil {
			return MicMutationResp{}, ErrControlUnavailable
		}
		seatRev = uint64(sr)
	}
	m.State = MicEnded
	m.Reason = reason
	m.Deadline = time.Time{}
	m.Revision++
	if _, err := tx.Exec(ctx, `UPDATE mic_applications SET state = 'ENDED', reason = $3, deadline = NULL, revision = $4, revoke_op_id = $5
		WHERE room_id = $1 AND application_id = $2`,
		int64(req.RoomID), m.ApplicationID, reason, int64(m.Revision), m.RevokeOpID); err != nil {
		return MicMutationResp{}, ErrControlUnavailable
	}
	if _, err := tx.Exec(ctx, `INSERT INTO control_commands
		(user_id, room_id, command_id, action, live_id, target_id, outcome, error_code, result_live_id, result_op_id, result_app_id)
		VALUES ($1, $2, $3, 'LEAVE_MIC', $4, $5, 'ACCEPTED', '', $4, $6, $5)`,
		req.UserID, int64(req.RoomID), req.CommandID, req.LiveID, m.ApplicationID, m.RevokeOpID); err != nil {
		return MicMutationResp{}, ErrControlUnavailable
	}
	if err := updateRoomControl(ctx, tx, st); err != nil {
		return MicMutationResp{}, err
	}
	if err := commitTx(ctx, tx); err != nil {
		return MicMutationResp{}, err
	}
	m.RevokeOp = revOp
	return MicMutationResp{
		ControlVersion: st.ControlVersion + 1,
		Mic:            *m,
		SeatRevision:   seatRev,
		SeatChanged:    wasActive,
		Operation:      revOp,
	}, nil
}

func (s *Store) CommitMicGranted(ctx context.Context, roomID uint64, expectedVersion int64, appID, liveID string) (MicMutationResp, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return MicMutationResp{}, ErrControlUnavailable
	}
	defer tx.Rollback(ctx)
	st, err := lockRoomControl(ctx, tx, roomID)
	if err != nil {
		return MicMutationResp{}, err
	}
	if st.ControlVersion != expectedVersion {
		return MicMutationResp{}, ErrVersionConflict
	}
	m, err := loadMicTx(ctx, tx, roomID, appID)
	if err != nil {
		return MicMutationResp{}, err
	}
	if m == nil || m.LiveID != liveID || m.State != MicReserved || st.ActiveLiveID != liveID {
		return MicMutationResp{ControlVersion: st.ControlVersion, ErrorCode: "STALE"}, nil
	}
	m.State = MicActive
	m.Deadline = time.Time{}
	m.Revision++
	var sr int64
	if err := tx.QueryRow(ctx, `UPDATE live_broadcasts SET seat_revision = seat_revision + 1
		WHERE room_id = $1 AND live_id = $2 RETURNING seat_revision`,
		int64(roomID), liveID).Scan(&sr); err != nil {
		return MicMutationResp{}, ErrControlUnavailable
	}
	if _, err := tx.Exec(ctx, `UPDATE mic_applications SET state = 'ACTIVE', deadline = NULL, revision = $3
		WHERE room_id = $1 AND application_id = $2`,
		int64(roomID), appID, int64(m.Revision)); err != nil {
		return MicMutationResp{}, ErrControlUnavailable
	}
	if _, err := tx.Exec(ctx, `UPDATE control_operations SET status = 'SUCCEEDED', dispatch_state = 'CONFIRMED'
		WHERE room_id = $1 AND operation_id = $2`,
		int64(roomID), appID); err != nil {
		return MicMutationResp{}, ErrControlUnavailable
	}
	if err := updateRoomControl(ctx, tx, st); err != nil {
		return MicMutationResp{}, err
	}
	if err := commitTx(ctx, tx); err != nil {
		return MicMutationResp{}, err
	}
	return MicMutationResp{
		ControlVersion: st.ControlVersion + 1,
		Mic:            *m,
		SeatRevision:   uint64(sr),
		SeatChanged:    true,
	}, nil
}

func (s *Store) CommitMicEnd(ctx context.Context, req MicEndReq) (MicMutationResp, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return MicMutationResp{}, ErrControlUnavailable
	}
	defer tx.Rollback(ctx)
	st, err := lockRoomControl(ctx, tx, req.RoomID)
	if err != nil {
		return MicMutationResp{}, err
	}
	if st.ControlVersion != req.ExpectedVersion {
		return MicMutationResp{}, ErrVersionConflict
	}
	m, err := loadMicTx(ctx, tx, req.RoomID, req.ApplicationID)
	if err != nil {
		return MicMutationResp{}, err
	}
	if m == nil || m.State == MicEnded {
		return MicMutationResp{ControlVersion: st.ControlVersion, ErrorCode: "STALE"}, nil
	}
	wasActive := m.State == MicActive
	wasSeat := m.State == MicReserved || m.State == MicActive
	var seatRev uint64
	var revOp *OperationRecord

	if req.Reason == "MIC_DENIED" {
		if _, err := tx.Exec(ctx, `UPDATE control_operations SET status = 'FAILED', dispatch_state = 'CONFIRMED', reason = 'MIC_DENIED'
			WHERE room_id = $1 AND operation_id = $2 AND status IN ('PROCESSING', 'PENDING')`,
			int64(req.RoomID), m.ApplicationID); err != nil {
			return MicMutationResp{}, ErrControlUnavailable
		}
	} else if wasSeat {
		if _, err := tx.Exec(ctx, `UPDATE control_operations SET status = 'CANCELLED',
			dispatch_state = CASE WHEN dispatch_state = 'INTENT' THEN 'CONFIRMED' ELSE dispatch_state END
			WHERE room_id = $1 AND operation_id = $2 AND status IN ('PROCESSING', 'PENDING')`,
			int64(req.RoomID), m.ApplicationID); err != nil {
			return MicMutationResp{}, ErrControlUnavailable
		}
	}

	if wasSeat && req.Revoke && m.RevokeOpID == "" {
		revID := "R" + m.ApplicationID
		m.RevokeOpID = revID
		revOp = &OperationRecord{
			RoomID:        req.RoomID,
			OperationID:   revID,
			LiveID:        m.LiveID,
			Kind:          OpRevokeMic,
			TargetID:      m.ApplicationID,
			UserID:        m.UserID,
			Generation:    m.WatchGeneration,
			Status:        StatusProcessing,
			DispatchState: DispatchIntent,
			Deadline:      req.OpDeadline,
		}
		if _, err := tx.Exec(ctx, `INSERT INTO control_operations
			(room_id, operation_id, live_id, kind, target_id, user_id, generation, status, dispatch_state, reason, deadline)
			VALUES ($1, $2, $3, 'REVOKE_MIC', $4, $5, $6, 'PROCESSING', 'INTENT', '', $7)
			ON CONFLICT (room_id, operation_id) DO NOTHING`,
			int64(req.RoomID), revID, m.LiveID, m.ApplicationID, m.UserID, int64(m.WatchGeneration), req.OpDeadline); err != nil {
			return MicMutationResp{}, ErrControlUnavailable
		}
	}
	if wasActive && st.ActiveLiveID == m.LiveID {
		var sr int64
		if err := tx.QueryRow(ctx, `UPDATE live_broadcasts SET seat_revision = seat_revision + 1
			WHERE room_id = $1 AND live_id = $2 RETURNING seat_revision`,
			int64(req.RoomID), m.LiveID).Scan(&sr); err != nil {
			return MicMutationResp{}, ErrControlUnavailable
		}
		seatRev = uint64(sr)
	}
	m.State = MicEnded
	m.Reason = req.Reason
	m.Deadline = time.Time{}
	m.Revision++
	if _, err := tx.Exec(ctx, `UPDATE mic_applications SET state = 'ENDED', reason = $3, deadline = NULL, revision = $4, revoke_op_id = $5
		WHERE room_id = $1 AND application_id = $2`,
		int64(req.RoomID), m.ApplicationID, req.Reason, int64(m.Revision), m.RevokeOpID); err != nil {
		return MicMutationResp{}, ErrControlUnavailable
	}
	if err := updateRoomControl(ctx, tx, st); err != nil {
		return MicMutationResp{}, err
	}
	if err := commitTx(ctx, tx); err != nil {
		return MicMutationResp{}, err
	}
	m.RevokeOp = revOp
	return MicMutationResp{
		ControlVersion: st.ControlVersion + 1,
		Mic:            *m,
		SeatRevision:   seatRev,
		SeatChanged:    wasActive && st.ActiveLiveID == m.LiveID,
		Operation:      revOp,
	}, nil
}
