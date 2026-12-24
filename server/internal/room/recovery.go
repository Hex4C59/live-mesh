package room

import (
	"context"
	"time"

	pb "github.com/Hex4C59/live-mesh/generated/go/client/v1"
	"github.com/Hex4C59/live-mesh/server/internal/controlstore"
)

func protoLivePhase(p controlstore.LivePhase) pb.LivePhase {
	switch p {
	case controlstore.PhasePreparing:
		return pb.LivePhase_PREPARING
	case controlstore.PhaseLive:
		return pb.LivePhase_LIVE
	case controlstore.PhaseEnded:
		return pb.LivePhase_ENDED
	default:
		return pb.LivePhase_LIVE_PHASE_UNSPECIFIED
	}
}

func (s *state) hydrateRecovery(rec *controlstore.RecoverySnapshot) {
	if rec == nil {
		return
	}
	b := &s.live
	if rec.Room.LiveRevision > b.lastRevision {
		b.lastRevision = rec.Room.LiveRevision
	}

	var refLive *controlstore.LiveRecord
	if rec.ActiveLive != nil {
		refLive = rec.ActiveLive
	} else if rec.LatestLive != nil {
		refLive = rec.LatestLive
	}

	if refLive != nil {
		phase := protoLivePhase(refLive.Phase)
		b.setSnapshot(refLive.LiveID, phase, refLive.Revision)
		stopID := refLive.StopOpID
		if stopID == "" && len(refLive.LiveID) > 1 {
			stopID = "S" + refLive.LiveID[1:]
		}
		entry := &broadcast{
			stopID:    stopID,
			applicant: 0, // Never re-deliver pre-crash private publish access (AC-64, AC-74).
			reference: refLive.MediaRef,
		}
		b.history[refLive.LiveID] = entry
		if refLive.Phase == controlstore.PhaseLive {
			if refLive.SeatRevision > 0 {
				s.seatRevision = refLive.SeatRevision
			} else {
				s.seatRevision = 1
			}
		}
	}

	liveRevFor := func(liveID string) uint64 {
		if rec.ActiveLive != nil && rec.ActiveLive.LiveID == liveID {
			return rec.ActiveLive.Revision
		}
		if rec.LatestLive != nil && rec.LatestLive.LiveID == liveID {
			return rec.LatestLive.Revision
		}
		return rec.Room.LiveRevision
	}
	liveRefFor := func(liveID string) string {
		if rec.ActiveLive != nil && rec.ActiveLive.LiveID == liveID {
			return rec.ActiveLive.MediaRef
		}
		if rec.LatestLive != nil && rec.LatestLive.LiveID == liveID {
			return rec.LatestLive.MediaRef
		}
		return ""
	}
	startOpFor := func(liveID string) string {
		if rec.ActiveLive != nil && rec.ActiveLive.LiveID == liveID && rec.ActiveLive.StartOpID != "" {
			return rec.ActiveLive.StartOpID
		}
		if rec.LatestLive != nil && rec.LatestLive.LiveID == liveID && rec.LatestLive.StartOpID != "" {
			return rec.LatestLive.StartOpID
		}
		if len(liveID) > 1 {
			return "P" + liveID[1:]
		}
		return ""
	}

	for _, opRec := range rec.UnsettledOps {
		job := MediaJob{
			RoomID:      s.profile.ID,
			LiveID:      opRec.LiveID,
			OperationID: opRec.OperationID,
			Revision:    liveRevFor(opRec.LiveID),
		}
		switch opRec.Kind {
		case controlstore.OpPublish:
			job.Action = Publish
			job.PublishID = opRec.OperationID
		case controlstore.OpRevokeLive:
			job.Action = RevokeLive
			job.PublishID = startOpFor(opRec.LiveID)
		case controlstore.OpRevokeWatch:
			job.Action = RevokeWatch
			job.WatchID = opRec.TargetID
			job.Generation = opRec.Generation
			job.Reference = liveRefFor(opRec.LiveID)
		case controlstore.OpRevokeMic:
			job.Action = RevokeMic
			job.ApplicationID = opRec.TargetID
			job.Generation = opRec.Generation
			job.Reference = liveRefFor(opRec.LiveID)
		default:
			continue
		}
		op := &operation{
			job:      job,
			deadline: opRec.Deadline,
			status:   protoOpState(opRec.Status, time.Time{}, s.now()),
			reason:   opRec.Reason,
		}
		b.operations[opRec.OperationID] = op
		if entry := b.history[opRec.LiveID]; entry != nil {
			if opRec.Kind == controlstore.OpPublish {
				entry.start = op
			} else if opRec.Kind == controlstore.OpRevokeLive {
				entry.stop = op
			}
		}
	}

	// Register recovered LIVE broadcast with interaction hub & ranking (fresh binding, like_total=0).
	if rec.ActiveLive != nil && rec.ActiveLive.Phase == controlstore.PhaseLive {
		s.publishAudience(nil)
	}

	// Dispatch only INTENT revokes (never re-dispatch Publish or already-dispatched revokes).
	for _, opRec := range rec.PendingRevokes {
		if op := b.operations[opRec.OperationID]; op != nil {
			s.dispatchMedia(op.job)
		}
	}
}

func (s *state) consumeRecoveredRevoke(e MediaEvent) {
	op := s.live.operations[e.Job.OperationID]
	if op == nil || op.job != e.Job || !opActive(op.status) {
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
			if !opActive(op.status) {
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
			op.receiveRevoke(e)
		},
	})
}
