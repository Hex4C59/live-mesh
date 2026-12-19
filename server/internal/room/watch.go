package room

import (
	"strconv"
	"time"

	pb "github.com/Hex4C59/live-mesh/generated/go/client/v1"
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

func (s *state) notifyWatch(w *watch, access string) {
	m, ok := s.members[w.user]
	if !ok || m.joined != w.joined || m.peer.Notify == nil {
		return
	}
	var invalid <-chan struct{}
	if access != "" {
		invalid = s.delivery(w.user)
	}
	m.peer.Notify(Update{Invalid: invalid, Watch: &pb.WatchChanged{JoinedRevision: w.joined, Status: w.status(), Access: access}})
}

func (s *state) applyWatch(m member) {
	live := s.live.current
	if m.value.Role != pb.Role_VIEWER || live.GetPhase() != pb.LivePhase_LIVE {
		return
	}
	stream := s.live.history[live.LiveId]
	if stream.reference == "" {
		return
	}
	// One stop per live and one cleanup per outstanding watch must always fit.
	// The actor is the only producer. Replacing an existing grant reuses its slot.
	free := cap(s.live.jobs) - len(s.live.jobs) - 1 - len(s.activeWatchByUser)
	prior := s.activeWatchByUser[m.peer.User]
	if prior != nil && prior.state == pb.WatchState_WATCH_RECOVERABLE && prior.job.LiveID == live.LiveId {
		if free < 1 {
			prior.joined = m.joined
			s.endWatch(prior, pb.WatchState_WATCH_FAILED, "WATCH_BUSY", true)
			return
		}
		prior.state = pb.WatchState_WATCH_RENEWING
		prior.joined = m.joined
		prior.job.Action = RenewWatch
		prior.job.Generation++
		prior.revision++
		prior.deadline = time.Now().Add(operationWait)
		s.notifyWatch(prior, "")
		s.live.jobs <- prior.job
		return
	}
	id := "W" + strconv.Itoa(len(s.watchByID)+1)
	job := MediaJob{RoomID: ID, LiveID: live.LiveId, Revision: live.Revision,
		OperationID: id, WatchID: id, Generation: 1, Action: RequestWatch, Reference: stream.reference}
	w := &watch{user: m.peer.User, joined: m.joined, job: job, state: pb.WatchState_WATCH_REQUESTING, revision: 1}
	s.watchByID[id] = w
	if free < 2 {
		w.state = pb.WatchState_WATCH_FAILED
		w.reason = "WATCH_BUSY"
		s.notifyWatch(w, "")
		return
	}
	s.activeWatchByUser[m.peer.User] = w
	w.deadline = time.Now().Add(operationWait)
	s.notifyWatch(w, "")
	s.live.jobs <- job
}

func (s *state) consumeWatch(e MediaEvent) {
	w := s.watchByID[e.Job.WatchID]
	if w != nil && e.Job.Action == RevokeWatch {
		w.revoke.receiveRevoke(e)
		return
	}
	if w == nil || s.activeWatchByUser[w.user] != w || w.job != e.Job || e.Reference != w.job.Reference ||
		s.live.current.GetPhase() != pb.LivePhase_LIVE || s.live.current.LiveId != w.job.LiveID ||
		s.members[w.user].joined != w.joined || (w.state != pb.WatchState_WATCH_REQUESTING && w.state != pb.WatchState_WATCH_RENEWING) {
		return
	}
	if e.Result == WatchDenied {
		s.endWatch(w, pb.WatchState_WATCH_FAILED, "WATCH_DENIED", w.job.Action == RenewWatch)
		return
	}
	if e.Result == Granted && e.Access != "" {
		w.deadline = time.Time{}
		w.state = pb.WatchState_WATCH_GRANTED
		w.revision++
		s.notifyWatch(w, e.Access)
	}
}

func (s *state) endWatch(w *watch, state pb.WatchState, reason string, revoke bool) {
	delete(s.activeWatchByUser, w.user)
	w.state, w.reason, w.deadline = state, reason, time.Time{}
	w.revision++
	if revoke {
		j := w.job
		j.Action, j.OperationID = RevokeWatch, "R"+w.job.WatchID[1:]
		w.revoke = &operation{job: j, deadline: time.Now().Add(operationWait), status: pb.OperationState_PROCESSING}
		s.live.jobs <- j
	}
	if reason != "" {
		s.notifyWatch(w, "")
	}
}

// Recheck deadlines before consuming an event even if the timer and input
// were ready together. The timer also wakes an otherwise idle room.
func (s *state) expire(now time.Time) {
	for _, w := range s.activeWatchByUser {
		if !w.deadline.IsZero() && !now.Before(w.deadline) {
			if w.state == pb.WatchState_WATCH_RECOVERABLE {
				s.endWatch(w, pb.WatchState_WATCH_EXPIRED, "", true)
			} else {
				s.endWatch(w, pb.WatchState_WATCH_FAILED, "WATCH_TIMEOUT", true)
			}
		}
	}
}

func (s *state) wake(timer *time.Timer) <-chan time.Time {
	var next time.Time
	for _, w := range s.activeWatchByUser {
		if !w.deadline.IsZero() && (next.IsZero() || w.deadline.Before(next)) {
			next = w.deadline
		}
	}
	if next.IsZero() {
		timer.Stop()
		return nil
	}
	timer.Reset(time.Until(next))
	return timer.C
}

func (s *state) leaveWatch(user string, exit Departure) {
	w := s.activeWatchByUser[user]
	if w == nil {
		return
	}
	if w.state == pb.WatchState_WATCH_GRANTED {
		if !exit.LostAt.IsZero() {
			w.deadline = exit.LostAt.Add(10 * time.Second)
			w.state = pb.WatchState_WATCH_RECOVERABLE
			w.revision++
			return
		}
		s.endWatch(w, pb.WatchState_WATCH_EXPIRED, "", true)
		return
	}
	s.endWatch(w, pb.WatchState_WATCH_CANCELLED, "", true)
}
