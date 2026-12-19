package room

import (
	"strconv"
	"time"

	pb "github.com/Hex4C59/live-mesh/generated/go/client/v1"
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
	if user == s.profile.Owner {
		return "VIEWER_REQUIRED"
	}
	if s.live.current.GetPhase() != pb.LivePhase_LIVE || s.live.current.LiveId != live {
		return "LIVE_NOT_ACTIVE"
	}
	w := s.activeWatchByUser[user]
	if w == nil || w.job.LiveID != live || w.joined != s.members[user].joined || w.state != pb.WatchState_WATCH_GRANTED {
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

func (s *state) micCommand(c command) Result {
	user := c.peer.User
	if c.Action == ApplyMic {
		return s.applyMic(user, c.LiveID)
	}
	q := s.micByID[c.Target]
	if q == nil || q.live != c.LiveID || (user != s.profile.Owner && user != q.user) {
		return Result{Code: "MIC_NOT_FOUND"}
	}
	if c.Action != LeaveMic && user != s.profile.Owner {
		return Result{Code: "HOST_REQUIRED"}
	}
	if q.phase == pb.MicState_MIC_ENDED || (c.Action != LeaveMic && q.phase != pb.MicState_MIC_WAITING) {
		return Result{Code: "MIC_CLOSED"}
	}
	switch c.Action {
	case LeaveMic:
		reason := "LEFT"
		if q.phase == pb.MicState_MIC_WAITING {
			if user == s.profile.Owner {
				return Result{Code: "VIEWER_REQUIRED"}
			}
			reason = "WITHDRAWN"
		} else if user == s.profile.Owner {
			reason = "REMOVED"
		}
		s.endMic(q, reason, user)
	case ApproveMic:
		s.reserveMic(q)
	case RejectMic:
		s.endMic(q, "REJECTED", user)
	default:
		return Result{Code: "UNEXPECTED_PAYLOAD"}
	}
	return q.result()
}
func (s *state) applyMic(user, live string) Result {
	if code := s.micEligibility(user, live); code != "" {
		return Result{Code: code}
	}
	if s.seat != nil {
		return Result{Code: "MIC_FULL"}
	}
	if s.micByUser[user] != nil {
		return Result{Code: "MIC_EXISTS"}
	}
	w := s.activeWatchByUser[user]
	q := &micApplication{
		id: "Q" + strconv.Itoa(len(s.micByID)+1), user: user, live: live,
		watch: w.job.WatchID, joined: w.joined, generation: w.job.Generation,
		revision: 1, phase: pb.MicState_MIC_WAITING, deadline: time.Now().Add(30 * time.Second),
	}
	s.micByID[q.id], s.micByUser[user] = q, q
	if h := s.members[s.profile.Owner]; h.peer.Notify != nil {
		h.peer.Notify(Update{Requested: &pb.MicRequested{JoinedRevision: h.joined, Status: q.status()}})
	}
	return q.result()
}

func (s *state) recheckMic(q *micApplication) string {
	if code := s.micEligibility(q.user, q.live); code != "" {
		return code
	}
	w := s.activeWatchByUser[q.user]
	if w.joined != q.joined || w.job.WatchID != q.watch || w.job.Generation != q.generation {
		return "WATCH_REQUIRED"
	}
	return ""
}

// Admission and reservation share one actor turn, before the job becomes visible.
func (s *state) reserveMic(q *micApplication) {
	code := s.recheckMic(q)
	if code == "" {
		switch {
		case s.seat != nil:
			code = "MIC_FULL"
		case s.freeJobs() < 2:
			code = "MIC_BUSY"
		}
	}
	if code != "" {
		s.endMic(q, code, s.profile.Owner)
		return
	}
	s.seat = q
	q.phase = pb.MicState_MIC_RESERVED
	q.revision++
	q.deadline = time.Now().Add(operationWait)
	watch := s.activeWatchByUser[q.user].job
	q.job = MediaJob{
		RoomID: s.profile.ID, LiveID: q.live, OperationID: q.id, ApplicationID: q.id,
		Action: RequestMic, Reference: watch.Reference, Revision: watch.Revision,
	}
	s.live.jobs <- q.job
	s.notifyMic(q, q.user, "")
}

func (s *state) notifyMic(q *micApplication, recipient, access string) {
	m, ok := s.members[recipient]
	if !ok || m.peer.Notify == nil || recipient != s.profile.Owner && m.joined != q.joined {
		return
	}
	u := Update{Updated: &pb.MicUpdated{JoinedRevision: m.joined, Status: q.status(), Access: access}}
	if access != "" {
		u.Invalid = s.delivery(recipient, speaking)
	}
	m.peer.Notify(u)
}

func (s *state) revokeMic(q *micApplication) {
	j := q.job
	j.Action, j.OperationID = RevokeMic, "R"+q.id
	q.revoke = &operation{job: j, deadline: time.Now().Add(operationWait), status: pb.OperationState_PROCESSING}
	s.live.jobs <- j
}

func (s *state) endMic(q *micApplication, reason, caller string) {
	if q == nil || s.micByUser[q.user] != q {
		return
	}
	delete(s.micByUser, q.user)
	if s.seat == q {
		s.seat = nil
		s.invalidate(q.user, speaking)
		if q.phase == pb.MicState_MIC_ACTIVE && s.live.current.GetPhase() == pb.LivePhase_LIVE {
			s.announceSeat()
		}
		if q.revoke == nil && reason != "MIC_DENIED" {
			s.revokeMic(q)
		}
	}
	q.phase, q.reason, q.deadline = pb.MicState_MIC_ENDED, reason, time.Time{}
	q.revision++
	for _, recipient := range []string{s.profile.Owner, q.user} {
		if recipient != caller {
			s.notifyMic(q, recipient, "")
		}
	}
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
	seat := s.seatView()
	for _, m := range s.members {
		if m.peer.Notify != nil {
			m.peer.Notify(Update{Seat: seat})
		}
	}
}

func (s *state) consumeMic(e MediaEvent) {
	q := s.micByID[e.Job.ApplicationID]
	if q != nil && e.Job.Action == RevokeMic {
		q.revoke.receiveRevoke(e)
		return
	}
	if q == nil || q != s.seat || q.job != e.Job || q.phase != pb.MicState_MIC_RESERVED || e.Reference != q.job.Reference {
		return
	}
	if e.Result == MicDenied {
		s.endMic(q, "MIC_DENIED", "")
		return
	}
	if e.Result != Granted || e.Access == "" {
		return
	}
	if s.recheckMic(q) != "" {
		return
	}
	q.phase = pb.MicState_MIC_ACTIVE
	q.deadline = time.Time{}
	q.revision++
	s.notifyMic(q, q.user, e.Access)
	s.notifyMic(q, s.profile.Owner, "")
	s.announceSeat()
}
