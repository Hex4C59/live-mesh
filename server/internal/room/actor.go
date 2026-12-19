// Package room serializes membership and broadcast changes for the single preset room.
package room

import (
	"context"
	"sort"
	"time"
	"unicode"

	pb "github.com/Hex4C59/live-mesh/generated/go/client/v1"
)

const (
	ID    uint64 = 1001
	Title        = "晚间直播"
	owner        = "A"
)

// Peer is created once per authenticated connection. Its address, not the
// display name or user ID alone, identifies the session that owns a seat.
type Peer struct {
	User     string
	Notify   func(Update) // nonblocking enqueue, called on the actor
	requests map[string]receipt
	retired  bool // actor only
}

// All payloads are immutable after a room turn. The gateway adds per-peer headers.
type Update struct {
	Invalid <-chan struct{}
	Roster  *pb.Roster
	Live    *pb.LiveSnapshot
	Access  *pb.PublishAccess
	Watch   *pb.WatchChanged
}

type Action uint8

const (
	Join Action = iota + 1
	Leave
	Start
	Stop
	Query
	QueryWatch
)

type Command struct {
	Action    Action
	RoomID    uint64
	RequestID string
	Nickname  string
	Target    string
}

type Result struct {
	Watch     *pb.WatchStatus
	Live      *pb.LiveSnapshot
	Operation *pb.OperationStatus
	Code      string
	Changed   bool
	Roster    *pb.Roster // immutable after creation
}

// A nonzero loss time marks an unexpected disconnect, not a regular departure.
type Departure struct{ LostAt time.Time }

type command struct {
	departure Departure
	peer      *Peer
	Command
	reply func(Result)
	done  chan Result
}

type Actor struct {
	commands  chan command
	stops     chan command
	jobs      chan MediaJob
	events    chan MediaEvent
	cleanup   chan command
	stopped   chan struct{}
	remaining int
}

func newActor() *Actor {
	return &Actor{
		commands: make(chan command, 32),
		stops:    make(chan command, 2),
		cleanup:  make(chan command, 2),
		jobs:     make(chan MediaJob, 32),
		events:   make(chan MediaEvent),
		stopped:  make(chan struct{}),
	}
}

func New(media Media) *Actor {
	a := newActor()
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
	delivery chan struct{}
	peer     *Peer
	joined   uint64
	value    *pb.Member
}

type state struct {
	watchByID         map[string]*watch // Includes failed and revoked records for private queries.
	activeWatchByUser map[string]*watch
	live              broadcasts
	members           map[string]member
	revision          uint64
}

func (a *Actor) run() {
	timer := time.NewTimer(0)
	defer timer.Stop()
	s := state{
		watchByID:         make(map[string]*watch),
		activeWatchByUser: make(map[string]*watch),
		members:           make(map[string]member),
		live:              newBroadcasts(a.jobs),
	}
	for {
		var c command
		var r Result
		before, previous := s.revision, s.live.current
		select {
		case now := <-s.wake(timer):
			s.expire(now)
			continue
		case next, ok := <-a.commands:
			if !ok {
				a.remaining = len(s.members)
				return
			}
			c = next
			s.expire(time.Now())
			r = s.apply(c)
		case c = <-a.stops:
			s.expire(time.Now())
			r = s.apply(c)
		case event := <-a.events:
			s.expire(time.Now())
			s.consume(event)
			if previous != s.live.current {
				s.announce()
				if s.live.current.Phase == pb.LivePhase_LIVE {
					for _, m := range s.members {
						s.applyWatch(m)
					}
				}
			}
			continue
		case c = <-a.cleanup:
			s.expire(time.Now())
			c.peer.retired = true
			c.peer.requests = nil
			r = s.remove(c.peer, c.departure)
		}
		r.Changed = before != s.revision
		if c.reply != nil {
			c.reply(r)
		}
		if r.Changed {
			for _, m := range s.members {
				if m.peer != c.peer && m.peer.Notify != nil {
					m.peer.Notify(Update{Roster: r.Roster})
				}
			}
		}
		if previous != s.live.current {
			s.announce()
		}
		if c.Action == Join && r.Changed && r.Code == "JOINED" {
			s.applyWatch(s.members[c.peer.User])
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
	if c.RoomID != ID {
		return Result{Code: "ROOM_NOT_FOUND"}
	}
	switch c.Action {
	case Leave:
		return s.remove(p, Departure{})
	case Start, Stop, Query, QueryWatch:
		m, ok := s.members[p.User]
		if !ok || m.peer != p {
			return Result{Code: "NOT_IN_ROOM"}
		}
		if c.Action == QueryWatch {
			w := s.watchByID[c.Target]
			if w == nil || w.user != p.User {
				return Result{Code: "WATCH_NOT_FOUND"}
			}
			return Result{Code: "WATCH_STATUS", Watch: w.status()}
		}
		if p.User != owner {
			return Result{Code: "HOST_REQUIRED"}
		}
		return s.control(c)
	case Join:
	default:
		return Result{Code: "UNEXPECTED_PAYLOAD"}
	}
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
		role := pb.Role_VIEWER
		if p.User == owner {
			role = pb.Role_HOST
		}
		s.members[p.User] = member{peer: p, joined: s.revision + 1, value: &pb.Member{UserId: p.User, Nickname: c.Nickname, Role: role}}
		s.revision++
	}
	return Result{Code: "JOINED", Roster: s.snapshot(), Live: s.live.current}
}

// Invalidates access waiting behind slower writes, never an unrelated reply.
func (s *state) invalidate(user string) {
	m := s.members[user]
	if m.delivery != nil {
		close(m.delivery)
		m.delivery = nil
		s.members[user] = m
	}
}

func (s *state) delivery(user string) <-chan struct{} {
	s.invalidate(user)
	m := s.members[user]
	m.delivery = make(chan struct{})
	s.members[user] = m
	return m.delivery
}

func (s *state) remove(p *Peer, exit Departure) Result {
	if s.members[p.User].peer == p {
		s.leaveWatch(p.User, exit)
		s.invalidate(p.User)
		delete(s.members, p.User)
		s.revision++
	}
	return Result{Code: "LEFT", Roster: s.snapshot()}
}
