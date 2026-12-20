package room

import (
	"strconv"
	"time"

	"github.com/Hex4C59/live-mesh/server/internal/interaction"

	pb "github.com/Hex4C59/live-mesh/generated/go/client/v1"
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
	roomID     uint64
	current    *pb.LiveSnapshot
	history    map[string]*broadcast
	operations map[string]*operation
	jobs       chan<- MediaJob
}

func newBroadcasts(roomID uint64, jobs chan<- MediaJob) broadcasts {
	return broadcasts{roomID: roomID, history: make(map[string]*broadcast), operations: make(map[string]*operation), jobs: jobs}
}

func (b *broadcasts) transition(id string, phase pb.LivePhase) {
	b.current = &pb.LiveSnapshot{LiveId: id, Phase: phase, Revision: b.current.GetRevision() + 1}
}

func (b *broadcasts) issue(job MediaJob) *operation {
	job.RoomID = b.roomID
	job.LiveID = b.current.LiveId
	job.Revision = b.current.Revision
	op := &operation{job: job, deadline: time.Now().Add(operationWait), status: pb.OperationState_PROCESSING}
	b.operations[job.OperationID] = op
	// The actor is the only producer. Admission reserves one slot for Stop.
	b.jobs <- job
	return op
}

func (b *broadcasts) start(applicant uint64) *operation {
	if b.current != nil && b.current.Phase != pb.LivePhase_ENDED {
		return b.history[b.current.LiveId].start
	}
	if cap(b.jobs)-len(b.jobs) < 2 {
		return nil
	}
	seq := strconv.Itoa(len(b.history) + 1)
	id := "L" + seq
	b.transition(id, pb.LivePhase_PREPARING)
	current := &broadcast{applicant: applicant, stopID: "S" + seq}
	b.history[id] = current
	publishID := "P" + seq
	current.start = b.issue(MediaJob{Action: Publish, OperationID: publishID, PublishID: publishID})
	return current.start
}

func (b *broadcasts) stop(id string) (*operation, string) {
	target := b.history[id]
	if target == nil {
		return nil, "LIVE_NOT_FOUND"
	}
	if target.stop != nil {
		return target.stop, ""
	}
	if b.current.LiveId != id || b.current.Phase == pb.LivePhase_ENDED {
		return nil, "LIVE_ENDED"
	}
	if b.current.Phase == pb.LivePhase_PREPARING {
		target.start.status = pb.OperationState_CANCELLED
	}
	b.transition(id, pb.LivePhase_ENDED)
	target.reference = ""
	target.stop = b.issue(MediaJob{
		OperationID: target.stopID, PublishID: target.start.job.OperationID, Action: RevokeLive,
	})
	return target.stop, ""
}

func (s *state) control(c command) Result {
	p := c.peer
	if old, ok := p.requests[c.RequestID]; ok {
		return old.replay(c)
	}
	var op *operation
	var summary *interaction.Summary
	switch c.Action {
	case Start:
		op = s.live.start(s.members[p.User].joined)
		if op == nil {
			return Result{Code: "ROOM_BUSY"}
		}
	case Stop:
		var code string
		op, code = s.live.stop(c.Target)
		if code != "" {
			return Result{Code: code}
		}
		summary = s.publishAudience(nil).Ended
		for _, q := range s.micByUser {
			if q.live == c.Target {
				if q == s.seat {
					q.revoke = op
				}
				s.endMic(q, "LIVE_ENDED", "")
			}
		}
		for _, w := range s.activeWatchByUser {
			if w.job.LiveID == c.Target {
				s.invalidate(w.user, watching)
				s.endWatch(w, pb.WatchState_WATCH_EXPIRED, "", false)
				w.revoke = op
			}
		}
	case Query:
		op = s.live.operations[c.Target]
		if op == nil {
			return Result{Code: "OPERATION_NOT_FOUND"}
		}
	default:
		return Result{Code: "UNEXPECTED_PAYLOAD"}
	}
	p.remember(c, receipt{op: op})
	r := op.response()
	r.LikeSummary = summary
	return r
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
