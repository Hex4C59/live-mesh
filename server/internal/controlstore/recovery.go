package controlstore

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const restartRevokeTimeout = 5 * time.Second

// OpenAndRecover validates control tables and invariants, converges any stale
// online watch/mic/operation state from a previous process inside one
// transaction, and returns the opened Store together with the RecoverySnapshot.
func OpenAndRecover(ctx context.Context, dsn string, roomID uint64, now time.Time) (*Store, RecoverySnapshot, error) {
	if _, err := validateDSN(dsn); err != nil {
		return nil, RecoverySnapshot{}, err
	}
	poolCfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, RecoverySnapshot{}, ErrInvalidConfig
	}
	poolCfg.MaxConns = 4
	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		return nil, RecoverySnapshot{}, ErrStorageUnavailable
	}
	store := &Store{pool: pool}
	snap, err := store.RecoverRoom(ctx, roomID, now)
	if err != nil {
		pool.Close()
		return nil, RecoverySnapshot{}, err
	}
	return store, snap, nil
}

// RecoverRoom performs single-instance startup validation and convergence in a
// single PostgreSQL transaction (AC-54, AC-64..AC-70).
func (s *Store) RecoverRoom(ctx context.Context, roomID uint64, now time.Time) (RecoverySnapshot, error) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	ctx, tx, err := s.beginWriteTx(ctx)
	if err != nil {
		return RecoverySnapshot{}, ErrStorageUnavailable
	}
	defer tx.Rollback(ctx)

	// 1. Verify all 6 control tables exist in the active search_path.
	for _, table := range controlTables {
		var reg *string
		if err := tx.QueryRow(ctx, `SELECT to_regclass($1)::text`, table).Scan(&reg); err != nil {
			return RecoverySnapshot{}, ErrStorageUnavailable
		}
		if reg == nil || *reg == "" {
			return RecoverySnapshot{}, ErrNotInitialized
		}
	}

	// 2. Lock room_controls header (including Schema v3 lease columns & optional fence).
	var st RoomState
	var rid, liveRev, liveSeq, watchSeq, micSeq int64
	var leaseActive bool
	err = tx.QueryRow(ctx, `SELECT room_id, control_version, active_live_id, live_revision, live_seq, watch_seq, mic_seq,
		owner_id, owner_epoch, lease_until, (lease_until > NOW())
		FROM room_controls WHERE room_id = $1 FOR UPDATE`, int64(roomID)).Scan(
		&rid, &st.ControlVersion, &st.ActiveLiveID, &liveRev, &liveSeq, &watchSeq, &micSeq,
		&st.OwnerID, &st.OwnerEpoch, &st.LeaseUntil, &leaseActive,
	)
	if errors.Is(err, pgx.ErrNoRows) || isUndefinedTable(err) || isUndefinedColumn(err) {
		return RecoverySnapshot{}, ErrNotInitialized
	}
	if err != nil {
		return RecoverySnapshot{}, ErrStorageUnavailable
	}
	if rid != int64(roomID) || st.ControlVersion < 0 || liveRev < 0 || liveSeq < 0 || watchSeq < 0 || micSeq < 0 || st.OwnerEpoch < 0 {
		return RecoverySnapshot{}, ErrInvalidState
	}
	if fence := leaseFenceFromCtx(ctx); fence.OwnerID != "" {
		if st.OwnerID != fence.OwnerID || st.OwnerEpoch != fence.OwnerEpoch || !leaseActive {
			return RecoverySnapshot{}, ErrLeaseLost
		}
	}
	st.RoomID = uint64(rid)
	st.LiveRevision = uint64(liveRev)
	st.LiveSeq = uint64(liveSeq)
	st.WatchSeq = uint64(watchSeq)
	st.MicSeq = uint64(micSeq)

	// 3. Load and validate all broadcasts.
	rows, err := tx.Query(ctx, `SELECT live_id, phase, revision, start_op_id, stop_op_id, media_ref, seat_revision
		FROM live_broadcasts WHERE room_id = $1`, int64(roomID))
	if err != nil {
		return RecoverySnapshot{}, ErrStorageUnavailable
	}
	var activeLives []*LiveRecord
	var latestEnded *LiveRecord
	var maxLiveRev, maxLiveSeq uint64
	liveExists := make(map[string]LivePhase)
	for rows.Next() {
		var l LiveRecord
		var phase string
		var rev, seatRev int64
		if err := rows.Scan(&l.LiveID, &phase, &rev, &l.StartOpID, &l.StopOpID, &l.MediaRef, &seatRev); err != nil {
			rows.Close()
			return RecoverySnapshot{}, ErrStorageUnavailable
		}
		if rev <= 0 || seatRev < 0 || l.StartOpID == "" {
			rows.Close()
			return RecoverySnapshot{}, ErrInvalidState
		}
		n, ok := parsePrefixedSeq(l.LiveID, "L")
		if !ok {
			rows.Close()
			return RecoverySnapshot{}, ErrInvalidState
		}
		l.RoomID = roomID
		l.Phase = LivePhase(phase)
		l.Revision = uint64(rev)
		l.SeatRevision = uint64(seatRev)
		if n > maxLiveSeq {
			maxLiveSeq = n
		}
		if l.Revision > maxLiveRev {
			maxLiveRev = l.Revision
		}
		liveExists[l.LiveID] = l.Phase
		switch l.Phase {
		case PhasePreparing, PhaseLive:
			cp := l
			activeLives = append(activeLives, &cp)
		case PhaseEnded:
			if latestEnded == nil || l.Revision > latestEnded.Revision {
				cp := l
				latestEnded = &cp
			}
		default:
			rows.Close()
			return RecoverySnapshot{}, ErrInvalidState
		}
	}
	if err := rows.Err(); err != nil {
		return RecoverySnapshot{}, ErrStorageUnavailable
	}
	if maxLiveSeq > st.LiveSeq || maxLiveRev > st.LiveRevision || len(activeLives) > 1 {
		return RecoverySnapshot{}, ErrInvalidState
	}
	var activeLive *LiveRecord
	if len(activeLives) == 1 {
		if st.ActiveLiveID != activeLives[0].LiveID {
			return RecoverySnapshot{}, ErrInvalidState
		}
		activeLive = activeLives[0]
	} else if st.ActiveLiveID != "" {
		return RecoverySnapshot{}, ErrInvalidState
	}

	// 4. Load and validate all operations first so we can check dispatch states during watch/mic convergence.
	oRows, err := tx.Query(ctx, `SELECT operation_id, live_id, kind, target_id, user_id, generation, status, dispatch_state, reason, deadline
		FROM control_operations WHERE room_id = $1`, int64(roomID))
	if err != nil {
		return RecoverySnapshot{}, ErrStorageUnavailable
	}
	opsByID := make(map[string]*OperationRecord)
	for oRows.Next() {
		var op OperationRecord
		var kind, status, disp string
		var gen int64
		if err := oRows.Scan(&op.OperationID, &op.LiveID, &kind, &op.TargetID, &op.UserID, &gen, &status, &disp, &op.Reason, &op.Deadline); err != nil {
			oRows.Close()
			return RecoverySnapshot{}, ErrStorageUnavailable
		}
		if _, ok := liveExists[op.LiveID]; !ok {
			oRows.Close()
			return RecoverySnapshot{}, ErrInvalidState
		}
		op.RoomID = roomID
		op.Kind = OpKind(kind)
		op.Generation = uint64(gen)
		op.Status = OpStatus(status)
		op.DispatchState = DispatchState(disp)
		switch op.Status {
		case StatusProcessing, StatusPending, StatusSucceeded, StatusFailed, StatusCancelled:
		default:
			oRows.Close()
			return RecoverySnapshot{}, ErrInvalidState
		}
		cp := op
		opsByID[op.OperationID] = &cp
	}
	if err := oRows.Err(); err != nil {
		return RecoverySnapshot{}, ErrStorageUnavailable
	}

	// 5. Load and validate all watches; collect active watches to converge.
	wRows, err := tx.Query(ctx, `SELECT watch_id, live_id, user_id, generation, revision, state, reason, deadline, revoke_op_id
		FROM watch_grants WHERE room_id = $1`, int64(roomID))
	if err != nil {
		return RecoverySnapshot{}, ErrStorageUnavailable
	}
	var maxWatchSeq uint64
	var activeWatches []WatchRecord
	for wRows.Next() {
		var w WatchRecord
		var gen, rev int64
		var ws string
		var deadline *time.Time
		if err := wRows.Scan(&w.WatchID, &w.LiveID, &w.UserID, &gen, &rev, &ws, &w.Reason, &deadline, &w.RevokeOpID); err != nil {
			wRows.Close()
			return RecoverySnapshot{}, ErrStorageUnavailable
		}
		n, ok := parsePrefixedSeq(w.WatchID, "W")
		if !ok {
			wRows.Close()
			return RecoverySnapshot{}, ErrInvalidState
		}
		if n > maxWatchSeq {
			maxWatchSeq = n
		}
		lp, ok := liveExists[w.LiveID]
		if !ok {
			wRows.Close()
			return RecoverySnapshot{}, ErrInvalidState
		}
		w.RoomID = roomID
		w.Generation = uint64(gen)
		w.Revision = uint64(rev)
		w.State = WatchState(ws)
		if deadline != nil {
			w.Deadline = *deadline
		}
		switch w.State {
		case WatchRequesting, WatchGranted, WatchRecoverable, WatchRenewing:
			if lp == PhaseEnded {
				wRows.Close()
				return RecoverySnapshot{}, ErrInvalidState
			}
			activeWatches = append(activeWatches, w)
		}
	}
	if err := wRows.Err(); err != nil {
		return RecoverySnapshot{}, ErrStorageUnavailable
	}
	if maxWatchSeq > st.WatchSeq {
		return RecoverySnapshot{}, ErrInvalidState
	}

	// 6. Load and validate all mic applications; collect active mics to converge.
	mRows, err := tx.Query(ctx, `SELECT application_id, live_id, user_id, watch_id, watch_generation, revision, state, reason, deadline, revoke_op_id
		FROM mic_applications WHERE room_id = $1`, int64(roomID))
	if err != nil {
		return RecoverySnapshot{}, ErrStorageUnavailable
	}
	var maxMicSeq uint64
	var activeMics []MicRecord
	for mRows.Next() {
		var m MicRecord
		var wgen, rev int64
		var ms string
		var deadline *time.Time
		if err := mRows.Scan(&m.ApplicationID, &m.LiveID, &m.UserID, &m.WatchID, &wgen, &rev, &ms, &m.Reason, &deadline, &m.RevokeOpID); err != nil {
			mRows.Close()
			return RecoverySnapshot{}, ErrStorageUnavailable
		}
		n, ok := parsePrefixedSeq(m.ApplicationID, "Q")
		if !ok {
			mRows.Close()
			return RecoverySnapshot{}, ErrInvalidState
		}
		if n > maxMicSeq {
			maxMicSeq = n
		}
		lp, ok := liveExists[m.LiveID]
		if !ok {
			mRows.Close()
			return RecoverySnapshot{}, ErrInvalidState
		}
		m.RoomID = roomID
		m.WatchGeneration = uint64(wgen)
		m.Revision = uint64(rev)
		m.State = MicState(ms)
		if deadline != nil {
			m.Deadline = *deadline
		}
		switch m.State {
		case MicWaiting, MicReserved, MicActive:
			if lp == PhaseEnded {
				mRows.Close()
				return RecoverySnapshot{}, ErrInvalidState
			}
			activeMics = append(activeMics, m)
		}
	}
	if err := mRows.Err(); err != nil {
		return RecoverySnapshot{}, ErrStorageUnavailable
	}
	if maxMicSeq > st.MicSeq {
		return RecoverySnapshot{}, ErrInvalidState
	}

	// 7. Converge stale online mic applications (AC-68).
	mutated := false
	revokeDeadline := now.Add(restartRevokeTimeout)
	for _, m := range activeMics {
		mutated = true
		wasActive := m.State == MicActive
		reqOp := opsByID[m.ApplicationID]
		needRevoke := wasActive || (m.State == MicReserved && reqOp != nil && (reqOp.DispatchState == DispatchDispatched || reqOp.DispatchState == DispatchUncertain))
		if reqOp != nil && (reqOp.Status == StatusProcessing || reqOp.Status == StatusPending) {
			nextDisp := DispatchUncertain
			if reqOp.DispatchState == DispatchIntent {
				nextDisp = DispatchConfirmed
			}
			if _, err := tx.Exec(ctx, `UPDATE control_operations SET status = 'CANCELLED', dispatch_state = $3
				WHERE room_id = $1 AND operation_id = $2`, int64(roomID), reqOp.OperationID, string(nextDisp)); err != nil {
				return RecoverySnapshot{}, ErrControlUnavailable
			}
			reqOp.Status = StatusCancelled
			reqOp.DispatchState = nextDisp
		}
		revID := m.RevokeOpID
		if needRevoke && revID == "" {
			revID = "R" + m.ApplicationID
			revOp := OperationRecord{
				RoomID:        roomID,
				OperationID:   revID,
				LiveID:        m.LiveID,
				Kind:          OpRevokeMic,
				TargetID:      m.ApplicationID,
				UserID:        m.UserID,
				Generation:    m.WatchGeneration,
				Status:        StatusProcessing,
				DispatchState: DispatchIntent,
				Deadline:      revokeDeadline,
			}
			if _, err := tx.Exec(ctx, `INSERT INTO control_operations
				(room_id, operation_id, live_id, kind, target_id, user_id, generation, status, dispatch_state, reason, deadline)
				VALUES ($1, $2, $3, 'REVOKE_MIC', $4, $5, $6, 'PROCESSING', 'INTENT', '', $7)
				ON CONFLICT (room_id, operation_id) DO NOTHING`,
				int64(roomID), revID, m.LiveID, m.ApplicationID, m.UserID, int64(m.WatchGeneration), revokeDeadline); err != nil {
				return RecoverySnapshot{}, ErrControlUnavailable
			}
			if _, exists := opsByID[revID]; !exists {
				cp := revOp
				opsByID[revID] = &cp
			}
		}
		if wasActive && activeLive != nil && activeLive.LiveID == m.LiveID {
			var sr int64
			if err := tx.QueryRow(ctx, `UPDATE live_broadcasts SET seat_revision = seat_revision + 1
				WHERE room_id = $1 AND live_id = $2 RETURNING seat_revision`, int64(roomID), m.LiveID).Scan(&sr); err != nil {
				return RecoverySnapshot{}, ErrControlUnavailable
			}
			activeLive.SeatRevision = uint64(sr)
		}
		if _, err := tx.Exec(ctx, `UPDATE mic_applications
			SET state = 'ENDED', reason = 'DEPARTED', revision = revision + 1, deadline = NULL, revoke_op_id = $3
			WHERE room_id = $1 AND application_id = $2`, int64(roomID), m.ApplicationID, revID); err != nil {
			return RecoverySnapshot{}, ErrControlUnavailable
		}
	}

	// 8. Converge stale online watches (AC-69).
	for _, w := range activeWatches {
		mutated = true
		curOpID := watchOpID(w.WatchID, w.Generation)
		curOp := opsByID[curOpID]
		needRevoke := w.State == WatchGranted || w.State == WatchRecoverable ||
			(curOp != nil && (curOp.DispatchState == DispatchDispatched || curOp.DispatchState == DispatchUncertain))
		if curOp != nil && (curOp.Status == StatusProcessing || curOp.Status == StatusPending) {
			nextDisp := DispatchUncertain
			if curOp.DispatchState == DispatchIntent {
				nextDisp = DispatchConfirmed
			}
			if _, err := tx.Exec(ctx, `UPDATE control_operations SET status = 'CANCELLED', dispatch_state = $3
				WHERE room_id = $1 AND operation_id = $2`, int64(roomID), curOp.OperationID, string(nextDisp)); err != nil {
				return RecoverySnapshot{}, ErrControlUnavailable
			}
			curOp.Status = StatusCancelled
			curOp.DispatchState = nextDisp
		}
		revID := w.RevokeOpID
		if needRevoke && revID == "" {
			revID = "R" + w.WatchID[1:]
			revOp := OperationRecord{
				RoomID:        roomID,
				OperationID:   revID,
				LiveID:        w.LiveID,
				Kind:          OpRevokeWatch,
				TargetID:      w.WatchID,
				UserID:        w.UserID,
				Generation:    w.Generation,
				Status:        StatusProcessing,
				DispatchState: DispatchIntent,
				Deadline:      revokeDeadline,
			}
			if _, err := tx.Exec(ctx, `INSERT INTO control_operations
				(room_id, operation_id, live_id, kind, target_id, user_id, generation, status, dispatch_state, reason, deadline)
				VALUES ($1, $2, $3, 'REVOKE_WATCH', $4, $5, $6, 'PROCESSING', 'INTENT', '', $7)
				ON CONFLICT (room_id, operation_id) DO NOTHING`,
				int64(roomID), revID, w.LiveID, w.WatchID, w.UserID, int64(w.Generation), revokeDeadline); err != nil {
				return RecoverySnapshot{}, ErrControlUnavailable
			}
			if _, exists := opsByID[revID]; !exists {
				cp := revOp
				opsByID[revID] = &cp
			}
		}
		if _, err := tx.Exec(ctx, `UPDATE watch_grants
			SET state = 'EXPIRED', reason = '', revision = revision + 1, deadline = NULL, revoke_op_id = $3
			WHERE room_id = $1 AND watch_id = $2`, int64(roomID), w.WatchID, revID); err != nil {
			return RecoverySnapshot{}, ErrControlUnavailable
		}
	}

	// 9. Reconcile unsettled operations (AC-64, AC-66, AC-70).
	var unsettled []OperationRecord
	var pendingRevokes []OperationRecord
	for _, op := range opsByID {
		if op.Status == StatusProcessing || op.Status == StatusPending {
			switch op.Kind {
			case OpPublish:
				// Never auto-publish on restart; mark PENDING/UNCERTAIN with empty wire reason (v1 contract).
				if op.Status != StatusPending || op.DispatchState != DispatchUncertain || op.Reason != "" {
					mutated = true
					if _, err := tx.Exec(ctx, `UPDATE control_operations
						SET status = 'PENDING', dispatch_state = 'UNCERTAIN', reason = ''
						WHERE room_id = $1 AND operation_id = $2`, int64(roomID), op.OperationID); err != nil {
						return RecoverySnapshot{}, ErrControlUnavailable
					}
					op.Status = StatusPending
					op.DispatchState = DispatchUncertain
					op.Reason = ""
				}
				unsettled = append(unsettled, *op)
			case OpRevokeLive, OpRevokeWatch, OpRevokeMic:
				if op.DispatchState == DispatchIntent {
					pendingRevokes = append(pendingRevokes, *op)
					unsettled = append(unsettled, *op)
				} else {
					if op.Status != StatusPending || op.DispatchState != DispatchUncertain {
						mutated = true
						if _, err := tx.Exec(ctx, `UPDATE control_operations
							SET status = 'PENDING', dispatch_state = 'UNCERTAIN'
							WHERE room_id = $1 AND operation_id = $2`, int64(roomID), op.OperationID); err != nil {
							return RecoverySnapshot{}, ErrControlUnavailable
						}
						op.Status = StatusPending
						op.DispatchState = DispatchUncertain
					}
					unsettled = append(unsettled, *op)
				}
			default:
				// Any lingering watch/mic request op without active watch/mic is cancelled.
				mutated = true
				nextDisp := DispatchUncertain
				if op.DispatchState == DispatchIntent {
					nextDisp = DispatchConfirmed
				}
				if _, err := tx.Exec(ctx, `UPDATE control_operations
					SET status = 'CANCELLED', dispatch_state = $3
					WHERE room_id = $1 AND operation_id = $2`, int64(roomID), op.OperationID, string(nextDisp)); err != nil {
					return RecoverySnapshot{}, ErrControlUnavailable
				}
				op.Status = StatusCancelled
				op.DispatchState = nextDisp
				if nextDisp == DispatchUncertain {
					unsettled = append(unsettled, *op)
				}
			}
		} else if op.DispatchState == DispatchUncertain {
			unsettled = append(unsettled, *op)
		}
	}

	if mutated {
		if err := updateRoomControl(ctx, tx, st); err != nil {
			return RecoverySnapshot{}, err
		}
		st.ControlVersion++
	}
	if err := commitTx(ctx, tx); err != nil {
		return RecoverySnapshot{}, err
	}

	snap := RecoverySnapshot{
		Room:           st,
		ActiveLive:     activeLive,
		UnsettledOps:   unsettled,
		PendingRevokes: pendingRevokes,
	}
	if activeLive == nil && latestEnded != nil {
		snap.LatestLive = latestEnded
	}
	return snap, nil
}
