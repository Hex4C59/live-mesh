package room

import (
	"context"
	"errors"
	"sync"
	"time"

	pb "github.com/Hex4C59/live-mesh/generated/go/client/v1"
	"github.com/Hex4C59/live-mesh/server/internal/controlstore"
)

// ControlStore defines the transactional persistence operations required by the room actor.
// Both PostgreSQL (*controlstore.Store) and in-memory (*controlstore.MemoryStore) implement it.
type ControlStore interface {
	LoadRoomState(ctx context.Context, roomID uint64) (controlstore.RoomState, error)
	GetCommandResult(ctx context.Context, roomID uint64, userID, commandID string) (*controlstore.CommandResult, error)
	GetOperation(ctx context.Context, roomID uint64, opID string) (*controlstore.OperationRecord, error)
	GetMic(ctx context.Context, roomID uint64, appID string) (*controlstore.MicRecord, error)
	GetWatch(ctx context.Context, roomID uint64, watchID string) (*controlstore.WatchRecord, error)
	ClaimDispatch(ctx context.Context, roomID uint64, opID string) (bool, error)
	MarkDispatchUncertain(ctx context.Context, roomID uint64, opID string) error

	CommitStartLive(ctx context.Context, req controlstore.StartLiveReq) (controlstore.StartLiveResp, error)
	CommitStopLive(ctx context.Context, req controlstore.StopLiveReq) (controlstore.StopLiveResp, error)
	RecordPublishGranted(ctx context.Context, roomID uint64, expectedVersion int64, liveID, opID, mediaRef string) (int64, bool, error)
	RecordPublishReady(ctx context.Context, roomID uint64, expectedVersion int64, liveID, opID, mediaRef string) (int64, uint64, bool, error)
	RecordPublishDenied(ctx context.Context, roomID uint64, expectedVersion int64, liveID, opID string, now time.Time) (int64, uint64, bool, error)
	RecordRevokeResult(ctx context.Context, roomID uint64, opID string, succeeded bool, reason string) (bool, error)

	CommitWatchRequest(ctx context.Context, req controlstore.WatchRequestReq) (controlstore.WatchMutationResp, error)
	CommitWatchRenew(ctx context.Context, req controlstore.WatchRenewReq) (controlstore.WatchMutationResp, error)
	CommitWatchGranted(ctx context.Context, roomID uint64, expectedVersion int64, watchID, liveID string, generation uint64) (controlstore.WatchMutationResp, error)
	CommitWatchRecoverable(ctx context.Context, roomID uint64, expectedVersion int64, watchID string, deadline time.Time) (controlstore.WatchMutationResp, error)
	CommitWatchEnd(ctx context.Context, req controlstore.WatchEndReq) (controlstore.WatchMutationResp, error)

	CommitApplyMic(ctx context.Context, req controlstore.ApplyMicReq) (controlstore.MicMutationResp, error)
	CommitDecideMic(ctx context.Context, req controlstore.DecideMicReq) (controlstore.MicMutationResp, error)
	CommitLeaveMic(ctx context.Context, req controlstore.LeaveMicReq) (controlstore.MicMutationResp, error)
	CommitMicGranted(ctx context.Context, roomID uint64, expectedVersion int64, appID, liveID string) (controlstore.MicMutationResp, error)
	CommitMicEnd(ctx context.Context, req controlstore.MicEndReq) (controlstore.MicMutationResp, error)
}

const (
	maxNormalTxQueue   = 32
	reconcileMinDelay  = 250 * time.Millisecond
	reconcileMaxDelay  = 5 * time.Second
)

type txPriority uint8

const (
	priorityStop txPriority = iota
	priorityCleanup
	priorityNormal
)

type txTask struct {
	priority txPriority
	prepare  func(s *state) (exec func(context.Context) any, ok bool)
	apply    func(s *state, outcome any)
	skip     func(s *state)
}

type txOutcome struct {
	task   txTask
	result any
}

type pendingStop struct {
	userID    string
	commandID string
	liveID    string
	deadline  time.Time
	uncertain bool
}

type uncertainCmd struct {
	userID    string
	commandID string
	action    controlstore.CommandAction
	liveID    string
	targetID  string
}

type seenCommand struct {
	action   Action
	liveID   string
	targetID string
}

func actionToControlAction(a Action) controlstore.CommandAction {
	switch a {
	case Start:
		return controlstore.ActionStartLive
	case Stop:
		return controlstore.ActionStopLive
	case ApplyMic:
		return controlstore.ActionApplyMic
	case ApproveMic:
		return controlstore.ActionApproveMic
	case RejectMic:
		return controlstore.ActionRejectMic
	case LeaveMic:
		return controlstore.ActionLeaveMic
	default:
		return ""
	}
}

func protoCommandAction(a controlstore.CommandAction) pb.CommandAction {
	switch a {
	case controlstore.ActionStartLive:
		return pb.CommandAction_COMMAND_START_LIVE
	case controlstore.ActionStopLive:
		return pb.CommandAction_COMMAND_STOP_LIVE
	case controlstore.ActionApplyMic:
		return pb.CommandAction_COMMAND_APPLY_MIC
	case controlstore.ActionApproveMic:
		return pb.CommandAction_COMMAND_APPROVE_MIC
	case controlstore.ActionRejectMic:
		return pb.CommandAction_COMMAND_REJECT_MIC
	case controlstore.ActionLeaveMic:
		return pb.CommandAction_COMMAND_LEAVE_MIC
	default:
		return pb.CommandAction_COMMAND_ACTION_UNSPECIFIED
	}
}

func protoOpState(st controlstore.OpStatus, deadline, now time.Time) pb.OperationState {
	switch st {
	case controlstore.StatusProcessing:
		if !deadline.IsZero() && !now.Before(deadline) {
			return pb.OperationState_PENDING
		}
		return pb.OperationState_PROCESSING
	case controlstore.StatusPending:
		return pb.OperationState_PENDING
	case controlstore.StatusSucceeded:
		return pb.OperationState_SUCCEEDED
	case controlstore.StatusFailed:
		return pb.OperationState_FAILED
	case controlstore.StatusCancelled:
		return pb.OperationState_CANCELLED
	default:
		return pb.OperationState_OPERATION_STATE_UNSPECIFIED
	}
}

func protoOpStatus(op *controlstore.OperationRecord, now time.Time) *pb.OperationStatus {
	if op == nil {
		return nil
	}
	kind := pb.OperationKind_START
	if op.Kind == controlstore.OpRevokeLive {
		kind = pb.OperationKind_STOP
	}
	return &pb.OperationStatus{
		LiveId:      op.LiveID,
		OperationId: op.OperationID,
		Kind:        kind,
		Status:      protoOpState(op.Status, op.Deadline, now),
		Reason:      op.Reason,
	}
}

func protoMicState(st controlstore.MicState) pb.MicState {
	switch st {
	case controlstore.MicWaiting:
		return pb.MicState_MIC_WAITING
	case controlstore.MicReserved:
		return pb.MicState_MIC_RESERVED
	case controlstore.MicActive:
		return pb.MicState_MIC_ACTIVE
	case controlstore.MicEnded:
		return pb.MicState_MIC_ENDED
	default:
		return pb.MicState(0)
	}
}

func protoMicStatus(m *controlstore.MicRecord, now time.Time) *pb.MicStatus {
	if m == nil {
		return nil
	}
	out := &pb.MicStatus{
		ApplicationId: m.ApplicationID,
		LiveId:        m.LiveID,
		UserId:        m.UserID,
		Revision:      m.Revision,
		State:         protoMicState(m.State),
		Reason:        m.Reason,
	}
	if m.RevokeOp != nil {
		out.Revoke = protoOpState(m.RevokeOp.Status, m.RevokeOp.Deadline, now)
		out.RevokeReason = m.RevokeOp.Reason
	}
	return out
}

func protoWatchState(st controlstore.WatchState) pb.WatchState {
	switch st {
	case controlstore.WatchRequesting:
		return pb.WatchState_WATCH_REQUESTING
	case controlstore.WatchGranted:
		return pb.WatchState_WATCH_GRANTED
	case controlstore.WatchRecoverable:
		return pb.WatchState_WATCH_RECOVERABLE
	case controlstore.WatchRenewing:
		return pb.WatchState_WATCH_RENEWING
	case controlstore.WatchFailed:
		return pb.WatchState_WATCH_FAILED
	case controlstore.WatchCancelled:
		return pb.WatchState_WATCH_CANCELLED
	case controlstore.WatchExpired:
		return pb.WatchState_WATCH_EXPIRED
	default:
		return pb.WatchState(0)
	}
}

func protoWatchStatus(w *controlstore.WatchRecord, now time.Time) *pb.WatchStatus {
	if w == nil {
		return nil
	}
	out := &pb.WatchStatus{
		WatchId:    w.WatchID,
		LiveId:     w.LiveID,
		Generation: w.Generation,
		Revision:   w.Revision,
		State:      protoWatchState(w.State),
		Reason:     w.Reason,
	}
	if w.RevokeOp != nil {
		out.Revoke = protoOpState(w.RevokeOp.Status, w.RevokeOp.Deadline, now)
		out.RevokeReason = w.RevokeOp.Reason
	}
	return out
}

func protoCommandResult(cr *controlstore.CommandResult, now time.Time) *pb.CommandResult {
	out := &pb.CommandResult{
		CommandId: cr.CommandID,
		Action:    protoCommandAction(cr.Action),
	}
	if cr.Outcome == "REJECTED" {
		out.Outcome = pb.CommandOutcome_COMMAND_REJECTED
		out.Detail = &pb.CommandResult_ErrorCode{ErrorCode: cr.ErrorCode}
		return out
	}
	out.Outcome = pb.CommandOutcome_COMMAND_ACCEPTED
	if cr.Operation != nil {
		out.Detail = &pb.CommandResult_Operation{Operation: protoOpStatus(cr.Operation, now)}
	} else if cr.Mic != nil {
		out.Detail = &pb.CommandResult_Mic{Mic: protoMicStatus(cr.Mic, now)}
	}
	return out
}

func controlErrorCode(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, controlstore.ErrCommandConflict):
		return "REQUEST_CONFLICT"
	case errors.Is(err, controlstore.ErrCommandNotFound):
		return "COMMAND_NOT_FOUND"
	case errors.Is(err, controlstore.ErrCommitUnknown), errors.Is(err, context.DeadlineExceeded):
		return "RESULT_UNKNOWN"
	default:
		return "CONTROL_UNAVAILABLE"
	}
}

func (s *state) enqueueTx(task txTask) bool {
	if task.priority == priorityNormal {
		normal := 0
		for _, t := range s.txQueue {
			if t.priority == priorityNormal {
				normal++
			}
		}
		if normal >= maxNormalTxQueue {
			return false
		}
	}
	// Insert in priority order (FIFO within same priority).
	idx := len(s.txQueue)
	for i, existing := range s.txQueue {
		if task.priority < existing.priority {
			idx = i
			break
		}
	}
	s.txQueue = append(s.txQueue, txTask{})
	copy(s.txQueue[idx+1:], s.txQueue[idx:])
	s.txQueue[idx] = task
	s.pumpTx()
	return true
}

func (s *state) pumpTx() {
	for !s.txInFlight && len(s.txQueue) > 0 {
		task := s.txQueue[0]
		s.txQueue = s.txQueue[1:]
		exec, ok := task.prepare(s)
		if !ok {
			if task.skip != nil {
				task.skip(s)
			}
			continue
		}
		s.txInFlight = true
		s.wg.Add(1)
		go func(t txTask, fn func(context.Context) any) {
			defer s.wg.Done()
			ctx, cancel := context.WithTimeout(s.actorCtx, controlstore.OnlineBudget)
			defer cancel()
			res := fn(ctx)
			select {
			case s.txResults <- txOutcome{task: t, result: res}:
			case <-s.actorCtx.Done():
			}
		}(task, exec)
		return
	}
}

// dispatchMedia claims the persistent dispatch lease before sending the job to the Media adapter.
// No MediaJob may enter s.live.jobs without first winning ClaimDispatch.
func (s *state) dispatchMedia(job MediaJob) {
	if s.store == nil || job.OperationID == "" {
		return
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		ctx, cancel := context.WithTimeout(s.actorCtx, controlstore.OnlineBudget)
		claimed, err := s.store.ClaimDispatch(ctx, s.profile.ID, job.OperationID)
		cancel()
		if err != nil || !claimed {
			return
		}
		select {
		case s.live.jobs <- job:
		case <-s.actorCtx.Done():
			mctx, mcancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
			_ = s.store.MarkDispatchUncertain(mctx, s.profile.ID, job.OperationID)
			mcancel()
		}
	}()
}

// runAsyncRead runs a read-only control query outside the actor without serializing behind writes.
func (s *state) runAsyncRead(c command, fn func(context.Context) Result) {
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		ctx, cancel := context.WithTimeout(s.actorCtx, controlstore.OnlineBudget)
		r := fn(ctx)
		cancel()
		select {
		case s.readResults <- readOutcome{cmd: c, res: r}:
		case <-s.actorCtx.Done():
			r := Result{Code: "CONTROL_UNAVAILABLE"}
			if c.reply != nil {
				c.reply(r)
			}
			if c.done != nil {
				select {
				case c.done <- r:
				default:
				}
			}
		}
	}()
}

type readOutcome struct {
	cmd command
	res Result
}

func (s *state) scheduleReconcile() {
	if s.stopPending == nil && s.uncertainCmd == nil {
		s.reconcileDelay = 0
		s.reconcileAt = time.Time{}
		return
	}
	if s.reconcileDelay == 0 {
		s.reconcileDelay = reconcileMinDelay
	} else {
		s.reconcileDelay *= 2
		if s.reconcileDelay > reconcileMaxDelay {
			s.reconcileDelay = reconcileMaxDelay
		}
	}
	s.reconcileAt = s.now().Add(s.reconcileDelay)
}

func (s *state) resetReconcile() {
	s.reconcileDelay = 0
	s.reconcileAt = time.Time{}
}

func (s *state) maybeReconcile(now time.Time) {
	if s.reconcileInFlight || s.reconcileAt.IsZero() || now.Before(s.reconcileAt) {
		return
	}
	if s.stopPending != nil {
		sp := *s.stopPending
		s.reconcileInFlight = true
		s.reconcileAt = time.Time{}
		s.enqueueTx(txTask{
			priority: priorityStop,
			prepare: func(st *state) (func(context.Context) any, bool) {
				if st.stopPending == nil || st.stopPending.commandID != sp.commandID {
					st.reconcileInFlight = false
					return nil, false
				}
				return func(ctx context.Context) any {
					return reconcileStopWork(ctx, st.store, st.profile.ID, sp, st.now())
				}, true
			},
			apply: func(st *state, out any) {
				st.reconcileInFlight = false
				res := out.(stopReconcileResult)
				st.applyStopReconcile(sp, res)
			},
		})
		return
	}
	if s.uncertainCmd != nil {
		uc := *s.uncertainCmd
		s.reconcileInFlight = true
		s.reconcileAt = time.Time{}
		s.enqueueTx(txTask{
			priority: priorityCleanup,
			prepare: func(st *state) (func(context.Context) any, bool) {
				if st.uncertainCmd == nil || st.uncertainCmd.commandID != uc.commandID {
					st.reconcileInFlight = false
					return nil, false
				}
				return func(ctx context.Context) any {
					return reconcileUncertainWork(ctx, st.store, st.profile.ID, uc)
				}, true
			},
			apply: func(st *state, out any) {
				st.reconcileInFlight = false
				res := out.(uncertainReconcileResult)
				st.applyUncertainReconcile(uc, res)
			},
		})
	}
}

type stopReconcileResult struct {
	state    controlstore.RoomState
	resp     controlstore.StopLiveResp
	conflict bool
	found    bool
	err      error
}

func reconcileStopWork(ctx context.Context, store ControlStore, roomID uint64, sp pendingStop, now time.Time) stopReconcileResult {
	st, err := store.LoadRoomState(ctx, roomID)
	if err != nil {
		return stopReconcileResult{err: err}
	}
	cr, err := store.GetCommandResult(ctx, roomID, sp.userID, sp.commandID)
	if err == nil {
		if cr.Action != controlstore.ActionStopLive || cr.LiveID != sp.liveID {
			return stopReconcileResult{state: st, conflict: true}
		}
		if cr.Outcome == "REJECTED" {
			return stopReconcileResult{state: st, found: true, resp: controlstore.StopLiveResp{ControlVersion: st.ControlVersion, Replayed: true, ErrorCode: cr.ErrorCode}}
		}
		resp := controlstore.StopLiveResp{
			ControlVersion: st.ControlVersion,
			Replayed:       true,
			Live:           controlstore.LiveRecord{RoomID: roomID, LiveID: sp.liveID, Phase: controlstore.PhaseEnded, Revision: st.LiveRevision},
		}
		if cr.Operation != nil {
			resp.Operation = *cr.Operation
		}
		return stopReconcileResult{state: st, found: true, resp: resp}
	}
	if !errors.Is(err, controlstore.ErrCommandNotFound) {
		return stopReconcileResult{err: err}
	}
	if st.ActiveLiveID != sp.liveID {
		return stopReconcileResult{state: st, found: true, resp: controlstore.StopLiveResp{ControlVersion: st.ControlVersion, ErrorCode: "LIVE_ENDED"}}
	}
	resp, err := store.CommitStopLive(ctx, controlstore.StopLiveReq{
		RoomID:          roomID,
		UserID:          sp.userID,
		CommandID:       sp.commandID,
		LiveID:          sp.liveID,
		ExpectedVersion: st.ControlVersion,
		Now:             now,
		OpDeadline:      now.Add(operationWait),
	})
	if errors.Is(err, controlstore.ErrCommandConflict) {
		return stopReconcileResult{state: st, conflict: true}
	}
	if err != nil {
		return stopReconcileResult{state: st, err: err}
	}
	return stopReconcileResult{state: st, found: true, resp: resp}
}

func (s *state) applyStopReconcile(sp pendingStop, res stopReconcileResult) {
	if res.err != nil {
		if res.state.ControlVersion > s.controlVersion {
			s.controlVersion = res.state.ControlVersion
		}
		s.scheduleReconcile()
		return
	}
	if res.state.ControlVersion > s.controlVersion {
		s.controlVersion = res.state.ControlVersion
	}
	if res.resp.ControlVersion > s.controlVersion {
		s.controlVersion = res.resp.ControlVersion
	}
	s.stopPending = nil
	s.resetReconcile()
	if res.conflict || res.resp.ErrorCode != "" {
		return
	}
	beforeEnded := s.live.current == nil || s.live.current.Phase == pb.LivePhase_ENDED
	s.applyCommittedStop(res.resp)
	if !beforeEnded && s.live.current != nil && s.live.current.Phase == pb.LivePhase_ENDED {
		s.announce()
	}
}

type uncertainReconcileResult struct {
	state controlstore.RoomState
	cmd   *controlstore.CommandResult
	err   error
}

func reconcileUncertainWork(ctx context.Context, store ControlStore, roomID uint64, uc uncertainCmd) uncertainReconcileResult {
	st, err := store.LoadRoomState(ctx, roomID)
	if err != nil {
		return uncertainReconcileResult{err: err}
	}
	cr, err := store.GetCommandResult(ctx, roomID, uc.userID, uc.commandID)
	if errors.Is(err, controlstore.ErrCommandNotFound) {
		return uncertainReconcileResult{state: st}
	}
	if err != nil {
		return uncertainReconcileResult{state: st, err: err}
	}
	return uncertainReconcileResult{state: st, cmd: cr}
}

func (s *state) applyUncertainReconcile(uc uncertainCmd, res uncertainReconcileResult) {
	if res.err != nil {
		s.scheduleReconcile()
		return
	}
	if res.state.ControlVersion > s.controlVersion {
		s.controlVersion = res.state.ControlVersion
	}
	s.uncertainCmd = nil
	s.resetReconcile()
	if res.cmd == nil || res.cmd.Outcome != "ACCEPTED" {
		return
	}
	if res.cmd.Action == controlstore.ActionStartLive && res.cmd.Operation != nil {
		op := *res.cmd.Operation
		if s.live.history[op.LiveID] == nil && res.state.ActiveLiveID == op.LiveID {
			live := controlstore.LiveRecord{
				RoomID:    s.profile.ID,
				LiveID:    op.LiveID,
				Phase:     controlstore.PhasePreparing,
				Revision:  res.state.LiveRevision,
				StartOpID: op.OperationID,
			}
			s.applyCommittedStart(live, op, s.members[s.profile.Owner].joined, true)
			s.announce()
		}
	}
}

// commandResultQuery handles GetCommandResult (AC-45, AC-46, AC-47, AC-56).
func (s *state) commandResultQuery(c command) {
	p := c.peer
	if !controlstore.ValidCommandID(c.Target) {
		s.finishCommand(c, Result{Code: "INVALID_ENVELOPE"})
		return
	}
	// Check in-process pending stop or uncertain command before hitting storage.
	if s.stopPending != nil && s.stopPending.userID == p.User && s.stopPending.commandID == c.Target {
		s.finishCommand(c, Result{
			Code: "COMMAND_RESULT",
			CommandResult: &pb.CommandResult{
				CommandId: c.Target,
				Action:    pb.CommandAction_COMMAND_STOP_LIVE,
				Outcome:   pb.CommandOutcome_COMMAND_STOP_PENDING,
			},
		})
		return
	}
	if s.uncertainCmd != nil && s.uncertainCmd.userID == p.User && s.uncertainCmd.commandID == c.Target {
		s.finishCommand(c, Result{
			Code: "COMMAND_RESULT",
			CommandResult: &pb.CommandResult{
				CommandId: c.Target,
				Action:    protoCommandAction(s.uncertainCmd.action),
				Outcome:   pb.CommandOutcome_COMMAND_RESULT_UNKNOWN,
			},
		})
		return
	}
	// If an in-flight write for this user+commandID is currently executing, report RESULT_UNKNOWN
	// rather than prematurely reporting COMMAND_NOT_FOUND.
	if s.inFlightCmd != nil && s.inFlightCmd.userID == p.User && s.inFlightCmd.commandID == c.Target {
		s.finishCommand(c, Result{
			Code: "COMMAND_RESULT",
			CommandResult: &pb.CommandResult{
				CommandId: c.Target,
				Action:    protoCommandAction(s.inFlightCmd.action),
				Outcome:   pb.CommandOutcome_COMMAND_RESULT_UNKNOWN,
			},
		})
		return
	}
	userID := p.User
	roomID := s.profile.ID
	targetID := c.Target
	nowFn := s.now
	store := s.store
	s.runAsyncRead(c, func(ctx context.Context) Result {
		cr, err := store.GetCommandResult(ctx, roomID, userID, targetID)
		if err != nil {
			return Result{Code: controlErrorCode(err)}
		}
		return Result{
			Code:          "COMMAND_RESULT",
			CommandResult: protoCommandResult(cr, nowFn()),
		}
	})
}

// Keep unused import check satisfied if sync is only used in actor.go.
var _ sync.WaitGroup
