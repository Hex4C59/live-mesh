package room

import (
	"context"
	"errors"
	"time"

	pb "github.com/Hex4C59/live-mesh/generated/go/client/v1"
	"github.com/Hex4C59/live-mesh/server/internal/controlstore"
	"github.com/Hex4C59/live-mesh/server/internal/interaction"
)

const operationWait = 5 * time.Second

// Results are room-owned, independent of the connection and of the active live.
// Every wire response is a fresh snapshot, never mutated after enqueueing.
type operation struct {
	job      MediaJob
	deadline time.Time
	status   pb.OperationState
	reason   string
}

// A timeout is observable without making the provider result final.
func (o *operation) observed() pb.OperationState {
	if o.status == pb.OperationState_PROCESSING && !time.Now().Before(o.deadline) {
		return pb.OperationState_PENDING
	}
	return o.status
}

func (o *operation) response() Result {
	kind := pb.OperationKind_START
	if o.job.Action == RevokeLive {
		kind = pb.OperationKind_STOP
	}
	status := o.observed()
	return Result{Code: "OPERATION", Operation: &pb.OperationStatus{
		LiveId: o.job.LiveID, OperationId: o.job.OperationID, Kind: kind, Status: status, Reason: o.reason,
	}}
}

type broadcast struct {
	start, stop *operation
	stopID      string
	applicant   uint64
	reference   string
}

type broadcasts struct {
	roomID       uint64
	lastRevision uint64
	current      *pb.LiveSnapshot
	history      map[string]*broadcast
	operations   map[string]*operation
	jobs         chan<- MediaJob
}

func newBroadcasts(roomID uint64, jobs chan<- MediaJob) broadcasts {
	return broadcasts{roomID: roomID, history: make(map[string]*broadcast), operations: make(map[string]*operation), jobs: jobs}
}

func (b *broadcasts) setSnapshot(id string, phase pb.LivePhase, revision uint64) {
	if revision == 0 {
		revision = max(b.current.GetRevision(), b.lastRevision) + 1
	}
	b.lastRevision = max(b.lastRevision, revision)
	b.current = &pb.LiveSnapshot{LiveId: id, Phase: phase, Revision: revision}
}

func (s *state) applyCommittedStart(live controlstore.LiveRecord, opRec controlstore.OperationRecord, applicant uint64, createdNew bool) *operation {
	b := &s.live
	entry := b.history[live.LiveID]
	if entry == nil {
		stopID := "S" + live.LiveID[1:]
		entry = &broadcast{applicant: applicant, stopID: stopID, reference: live.MediaRef}
		b.history[live.LiveID] = entry
	}
	op := b.operations[opRec.OperationID]
	if op == nil {
		job := MediaJob{
			RoomID:      s.profile.ID,
			LiveID:      live.LiveID,
			OperationID: opRec.OperationID,
			PublishID:   opRec.OperationID,
			Revision:    live.Revision,
			Action:      Publish,
		}
		op = &operation{
			job:      job,
			deadline: opRec.Deadline,
			status:   protoOpState(opRec.Status, time.Time{}, s.now()),
			reason:   opRec.Reason,
		}
		b.operations[opRec.OperationID] = op
	}
	entry.start = op
	if createdNew {
		b.setSnapshot(live.LiveID, pb.LivePhase_PREPARING, live.Revision)
		s.dispatchMedia(op.job)
	}
	return op
}

func (s *state) applyCommittedStop(resp controlstore.StopLiveResp) (*operation, *interaction.Summary) {
	b := &s.live
	liveID := resp.Live.LiveID
	if liveID == "" {
		liveID = resp.Operation.LiveID
	}
	entry := b.history[liveID]
	if entry == nil {
		entry = &broadcast{stopID: resp.Operation.OperationID}
		b.history[liveID] = entry
	}
	op := b.operations[resp.Operation.OperationID]
	if op == nil {
		pubID := resp.Live.StartOpID
		if pubID == "" && entry.start != nil {
			pubID = entry.start.job.OperationID
		}
		if pubID == "" && len(liveID) > 1 {
			pubID = "P" + liveID[1:]
		}
		job := MediaJob{
			RoomID:      s.profile.ID,
			LiveID:      liveID,
			OperationID: resp.Operation.OperationID,
			PublishID:   pubID,
			Revision:    resp.Live.Revision,
			Action:      RevokeLive,
		}
		op = &operation{
			job:      job,
			deadline: resp.Operation.Deadline,
			status:   protoOpState(resp.Operation.Status, time.Time{}, s.now()),
			reason:   resp.Operation.Reason,
		}
		b.operations[resp.Operation.OperationID] = op
	}
	entry.stop = op

	var summary *interaction.Summary
	endedNow := resp.EndedNew || (b.current != nil && b.current.LiveId == liveID && b.current.Phase != pb.LivePhase_ENDED)
	if endedNow {
		if b.current != nil && b.current.Phase == pb.LivePhase_PREPARING && entry.start != nil {
			entry.start.status = pb.OperationState_CANCELLED
		}
		b.setSnapshot(liveID, pb.LivePhase_ENDED, resp.Live.Revision)
		entry.reference = ""
		summary = s.publishAudience(nil).Ended
		for _, q := range s.micByUser {
			if q.live == liveID {
				if q == s.seat {
					q.revoke = op
				}
				s.endMic(q, "LIVE_ENDED", "", false)
			}
		}
		for _, w := range s.activeWatchByUser {
			if w.job.LiveID == liveID {
				s.invalidate(w.user, watching)
				s.endWatch(w, pb.WatchState_WATCH_EXPIRED, "", false, false)
				w.revoke = op
			}
		}
		s.dispatchMedia(op.job)
	}
	return op, summary
}

type startTxOutcome struct {
	resp controlstore.StartLiveResp
	err  error
}

type stopTxOutcome struct {
	resp controlstore.StopLiveResp
	err  error
}

func (s *state) seenKey(user, cmdID string) string { return user + ":" + cmdID }

func (s *state) checkLocalConflict(user string, c command) bool {
	if c.CommandID == "" {
		return false
	}
	prev, ok := s.seenCmds[s.seenKey(user, c.CommandID)]
	if !ok {
		return false
	}
	return prev.action != c.Action || prev.liveID != c.LiveID || prev.targetID != c.Target
}

func (s *state) recordSeen(user string, c command) {
	if c.CommandID == "" {
		return
	}
	s.seenCmds[s.seenKey(user, c.CommandID)] = seenCommand{action: c.Action, liveID: c.LiveID, targetID: c.Target}
}

func (s *state) controlAsync(c command) {
	p := c.peer
	if old, ok := p.requests[c.RequestID]; ok {
		s.finishCommand(c, old.replay(c))
		return
	}
	switch c.Action {
	case Query:
		if op := s.live.operations[c.Target]; op != nil {
			p.remember(c, receipt{op: op})
			s.finishCommand(c, op.response())
			return
		}
		roomID := s.profile.ID
		target := c.Target
		nowFn := s.now
		store := s.store
		s.runAsyncRead(c, func(ctx context.Context) Result {
			rec, err := store.GetOperation(ctx, roomID, target)
			if err != nil {
				return Result{Code: controlErrorCode(err)}
			}
			if rec == nil || (rec.Kind != controlstore.OpPublish && rec.Kind != controlstore.OpRevokeLive) {
				return Result{Code: "OPERATION_NOT_FOUND"}
			}
			return Result{Code: "OPERATION", Operation: protoOpStatus(rec, nowFn())}
		})
		return
	case Start:
		if !controlstore.ValidCommandID(c.CommandID) {
			s.finishCommand(c, Result{Code: "INVALID_ENVELOPE"})
			return
		}
		if s.checkLocalConflict(p.User, c) {
			s.finishCommand(c, Result{Code: "REQUEST_CONFLICT"})
			return
		}
		if s.stopPending != nil {
			s.finishCommand(c, Result{Code: "ROOM_BUSY"})
			return
		}
		if (s.live.current == nil || s.live.current.Phase == pb.LivePhase_ENDED) && cap(s.live.jobs)-len(s.live.jobs) < 2 {
			s.finishCommand(c, Result{Code: "ROOM_BUSY"})
			return
		}
		applicant := s.members[p.User].joined
		ok := s.enqueueTx(txTask{
			priority: priorityNormal,
			prepare: func(st *state) (func(context.Context) any, bool) {
				if st.stopPending != nil {
					return nil, false
				}
				now := st.now()
				req := controlstore.StartLiveReq{
					RoomID:          st.profile.ID,
					UserID:          p.User,
					CommandID:       c.CommandID,
					ExpectedVersion: st.controlVersion,
					Now:             now,
					OpDeadline:      now.Add(operationWait),
				}
				st.inFlightCmd = &uncertainCmd{userID: p.User, commandID: c.CommandID, action: controlstore.ActionStartLive}
				return func(ctx context.Context) any {
					resp, err := st.store.CommitStartLive(ctx, req)
					return startTxOutcome{resp: resp, err: err}
				}, true
			},
			skip: func(st *state) {
				st.finishCommand(c, Result{Code: "ROOM_BUSY"})
			},
			apply: func(st *state, raw any) {
				out := raw.(startTxOutcome)
				if out.err != nil {
					if errors.Is(out.err, controlstore.ErrCommitUnknown) || errors.Is(out.err, context.DeadlineExceeded) {
						st.uncertainCmd = &uncertainCmd{userID: p.User, commandID: c.CommandID, action: controlstore.ActionStartLive}
						st.scheduleReconcile()
						st.finishCommand(c, Result{Code: "RESULT_UNKNOWN"})
						return
					}
					st.finishCommand(c, Result{Code: controlErrorCode(out.err)})
					return
				}
				if out.resp.ControlVersion > st.controlVersion {
					st.controlVersion = out.resp.ControlVersion
				}
				st.recordSeen(p.User, c)
				if out.resp.ErrorCode != "" {
					p.remember(c, receipt{code: out.resp.ErrorCode})
					st.finishCommand(c, Result{Code: out.resp.ErrorCode})
					return
				}
				op := st.applyCommittedStart(out.resp.Live, out.resp.Operation, applicant, out.resp.CreatedNew)
				p.remember(c, receipt{op: op})
				st.finishCommand(c, op.response())
				if out.resp.CreatedNew {
					st.announce()
				}
			},
		})
		if !ok {
			s.finishCommand(c, Result{Code: "ROOM_BUSY"})
		}
		return
	case Stop:
		if !controlstore.ValidCommandID(c.CommandID) || c.Target == "" {
			s.finishCommand(c, Result{Code: "INVALID_ENVELOPE"})
			return
		}
		if s.checkLocalConflict(p.User, c) {
			s.finishCommand(c, Result{Code: "REQUEST_CONFLICT"})
			return
		}
		activeTarget := s.live.current != nil && s.live.current.Phase != pb.LivePhase_ENDED && s.live.current.LiveId == c.Target
		if activeTarget {
			if s.stopPending != nil {
				if s.stopPending.commandID == c.CommandID && s.stopPending.liveID == c.Target {
					s.finishCommand(c, Result{Code: "STOP_PENDING"})
					return
				}
				s.finishCommand(c, Result{Code: "ROOM_BUSY"})
				return
			}
			// Activate local stop protection immediately: block new grants, late private access, and restart.
			s.stopPending = &pendingStop{
				userID:    p.User,
				commandID: c.CommandID,
				liveID:    c.Target,
				deadline:  s.now().Add(operationWait),
			}
			for user := range s.members {
				s.invalidateAll(user)
			}
		}
		s.enqueueTx(txTask{
			priority: priorityStop,
			prepare: func(st *state) (func(context.Context) any, bool) {
				now := st.now()
				req := controlstore.StopLiveReq{
					RoomID:          st.profile.ID,
					UserID:          p.User,
					CommandID:       c.CommandID,
					LiveID:          c.Target,
					ExpectedVersion: st.controlVersion,
					Now:             now,
					OpDeadline:      now.Add(operationWait),
				}
				st.inFlightCmd = &uncertainCmd{userID: p.User, commandID: c.CommandID, action: controlstore.ActionStopLive, liveID: c.Target}
				return func(ctx context.Context) any {
					resp, err := st.store.CommitStopLive(ctx, req)
					return stopTxOutcome{resp: resp, err: err}
				}, true
			},
			apply: func(st *state, raw any) {
				out := raw.(stopTxOutcome)
				ownsPending := st.stopPending != nil && st.stopPending.commandID == c.CommandID
				if out.err != nil {
					if errors.Is(out.err, controlstore.ErrCommandConflict) {
						if ownsPending {
							st.stopPending = nil
							st.resetReconcile()
						}
						st.finishCommand(c, Result{Code: "REQUEST_CONFLICT"})
						return
					}
					if ownsPending {
						if errors.Is(out.err, controlstore.ErrCommitUnknown) || errors.Is(out.err, context.DeadlineExceeded) {
							st.stopPending.uncertain = true
						}
						st.scheduleReconcile()
						st.finishCommand(c, Result{Code: "STOP_PENDING"})
						return
					}
					st.finishCommand(c, Result{Code: controlErrorCode(out.err)})
					return
				}
				if out.resp.ControlVersion > st.controlVersion {
					st.controlVersion = out.resp.ControlVersion
				}
				if ownsPending {
					st.stopPending = nil
					st.resetReconcile()
				}
				st.recordSeen(p.User, c)
				if out.resp.ErrorCode != "" {
					p.remember(c, receipt{code: out.resp.ErrorCode})
					st.finishCommand(c, Result{Code: out.resp.ErrorCode})
					return
				}
				op, summary := st.applyCommittedStop(out.resp)
				p.remember(c, receipt{op: op})
				r := op.response()
				r.LikeSummary = summary
				st.finishCommand(c, r)
				if out.resp.EndedNew {
					st.announce()
				}
			},
		})
		return
	default:
		s.finishCommand(c, Result{Code: "UNEXPECTED_PAYLOAD"})
	}
}

func (s *state) announce() {
	seq := s.history.record(s.now(), &pb.ControlEvent{Change: &pb.ControlEvent_Live{Live: s.live.current}})
	for user, m := range s.members {
		if s.live.current.Phase == pb.LivePhase_ENDED {
			s.invalidateAll(user)
		}
		if m.peer.Notify != nil {
			m.peer.Notify(Update{Seq: seq, Live: s.live.current})
		}
	}
}
