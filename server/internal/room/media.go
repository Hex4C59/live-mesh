package room

import (
	"context"

	pb "github.com/Hex4C59/live-mesh/generated/go/client/v1"
)

// Media runs outside the actor. Job and event identifiers are internal;
// no WebSocket request can supply a provider event.
type Media interface {
	SupportsRTC() bool
	Run(context.Context, <-chan MediaJob, chan<- MediaEvent)
}

// SeededMedia is optionally implemented by local/test media adapters so
// recovered active broadcasts keep their persisted media_ref without
// issuing a duplicate Publish call on restart (AC-64, AC-65).
type SeededMedia interface {
	WithSeededLive(liveID, mediaRef string) Media
}

type MediaAction uint8

const (
	Publish MediaAction = iota + 1
	RequestWatch
	RenewWatch
	RevokeWatch
	RevokeLive
	RequestMic
	RevokeMic
)

type MediaJob struct {
	ApplicationID                  string
	RoomID                         uint64
	LiveID, OperationID, PublishID string
	Revision                       uint64
	Action                         MediaAction
	WatchID, Reference             string
	Generation                     uint64
}

type MediaResult uint8

const (
	Granted MediaResult = iota + 1
	Ready
	PublishDenied
	WatchDenied
	MicDenied
	Revoked
	RevokeDenied
)

type MediaEvent struct {
	Job               MediaJob
	Result            MediaResult
	Reference, Access string
	SubscribeAccess   string // RequestMic only: independent host grant; never sent to the guest.
}

func opActive(st pb.OperationState) bool {
	return st == pb.OperationState_PROCESSING || st == pb.OperationState_PENDING
}

func (o *operation) receiveRevoke(e MediaEvent) {
	if o == nil || o.job != e.Job || !opActive(o.status) {
		return
	}
	switch e.Result {
	case Revoked:
		o.status = pb.OperationState_SUCCEEDED
	case RevokeDenied:
		o.status, o.reason = pb.OperationState_FAILED, "REVOKE_DENIED"
	}
}

type publishGrantedOutcome struct {
	version int64
	updated bool
	err     error
}

type publishPhaseOutcome struct {
	version int64
	rev     uint64
	updated bool
	err     error
}

type revokeOutcome struct {
	updated bool
	err     error
}

// Only the actor consumes provider events. A late revoke belongs to its own
// operation even when another broadcast is already on the air.
func (s *state) consume(e MediaEvent) {
	if e.Job.ApplicationID != "" {
		if e.Job.Action == RevokeMic && s.micByID[e.Job.ApplicationID] == nil {
			s.consumeRecoveredRevoke(e)
			return
		}
		s.consumeMic(e)
		return
	}
	if e.Job.WatchID != "" {
		if e.Job.Action == RevokeWatch && s.watchByID[e.Job.WatchID] == nil {
			s.consumeRecoveredRevoke(e)
			return
		}
		s.consumeWatch(e)
		return
	}
	b := &s.live
	op := b.operations[e.Job.OperationID]
	if op == nil || op.job != e.Job || !opActive(op.status) {
		return
	}
	if e.Job.Action == RevokeLive {
		s.consumeRecoveredRevoke(e)
		return
	}
	if s.stopPending != nil || b.current.GetLiveId() != e.Job.LiveID || b.current.GetPhase() != pb.LivePhase_PREPARING {
		return
	}
	current := b.history[e.Job.LiveID]
	if current == nil {
		return
	}
	switch e.Result {
	case Granted:
		if current.reference != "" || e.Reference == "" || e.Access == "" {
			return
		}
		s.enqueueTx(txTask{
			priority: priorityNormal,
			prepare: func(st *state) (func(context.Context) any, bool) {
				if st.stopPending != nil || st.live.current.GetLiveId() != e.Job.LiveID || st.live.current.GetPhase() != pb.LivePhase_PREPARING || current.reference != "" {
					return nil, false
				}
				ver := st.controlVersion
				return func(ctx context.Context) any {
					newVer, updated, err := st.store.RecordPublishGranted(ctx, st.profile.ID, ver, e.Job.LiveID, e.Job.OperationID, e.Reference)
					return publishGrantedOutcome{version: newVer, updated: updated, err: err}
				}, true
			},
			apply: func(st *state, raw any) {
				out := raw.(publishGrantedOutcome)
				if out.err != nil {
					return
				}
				if out.version > st.controlVersion {
					st.controlVersion = out.version
				}
				if !out.updated {
					return
				}
				if st.stopPending != nil || st.live.current.GetLiveId() != e.Job.LiveID || st.live.current.GetPhase() != pb.LivePhase_PREPARING {
					return
				}
				current.reference = e.Reference
				m, ok := st.members[st.profile.Owner]
				if ok && m.joined == current.applicant && m.peer.Notify != nil {
					m.peer.Notify(Update{Invalid: st.delivery(st.profile.Owner, publishing), Access: &pb.PublishAccess{LiveId: e.Job.LiveID, OperationId: e.Job.OperationID, Access: e.Access}})
				}
			},
		})
	case Ready:
		if current.reference != "" && current.reference != e.Reference {
			return
		}
		s.enqueueTx(txTask{
			priority: priorityNormal,
			prepare: func(st *state) (func(context.Context) any, bool) {
				if st.stopPending != nil || st.live.current.GetLiveId() != e.Job.LiveID || st.live.current.GetPhase() != pb.LivePhase_PREPARING || current.reference == "" || current.reference != e.Reference {
					return nil, false
				}
				ver := st.controlVersion
				return func(ctx context.Context) any {
					newVer, rev, updated, err := st.store.RecordPublishReady(ctx, st.profile.ID, ver, e.Job.LiveID, e.Job.OperationID, e.Reference)
					return publishPhaseOutcome{version: newVer, rev: rev, updated: updated, err: err}
				}, true
			},
			apply: func(st *state, raw any) {
				out := raw.(publishPhaseOutcome)
				if out.err != nil {
					return
				}
				if out.version > st.controlVersion {
					st.controlVersion = out.version
				}
				if !out.updated {
					return
				}
				if st.stopPending != nil || st.live.current.GetLiveId() != e.Job.LiveID || st.live.current.GetPhase() != pb.LivePhase_PREPARING {
					return
				}
				op.status = pb.OperationState_SUCCEEDED
				ready := make(chan struct{})
				st.live.setSnapshot(e.Job.LiveID, pb.LivePhase_LIVE, out.rev)
				st.seatRevision = 1
				st.publishAudience(ready)
				st.announce()
				close(ready)
				for _, m := range st.members {
					st.applyWatch(m)
				}
			},
		})
	case PublishDenied:
		if current.reference != "" {
			return
		}
		s.enqueueTx(txTask{
			priority: priorityCleanup,
			prepare: func(st *state) (func(context.Context) any, bool) {
				if st.live.current.GetLiveId() != e.Job.LiveID || st.live.current.GetPhase() != pb.LivePhase_PREPARING {
					return nil, false
				}
				ver := st.controlVersion
				now := st.now()
				return func(ctx context.Context) any {
					newVer, rev, updated, err := st.store.RecordPublishDenied(ctx, st.profile.ID, ver, e.Job.LiveID, e.Job.OperationID, now)
					return publishPhaseOutcome{version: newVer, rev: rev, updated: updated, err: err}
				}, true
			},
			apply: func(st *state, raw any) {
				out := raw.(publishPhaseOutcome)
				if out.err != nil {
					return
				}
				if out.version > st.controlVersion {
					st.controlVersion = out.version
				}
				if !out.updated {
					return
				}
				if st.live.current.GetLiveId() != e.Job.LiveID || st.live.current.GetPhase() != pb.LivePhase_PREPARING {
					return
				}
				op.status, op.reason = pb.OperationState_FAILED, "PUBLISH_DENIED"
				st.live.setSnapshot(e.Job.LiveID, pb.LivePhase_ENDED, out.rev)
				st.announce()
			},
		})
	}
}

// The actor is the only producer. Reserve one stop and one cleanup per
// outstanding watch or guest authorization before admitting any new job.
func (s *state) freeJobs() int {
	free := cap(s.live.jobs) - len(s.live.jobs) - 1 - len(s.activeWatchByUser)
	if s.seat != nil {
		free--
	}
	return free
}
