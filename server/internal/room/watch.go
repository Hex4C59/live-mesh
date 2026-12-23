package room

import (
	"context"
	"time"

	pb "github.com/Hex4C59/live-mesh/generated/go/client/v1"
	"github.com/Hex4C59/live-mesh/server/internal/controlstore"
)

// The actor owns these records. Neither credentials nor peers survive in history.
type watch struct {
	deadline time.Time
	revoke   *operation
	user     string
	joined   uint64
	job      MediaJob
	state    pb.WatchState
	revision uint64
	reason   string
}

func (w *watch) status() *pb.WatchStatus {
	out := &pb.WatchStatus{WatchId: w.job.WatchID, LiveId: w.job.LiveID, Generation: w.job.Generation,
		Revision: w.revision, State: w.state, Reason: w.reason}
	if w.revoke != nil {
		out.Revoke = w.revoke.observed()
		out.RevokeReason = w.revoke.reason
	}
	return out
}

func controlWatchState(st pb.WatchState) controlstore.WatchState {
	switch st {
	case pb.WatchState_WATCH_FAILED:
		return controlstore.WatchFailed
	case pb.WatchState_WATCH_CANCELLED:
		return controlstore.WatchCancelled
	case pb.WatchState_WATCH_EXPIRED:
		return controlstore.WatchExpired
	default:
		return controlstore.WatchCancelled
	}
}

func (s *state) notifyWatch(w *watch, access string) {
	m, ok := s.members[w.user]
	if !ok || m.joined != w.joined || m.peer.Notify == nil {
		return
	}
	var invalid <-chan struct{}
	if access != "" {
		invalid = s.delivery(w.user, watching)
	}
	m.peer.Notify(Update{Invalid: invalid, Watch: &pb.WatchChanged{JoinedRevision: w.joined, Status: w.status(), Access: access}})
}

type watchTxOutcome struct {
	resp controlstore.WatchMutationResp
	err  error
}

func (s *state) applyWatch(m member) {
	if s.stopPending != nil {
		return
	}
	live := s.live.current
	if m.value.Role != pb.Role_VIEWER || live.GetPhase() != pb.LivePhase_LIVE {
		return
	}
	stream := s.live.history[live.LiveId]
	if stream == nil || stream.reference == "" {
		return
	}
	liveID := live.LiveId
	liveRev := live.Revision
	ref := stream.reference
	user := m.peer.User
	joined := m.joined

	// The actor is the only producer. Replacing an existing grant reuses its slot.
	free := s.freeJobs()
	prior := s.activeWatchByUser[user]
	if prior != nil && prior.state == pb.WatchState_WATCH_RECOVERABLE && prior.job.LiveID == liveID {
		if free < 1 {
			prior.joined = joined
			s.endWatch(prior, pb.WatchState_WATCH_FAILED, "WATCH_BUSY", true, true)
			return
		}
		s.enqueueTx(txTask{
			priority: priorityNormal,
			prepare: func(st *state) (func(context.Context) any, bool) {
				if st.stopPending != nil || st.live.current.GetPhase() != pb.LivePhase_LIVE || st.live.current.LiveId != liveID ||
					st.activeWatchByUser[user] != prior || prior.state != pb.WatchState_WATCH_RECOVERABLE || st.members[user].joined != joined {
					return nil, false
				}
				now := st.now()
				req := controlstore.WatchRenewReq{
					RoomID:          st.profile.ID,
					WatchID:         prior.job.WatchID,
					LiveID:          liveID,
					UserID:          user,
					ExpectedVersion: st.controlVersion,
					Now:             now,
					OpDeadline:      now.Add(operationWait),
				}
				return func(ctx context.Context) any {
					resp, err := st.store.CommitWatchRenew(ctx, req)
					return watchTxOutcome{resp: resp, err: err}
				}, true
			},
			apply: func(st *state, raw any) {
				out := raw.(watchTxOutcome)
				if out.resp.ControlVersion > st.controlVersion {
					st.controlVersion = out.resp.ControlVersion
				}
				if out.err != nil || out.resp.ErrorCode != "" || out.resp.Operation == nil {
					return
				}
				prior.joined = joined
				prior.job.Action = RenewWatch
				prior.job.Generation = out.resp.Watch.Generation
				prior.job.OperationID = out.resp.Operation.OperationID
				prior.revision = out.resp.Watch.Revision
				prior.deadline = out.resp.Operation.Deadline
				if st.stopPending != nil || st.live.current.GetPhase() != pb.LivePhase_LIVE || st.live.current.LiveId != liveID || st.members[user].joined != joined {
					st.endWatch(prior, pb.WatchState_WATCH_CANCELLED, "", true, true)
					return
				}
				prior.state = pb.WatchState_WATCH_RENEWING
				st.notifyWatch(prior, "")
				st.dispatchMedia(prior.job)
			},
		})
		return
	}
	if prior != nil {
		return
	}
	if free < 2 {
		w := &watch{
			user: user, joined: joined,
			job: MediaJob{RoomID: s.profile.ID, LiveID: liveID, Revision: liveRev, WatchID: "W-busy", Generation: 1, Action: RequestWatch, Reference: ref},
			state: pb.WatchState_WATCH_FAILED, revision: 1, reason: "WATCH_BUSY",
		}
		s.notifyWatch(w, "")
		return
	}
	s.enqueueTx(txTask{
		priority: priorityNormal,
		prepare: func(st *state) (func(context.Context) any, bool) {
			if st.stopPending != nil || st.live.current.GetPhase() != pb.LivePhase_LIVE || st.live.current.LiveId != liveID ||
				st.activeWatchByUser[user] != nil || st.members[user].joined != joined {
				return nil, false
			}
			req := controlstore.WatchRequestReq{
				RoomID:          st.profile.ID,
				LiveID:          liveID,
				UserID:          user,
				ExpectedVersion: st.controlVersion,
				OpDeadline:      st.now().Add(operationWait),
			}
			return func(ctx context.Context) any {
				resp, err := st.store.CommitWatchRequest(ctx, req)
				return watchTxOutcome{resp: resp, err: err}
			}, true
		},
		apply: func(st *state, raw any) {
			out := raw.(watchTxOutcome)
			if out.resp.ControlVersion > st.controlVersion {
				st.controlVersion = out.resp.ControlVersion
			}
			if out.err != nil || out.resp.ErrorCode != "" || out.resp.Operation == nil {
				return
			}
			job := MediaJob{
				RoomID:      st.profile.ID,
				LiveID:      liveID,
				Revision:    liveRev,
				OperationID: out.resp.Operation.OperationID,
				WatchID:     out.resp.Watch.WatchID,
				Generation:  out.resp.Watch.Generation,
				Action:      RequestWatch,
				Reference:   ref,
			}
			w := &watch{
				user:     user,
				joined:   joined,
				job:      job,
				state:    pb.WatchState_WATCH_REQUESTING,
				revision: out.resp.Watch.Revision,
				deadline: out.resp.Operation.Deadline,
			}
			st.watchByID[job.WatchID] = w
			if st.stopPending != nil || st.live.current.GetPhase() != pb.LivePhase_LIVE || st.live.current.LiveId != liveID || st.members[user].joined != joined {
				st.endWatch(w, pb.WatchState_WATCH_CANCELLED, "", false, true)
				return
			}
			st.activeWatchByUser[user] = w
			st.notifyWatch(w, "")
			st.dispatchMedia(job)
		},
	})
}

func (s *state) consumeWatch(e MediaEvent) {
	w := s.watchByID[e.Job.WatchID]
	if w != nil && e.Job.Action == RevokeWatch {
		if w.revoke == nil || w.revoke.job != e.Job || w.revoke.status != pb.OperationState_PROCESSING {
			return
		}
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
				if w.revoke == nil || w.revoke.job != e.Job || w.revoke.status != pb.OperationState_PROCESSING {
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
				w.revoke.receiveRevoke(e)
			},
		})
		return
	}
	if w == nil || s.activeWatchByUser[w.user] != w || w.job != e.Job || e.Reference != w.job.Reference ||
		s.stopPending != nil || s.live.current.GetPhase() != pb.LivePhase_LIVE || s.live.current.LiveId != w.job.LiveID ||
		s.members[w.user].joined != w.joined || (w.state != pb.WatchState_WATCH_REQUESTING && w.state != pb.WatchState_WATCH_RENEWING) {
		return
	}
	if e.Result == WatchDenied {
		s.endWatch(w, pb.WatchState_WATCH_FAILED, "WATCH_DENIED", w.job.Action == RenewWatch, true)
		return
	}
	if e.Result == Granted && e.Access != "" {
		access := e.Access
		s.enqueueTx(txTask{
			priority: priorityNormal,
			prepare: func(st *state) (func(context.Context) any, bool) {
				if st.stopPending != nil || st.activeWatchByUser[w.user] != w || st.live.current.GetPhase() != pb.LivePhase_LIVE ||
					st.live.current.LiveId != w.job.LiveID || st.members[w.user].joined != w.joined ||
					(w.state != pb.WatchState_WATCH_REQUESTING && w.state != pb.WatchState_WATCH_RENEWING) {
					return nil, false
				}
				ver := st.controlVersion
				return func(ctx context.Context) any {
					resp, err := st.store.CommitWatchGranted(ctx, st.profile.ID, ver, w.job.WatchID, w.job.LiveID, w.job.Generation)
					return watchTxOutcome{resp: resp, err: err}
				}, true
			},
			apply: func(st *state, raw any) {
				out := raw.(watchTxOutcome)
				if out.resp.ControlVersion > st.controlVersion {
					st.controlVersion = out.resp.ControlVersion
				}
				if out.err != nil || out.resp.ErrorCode != "" {
					return
				}
				// AC-52: Re-verify viewer membership, active live, and stopPending before delivering private access.
				if st.stopPending != nil || st.activeWatchByUser[w.user] != w || st.live.current.GetPhase() != pb.LivePhase_LIVE ||
					st.live.current.LiveId != w.job.LiveID || st.members[w.user].joined != w.joined ||
					(w.state != pb.WatchState_WATCH_REQUESTING && w.state != pb.WatchState_WATCH_RENEWING) {
					if st.activeWatchByUser[w.user] == w {
						st.endWatch(w, pb.WatchState_WATCH_CANCELLED, "", true, true)
					}
					return
				}
				w.deadline = time.Time{}
				w.state = pb.WatchState_WATCH_GRANTED
				w.revision = out.resp.Watch.Revision
				st.publishAudience(nil)
				st.notifyWatch(w, access)
			},
		})
	}
}

func (s *state) endWatch(w *watch, ws pb.WatchState, reason string, revoke bool, persist bool) {
	if w == nil {
		return
	}
	s.endMic(s.micByUser[w.user], "WATCH_REQUIRED", "", persist)
	delete(s.activeWatchByUser, w.user)
	w.state, w.reason, w.deadline = ws, reason, time.Time{}
	w.revision++
	if reason != "" {
		s.notifyWatch(w, "")
	}
	if !persist {
		return
	}
	s.enqueueTx(txTask{
		priority: priorityCleanup,
		prepare: func(st *state) (func(context.Context) any, bool) {
			req := controlstore.WatchEndReq{
				RoomID:          st.profile.ID,
				WatchID:         w.job.WatchID,
				ExpectedVersion: st.controlVersion,
				State:           controlWatchState(ws),
				Reason:          reason,
				Revoke:          revoke,
				OpDeadline:      st.now().Add(operationWait),
			}
			return func(ctx context.Context) any {
				resp, err := st.store.CommitWatchEnd(ctx, req)
				return watchTxOutcome{resp: resp, err: err}
			}, true
		},
		apply: func(st *state, raw any) {
			out := raw.(watchTxOutcome)
			if out.resp.ControlVersion > st.controlVersion {
				st.controlVersion = out.resp.ControlVersion
			}
			if out.err != nil || out.resp.ErrorCode != "" {
				return
			}
			if out.resp.Watch.Revision > w.revision {
				w.revision = out.resp.Watch.Revision
			}
			if revoke && out.resp.Operation != nil && w.revoke == nil {
				j := w.job
				j.Action, j.OperationID = RevokeWatch, out.resp.Operation.OperationID
				w.revoke = &operation{job: j, deadline: out.resp.Operation.Deadline, status: pb.OperationState_PROCESSING}
				st.dispatchMedia(j)
			}
		},
	})
}

func (s *state) leaveWatch(user string, exit Departure) {
	w := s.activeWatchByUser[user]
	if w == nil {
		return
	}
	if w.state == pb.WatchState_WATCH_GRANTED {
		if !exit.LostAt.IsZero() {
			deadline := exit.LostAt.Add(10 * time.Second)
			w.deadline = deadline
			w.state = pb.WatchState_WATCH_RECOVERABLE
			w.revision++
			s.enqueueTx(txTask{
				priority: priorityCleanup,
				prepare: func(st *state) (func(context.Context) any, bool) {
					ver := st.controlVersion
					return func(ctx context.Context) any {
						resp, err := st.store.CommitWatchRecoverable(ctx, st.profile.ID, ver, w.job.WatchID, deadline)
						return watchTxOutcome{resp: resp, err: err}
					}, true
				},
				apply: func(st *state, raw any) {
					out := raw.(watchTxOutcome)
					if out.resp.ControlVersion > st.controlVersion {
						st.controlVersion = out.resp.ControlVersion
					}
					if out.err == nil && out.resp.ErrorCode == "" && out.resp.Watch.Revision > w.revision {
						w.revision = out.resp.Watch.Revision
					}
				},
			})
			return
		}
		s.endWatch(w, pb.WatchState_WATCH_EXPIRED, "", true, true)
		return
	}
	s.endWatch(w, pb.WatchState_WATCH_CANCELLED, "", true, true)
}
