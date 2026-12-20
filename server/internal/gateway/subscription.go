package gateway

import (
	"sync"

	pb "github.com/Hex4C59/live-mesh/generated/go/client/v1"
	"google.golang.org/protobuf/proto"
)

// Retained by the credential only until rotation. Never retains a transport,
// a command reply, an access value, or the original connection.
type subscription struct {
	mu                            sync.Mutex
	room, joined, base, sent, ack uint64
	live                          string
	liveFrom                      uint64
	writing                       uint64
	finished                      chan struct{}
}

type rejoin struct {
	room   uint64
	cursor *pb.ResumeCursor
}

// The reader can already see an ACK when Write is returning. Only that
// specific sequence must wait for the bounded write, never the actor.
func (p *subscription) begin(seq uint64) {
	if seq == 0 {
		return
	}
	p.mu.Lock()
	p.writing = seq
	p.finished = make(chan struct{})
	p.mu.Unlock()
}

func (p *subscription) finish(m *pb.Envelope, ok bool) {
	if m.EventSeq == 0 && m.GetLeft() == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if m.EventSeq != 0 {
		close(p.finished)
		p.writing = 0
		p.finished = nil
	}
	if !ok {
		return
	}
	if m.GetLeft() != nil {
		p.room, p.joined, p.base, p.sent, p.ack = 0, 0, 0, 0, 0
		p.live, p.liveFrom = "", 0
		return
	}
	live := m.GetLiveSnapshot()
	if j := m.GetJoined(); j != nil {
		if p.joined == 0 {
			p.room, p.joined, p.base = m.RoomId, j.Roster.Revision, m.EventSeq
		}
		live = j.Live
	}
	if live != nil {
		// PREPARING and LIVE share the same ID. A cursor before the first
		// delivered LIVE event must still receive a fresh snapshot.
		if live.Phase != pb.LivePhase_LIVE {
			p.live, p.liveFrom = "", 0
		} else if p.live != live.LiveId {
			p.live, p.liveFrom = live.LiveId, m.EventSeq
		}
	}
	p.sent = m.EventSeq
}

func (p *subscription) lockFor(seq uint64) {
	p.mu.Lock()
	if seq > p.sent && seq == p.writing {
		done := p.finished
		p.mu.Unlock()
		<-done
		p.mu.Lock()
	}
}

func (p *subscription) confirm(room uint64, a *pb.AckEvents) bool {
	p.lockFor(a.EventSeq)
	defer p.mu.Unlock()
	if p.room == 0 || p.room != room || p.joined != a.JoinedRevision || a.EventSeq < p.base || a.EventSeq > p.sent {
		return false
	}
	p.ack = max(p.ack, a.EventSeq)
	return true
}

func (p *subscription) restore(c *pb.ResumeCursor) (*rejoin, bool) {
	p.lockFor(c.GetEventSeq())
	defer p.mu.Unlock()
	if p.joined == 0 {
		return nil, c == nil
	}
	intent := &rejoin{room: p.room}
	if c != nil {
		if c.RoomId != p.room || c.JoinedRevision != p.joined || c.EventSeq < p.base || c.EventSeq > p.sent {
			return nil, false
		}
		if p.live != "" && c.EventSeq >= p.ack && c.LiveId == p.live && c.EventSeq >= p.liveFrom {
			intent.cursor = c
		}
	}
	return intent, true
}

// Size the final wire envelope, including correlation and all nested lengths.
func fitJoin(m *pb.Envelope) bool {
	if proto.Size(m) <= 65536 {
		return true
	}
	if j := m.GetJoined(); j.GetRecovery().GetMode() == pb.Recovery_REPLAY {
		j.Recovery = &pb.Recovery{Mode: pb.Recovery_SNAPSHOT}
		return proto.Size(m) <= 65536
	}
	return false
}
