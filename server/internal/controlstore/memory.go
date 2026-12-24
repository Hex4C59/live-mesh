package controlstore

import (
	"context"
	"strconv"
	"sync"
	"time"
)

type cmdKey struct {
	userID    string
	roomID    uint64
	commandID string
}

type storedCmd struct {
	action    CommandAction
	liveID    string
	targetID  string
	outcome   string
	errorCode string
	resLiveID string
	resOpID   string
	resAppID  string
}

// MemoryStore is an in-process transactional control store used ONLY by
// database-free unit tests. It enforces the same version, uniqueness, and
// dispatch-lease invariants as the PostgreSQL Store.
type MemoryStore struct {
	mu       sync.Mutex
	rooms    map[uint64]*RoomState
	lives    map[uint64]map[string]*LiveRecord
	ops      map[uint64]map[string]*OperationRecord
	watches  map[uint64]map[string]*WatchRecord
	mics     map[uint64]map[string]*MicRecord
	commands map[cmdKey]storedCmd
}

func NewMemory(roomID uint64) *MemoryStore {
	return &MemoryStore{
		rooms:    map[uint64]*RoomState{roomID: {RoomID: roomID}},
		lives:    map[uint64]map[string]*LiveRecord{roomID: {}},
		ops:      map[uint64]map[string]*OperationRecord{roomID: {}},
		watches:  map[uint64]map[string]*WatchRecord{roomID: {}},
		mics:     map[uint64]map[string]*MicRecord{roomID: {}},
		commands: make(map[cmdKey]storedCmd),
	}
}

func (m *MemoryStore) Close() {}

func (m *MemoryStore) LoadRoomState(ctx context.Context, roomID uint64) (RoomState, error) {
	if err := ctx.Err(); err != nil {
		return RoomState{}, ErrControlUnavailable
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	st, ok := m.rooms[roomID]
	if !ok {
		return RoomState{}, ErrNotInitialized
	}
	return *st, nil
}

func (m *MemoryStore) GetCommandResult(ctx context.Context, roomID uint64, userID, commandID string) (*CommandResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, ErrControlUnavailable
	}
	if !ValidCommandID(commandID) {
		return nil, ErrCommandNotFound
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	sc, ok := m.commands[cmdKey{userID: userID, roomID: roomID, commandID: commandID}]
	if !ok {
		return nil, ErrCommandNotFound
	}
	cr := &CommandResult{
		UserID:    userID,
		RoomID:    roomID,
		CommandID: commandID,
		Action:    sc.action,
		LiveID:    sc.liveID,
		TargetID:  sc.targetID,
		Outcome:   sc.outcome,
		ErrorCode: sc.errorCode,
	}
	if sc.resOpID != "" {
		if op := m.ops[roomID][sc.resOpID]; op != nil {
			cp := *op
			cr.Operation = &cp
		}
	}
	if sc.resAppID != "" {
		if mic := m.mics[roomID][sc.resAppID]; mic != nil {
			cp := *mic
			if cp.RevokeOpID != "" {
				if rop := m.ops[roomID][cp.RevokeOpID]; rop != nil {
					rcp := *rop
					cp.RevokeOp = &rcp
				}
			}
			cr.Mic = &cp
		}
	}
	return cr, nil
}

func (m *MemoryStore) GetOperation(ctx context.Context, roomID uint64, opID string) (*OperationRecord, error) {
	if err := ctx.Err(); err != nil {
		return nil, ErrControlUnavailable
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	op := m.ops[roomID][opID]
	if op == nil {
		return nil, nil
	}
	cp := *op
	return &cp, nil
}

func (m *MemoryStore) GetLive(ctx context.Context, roomID uint64, liveID string) (*LiveRecord, error) {
	if err := ctx.Err(); err != nil {
		return nil, ErrControlUnavailable
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	l := m.lives[roomID][liveID]
	if l == nil {
		return nil, nil
	}
	cp := *l
	return &cp, nil
}

func (m *MemoryStore) RecoverRoom(ctx context.Context, roomID uint64, now time.Time) (RecoverySnapshot, error) {
	if err := ctx.Err(); err != nil {
		return RecoverySnapshot{}, ErrStorageUnavailable
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	st, ok := m.rooms[roomID]
	if !ok {
		return RecoverySnapshot{}, ErrNotInitialized
	}
	var activeLive, latestEnded *LiveRecord
	for _, l := range m.lives[roomID] {
		switch l.Phase {
		case PhasePreparing, PhaseLive:
			if activeLive != nil {
				return RecoverySnapshot{}, ErrInvalidState
			}
			cp := *l
			activeLive = &cp
		case PhaseEnded:
			if latestEnded == nil || l.Revision > latestEnded.Revision {
				cp := *l
				latestEnded = &cp
			}
		}
	}
	if (activeLive != nil && st.ActiveLiveID != activeLive.LiveID) || (activeLive == nil && st.ActiveLiveID != "") {
		return RecoverySnapshot{}, ErrInvalidState
	}

	mutated := false
	revokeDeadline := now.Add(restartRevokeTimeout)

	for _, mic := range m.mics[roomID] {
		if mic.State != MicWaiting && mic.State != MicReserved && mic.State != MicActive {
			continue
		}
		mutated = true
		wasActive := mic.State == MicActive
		reqOp := m.ops[roomID][mic.ApplicationID]
		needRevoke := wasActive || (mic.State == MicReserved && reqOp != nil && (reqOp.DispatchState == DispatchDispatched || reqOp.DispatchState == DispatchUncertain))
		if reqOp != nil && (reqOp.Status == StatusProcessing || reqOp.Status == StatusPending) {
			reqOp.Status = StatusCancelled
			if reqOp.DispatchState == DispatchIntent {
				reqOp.DispatchState = DispatchConfirmed
			} else {
				reqOp.DispatchState = DispatchUncertain
			}
		}
		if needRevoke && mic.RevokeOpID == "" {
			revID := "R" + mic.ApplicationID
			mic.RevokeOpID = revID
			if _, exists := m.ops[roomID][revID]; !exists {
				m.ops[roomID][revID] = &OperationRecord{
					RoomID:        roomID,
					OperationID:   revID,
					LiveID:        mic.LiveID,
					Kind:          OpRevokeMic,
					TargetID:      mic.ApplicationID,
					UserID:        mic.UserID,
					Generation:    mic.WatchGeneration,
					Status:        StatusProcessing,
					DispatchState: DispatchIntent,
					Deadline:      revokeDeadline,
				}
			}
		}
		if wasActive && activeLive != nil && activeLive.LiveID == mic.LiveID {
			m.lives[roomID][mic.LiveID].SeatRevision++
			activeLive.SeatRevision = m.lives[roomID][mic.LiveID].SeatRevision
		}
		mic.State = MicEnded
		mic.Reason = "DEPARTED"
		mic.Revision++
		mic.Deadline = time.Time{}
	}

	for _, w := range m.watches[roomID] {
		if w.State != WatchRequesting && w.State != WatchGranted && w.State != WatchRecoverable && w.State != WatchRenewing {
			continue
		}
		mutated = true
		curOp := m.ops[roomID][watchOpID(w.WatchID, w.Generation)]
		needRevoke := w.State == WatchGranted || w.State == WatchRecoverable ||
			(curOp != nil && (curOp.DispatchState == DispatchDispatched || curOp.DispatchState == DispatchUncertain))
		if curOp != nil && (curOp.Status == StatusProcessing || curOp.Status == StatusPending) {
			curOp.Status = StatusCancelled
			if curOp.DispatchState == DispatchIntent {
				curOp.DispatchState = DispatchConfirmed
			} else {
				curOp.DispatchState = DispatchUncertain
			}
		}
		if needRevoke && w.RevokeOpID == "" {
			revID := "R" + w.WatchID[1:]
			w.RevokeOpID = revID
			if _, exists := m.ops[roomID][revID]; !exists {
				m.ops[roomID][revID] = &OperationRecord{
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
			}
		}
		w.State = WatchExpired
		w.Reason = ""
		w.Revision++
		w.Deadline = time.Time{}
	}

	var unsettled []OperationRecord
	var pendingRevokes []OperationRecord
	for _, op := range m.ops[roomID] {
		if op.Status == StatusProcessing || op.Status == StatusPending {
			switch op.Kind {
			case OpPublish:
				if op.Status != StatusPending || op.DispatchState != DispatchUncertain || op.Reason != "" {
					mutated = true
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
						op.Status = StatusPending
						op.DispatchState = DispatchUncertain
					}
					unsettled = append(unsettled, *op)
				}
			default:
				mutated = true
				op.Status = StatusCancelled
				if op.DispatchState == DispatchIntent {
					op.DispatchState = DispatchConfirmed
				} else {
					op.DispatchState = DispatchUncertain
					unsettled = append(unsettled, *op)
				}
			}
		} else if op.DispatchState == DispatchUncertain {
			unsettled = append(unsettled, *op)
		}
	}

	if mutated {
		st.ControlVersion++
	}
	snap := RecoverySnapshot{
		Room:           *st,
		ActiveLive:     activeLive,
		UnsettledOps:   unsettled,
		PendingRevokes: pendingRevokes,
	}
	if activeLive == nil && latestEnded != nil {
		snap.LatestLive = latestEnded
	}
	return snap, nil
}

func (m *MemoryStore) GetWatch(ctx context.Context, roomID uint64, watchID string) (*WatchRecord, error) {
	if err := ctx.Err(); err != nil {
		return nil, ErrControlUnavailable
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	w := m.watches[roomID][watchID]
	if w == nil {
		return nil, nil
	}
	cp := *w
	if cp.RevokeOpID != "" {
		if rop := m.ops[roomID][cp.RevokeOpID]; rop != nil {
			rcp := *rop
			cp.RevokeOp = &rcp
		}
	}
	return &cp, nil
}

func (m *MemoryStore) GetMic(ctx context.Context, roomID uint64, appID string) (*MicRecord, error) {
	if err := ctx.Err(); err != nil {
		return nil, ErrControlUnavailable
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	mic := m.mics[roomID][appID]
	if mic == nil {
		return nil, nil
	}
	cp := *mic
	if cp.RevokeOpID != "" {
		if rop := m.ops[roomID][cp.RevokeOpID]; rop != nil {
			rcp := *rop
			cp.RevokeOp = &rcp
		}
	}
	return &cp, nil
}

func (m *MemoryStore) ClaimDispatch(ctx context.Context, roomID uint64, opID string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, ErrControlUnavailable
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	op := m.ops[roomID][opID]
	if op == nil || op.DispatchState != DispatchIntent || op.Status != StatusProcessing {
		return false, nil
	}
	op.DispatchState = DispatchDispatched
	return true, nil
}

func (m *MemoryStore) MarkDispatchUncertain(ctx context.Context, roomID uint64, opID string) error {
	if err := ctx.Err(); err != nil {
		return ErrControlUnavailable
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if op := m.ops[roomID][opID]; op != nil && (op.Status == StatusProcessing || op.Status == StatusPending) {
		op.DispatchState = DispatchUncertain
	}
	return nil
}

func (m *MemoryStore) CommitStartLive(ctx context.Context, req StartLiveReq) (StartLiveResp, error) {
	if err := ctx.Err(); err != nil {
		return StartLiveResp{}, ErrControlUnavailable
	}
	if !ValidCommandID(req.CommandID) {
		return StartLiveResp{}, ErrCommandConflict
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	st, ok := m.rooms[req.RoomID]
	if !ok {
		return StartLiveResp{}, ErrNotInitialized
	}
	key := cmdKey{userID: req.UserID, roomID: req.RoomID, commandID: req.CommandID}
	if prev, ok := m.commands[key]; ok {
		if prev.action != ActionStartLive || prev.liveID != "" || prev.targetID != "" {
			return StartLiveResp{}, ErrCommandConflict
		}
		if prev.outcome == "REJECTED" {
			return StartLiveResp{ControlVersion: st.ControlVersion, Replayed: true, ErrorCode: prev.errorCode}, nil
		}
		live := m.lives[req.RoomID][prev.resLiveID]
		op := m.ops[req.RoomID][prev.resOpID]
		return StartLiveResp{ControlVersion: st.ControlVersion, Replayed: true, Live: *live, Operation: *op}, nil
	}
	if st.ControlVersion != req.ExpectedVersion {
		return StartLiveResp{}, ErrVersionConflict
	}
	if st.ActiveLiveID != "" {
		live := m.lives[req.RoomID][st.ActiveLiveID]
		op := m.ops[req.RoomID][live.StartOpID]
		m.commands[key] = storedCmd{action: ActionStartLive, outcome: "ACCEPTED", resLiveID: live.LiveID, resOpID: op.OperationID}
		st.ControlVersion++
		return StartLiveResp{ControlVersion: st.ControlVersion, Live: *live, Operation: *op}, nil
	}
	st.LiveSeq++
	st.LiveRevision++
	seq := strconv.FormatUint(st.LiveSeq, 10)
	liveID, pubID := "L"+seq, "P"+seq
	st.ActiveLiveID = liveID
	st.ControlVersion++
	live := &LiveRecord{RoomID: req.RoomID, LiveID: liveID, Phase: PhasePreparing, Revision: st.LiveRevision, StartOpID: pubID}
	op := &OperationRecord{RoomID: req.RoomID, OperationID: pubID, LiveID: liveID, Kind: OpPublish, TargetID: pubID, UserID: req.UserID, Status: StatusProcessing, DispatchState: DispatchIntent, Deadline: req.OpDeadline}
	m.lives[req.RoomID][liveID] = live
	m.ops[req.RoomID][pubID] = op
	m.commands[key] = storedCmd{action: ActionStartLive, outcome: "ACCEPTED", resLiveID: liveID, resOpID: pubID}
	return StartLiveResp{ControlVersion: st.ControlVersion, CreatedNew: true, Live: *live, Operation: *op}, nil
}

func (m *MemoryStore) CommitStopLive(ctx context.Context, req StopLiveReq) (StopLiveResp, error) {
	if err := ctx.Err(); err != nil {
		return StopLiveResp{}, ErrControlUnavailable
	}
	if !ValidCommandID(req.CommandID) {
		return StopLiveResp{}, ErrCommandConflict
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	st, ok := m.rooms[req.RoomID]
	if !ok {
		return StopLiveResp{}, ErrNotInitialized
	}
	key := cmdKey{userID: req.UserID, roomID: req.RoomID, commandID: req.CommandID}
	if prev, ok := m.commands[key]; ok {
		if prev.action != ActionStopLive || prev.liveID != req.LiveID || prev.targetID != "" {
			return StopLiveResp{}, ErrCommandConflict
		}
		if prev.outcome == "REJECTED" {
			return StopLiveResp{ControlVersion: st.ControlVersion, Replayed: true, ErrorCode: prev.errorCode}, nil
		}
		live := m.lives[req.RoomID][prev.resLiveID]
		op := m.ops[req.RoomID][prev.resOpID]
		return StopLiveResp{ControlVersion: st.ControlVersion, Replayed: true, Live: *live, Operation: *op}, nil
	}
	if st.ControlVersion != req.ExpectedVersion {
		return StopLiveResp{}, ErrVersionConflict
	}
	target := m.lives[req.RoomID][req.LiveID]
	if target == nil {
		m.commands[key] = storedCmd{action: ActionStopLive, liveID: req.LiveID, outcome: "REJECTED", errorCode: "LIVE_NOT_FOUND"}
		st.ControlVersion++
		return StopLiveResp{ControlVersion: st.ControlVersion, ErrorCode: "LIVE_NOT_FOUND"}, nil
	}
	if target.StopOpID != "" {
		op := m.ops[req.RoomID][target.StopOpID]
		m.commands[key] = storedCmd{action: ActionStopLive, liveID: req.LiveID, outcome: "ACCEPTED", resLiveID: target.LiveID, resOpID: op.OperationID}
		st.ControlVersion++
		return StopLiveResp{ControlVersion: st.ControlVersion, Live: *target, Operation: *op}, nil
	}
	if target.Phase == PhaseEnded || st.ActiveLiveID != target.LiveID {
		m.commands[key] = storedCmd{action: ActionStopLive, liveID: req.LiveID, outcome: "REJECTED", errorCode: "LIVE_ENDED"}
		st.ControlVersion++
		return StopLiveResp{ControlVersion: st.ControlVersion, ErrorCode: "LIVE_ENDED"}, nil
	}
	stopID := "S" + target.LiveID[1:]
	st.LiveRevision++
	st.ActiveLiveID = ""
	st.ControlVersion++
	if target.Phase == PhasePreparing {
		if sop := m.ops[req.RoomID][target.StartOpID]; sop != nil && (sop.Status == StatusProcessing || sop.Status == StatusPending) {
			sop.Status = StatusCancelled
			if sop.DispatchState == DispatchIntent {
				sop.DispatchState = DispatchConfirmed
			}
		}
	}
	target.Phase = PhaseEnded
	target.Revision = st.LiveRevision
	target.StopOpID = stopID
	target.MediaRef = ""
	for _, w := range m.watches[req.RoomID] {
		if w.LiveID == target.LiveID && (w.State == WatchRequesting || w.State == WatchGranted || w.State == WatchRecoverable || w.State == WatchRenewing) {
			w.State = WatchExpired
			w.Reason = ""
			w.Deadline = time.Time{}
			w.Revision++
			w.RevokeOpID = stopID
		}
	}
	for _, mc := range m.mics[req.RoomID] {
		if mc.LiveID == target.LiveID && (mc.State == MicWaiting || mc.State == MicReserved || mc.State == MicActive) {
			if mc.State == MicReserved || mc.State == MicActive {
				mc.RevokeOpID = stopID
			}
			mc.State = MicEnded
			mc.Reason = "LIVE_ENDED"
			mc.Deadline = time.Time{}
			mc.Revision++
		}
	}
	for _, op := range m.ops[req.RoomID] {
		if op.LiveID == target.LiveID && (op.Kind == OpRequestWatch || op.Kind == OpRenewWatch || op.Kind == OpRequestMic) &&
			(op.Status == StatusProcessing || op.Status == StatusPending) {
			op.Status = StatusCancelled
			if op.DispatchState == DispatchIntent {
				op.DispatchState = DispatchConfirmed
			}
		}
	}
	op := &OperationRecord{RoomID: req.RoomID, OperationID: stopID, LiveID: target.LiveID, Kind: OpRevokeLive, TargetID: target.StartOpID, UserID: req.UserID, Status: StatusProcessing, DispatchState: DispatchIntent, Deadline: req.OpDeadline}
	m.ops[req.RoomID][stopID] = op
	m.commands[key] = storedCmd{action: ActionStopLive, liveID: target.LiveID, outcome: "ACCEPTED", resLiveID: target.LiveID, resOpID: stopID}
	return StopLiveResp{ControlVersion: st.ControlVersion, EndedNew: true, Live: *target, Operation: *op}, nil
}

func (m *MemoryStore) RecordPublishGranted(ctx context.Context, roomID uint64, expectedVersion int64, liveID, opID, mediaRef string) (int64, bool, error) {
	if err := ctx.Err(); err != nil {
		return 0, false, ErrControlUnavailable
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	st := m.rooms[roomID]
	if st.ControlVersion != expectedVersion {
		return st.ControlVersion, false, ErrVersionConflict
	}
	live, op := m.lives[roomID][liveID], m.ops[roomID][opID]
	if live == nil || op == nil || live.Phase != PhasePreparing || live.MediaRef != "" ||
		(op.Status != StatusProcessing && op.Status != StatusPending) {
		return st.ControlVersion, false, nil
	}
	live.MediaRef = mediaRef
	st.ControlVersion++
	return st.ControlVersion, true, nil
}

func (m *MemoryStore) RecordPublishReady(ctx context.Context, roomID uint64, expectedVersion int64, liveID, opID, mediaRef string) (int64, uint64, bool, error) {
	if err := ctx.Err(); err != nil {
		return 0, 0, false, ErrControlUnavailable
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	st := m.rooms[roomID]
	if st.ControlVersion != expectedVersion {
		return st.ControlVersion, 0, false, ErrVersionConflict
	}
	live, op := m.lives[roomID][liveID], m.ops[roomID][opID]
	if live == nil || op == nil || live.Phase != PhasePreparing || live.MediaRef == "" || live.MediaRef != mediaRef ||
		(op.Status != StatusProcessing && op.Status != StatusPending) {
		return st.ControlVersion, 0, false, nil
	}
	st.LiveRevision++
	st.ControlVersion++
	live.Phase = PhaseLive
	live.Revision = st.LiveRevision
	live.SeatRevision = 1
	op.Status = StatusSucceeded
	op.DispatchState = DispatchConfirmed
	return st.ControlVersion, st.LiveRevision, true, nil
}

func (m *MemoryStore) RecordPublishDenied(ctx context.Context, roomID uint64, expectedVersion int64, liveID, opID string, now time.Time) (int64, uint64, bool, error) {
	if err := ctx.Err(); err != nil {
		return 0, 0, false, ErrControlUnavailable
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	st := m.rooms[roomID]
	if st.ControlVersion != expectedVersion {
		return st.ControlVersion, 0, false, ErrVersionConflict
	}
	live, op := m.lives[roomID][liveID], m.ops[roomID][opID]
	if live == nil || op == nil || live.Phase != PhasePreparing || live.MediaRef != "" ||
		(op.Status != StatusProcessing && op.Status != StatusPending) {
		return st.ControlVersion, 0, false, nil
	}
	st.LiveRevision++
	st.ActiveLiveID = ""
	st.ControlVersion++
	live.Phase = PhaseEnded
	live.Revision = st.LiveRevision
	op.Status = StatusFailed
	op.DispatchState = DispatchConfirmed
	op.Reason = "PUBLISH_DENIED"
	return st.ControlVersion, st.LiveRevision, true, nil
}

func (m *MemoryStore) RecordRevokeResult(ctx context.Context, roomID uint64, opID string, succeeded bool, reason string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, ErrControlUnavailable
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	op := m.ops[roomID][opID]
	if op == nil || (op.Kind != OpRevokeLive && op.Kind != OpRevokeWatch && op.Kind != OpRevokeMic) ||
		(op.Status != StatusProcessing && op.Status != StatusPending) {
		return false, nil
	}
	if succeeded {
		op.Status = StatusSucceeded
	} else {
		op.Status = StatusFailed
	}
	op.DispatchState = DispatchConfirmed
	op.Reason = reason
	return true, nil
}

func (m *MemoryStore) CommitWatchRequest(ctx context.Context, req WatchRequestReq) (WatchMutationResp, error) {
	if err := ctx.Err(); err != nil {
		return WatchMutationResp{}, ErrControlUnavailable
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	st := m.rooms[req.RoomID]
	if st.ControlVersion != req.ExpectedVersion {
		return WatchMutationResp{}, ErrVersionConflict
	}
	live := m.lives[req.RoomID][req.LiveID]
	if live == nil || live.Phase != PhaseLive || live.MediaRef == "" || st.ActiveLiveID != req.LiveID {
		return WatchMutationResp{ControlVersion: st.ControlVersion, ErrorCode: "LIVE_NOT_ACTIVE"}, nil
	}
	st.WatchSeq++
	st.ControlVersion++
	wid := "W" + strconv.FormatUint(st.WatchSeq, 10)
	opID := watchOpID(wid, 1)
	w := &WatchRecord{RoomID: req.RoomID, WatchID: wid, LiveID: req.LiveID, UserID: req.UserID, Generation: 1, Revision: 1, State: WatchRequesting, Deadline: req.OpDeadline}
	op := &OperationRecord{RoomID: req.RoomID, OperationID: opID, LiveID: req.LiveID, Kind: OpRequestWatch, TargetID: wid, UserID: req.UserID, Generation: 1, Status: StatusProcessing, DispatchState: DispatchIntent, Deadline: req.OpDeadline}
	m.watches[req.RoomID][wid] = w
	m.ops[req.RoomID][opID] = op
	opCopy := *op
	return WatchMutationResp{ControlVersion: st.ControlVersion, Watch: *w, Operation: &opCopy}, nil
}

func (m *MemoryStore) CommitWatchRenew(ctx context.Context, req WatchRenewReq) (WatchMutationResp, error) {
	if err := ctx.Err(); err != nil {
		return WatchMutationResp{}, ErrControlUnavailable
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	st := m.rooms[req.RoomID]
	if st.ControlVersion != req.ExpectedVersion {
		return WatchMutationResp{}, ErrVersionConflict
	}
	live := m.lives[req.RoomID][req.LiveID]
	if live == nil || live.Phase != PhaseLive || st.ActiveLiveID != req.LiveID {
		return WatchMutationResp{ControlVersion: st.ControlVersion, ErrorCode: "LIVE_NOT_ACTIVE"}, nil
	}
	w := m.watches[req.RoomID][req.WatchID]
	if w == nil || w.UserID != req.UserID || w.LiveID != req.LiveID || w.State != WatchRecoverable || (!w.Deadline.IsZero() && !req.Now.Before(w.Deadline)) {
		return WatchMutationResp{ControlVersion: st.ControlVersion, ErrorCode: "WATCH_EXPIRED"}, nil
	}
	w.Generation++
	w.Revision++
	w.State = WatchRenewing
	w.Deadline = req.OpDeadline
	st.ControlVersion++
	opID := watchOpID(w.WatchID, w.Generation)
	op := &OperationRecord{RoomID: req.RoomID, OperationID: opID, LiveID: w.LiveID, Kind: OpRenewWatch, TargetID: w.WatchID, UserID: w.UserID, Generation: w.Generation, Status: StatusProcessing, DispatchState: DispatchIntent, Deadline: req.OpDeadline}
	m.ops[req.RoomID][opID] = op
	opCopy := *op
	return WatchMutationResp{ControlVersion: st.ControlVersion, Watch: *w, Operation: &opCopy}, nil
}

func (m *MemoryStore) CommitWatchGranted(ctx context.Context, roomID uint64, expectedVersion int64, watchID, liveID string, generation uint64) (WatchMutationResp, error) {
	if err := ctx.Err(); err != nil {
		return WatchMutationResp{}, ErrControlUnavailable
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	st := m.rooms[roomID]
	if st.ControlVersion != expectedVersion {
		return WatchMutationResp{}, ErrVersionConflict
	}
	w := m.watches[roomID][watchID]
	if w == nil || w.LiveID != liveID || w.Generation != generation || (w.State != WatchRequesting && w.State != WatchRenewing) || st.ActiveLiveID != liveID {
		return WatchMutationResp{ControlVersion: st.ControlVersion, ErrorCode: "STALE"}, nil
	}
	w.State = WatchGranted
	w.Revision++
	w.Deadline = time.Time{}
	if op := m.ops[roomID][watchOpID(w.WatchID, w.Generation)]; op != nil {
		op.Status = StatusSucceeded
		op.DispatchState = DispatchConfirmed
	}
	st.ControlVersion++
	return WatchMutationResp{ControlVersion: st.ControlVersion, Watch: *w}, nil
}

func (m *MemoryStore) CommitWatchRecoverable(ctx context.Context, roomID uint64, expectedVersion int64, watchID string, deadline time.Time) (WatchMutationResp, error) {
	if err := ctx.Err(); err != nil {
		return WatchMutationResp{}, ErrControlUnavailable
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	st := m.rooms[roomID]
	if st.ControlVersion != expectedVersion {
		return WatchMutationResp{}, ErrVersionConflict
	}
	w := m.watches[roomID][watchID]
	if w == nil || w.State != WatchGranted {
		return WatchMutationResp{ControlVersion: st.ControlVersion, ErrorCode: "STALE"}, nil
	}
	w.State = WatchRecoverable
	w.Revision++
	w.Deadline = deadline
	st.ControlVersion++
	return WatchMutationResp{ControlVersion: st.ControlVersion, Watch: *w}, nil
}

func (m *MemoryStore) CommitWatchEnd(ctx context.Context, req WatchEndReq) (WatchMutationResp, error) {
	if err := ctx.Err(); err != nil {
		return WatchMutationResp{}, ErrControlUnavailable
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	st := m.rooms[req.RoomID]
	if st.ControlVersion != req.ExpectedVersion {
		return WatchMutationResp{}, ErrVersionConflict
	}
	w := m.watches[req.RoomID][req.WatchID]
	if w == nil || (w.State != WatchRequesting && w.State != WatchGranted && w.State != WatchRecoverable && w.State != WatchRenewing) {
		return WatchMutationResp{ControlVersion: st.ControlVersion, ErrorCode: "STALE"}, nil
	}
	if op := m.ops[req.RoomID][watchOpID(w.WatchID, w.Generation)]; op != nil && (op.Status == StatusProcessing || op.Status == StatusPending) {
		if req.State == WatchFailed {
			op.Status = StatusFailed
			op.DispatchState = DispatchConfirmed
			op.Reason = req.Reason
		} else {
			op.Status = StatusCancelled
			if op.DispatchState == DispatchIntent {
				op.DispatchState = DispatchConfirmed
			}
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
		if m.ops[req.RoomID][revID] == nil {
			m.ops[req.RoomID][revID] = &OperationRecord{RoomID: req.RoomID, OperationID: revID, LiveID: w.LiveID, Kind: OpRevokeWatch, TargetID: w.WatchID, UserID: w.UserID, Generation: w.Generation, Status: StatusProcessing, DispatchState: DispatchIntent, Deadline: req.OpDeadline}
		}
		cp := *m.ops[req.RoomID][revID]
		revOp = &cp
	}
	st.ControlVersion++
	wc := *w
	wc.RevokeOp = revOp
	return WatchMutationResp{ControlVersion: st.ControlVersion, Watch: wc, Operation: revOp}, nil
}

func (m *MemoryStore) CommitApplyMic(ctx context.Context, req ApplyMicReq) (MicMutationResp, error) {
	if err := ctx.Err(); err != nil {
		return MicMutationResp{}, ErrControlUnavailable
	}
	if !ValidCommandID(req.CommandID) {
		return MicMutationResp{}, ErrCommandConflict
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	st := m.rooms[req.RoomID]
	key := cmdKey{userID: req.UserID, roomID: req.RoomID, commandID: req.CommandID}
	if prev, ok := m.commands[key]; ok {
		if prev.action != ActionApplyMic || prev.liveID != req.LiveID || prev.targetID != "" {
			return MicMutationResp{}, ErrCommandConflict
		}
		if prev.outcome == "REJECTED" {
			return MicMutationResp{ControlVersion: st.ControlVersion, Replayed: true, ErrorCode: prev.errorCode}, nil
		}
		return MicMutationResp{ControlVersion: st.ControlVersion, Replayed: true, Mic: *m.mics[req.RoomID][prev.resAppID]}, nil
	}
	if st.ControlVersion != req.ExpectedVersion {
		return MicMutationResp{}, ErrVersionConflict
	}
	reject := func(code string) MicMutationResp {
		m.commands[key] = storedCmd{action: ActionApplyMic, liveID: req.LiveID, outcome: "REJECTED", errorCode: code}
		st.ControlVersion++
		return MicMutationResp{ControlVersion: st.ControlVersion, ErrorCode: code}
	}
	live := m.lives[req.RoomID][req.LiveID]
	if live == nil || live.Phase != PhaseLive || st.ActiveLiveID != req.LiveID {
		return reject("LIVE_NOT_ACTIVE"), nil
	}
	for _, mc := range m.mics[req.RoomID] {
		if mc.LiveID == req.LiveID && (mc.State == MicReserved || mc.State == MicActive) {
			return reject("MIC_FULL"), nil
		}
		if mc.LiveID == req.LiveID && mc.UserID == req.UserID && mc.State != MicEnded {
			return reject("MIC_EXISTS"), nil
		}
	}
	st.MicSeq++
	st.ControlVersion++
	appID := "Q" + strconv.FormatUint(st.MicSeq, 10)
	mc := &MicRecord{RoomID: req.RoomID, ApplicationID: appID, LiveID: req.LiveID, UserID: req.UserID, WatchID: req.WatchID, WatchGeneration: req.WatchGeneration, Revision: 1, State: MicWaiting, Deadline: req.ApprovalDue}
	m.mics[req.RoomID][appID] = mc
	m.commands[key] = storedCmd{action: ActionApplyMic, liveID: req.LiveID, outcome: "ACCEPTED", resLiveID: req.LiveID, resAppID: appID}
	return MicMutationResp{ControlVersion: st.ControlVersion, Mic: *mc}, nil
}

func (m *MemoryStore) CommitDecideMic(ctx context.Context, req DecideMicReq) (MicMutationResp, error) {
	if err := ctx.Err(); err != nil {
		return MicMutationResp{}, ErrControlUnavailable
	}
	if !ValidCommandID(req.CommandID) {
		return MicMutationResp{}, ErrCommandConflict
	}
	action := ActionRejectMic
	if req.Approve {
		action = ActionApproveMic
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	st := m.rooms[req.RoomID]
	key := cmdKey{userID: req.UserID, roomID: req.RoomID, commandID: req.CommandID}
	if prev, ok := m.commands[key]; ok {
		if prev.action != action || prev.liveID != req.LiveID || prev.targetID != req.ApplicationID {
			return MicMutationResp{}, ErrCommandConflict
		}
		if prev.outcome == "REJECTED" {
			return MicMutationResp{ControlVersion: st.ControlVersion, Replayed: true, ErrorCode: prev.errorCode}, nil
		}
		return MicMutationResp{ControlVersion: st.ControlVersion, Replayed: true, Mic: *m.mics[req.RoomID][prev.resAppID]}, nil
	}
	if st.ControlVersion != req.ExpectedVersion {
		return MicMutationResp{}, ErrVersionConflict
	}
	reject := func(code string) MicMutationResp {
		m.commands[key] = storedCmd{action: action, liveID: req.LiveID, targetID: req.ApplicationID, outcome: "REJECTED", errorCode: code}
		st.ControlVersion++
		return MicMutationResp{ControlVersion: st.ControlVersion, ErrorCode: code}
	}
	mc := m.mics[req.RoomID][req.ApplicationID]
	if mc == nil || mc.LiveID != req.LiveID {
		return reject("MIC_NOT_FOUND"), nil
	}
	if mc.State != MicWaiting {
		return reject("MIC_CLOSED"), nil
	}
	if !req.Approve {
		mc.State = MicEnded
		mc.Reason = "REJECTED"
		mc.Deadline = time.Time{}
		mc.Revision++
		st.ControlVersion++
		m.commands[key] = storedCmd{action: ActionRejectMic, liveID: req.LiveID, targetID: mc.ApplicationID, outcome: "ACCEPTED", resLiveID: req.LiveID, resAppID: mc.ApplicationID}
		return MicMutationResp{ControlVersion: st.ControlVersion, Mic: *mc}, nil
	}
	failReason := req.RejectCode
	if failReason == "" && !mc.Deadline.IsZero() && !req.Now.Before(mc.Deadline) {
		failReason = "APPROVAL_TIMEOUT"
	}
	if failReason == "" {
		for _, other := range m.mics[req.RoomID] {
			if other.LiveID == req.LiveID && (other.State == MicReserved || other.State == MicActive) {
				failReason = "MIC_FULL"
				break
			}
		}
	}
	if failReason != "" {
		mc.State = MicEnded
		mc.Reason = failReason
		mc.Deadline = time.Time{}
		mc.Revision++
		st.ControlVersion++
		m.commands[key] = storedCmd{action: ActionApproveMic, liveID: req.LiveID, targetID: mc.ApplicationID, outcome: "ACCEPTED", resLiveID: req.LiveID, resAppID: mc.ApplicationID}
		return MicMutationResp{ControlVersion: st.ControlVersion, Mic: *mc}, nil
	}
	mc.State = MicReserved
	mc.Deadline = req.OpDeadline
	mc.Revision++
	st.ControlVersion++
	op := &OperationRecord{RoomID: req.RoomID, OperationID: mc.ApplicationID, LiveID: mc.LiveID, Kind: OpRequestMic, TargetID: mc.ApplicationID, UserID: mc.UserID, Generation: mc.WatchGeneration, Status: StatusProcessing, DispatchState: DispatchIntent, Deadline: req.OpDeadline}
	m.ops[req.RoomID][op.OperationID] = op
	m.commands[key] = storedCmd{action: ActionApproveMic, liveID: req.LiveID, targetID: mc.ApplicationID, outcome: "ACCEPTED", resLiveID: req.LiveID, resOpID: op.OperationID, resAppID: mc.ApplicationID}
	opCopy := *op
	return MicMutationResp{ControlVersion: st.ControlVersion, Mic: *mc, Operation: &opCopy}, nil
}

func (m *MemoryStore) CommitLeaveMic(ctx context.Context, req LeaveMicReq) (MicMutationResp, error) {
	if err := ctx.Err(); err != nil {
		return MicMutationResp{}, ErrControlUnavailable
	}
	if !ValidCommandID(req.CommandID) {
		return MicMutationResp{}, ErrCommandConflict
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	st := m.rooms[req.RoomID]
	key := cmdKey{userID: req.UserID, roomID: req.RoomID, commandID: req.CommandID}
	if prev, ok := m.commands[key]; ok {
		if prev.action != ActionLeaveMic || prev.liveID != req.LiveID || prev.targetID != req.ApplicationID {
			return MicMutationResp{}, ErrCommandConflict
		}
		if prev.outcome == "REJECTED" {
			return MicMutationResp{ControlVersion: st.ControlVersion, Replayed: true, ErrorCode: prev.errorCode}, nil
		}
		return MicMutationResp{ControlVersion: st.ControlVersion, Replayed: true, Mic: *m.mics[req.RoomID][prev.resAppID]}, nil
	}
	if st.ControlVersion != req.ExpectedVersion {
		return MicMutationResp{}, ErrVersionConflict
	}
	reject := func(code string) MicMutationResp {
		m.commands[key] = storedCmd{action: ActionLeaveMic, liveID: req.LiveID, targetID: req.ApplicationID, outcome: "REJECTED", errorCode: code}
		st.ControlVersion++
		return MicMutationResp{ControlVersion: st.ControlVersion, ErrorCode: code}
	}
	mc := m.mics[req.RoomID][req.ApplicationID]
	if mc == nil || mc.LiveID != req.LiveID || (!req.IsHost && mc.UserID != req.UserID) {
		return reject("MIC_NOT_FOUND"), nil
	}
	if mc.State == MicEnded {
		return reject("MIC_CLOSED"), nil
	}
	reason := "LEFT"
	if mc.State == MicWaiting {
		if req.IsHost {
			return reject("VIEWER_REQUIRED"), nil
		}
		reason = "WITHDRAWN"
	} else if req.IsHost {
		reason = "REMOVED"
	}
	wasActive := mc.State == MicActive
	needRevoke := mc.State == MicReserved || mc.State == MicActive
	var seatRev uint64
	var revOp *OperationRecord
	if needRevoke {
		if op := m.ops[req.RoomID][mc.ApplicationID]; op != nil && (op.Status == StatusProcessing || op.Status == StatusPending) {
			op.Status = StatusCancelled
			if op.DispatchState == DispatchIntent {
				op.DispatchState = DispatchConfirmed
			}
		}
		revID := "R" + mc.ApplicationID
		mc.RevokeOpID = revID
		if m.ops[req.RoomID][revID] == nil {
			m.ops[req.RoomID][revID] = &OperationRecord{RoomID: req.RoomID, OperationID: revID, LiveID: mc.LiveID, Kind: OpRevokeMic, TargetID: mc.ApplicationID, UserID: mc.UserID, Generation: mc.WatchGeneration, Status: StatusProcessing, DispatchState: DispatchIntent, Deadline: req.OpDeadline}
		}
		cp := *m.ops[req.RoomID][revID]
		revOp = &cp
	}
	if wasActive {
		live := m.lives[req.RoomID][mc.LiveID]
		live.SeatRevision++
		seatRev = live.SeatRevision
	}
	mc.State = MicEnded
	mc.Reason = reason
	mc.Deadline = time.Time{}
	mc.Revision++
	st.ControlVersion++
	m.commands[key] = storedCmd{action: ActionLeaveMic, liveID: req.LiveID, targetID: mc.ApplicationID, outcome: "ACCEPTED", resLiveID: req.LiveID, resOpID: mc.RevokeOpID, resAppID: mc.ApplicationID}
	cp := *mc
	cp.RevokeOp = revOp
	return MicMutationResp{ControlVersion: st.ControlVersion, Mic: cp, SeatRevision: seatRev, SeatChanged: wasActive, Operation: revOp}, nil
}

func (m *MemoryStore) CommitMicGranted(ctx context.Context, roomID uint64, expectedVersion int64, appID, liveID string) (MicMutationResp, error) {
	if err := ctx.Err(); err != nil {
		return MicMutationResp{}, ErrControlUnavailable
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	st := m.rooms[roomID]
	if st.ControlVersion != expectedVersion {
		return MicMutationResp{}, ErrVersionConflict
	}
	mc := m.mics[roomID][appID]
	if mc == nil || mc.LiveID != liveID || mc.State != MicReserved || st.ActiveLiveID != liveID {
		return MicMutationResp{ControlVersion: st.ControlVersion, ErrorCode: "STALE"}, nil
	}
	mc.State = MicActive
	mc.Deadline = time.Time{}
	mc.Revision++
	live := m.lives[roomID][liveID]
	live.SeatRevision++
	if op := m.ops[roomID][appID]; op != nil {
		op.Status = StatusSucceeded
		op.DispatchState = DispatchConfirmed
	}
	st.ControlVersion++
	return MicMutationResp{ControlVersion: st.ControlVersion, Mic: *mc, SeatRevision: live.SeatRevision, SeatChanged: true}, nil
}

func (m *MemoryStore) CommitMicEnd(ctx context.Context, req MicEndReq) (MicMutationResp, error) {
	if err := ctx.Err(); err != nil {
		return MicMutationResp{}, ErrControlUnavailable
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	st := m.rooms[req.RoomID]
	if st.ControlVersion != req.ExpectedVersion {
		return MicMutationResp{}, ErrVersionConflict
	}
	mc := m.mics[req.RoomID][req.ApplicationID]
	if mc == nil || mc.State == MicEnded {
		return MicMutationResp{ControlVersion: st.ControlVersion, ErrorCode: "STALE"}, nil
	}
	wasActive := mc.State == MicActive
	wasSeat := mc.State == MicReserved || mc.State == MicActive
	var seatRev uint64
	var revOp *OperationRecord
	if req.Reason == "MIC_DENIED" {
		if op := m.ops[req.RoomID][mc.ApplicationID]; op != nil && (op.Status == StatusProcessing || op.Status == StatusPending) {
			op.Status = StatusFailed
			op.DispatchState = DispatchConfirmed
			op.Reason = "MIC_DENIED"
		}
	} else if wasSeat {
		if op := m.ops[req.RoomID][mc.ApplicationID]; op != nil && (op.Status == StatusProcessing || op.Status == StatusPending) {
			op.Status = StatusCancelled
			if op.DispatchState == DispatchIntent {
				op.DispatchState = DispatchConfirmed
			}
		}
	}
	if wasSeat && req.Revoke && mc.RevokeOpID == "" {
		revID := "R" + mc.ApplicationID
		mc.RevokeOpID = revID
		if m.ops[req.RoomID][revID] == nil {
			m.ops[req.RoomID][revID] = &OperationRecord{RoomID: req.RoomID, OperationID: revID, LiveID: mc.LiveID, Kind: OpRevokeMic, TargetID: mc.ApplicationID, UserID: mc.UserID, Generation: mc.WatchGeneration, Status: StatusProcessing, DispatchState: DispatchIntent, Deadline: req.OpDeadline}
		}
		cp := *m.ops[req.RoomID][revID]
		revOp = &cp
	}
	seatChanged := wasActive && st.ActiveLiveID == mc.LiveID
	if seatChanged {
		live := m.lives[req.RoomID][mc.LiveID]
		live.SeatRevision++
		seatRev = live.SeatRevision
	}
	mc.State = MicEnded
	mc.Reason = req.Reason
	mc.Deadline = time.Time{}
	mc.Revision++
	st.ControlVersion++
	cp := *mc
	cp.RevokeOp = revOp
	return MicMutationResp{ControlVersion: st.ControlVersion, Mic: cp, SeatRevision: seatRev, SeatChanged: seatChanged, Operation: revOp}, nil
}
