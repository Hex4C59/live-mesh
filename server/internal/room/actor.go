// Package room serializes membership, broadcast and mic changes for the single preset room.
package room

import (
	"context"
	"sort"
	"time"
	"unicode"

	pb "github.com/Hex4C59/live-mesh/generated/go/client/v1"
	"github.com/Hex4C59/live-mesh/server/internal/admission"
	"github.com/Hex4C59/live-mesh/server/internal/interaction"
)

// Peer is created once per authenticated connection. Its address, not the
// display name or user ID alone, identifies the session that owns a seat.
type Peer struct {
	Interactions interaction.Endpoint
	User         string
	Notify       func(Update) // nonblocking enqueue, called on the actor
	requests     map[string]receipt
	retired      bool // actor only
}

// All payloads are immutable after a room turn. The gateway adds per-peer headers.
type Update struct {
	Seq       uint64
	Requested *pb.MicRequested
	Updated   *pb.MicUpdated
	Seat      *pb.MicChanged
	Invalid   <-chan struct{}
	Roster    *pb.Roster
	Live      *pb.LiveSnapshot
	Access    *pb.PublishAccess
	Watch     *pb.WatchChanged
}

type Action uint8

const (
	Join Action = iota + 1
	Leave
	Start
	Stop
	Query
	QueryWatch
	ApplyMic
	ApproveMic
	RejectMic
	LeaveMic
	QueryMic
)

type Command struct {
	Recover   bool
	Cursor    *pb.ResumeCursor
	LiveID    string
	Action    Action
	RoomID    uint64
	RequestID string
	Nickname  string
	Target    string
}

type Result struct {
	Seq         uint64
	Recovery    *pb.Recovery
	Protection  *pb.DegradationChanged
	RetryAfter  time.Duration
	LikeTotal   *uint64
	LikeSummary *interaction.Summary
	Seat        *pb.MicChanged
	Mic         *pb.MicStatus
	Watch       *pb.WatchStatus
	Live        *pb.LiveSnapshot
	Operation   *pb.OperationStatus
	Code        string
	Changed     bool
	Roster      *pb.Roster // immutable after creation
}

// A nonzero loss time marks an unexpected disconnect, not a regular departure.
type Departure struct{ LostAt time.Time }

type receipt struct {
	action       Action
	target, live string
	op           *operation
	mic          *micApplication
	code         string
}

func (p *Peer) remember(c command, r receipt) {
	if p.requests == nil {
		p.requests = make(map[string]receipt)
	}
	r.action, r.target, r.live = c.Action, c.Target, c.LiveID
	p.requests[c.RequestID] = r
}

func (r receipt) replay(c command) Result {
	if c.Action != r.action || c.Target != r.target || c.LiveID != r.live {
		return Result{Code: "REQUEST_CONFLICT"}
	}
	if r.op != nil {
		return r.op.response()
	}
	if r.mic != nil {
		return r.mic.result()
	}
	return Result{Code: r.code}
}

type command struct {
	departure Departure
	peer      *Peer
	Command
	reply func(Result)
	done  chan Result
}

type Actor struct {
	now          func() time.Time
	interactions *interaction.Hub
	profile      Profile
	supportsRTC  func() bool
	commands     chan command
	stops        chan command
	jobs         chan MediaJob
	events       chan MediaEvent
	cleanup      chan command
	stopped      chan struct{}
	remaining    int
}

func newActor(profile Profile, interactions *interaction.Hub) *Actor {
	return &Actor{now: time.Now,
		interactions: interactions,
		profile:      profile,
		commands:     make(chan command, 32),
		stops:        make(chan command, 2),
		cleanup:      make(chan command, 2),
		jobs:         make(chan MediaJob, 32),
		events:       make(chan MediaEvent),
		stopped:      make(chan struct{}),
	}
}

func New(profile Profile, media Media, interactions *interaction.Hub, now func() time.Time) *Actor {
	a := newActor(profile, interactions)
	a.now = now
	a.supportsRTC = media.SupportsRTC
	go func() {
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() {
			defer close(done)
			media.Run(ctx, a.jobs, a.events)
		}()
		a.run()
		cancel()
		<-done
		close(a.stopped)
	}()
	return a
}

// Close is called after all connections have detached.
func (a *Actor) Close() int {
	close(a.commands)
	<-a.stopped
	return a.remaining
}

// Apply queues the reply before any subsequent change can enqueue a snapshot.
// Both reply and Peer.Notify must return without waiting for network I/O.
func (a *Actor) Apply(p *Peer, req Command, reply func(Result)) Result {
	c := command{peer: p, Command: req, reply: reply, done: make(chan Result, 1)}
	queue := a.commands
	if req.Action == Stop {
		queue = a.stops
	}
	select {
	case queue <- c:
		return <-c.done
	default:
		r := Result{Code: "ROOM_BUSY"}
		if reply != nil {
			reply(r)
		}
		return r
	}
}

func (a *Actor) Detach(p *Peer, exit Departure) Result {
	c := command{peer: p, departure: exit, done: make(chan Result, 1)}
	a.cleanup <- c
	return <-c.done
}

type member struct {
	delivery [purposeCount]chan struct{}
	peer     *Peer
	joined   uint64
	value    *pb.Member
}

type state struct {
	now               func() time.Time
	history           history
	joins             admission.Window
	joinsByUser       map[string]*admission.Window
	interactions      audiencePublisher
	profile           Profile
	seatRevision      uint64
	seat              *micApplication
	micByID           map[string]*micApplication
	micByUser         map[string]*micApplication
	supportsRTC       func() bool
	watchByID         map[string]*watch // Includes failed and revoked records for private queries.
	activeWatchByUser map[string]*watch
	live              broadcasts
	members           map[string]member
	revision          uint64
}

func (a *Actor) run() {
	go a.interactions.Run()
	defer a.interactions.Close()
	timer := time.NewTimer(0)
	defer timer.Stop()
	s := state{now: a.now,
		joinsByUser:       make(map[string]*admission.Window),
		interactions:      a.interactions,
		profile:           a.profile,
		micByID:           make(map[string]*micApplication),
		micByUser:         make(map[string]*micApplication),
		supportsRTC:       a.supportsRTC,
		watchByID:         make(map[string]*watch),
		activeWatchByUser: make(map[string]*watch),
		members:           make(map[string]member),
		live:              newBroadcasts(a.profile.ID, a.jobs),
	}
	for {
		var c command
		var r Result
		before, previous := s.revision, s.live.current
		select {
		case <-s.wake(timer):
			s.expire(s.now())
			continue
		case next, ok := <-a.commands:
			if !ok {
				a.remaining = len(s.members)
				return
			}
			c = next
			s.expire(s.now())
			r = s.apply(c)
		case c = <-a.stops:
			s.expire(s.now())
			r = s.apply(c)
		case event := <-a.events:
			s.expire(s.now())
			s.consume(event)
			if previous != s.live.current {
				// Make admission visible before announcing LIVE. Release delivery
				// only after every peer's control message has been enqueued.
				ready := make(chan struct{})
				s.publishAudience(ready)
				s.announce()
				close(ready)
				if s.live.current.Phase == pb.LivePhase_LIVE {
					s.seatRevision = 1
					for _, m := range s.members {
						s.applyWatch(m)
					}
				}
			}
			continue
		case c = <-a.cleanup:
			s.expire(s.now())
			c.peer.retired = true
			c.peer.requests = nil
			r = s.remove(c.peer, c.departure)
		}
		r.Changed = before != s.revision
		if r.Changed {
			s.history.record(s.now(), &pb.ControlEvent{Change: &pb.ControlEvent_Room{Room: &pb.RoomSnapshot{Roster: r.Roster}}})
		}
		joined := c.Action == Join && r.Changed && r.Code == "JOINED"
		var ready chan struct{}
		if c.Action == Join && r.Code == "JOINED" {
			// Snapshot and subscription share a cut. Delay only the new member's
			// batches until the join reply has entered its control queue.
			var cut interaction.Snapshot
			if joined {
				ready = make(chan struct{})
				cut = s.publishAudience(ready)
			} else {
				cut = s.interactions.Current()
			}
			r.Seq = s.history.seq
			if c.Recover {
				r.Recovery = s.history.recovery(s.now(), c.Cursor, r.Live)
			}
			if r.Live.GetPhase() == pb.LivePhase_LIVE {
				r.LikeTotal = &cut.Total
				if cut.Level != 0 {
					r.Protection = &pb.DegradationChanged{LiveId: r.Live.LiveId, JoinedRevision: s.members[c.peer.User].joined, Revision: cut.Revision, Level: &cut.Level}
				}
			}
		}
		if c.reply != nil {
			c.reply(r)
		}
		if ready != nil {
			close(ready)
		}
		if r.Changed {
			for _, m := range s.members {
				if m.peer != c.peer && m.peer.Notify != nil {
					m.peer.Notify(Update{Seq: s.history.seq, Roster: r.Roster})
				}
			}
		}
		if previous != s.live.current {
			s.announce()
		}
		if joined {
			s.applyWatch(s.members[c.peer.User])
			if c.peer.User == s.profile.Owner && s.seat != nil && s.seat.phase == pb.MicState_MIC_ACTIVE {
				s.notifyMic(s.seat, s.profile.Owner, "")
			}
		}
		c.done <- r
	}
}

func (s *state) snapshot() *pb.Roster {
	r := &pb.Roster{Revision: s.revision}
	for _, m := range s.members {
		r.Members = append(r.Members, m.value)
	}
	sort.Slice(r.Members, func(i, j int) bool { return r.Members[i].UserId < r.Members[j].UserId })
	return r
}

func (s *state) apply(c command) Result {
	p := c.peer
	if p.retired {
		return Result{Code: "INVALID_SESSION"}
	}
	if c.RoomID != s.profile.ID {
		return Result{Code: "ROOM_NOT_FOUND"}
	}
	switch c.Action {
	case Leave:
		return s.remove(p, Departure{})
	case Join:
		return s.join(c)
	}
	m, ok := s.members[p.User]
	if !ok || m.peer != p {
		return Result{Code: "NOT_IN_ROOM"}
	}
	switch c.Action {
	case QueryMic:
		q := s.micByID[c.Target]
		if q == nil || p.User != s.profile.Owner && q.user != p.User {
			return Result{Code: "MIC_NOT_FOUND"}
		}
		return q.result()
	case ApplyMic, ApproveMic, RejectMic, LeaveMic:
		if old, ok := p.requests[c.RequestID]; ok {
			return old.replay(c)
		}
		r := s.micCommand(c)
		p.remember(c, receipt{mic: s.micByID[r.Mic.GetApplicationId()], code: r.Code})
		return r
	case QueryWatch:
		w := s.watchByID[c.Target]
		if w == nil || w.user != p.User {
			return Result{Code: "WATCH_NOT_FOUND"}
		}
		return Result{Code: "WATCH_STATUS", Watch: w.status()}
	case Start, Stop, Query:
		if p.User != s.profile.Owner {
			return Result{Code: "HOST_REQUIRED"}
		}
		return s.control(c)
	default:
		return Result{Code: "UNEXPECTED_PAYLOAD"}
	}
}

func (s *state) join(c command) Result {
	p := c.peer
	if len(c.Nickname) > 64 {
		return Result{Code: "INVALID_NICKNAME"}
	}
	for _, r := range c.Nickname {
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
			return Result{Code: "INVALID_NICKNAME"}
		}
	}
	if c.Nickname == "" {
		c.Nickname = p.User
	}
	if current, ok := s.members[p.User]; ok {
		if current.peer != p {
			return Result{Code: "INVALID_SESSION"}
		}
	} else {
		now := s.now()
		user := s.joinsByUser[p.User]
		if user == nil {
			user = &admission.Window{}
		}
		if delay := max(user.Delay(now, 10), s.joins.Delay(now, 20)); delay > 0 {
			return Result{Code: "ROOM_BUSY", RetryAfter: delay}
		}
		s.joinsByUser[p.User] = user
		user.Record(now)
		s.joins.Record(now)
		role := pb.Role_VIEWER
		if p.User == s.profile.Owner {
			role = pb.Role_HOST
		}
		s.members[p.User] = member{peer: p, joined: s.revision + 1, value: &pb.Member{UserId: p.User, Nickname: c.Nickname, Role: role}}
		s.revision++
	}
	return Result{Code: "JOINED", Roster: s.snapshot(), Live: s.live.current, Seat: s.seatView()}
}

type purpose int

const (
	publishing purpose = iota
	watching
	speaking
	purposeCount
)

// A viewer can hold both a watch and a mic. Cancel only superseded deliveries.
func (s *state) invalidate(user string, p purpose) {
	m := s.members[user]
	if ch := m.delivery[p]; ch != nil {
		close(ch)
		m.delivery[p] = nil
		s.members[user] = m
	}
}

func (s *state) invalidateAll(user string) {
	for p := purpose(0); p < purposeCount; p++ {
		s.invalidate(user, p)
	}
}

func (s *state) delivery(user string, p purpose) <-chan struct{} {
	s.invalidate(user, p)
	m := s.members[user]
	m.delivery[p] = make(chan struct{})
	s.members[user] = m
	return m.delivery[p]
}

func (s *state) remove(p *Peer, exit Departure) Result {
	if s.members[p.User].peer == p {
		if p.User == s.profile.Owner {
			for _, q := range s.micByUser {
				if q.phase != pb.MicState_MIC_ACTIVE {
					s.endMic(q, "HOST_ABSENT", s.profile.Owner)
				}
			}
		} else {
			s.endMic(s.micByUser[p.User], "DEPARTED", p.User)
		}
		s.leaveWatch(p.User, exit)
		s.invalidateAll(p.User)
		delete(s.members, p.User)
		s.revision++
		s.publishAudience(nil)
	}
	return Result{Code: "LEFT", Roster: s.snapshot()}
}

// Recheck deadlines before consuming an event even if the timer and input
// were ready together. The timer also wakes an otherwise idle room.
func (s *state) expire(now time.Time) {
	s.history.expire(now)
	for _, q := range s.micByUser {
		if !q.deadline.IsZero() && !now.Before(q.deadline) {
			if q.phase == pb.MicState_MIC_RESERVED {
				s.endMic(q, "MIC_TIMEOUT", "")
			} else {
				s.endMic(q, "APPROVAL_TIMEOUT", "")
			}
		}
	}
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
	next := s.history.nextExpiry()
	for _, q := range s.micByUser {
		if !q.deadline.IsZero() && (next.IsZero() || q.deadline.Before(next)) {
			next = q.deadline
		}
	}
	for _, w := range s.activeWatchByUser {
		if !w.deadline.IsZero() && (next.IsZero() || w.deadline.Before(next)) {
			next = w.deadline
		}
	}
	if next.IsZero() {
		timer.Stop()
		return nil
	}
	timer.Reset(next.Sub(s.now()))
	return timer.C
}
