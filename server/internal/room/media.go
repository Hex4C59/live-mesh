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
}

func (o *operation) receiveRevoke(e MediaEvent) {
	if o == nil || o.job != e.Job || o.status != pb.OperationState_PROCESSING {
		return
	}
	switch e.Result {
	case Revoked:
		o.status = pb.OperationState_SUCCEEDED
	case RevokeDenied:
		o.status, o.reason = pb.OperationState_FAILED, "REVOKE_DENIED"
	}
}

// Only the actor consumes provider events. A late revoke belongs to its own
// operation even when another broadcast is already on the air.
func (s *state) consume(e MediaEvent) {
	if e.Job.ApplicationID != "" {
		s.consumeMic(e)
		return
	}
	if e.Job.WatchID != "" {
		s.consumeWatch(e)
		return
	}
	b := &s.live
	op := b.operations[e.Job.OperationID]
	if op == nil || op.job != e.Job || op.status != pb.OperationState_PROCESSING {
		return
	}
	if e.Job.Action == RevokeLive {
		op.receiveRevoke(e)
		return
	}
	if b.current.LiveId != e.Job.LiveID || b.current.Phase != pb.LivePhase_PREPARING {
		return
	}
	current := b.history[e.Job.LiveID]
	switch e.Result {
	case Granted:
		if current.reference != "" || e.Reference == "" || e.Access == "" {
			return
		}
		current.reference = e.Reference
		m, ok := s.members[s.profile.Owner]
		if ok && m.joined == current.applicant && m.peer.Notify != nil {
			m.peer.Notify(Update{Invalid: s.delivery(s.profile.Owner, publishing), Access: &pb.PublishAccess{LiveId: e.Job.LiveID, OperationId: e.Job.OperationID, Access: e.Access}})
		}
	case Ready:
		if current.reference == "" || current.reference != e.Reference {
			return
		}
		op.status = pb.OperationState_SUCCEEDED
		b.transition(e.Job.LiveID, pb.LivePhase_LIVE)
	case PublishDenied:
		if current.reference != "" {
			return
		}
		op.status, op.reason = pb.OperationState_FAILED, "PUBLISH_DENIED"
		b.transition(e.Job.LiveID, pb.LivePhase_ENDED)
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
