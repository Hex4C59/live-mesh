// Package room serializes membership, broadcast and mic changes for the single preset room.
package room

import (
	"context"
	"sort"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	pb "github.com/Hex4C59/live-mesh/generated/go/client/v1"
	"github.com/Hex4C59/live-mesh/server/internal/admission"
	"github.com/Hex4C59/live-mesh/server/internal/controlstore"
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
	QueryCommandResult
)

type Command struct {
	Recover   bool
	Cursor    *pb.ResumeCursor
	LiveID    string
	Action    Action
	RoomID    uint64
	RequestID string
	CommandID string
	Nickname  string
	Target    string
}

type Result struct {
	Seq           uint64
	Recovery      *pb.Recovery
	Protection    *pb.DegradationChanged
	RetryAfter    time.Duration
	LikeTotal     *uint64
	LikeSummary   *interaction.Summary
	Seat          *pb.MicChanged
	Mic           *pb.MicStatus
	Watch         *pb.WatchStatus
	Live          *pb.LiveSnapshot
	Operation     *pb.OperationStatus
	CommandResult *pb.CommandResult
	Code          string
	Changed       bool
	Roster        *pb.Roster // immutable after creation
}

// A nonzero loss time marks an unexpected disconnect, not a regular departure.
type Departure struct{ LostAt time.Time }

type receipt struct {
	action       Action
	target, live string
	commandID    string
	op           *operation
	mic          *micApplication
	code         string
}

func (p *Peer) remember(c command, r receipt) {
	if p.requests == nil {
		p.requests = make(map[string]receipt)
	}
	r.action, r.target, r.live, r.commandID = c.Action, c.Target, c.LiveID, c.CommandID
	p.requests[c.RequestID] = r
}

func (r receipt) replay(c command) Result {
	if c.Action != r.action || c.Target != r.target || c.LiveID != r.live || c.CommandID != r.commandID {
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
	store        ControlStore
	initial      controlstore.RoomState
	recovery     *controlstore.RecoverySnapshot
	supportsRTC  func() bool
	commands     chan command
	stops        chan command
	jobs         chan MediaJob
	events       chan MediaEvent
	cleanup      chan command
	stopped      chan struct{}
	idle         chan chan struct{}
	remaining    int
	fenced       atomic.Bool
	ownerEpoch   atomic.Int64
	closeOnce    sync.Once
}

func newActor(profile Profile, interactions *interaction.Hub, store ControlStore, initial controlstore.RoomState) *Actor {
	if store == nil {
		store = controlstore.NewMemory(profile.ID)
		initial = controlstore.RoomState{RoomID: profile.ID}
	}
	return &Actor{now: time.Now,
		interactions: interactions,
		profile:      profile,
		store:        store,
		initial:      initial,
		commands:     make(chan command, 32),
		stops:        make(chan command, 4),
		cleanup:      make(chan command, 4),
		jobs:         make(chan MediaJob, 32),
		events:       make(chan MediaEvent),
		stopped:      make(chan struct{}),
	}
}

func New(profile Profile, media Media, interactions *interaction.Hub, now func() time.Time) *Actor {
	return NewWithStore(profile, media, interactions, now, controlstore.NewMemory(profile.ID), controlstore.RoomState{RoomID: profile.ID})
}

func NewWithStore(profile Profile, media Media, interactions *interaction.Hub, now func() time.Time, store ControlStore, initial controlstore.RoomState) *Actor {
	return NewWithRecovery(profile, media, interactions, now, store, controlstore.RecoverySnapshot{Room: initial})
}

// NewWithRecovery constructs a room Actor hydrated from a single-instance
// startup RecoverySnapshot (M2.6c).
func NewWithRecovery(profile Profile, media Media, interactions *interaction.Hub, now func() time.Time, store ControlStore, recovery controlstore.RecoverySnapshot) *Actor {
	a := newActor(profile, interactions, store, recovery.Room)
	cp := recovery
	a.recovery = &cp
	a.now = now
	if recovery.ActiveLive != nil && recovery.ActiveLive.MediaRef != "" {
		if sm, ok := media.(SeededMedia); ok {
			media = sm.WithSeededLive(recovery.ActiveLive.LiveID, recovery.ActiveLive.MediaRef)
		}
	}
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

// SetOwnerEpoch records the PostgreSQL lease epoch currently owned by this Actor.
func (a *Actor) SetOwnerEpoch(epoch int64) { a.ownerEpoch.Store(epoch) }

// OwnerEpoch returns the current lease epoch (0 in single-instance mode).
func (a *Actor) OwnerEpoch() int64 { return a.ownerEpoch.Load() }

// Fence immediately marks the Actor as having lost its room lease so all
// subsequent commands, interactions, and late media callbacks are rejected (AC-77, AC-85).
func (a *Actor) Fence() { a.fenced.Store(true) }

// Fenced reports whether this Actor has been fenced off after losing its lease.
func (a *Actor) Fenced() bool { return a.fenced.Load() }

// Close is called after all connections have detached.
func (a *Actor) Close() int {
	a.closeOnce.Do(func() {
		a.fenced.Store(true)
		close(a.commands)
	})
	<-a.stopped
	return a.remaining
}

// Submit enqueues a command non-blockingly and invokes reply on the actor turn
// when the command completes. Returns false if the target queue is full or fenced.
func (a *Actor) Submit(p *Peer, req Command, reply func(Result)) bool {
	if a.fenced.Load() {
		if reply != nil {
			reply(Result{Code: "CONTROL_UNAVAILABLE"})
		}
		return false
	}
	c := command{peer: p, Command: req, reply: reply}
	queue := a.commands
	if req.Action == Stop {
		queue = a.stops
	}
	select {
	case queue <- c:
		return true
	default:
		if reply != nil {
			reply(Result{Code: "ROOM_BUSY"})
		}
		return false
	}
}

// Apply queues the reply before any subsequent change can enqueue a snapshot.
// Both reply and Peer.Notify must return without waiting for network I/O.
func (a *Actor) Apply(p *Peer, req Command, reply func(Result)) Result {
	if a.fenced.Load() {
		r := Result{Code: "CONTROL_UNAVAILABLE"}
		if reply != nil {
			reply(r)
		}
		return r
	}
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
	if a.fenced.Load() {
		return Result{}
	}
	c := command{peer: p, departure: exit, done: make(chan Result, 1)}
	select {
	case a.cleanup <- c:
		return <-c.done
	case <-a.stopped:
		return Result{}
	}
}

type member struct {
	delivery [purposeCount]chan struct{}
	peer     *Peer
	joined   uint64
	value    *pb.Member
}

type state struct {
	now               func() time.Time
	actorCtx          context.Context
	wg                sync.WaitGroup
	store             ControlStore
	controlVersion    int64
	txInFlight        bool
	txQueue           []txTask
	txResults         chan txOutcome
	readResults       chan readOutcome
	stopPending       *pendingStop
	uncertainCmd      *uncertainCmd
	inFlightCmd       *uncertainCmd
	seenCmds          map[string]seenCommand
	reconcileDelay    time.Duration
	reconcileAt       time.Time
	reconcileInFlight bool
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
	actorCtx, actorCancel := context.WithCancel(context.Background())
	timer := time.NewTimer(0)
	defer timer.Stop()
	s := state{now: a.now,
		actorCtx:          actorCtx,
		store:             a.store,
		controlVersion:    a.initial.ControlVersion,
		txResults:         make(chan txOutcome, 4),
		readResults:       make(chan readOutcome, 32),
		seenCmds:          make(map[string]seenCommand),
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
	if a.initial.LiveRevision > 0 {
		s.live.lastRevision = a.initial.LiveRevision
	}
	s.hydrateRecovery(a.recovery)
	var idleWaiters []chan struct{}
	notifyIdle := func() {
		if s.txInFlight || len(s.txQueue) > 0 || len(idleWaiters) == 0 {
			return
		}
		for _, ch := range idleWaiters {
			close(ch)
		}
		idleWaiters = nil
	}
	for {
		select {
		case <-s.wake(timer):
			now := s.now()
			s.expire(now)
			s.maybeReconcile(now)
		case out := <-s.txResults:
			s.txInFlight = false
			s.inFlightCmd = nil
			out.task.apply(&s, out.result)
			s.pumpTx()
			notifyIdle()
		case out := <-s.readResults:
			s.finishCommand(out.cmd, out.res)
		case next, ok := <-a.commands:
			if !ok {
				actorCancel()
				s.wg.Wait()
				a.remaining = len(s.members)
				notifyIdle()
				return
			}
			s.expire(s.now())
			s.handleCommand(next)
		case c := <-a.stops:
			s.expire(s.now())
			s.handleCommand(c)
		case event := <-a.events:
			if a.fenced.Load() {
				continue
			}
			s.expire(s.now())
			s.consume(event)
		case c := <-a.cleanup:
			before := s.revision
			s.expire(s.now())
			c.peer.retired = true
			c.peer.requests = nil
			r := s.remove(c.peer, c.departure)
			s.finishSyncRoomCommand(c, r, before)
		case ch := <-a.idle:
			if !s.txInFlight && len(s.txQueue) == 0 {
				close(ch)
			} else {
				idleWaiters = append(idleWaiters, ch)
			}
		}
	}
}

func (s *state) finishCommand(c command, r Result) {
	if c.reply != nil {
		c.reply(r)
	}
	if c.done != nil {
		c.done <- r
	}
}

func (s *state) finishSyncRoomCommand(c command, r Result, before uint64) {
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
	if joined {
		s.applyWatch(s.members[c.peer.User])
		if c.peer.User == s.profile.Owner && s.seat != nil && s.seat.phase == pb.MicState_MIC_ACTIVE {
			s.notifyMic(s.seat, s.profile.Owner, nil)
		}
	}
	if c.done != nil {
		c.done <- r
	}
}

func (s *state) handleCommand(c command) {
	p := c.peer
	if p.retired {
		s.finishCommand(c, Result{Code: "INVALID_SESSION"})
		return
	}
	if c.RoomID != s.profile.ID {
		s.finishCommand(c, Result{Code: "ROOM_NOT_FOUND"})
		return
	}
	switch c.Action {
	case Leave:
		before := s.revision
		r := s.remove(p, Departure{})
		s.finishSyncRoomCommand(c, r, before)
		return
	case Join:
		before := s.revision
		r := s.join(c)
		s.finishSyncRoomCommand(c, r, before)
		return
	}
	m, ok := s.members[p.User]
	if !ok || m.peer != p {
		s.finishCommand(c, Result{Code: "NOT_IN_ROOM"})
		return
	}
	switch c.Action {
	case QueryCommandResult:
		s.commandResultQuery(c)
	case QueryMic:
		if q := s.micByID[c.Target]; q != nil {
			if p.User != s.profile.Owner && q.user != p.User {
				s.finishCommand(c, Result{Code: "MIC_NOT_FOUND"})
				return
			}
			s.finishCommand(c, q.result())
			return
		}
		userID := p.User
		owner := s.profile.Owner
		roomID := s.profile.ID
		target := c.Target
		nowFn := s.now
		store := s.store
		s.runAsyncRead(c, func(ctx context.Context) Result {
			rec, err := store.GetMic(ctx, roomID, target)
			if err != nil {
				return Result{Code: controlErrorCode(err)}
			}
			if rec == nil || (userID != owner && rec.UserID != userID) {
				return Result{Code: "MIC_NOT_FOUND"}
			}
			return Result{Code: "MIC_STATUS", Mic: protoMicStatus(rec, nowFn())}
		})
	case ApplyMic, ApproveMic, RejectMic, LeaveMic:
		s.micCommandAsync(c)
	case QueryWatch:
		if w := s.watchByID[c.Target]; w != nil {
			if w.user != p.User {
				s.finishCommand(c, Result{Code: "WATCH_NOT_FOUND"})
				return
			}
			s.finishCommand(c, Result{Code: "WATCH_STATUS", Watch: w.status()})
			return
		}
		userID := p.User
		roomID := s.profile.ID
		target := c.Target
		nowFn := s.now
		store := s.store
		s.runAsyncRead(c, func(ctx context.Context) Result {
			rec, err := store.GetWatch(ctx, roomID, target)
			if err != nil {
				return Result{Code: controlErrorCode(err)}
			}
			if rec == nil || rec.UserID != userID {
				return Result{Code: "WATCH_NOT_FOUND"}
			}
			return Result{Code: "WATCH_STATUS", Watch: protoWatchStatus(rec, nowFn())}
		})
	case Start, Stop, Query:
		if p.User != s.profile.Owner {
			s.finishCommand(c, Result{Code: "HOST_REQUIRED"})
			return
		}
		s.controlAsync(c)
	default:
		s.finishCommand(c, Result{Code: "UNEXPECTED_PAYLOAD"})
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
					s.endMic(q, "HOST_ABSENT", s.profile.Owner, true)
				}
			}
		} else {
			s.endMic(s.micByUser[p.User], "DEPARTED", p.User, true)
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
				s.endMic(q, "MIC_TIMEOUT", "", true)
			} else {
				s.endMic(q, "APPROVAL_TIMEOUT", "", true)
			}
		}
	}
	for _, w := range s.activeWatchByUser {
		if w.deadline.IsZero() || now.Before(w.deadline) {
			continue
		}
		switch w.state {
		case pb.WatchState_WATCH_RECOVERABLE:
			s.endWatch(w, pb.WatchState_WATCH_EXPIRED, "", true, true)
		case pb.WatchState_WATCH_REQUESTING, pb.WatchState_WATCH_RENEWING:
			s.endWatch(w, pb.WatchState_WATCH_FAILED, "WATCH_TIMEOUT", true, true)
		}
	}
}

func (s *state) wake(t *time.Timer) <-chan time.Time {
	if !t.Stop() {
		select {
		case <-t.C:
		default:
		}
	}
	var next time.Time
	pick := func(at time.Time) {
		if !at.IsZero() && (next.IsZero() || at.Before(next)) {
			next = at
		}
	}
	pick(s.history.nextExpiry())
	pick(s.reconcileAt)
	for _, q := range s.micByUser {
		pick(q.deadline)
	}
	for _, w := range s.activeWatchByUser {
		pick(w.deadline)
	}
	if next.IsZero() {
		return nil
	}
	d := max(next.Sub(s.now()), 0)
	t.Reset(d)
	return t.C
}
