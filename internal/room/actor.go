// Package room serializes membership changes for the single preset room.
package room

import (
	"sort"
	"unicode"

	pb "github.com/Hex4C59/live-mesh/gen/go/client/v1"
)

const (
	ID    uint64 = 1001
	Title        = "晚间直播"
	owner        = "A"
)

// Peer is created once per authenticated connection. Its address, not the
// display name or user ID alone, identifies the session that owns a seat.
type Peer struct {
	User    string
	Notify  func(*pb.Roster) // nonblocking enqueue, called on the actor
	retired bool             // actor only
}

type Result struct {
	Code    string
	Changed bool
	Roster  *pb.Roster // immutable after creation
}

type command struct {
	peer  *Peer
	id    uint64
	join  bool
	name  string
	reply func(Result)
	done  chan Result
}

type Actor struct {
	commands  chan command
	cleanup   chan command
	stopped   chan struct{}
	remaining int
}

func New() *Actor {
	a := &Actor{commands: make(chan command, 32), cleanup: make(chan command, 2), stopped: make(chan struct{})}
	go a.run()
	return a
}

// Close is called after all connections have detached.
func (a *Actor) Close() int { close(a.commands); <-a.stopped; return a.remaining }

// Apply queues the reply before any subsequent change can enqueue a snapshot.
// Both reply and Peer.Notify must return without waiting for network I/O.
func (a *Actor) Apply(p *Peer, id uint64, join bool, nickname string, reply func(Result)) Result {
	c := command{peer: p, id: id, join: join, name: nickname, reply: reply, done: make(chan Result, 1)}
	select {
	case a.commands <- c:
		return <-c.done
	default:
		r := Result{Code: "ROOM_BUSY"}
		if reply != nil {
			reply(r)
		}
		return r
	}
}

func (a *Actor) Detach(p *Peer) Result {
	c := command{peer: p, id: ID, done: make(chan Result, 1)}
	a.cleanup <- c
	return <-c.done
}

type member struct {
	peer  *Peer
	value *pb.Member
}
type state struct {
	members  map[string]member
	revision uint64
}

func (a *Actor) run() {
	defer close(a.stopped)
	s := state{members: make(map[string]member)}
	for {
		var c command
		var r Result
		before := s.revision
		select {
		case next, ok := <-a.commands:
			if !ok {
				a.remaining = len(s.members)
				return
			}
			c = next
			r = s.apply(c)
		case c = <-a.cleanup:
			c.peer.retired = true
			r = s.remove(c.peer)
		}
		r.Changed = before != s.revision
		if c.reply != nil {
			c.reply(r)
		}
		if r.Changed {
			for _, m := range s.members {
				if m.peer != c.peer && m.peer.Notify != nil {
					m.peer.Notify(r.Roster)
				}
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
	if c.id != ID {
		return Result{Code: "ROOM_NOT_FOUND"}
	}
	if !c.join {
		return s.remove(p)
	}
	if len(c.name) > 64 {
		return Result{Code: "INVALID_NICKNAME"}
	}
	for _, r := range c.name {
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
			return Result{Code: "INVALID_NICKNAME"}
		}
	}
	if c.name == "" {
		c.name = p.User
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
		s.members[p.User] = member{p, &pb.Member{UserId: p.User, Nickname: c.name, Role: role}}
		s.revision++
	}
	return Result{Code: "JOINED", Roster: s.snapshot()}
}

func (s *state) remove(p *Peer) Result {
	if s.members[p.User].peer == p {
		delete(s.members, p.User)
		s.revision++
	}
	return Result{Code: "LEFT", Roster: s.snapshot()}
}
