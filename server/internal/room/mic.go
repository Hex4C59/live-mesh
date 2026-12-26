package room

import (
	"context"
	"errors"
	"time"

	pb "github.com/Hex4C59/live-mesh/generated/go/client/v1"
	"github.com/Hex4C59/live-mesh/server/internal/controlstore"
)

type micApplication struct {
	revoke                       *operation
	job                          MediaJob
	id, user, live, watch        string
	joined, generation, revision uint64
	phase                        pb.MicState
	deadline                     time.Time
	reason                       string
}

func (q *micApplication) status() *pb.MicStatus {
	status := &pb.MicStatus{
		ApplicationId: q.id, LiveId: q.live, UserId: q.user,
		Revision: q.revision, State: q.phase, Reason: q.reason,
	}
	if q.revoke != nil {
		status.Revoke = q.revoke.observed()
		status.RevokeReason = q.revoke.reason
	}
	return status
}

func (q *micApplication) result() Result { return Result{Code: "MIC_STATUS", Mic: q.status()} }

func (s *state) micEligibility(user, live string) string {
	if s.stopPending != nil {
		return "ROOM_BUSY"
	}
	if user == s.profile.Owner {
		return "VIEWER_REQUIRED"
	}
	if s.live.current.GetPhase() != pb.LivePhase_LIVE || s.live.current.LiveId != live {
		return "LIVE_NOT_ACTIVE"
	}
	if !s.hasWatch(user, live) {
		return "WATCH_REQUIRED"
	}
	if s.members[s.profile.Owner].peer == nil {
		return "HOST_ABSENT"
	}
	if s.supportsRTC == nil || !s.supportsRTC() {
		return "RTC_UNSUPPORTED"
	}
	return ""
}

type micTxOutcome struct {
	resp controlstore.MicMutationResp
	err  error
}

func (s *state) micCommandAsync(c command) {
	p := c.peer
	if old, ok := p.requests[c.RequestID]; ok {
		s.finishCommand(c, old.replay(c))
		return
	}
	if !controlstore.ValidCommandID(c.CommandID) {
		s.finishCommand(c, Result{Code: "INVALID_ENVELOPE"})
		return
	}
	if s.checkLocalConflict(p.User, c) {
		s.finishCommand(c, Result{Code: "REQUEST_CONFLICT"})
		return
	}
	switch c.Action {
	case ApplyMic:
		s.applyMicAsync(c)
	case ApproveMic, RejectMic:
		if p.User != s.profile.Owner {
			s.finishCommand(c, Result{Code: "HOST_REQUIRED"})
			return
		}
		s.decideMicAsync(c)
	case LeaveMic:
		s.leaveMicAsync(c)
	default:
		s.finishCommand(c, Result{Code: "UNEXPECTED_PAYLOAD"})
	}
}

func (s *state) applyMicAsync(c command) {
	p := c.peer
	user := p.User
	if code := s.micEligibility(user, c.LiveID); code != "" {
		// Allow idempotent replay only if we don't know this command failed locally;
		// for non-conflict rejections when command_id might have already committed on a prior session,
		// if stopPending is active we reject immediately.
		if s.stopPending != nil {
			s.finishCommand(c, Result{Code: "ROOM_BUSY"})
			return
		}
	}
	ok := s.enqueueTx(txTask{
		priority: priorityNormal,
		prepare: func(st *state) (func(context.Context) any, bool) {
			if st.stopPending != nil {
				return nil, false
			}
			var watchID string
			var watchGen uint64
			if w := st.activeWatchByUser[user]; w != nil && w.job.LiveID == c.LiveID && w.state == pb.WatchState_WATCH_GRANTED {
				watchID = w.job.WatchID
				watchGen = w.job.Generation
			}
			// Pre-check local eligibility if this isn't a known replay; pass empty watchID if ineligible
			// so CommitApplyMic still honors command_id replay first before rejecting.
			localErr := st.micEligibility(user, c.LiveID)
			if localErr == "" && st.seat != nil {
				localErr = "MIC_FULL"
			}
			if localErr == "" && st.micByUser[user] != nil {
				localErr = "MIC_EXISTS"
			}
			if localErr != "" {
				// Still check GetCommandResult via CommitApplyMic if user might be replaying,
				// or handle local-only rejections (HOST_ABSENT, RTC_UNSUPPORTED, VIEWER_REQUIRED, WATCH_REQUIRED).
				req := controlstore.ApplyMicReq{
					RoomID:          st.profile.ID,
					UserID:          user,
					CommandID:       c.CommandID,
					LiveID:          c.LiveID,
					WatchID:         watchID,
					WatchGeneration: watchGen,
					ExpectedVersion: st.controlVersion,
					ApprovalDue:     st.now().Add(30 * time.Second),
				}
				st.inFlightCmd = &uncertainCmd{userID: user, commandID: c.CommandID, action: controlstore.ActionApplyMic, liveID: c.LiveID}
				return func(ctx context.Context) any {
					if cr, err := st.store.GetCommandResult(ctx, st.profile.ID, user, c.CommandID); err == nil {
						if cr.Action != controlstore.ActionApplyMic || cr.LiveID != c.LiveID {
							return micTxOutcome{err: controlstore.ErrCommandConflict}
						}
						if cr.Outcome == "REJECTED" {
							return micTxOutcome{resp: controlstore.MicMutationResp{Replayed: true, ErrorCode: cr.ErrorCode}}
						}
						if cr.Mic != nil {
							return micTxOutcome{resp: controlstore.MicMutationResp{Replayed: true, Mic: *cr.Mic}}
						}
					}
					if localErr == "HOST_ABSENT" || localErr == "RTC_UNSUPPORTED" || localErr == "VIEWER_REQUIRED" || localErr == "WATCH_REQUIRED" {
						return micTxOutcome{resp: controlstore.MicMutationResp{ErrorCode: localErr}}
					}
					resp, err := st.store.CommitApplyMic(ctx, req)
					return micTxOutcome{resp: resp, err: err}
				}, true
			}
			req := controlstore.ApplyMicReq{
				RoomID:          st.profile.ID,
				UserID:          user,
				CommandID:       c.CommandID,
				LiveID:          c.LiveID,
				WatchID:         watchID,
				WatchGeneration: watchGen,
				ExpectedVersion: st.controlVersion,
				ApprovalDue:     st.now().Add(30 * time.Second),
			}
			st.inFlightCmd = &uncertainCmd{userID: user, commandID: c.CommandID, action: controlstore.ActionApplyMic, liveID: c.LiveID}
			return func(ctx context.Context) any {
				resp, err := st.store.CommitApplyMic(ctx, req)
				return micTxOutcome{resp: resp, err: err}
			}, true
		},
		skip: func(st *state) {
			st.finishCommand(c, Result{Code: "ROOM_BUSY"})
		},
		apply: func(st *state, raw any) {
			out := raw.(micTxOutcome)
			if out.err != nil {
				if errors.Is(out.err, controlstore.ErrCommitUnknown) || errors.Is(out.err, context.DeadlineExceeded) {
					st.uncertainCmd = &uncertainCmd{userID: user, commandID: c.CommandID, action: controlstore.ActionApplyMic, liveID: c.LiveID}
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
			st.recordSeen(user, c)
			if out.resp.ErrorCode != "" {
				p.remember(c, receipt{code: out.resp.ErrorCode})
				st.finishCommand(c, Result{Code: out.resp.ErrorCode})
				return
			}
			rec := out.resp.Mic
			q := st.micByID[rec.ApplicationID]
			if q == nil {
				var joined uint64
				if w := st.activeWatchByUser[user]; w != nil {
					joined = w.joined
				} else if m, ok := st.members[user]; ok {
					joined = m.joined
				}
				q = &micApplication{
					id:         rec.ApplicationID,
					user:       rec.UserID,
					live:       rec.LiveID,
					watch:      rec.WatchID,
					joined:     joined,
					generation: rec.WatchGeneration,
					revision:   rec.Revision,
					phase:      protoMicState(rec.State),
					deadline:   rec.Deadline,
					reason:     rec.Reason,
				}
				st.micByID[q.id] = q
				if q.phase == pb.MicState_MIC_WAITING {
					st.micByUser[user] = q
				}
			}
			if !out.resp.Replayed {
				if h := st.members[st.profile.Owner]; h.peer != nil && h.peer.Notify != nil {
					h.peer.Notify(Update{Requested: &pb.MicRequested{JoinedRevision: h.joined, Status: q.status()}})
				}
			}
			p.remember(c, receipt{mic: q})
			st.finishCommand(c, Result{Code: "MIC_STATUS", Mic: protoMicStatus(&rec, st.now())})
		},
	})
	if !ok {
		s.finishCommand(c, Result{Code: "ROOM_BUSY"})
	}
}

func (s *state) decideMicAsync(c command) {
	p := c.peer
	approve := c.Action == ApproveMic
	action := controlstore.ActionRejectMic
	if approve {
		action = controlstore.ActionApproveMic
	}
	ok := s.enqueueTx(txTask{
		priority: priorityNormal,
		prepare: func(st *state) (func(context.Context) any, bool) {
			if approve && st.stopPending != nil {
				return nil, false
			}
			var rejectCode string
			if approve {
				if q := st.micByID[c.Target]; q != nil && q.live == c.LiveID && q.phase == pb.MicState_MIC_WAITING {
					rejectCode = st.recheckMic(q)
					if rejectCode == "" {
						switch {
						case st.seat != nil:
							rejectCode = "MIC_FULL"
						case st.freeJobs() < 2:
							rejectCode = "MIC_BUSY"
						}
					}
				}
			}
			now := st.now()
			req := controlstore.DecideMicReq{
				RoomID:          st.profile.ID,
				UserID:          p.User,
				CommandID:       c.CommandID,
				LiveID:          c.LiveID,
				ApplicationID:   c.Target,
				Approve:         approve,
				ExpectedVersion: st.controlVersion,
				Now:             now,
				OpDeadline:      now.Add(operationWait),
				RejectCode:      rejectCode,
			}
			st.inFlightCmd = &uncertainCmd{userID: p.User, commandID: c.CommandID, action: action, liveID: c.LiveID, targetID: c.Target}
			return func(ctx context.Context) any {
				resp, err := st.store.CommitDecideMic(ctx, req)
				return micTxOutcome{resp: resp, err: err}
			}, true
		},
		skip: func(st *state) {
			st.finishCommand(c, Result{Code: "ROOM_BUSY"})
		},
		apply: func(st *state, raw any) {
			out := raw.(micTxOutcome)
			if out.err != nil {
				if errors.Is(out.err, controlstore.ErrCommitUnknown) || errors.Is(out.err, context.DeadlineExceeded) {
					st.uncertainCmd = &uncertainCmd{userID: p.User, commandID: c.CommandID, action: action, liveID: c.LiveID, targetID: c.Target}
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
			rec := out.resp.Mic
			q := st.micByID[rec.ApplicationID]
			if q != nil && !out.resp.Replayed {
				if rec.State == controlstore.MicReserved && out.resp.Operation != nil {
					q.phase = pb.MicState_MIC_RESERVED
					q.revision = rec.Revision
					q.deadline = out.resp.Operation.Deadline
					st.seat = q
					var watchRef string
					var watchRev uint64
					if w := st.activeWatchByUser[q.user]; w != nil {
						watchRef = w.job.Reference
						watchRev = w.job.Revision
					} else if stream := st.live.history[q.live]; stream != nil {
						watchRef = stream.reference
						watchRev = st.live.current.GetRevision()
					}
					q.job = MediaJob{
						RoomID:        st.profile.ID,
						LiveID:        q.live,
						OperationID:   out.resp.Operation.OperationID,
						ApplicationID: q.id,
						Action:        RequestMic,
						Reference:     watchRef,
						Revision:      watchRev,
					}
					st.dispatchMedia(q.job)
					st.notifyMic(q, q.user, nil)
				} else if rec.State == controlstore.MicEnded {
					delete(st.micByUser, q.user)
					q.phase = pb.MicState_MIC_ENDED
					q.reason = rec.Reason
					q.deadline = time.Time{}
					q.revision = rec.Revision
					st.notifyMic(q, q.user, nil)
				}
			}
			if q != nil {
				p.remember(c, receipt{mic: q})
			}
			st.finishCommand(c, Result{Code: "MIC_STATUS", Mic: protoMicStatus(&rec, st.now())})
		},
	})
	if !ok {
		s.finishCommand(c, Result{Code: "ROOM_BUSY"})
	}
}

func (s *state) leaveMicAsync(c command) {
	p := c.peer
	s.enqueueTx(txTask{
		priority: priorityCleanup,
		prepare: func(st *state) (func(context.Context) any, bool) {
			req := controlstore.LeaveMicReq{
				RoomID:          st.profile.ID,
				UserID:          p.User,
				CommandID:       c.CommandID,
				LiveID:          c.LiveID,
				ApplicationID:   c.Target,
				IsHost:          p.User == st.profile.Owner,
				ExpectedVersion: st.controlVersion,
				OpDeadline:      st.now().Add(operationWait),
			}
			st.inFlightCmd = &uncertainCmd{userID: p.User, commandID: c.CommandID, action: controlstore.ActionLeaveMic, liveID: c.LiveID, targetID: c.Target}
			return func(ctx context.Context) any {
				resp, err := st.store.CommitLeaveMic(ctx, req)
				return micTxOutcome{resp: resp, err: err}
			}, true
		},
		apply: func(st *state, raw any) {
			out := raw.(micTxOutcome)
			if out.err != nil {
				if errors.Is(out.err, controlstore.ErrCommitUnknown) || errors.Is(out.err, context.DeadlineExceeded) {
					st.uncertainCmd = &uncertainCmd{userID: p.User, commandID: c.CommandID, action: controlstore.ActionLeaveMic, liveID: c.LiveID, targetID: c.Target}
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
			rec := out.resp.Mic
			q := st.micByID[rec.ApplicationID]
			if q != nil && !out.resp.Replayed {
				delete(st.micByUser, q.user)
				if st.seat == q {
					st.seat = nil
					st.invalidate(q.user, speaking)
					st.invalidate(st.profile.Owner, speaking)
					if out.resp.SeatChanged && st.live.current.GetPhase() == pb.LivePhase_LIVE {
						st.announceSeatAt(out.resp.SeatRevision)
					}
					if out.resp.Operation != nil && q.revoke == nil {
						j := q.job
						j.Action, j.OperationID = RevokeMic, out.resp.Operation.OperationID
						q.revoke = &operation{job: j, deadline: out.resp.Operation.Deadline, status: pb.OperationState_PROCESSING}
						st.dispatchMedia(j)
					}
				}
				q.phase, q.reason, q.deadline, q.revision = pb.MicState_MIC_ENDED, rec.Reason, time.Time{}, rec.Revision
				for _, recipient := range []string{st.profile.Owner, q.user} {
					if recipient != p.User {
						st.notifyMic(q, recipient, nil)
					}
				}
			}
			if q != nil {
				p.remember(c, receipt{mic: q})
			}
			st.finishCommand(c, Result{Code: "MIC_STATUS", Mic: protoMicStatus(&rec, st.now())})
		},
	})
}

func (s *state) recheckMic(q *micApplication) string {
	if code := s.micEligibility(q.user, q.live); code != "" {
		return code
	}
	w := s.activeWatchByUser[q.user]
	if w == nil || w.joined != q.joined || w.job.WatchID != q.watch || w.job.Generation != q.generation {
		return "WATCH_REQUIRED"
	}
	return ""
}

func (s *state) notifyMic(q *micApplication, recipient string, grant *MediaEvent) {
	m, ok := s.members[recipient]
	if !ok || m.peer.Notify == nil {
		return
	}
	host := recipient == s.profile.Owner
	if !host && (recipient != q.user || m.joined != q.joined) {
		return
	}
	msg := &pb.MicUpdated{JoinedRevision: m.joined, Status: q.status()}
	if grant != nil && q.phase == pb.MicState_MIC_ACTIVE {
		if host {
			msg.SubscribeAccess = grant.SubscribeAccess
		} else {
			msg.Access = grant.Access
		}
	}
	u := Update{Updated: msg}
	if msg.Access != "" || msg.SubscribeAccess != "" {
		u.Invalid = s.delivery(recipient, speaking)
	}
	m.peer.Notify(u)
}

func (s *state) endMic(q *micApplication, reason, caller string, persist bool) {
	if q == nil || s.micByUser[q.user] != q {
		return
	}
	delete(s.micByUser, q.user)
	needRevoke := false
	if s.seat == q {
		s.seat = nil
		s.invalidate(q.user, speaking)
		s.invalidate(s.profile.Owner, speaking)
		if q.phase == pb.MicState_MIC_ACTIVE && s.live.current.GetPhase() == pb.LivePhase_LIVE {
			s.announceSeat()
		}
		if q.revoke == nil && reason != "MIC_DENIED" {
			needRevoke = true
		}
	}
	q.phase, q.reason, q.deadline = pb.MicState_MIC_ENDED, reason, time.Time{}
	q.revision++
	for _, recipient := range []string{s.profile.Owner, q.user} {
		if recipient != caller {
			s.notifyMic(q, recipient, nil)
		}
	}
	if !persist {
		return
	}
	s.enqueueTx(txTask{
		priority: priorityCleanup,
		prepare: func(st *state) (func(context.Context) any, bool) {
			req := controlstore.MicEndReq{
				RoomID:          st.profile.ID,
				ApplicationID:   q.id,
				ExpectedVersion: st.controlVersion,
				Reason:          reason,
				Revoke:          needRevoke,
				OpDeadline:      st.now().Add(operationWait),
			}
			return func(ctx context.Context) any {
				resp, err := st.store.CommitMicEnd(ctx, req)
				return micTxOutcome{resp: resp, err: err}
			}, true
		},
		apply: func(st *state, raw any) {
			out := raw.(micTxOutcome)
			if out.resp.ControlVersion > st.controlVersion {
				st.controlVersion = out.resp.ControlVersion
			}
			if out.err != nil || out.resp.ErrorCode != "" {
				return
			}
			if out.resp.Mic.Revision > q.revision {
				q.revision = out.resp.Mic.Revision
			}
			if out.resp.SeatRevision > st.seatRevision {
				st.seatRevision = out.resp.SeatRevision
			}
			if needRevoke && out.resp.Operation != nil && q.revoke == nil {
				j := q.job
				j.Action, j.OperationID = RevokeMic, out.resp.Operation.OperationID
				q.revoke = &operation{job: j, deadline: out.resp.Operation.Deadline, status: pb.OperationState_PROCESSING}
				st.dispatchMedia(j)
			}
		},
	})
}

func (s *state) seatView() *pb.MicChanged {
	if s.live.current.GetPhase() != pb.LivePhase_LIVE {
		return nil
	}
	seat := &pb.MicChanged{LiveId: s.live.current.LiveId, Seat: 1, Revision: s.seatRevision}
	if s.seat != nil && s.seat.phase == pb.MicState_MIC_ACTIVE {
		seat.UserId = s.seat.user
	}
	return seat
}

func (s *state) announceSeat() {
	s.seatRevision++
	s.broadcastSeat()
}

func (s *state) announceSeatAt(rev uint64) {
	if rev > s.seatRevision {
		s.seatRevision = rev
	} else {
		s.seatRevision++
	}
	s.broadcastSeat()
}

func (s *state) broadcastSeat() {
	seat := s.seatView()
	if seat == nil {
		return
	}
	seq := s.history.record(s.now(), &pb.ControlEvent{Change: &pb.ControlEvent_Mic{Mic: seat}})
	for _, m := range s.members {
		if m.peer.Notify != nil {
			m.peer.Notify(Update{Seq: seq, Seat: seat})
		}
	}
}

func (s *state) consumeMic(e MediaEvent) {
	q := s.micByID[e.Job.ApplicationID]
	if q != nil && e.Job.Action == RevokeMic {
		succeeded := e.Result == Revoked
		reason := ""
		if e.Result == RevokeDenied {
			reason = "REVOKE_DENIED"
		} else if !succeeded {
			return
		}
		s.enqueueTx(txTask{
			priority: priorityCleanup,
			prepare: func(st *state) (func(context.Context) any, bool) {
				if q.revoke == nil || q.revoke.status != pb.OperationState_PROCESSING {
					return nil, false
				}
				return func(ctx context.Context) any {
					updated, err := st.store.RecordRevokeResult(ctx, st.profile.ID, e.Job.OperationID, succeeded, reason)
					return revokeOutcome{updated: updated, err: err}
				}, true
			},
			apply: func(st *state, raw any) {
				out := raw.(revokeOutcome)
				if out.err != nil {
					return
				}
				q.revoke.receiveRevoke(e)
			},
		})
		return
	}
	if q == nil || q != s.seat || q.job != e.Job || q.phase != pb.MicState_MIC_RESERVED || e.Reference != q.job.Reference {
		return
	}
	if e.Result == MicDenied {
		s.endMic(q, "MIC_DENIED", "", true)
		return
	}
	if e.Result != Granted || e.Access == "" {
		return
	}
	if s.recheckMic(q) != "" {
		return
	}
	s.enqueueTx(txTask{
		priority: priorityNormal,
		prepare: func(st *state) (func(context.Context) any, bool) {
			if st.stopPending != nil || st.seat != q || q.phase != pb.MicState_MIC_RESERVED || st.recheckMic(q) != "" {
				return nil, false
			}
			ver := st.controlVersion
			return func(ctx context.Context) any {
				resp, err := st.store.CommitMicGranted(ctx, st.profile.ID, ver, q.id, q.live)
				return micTxOutcome{resp: resp, err: err}
			}, true
		},
		apply: func(st *state, raw any) {
			out := raw.(micTxOutcome)
			if out.resp.ControlVersion > st.controlVersion {
				st.controlVersion = out.resp.ControlVersion
			}
			if out.err != nil || out.resp.ErrorCode != "" {
				return
			}
			// AC-52: Re-verify seat, viewer watch, host presence, and stopPending before delivering private access.
			if st.stopPending != nil || st.seat != q || q.phase != pb.MicState_MIC_RESERVED || st.recheckMic(q) != "" {
				if st.seat == q {
					st.endMic(q, "WATCH_REQUIRED", "", true)
				}
				return
			}
			q.phase = pb.MicState_MIC_ACTIVE
			q.deadline = time.Time{}
			q.revision = out.resp.Mic.Revision
			st.notifyMic(q, q.user, &e)
			if e.SubscribeAccess == "" {
				// Keep the existing status-only notification order for mock media.
				st.notifyMic(q, st.profile.Owner, nil)
			}
			st.announceSeatAt(out.resp.SeatRevision)
			if e.SubscribeAccess != "" {
				// The host validates the subscriber grant against its public seat view.
				st.notifyMic(q, st.profile.Owner, &e)
			}
		},
	})
}
