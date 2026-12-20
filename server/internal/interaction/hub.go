// Package interaction accepts and batches chat and likes independently of room commands.
package interaction

import (
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	pb "github.com/Hex4C59/live-mesh/generated/go/client/v1"
	"github.com/Hex4C59/live-mesh/server/internal/ranking"
	"google.golang.org/protobuf/proto"
)

// Endpoint belongs to exactly one authenticated connection. Deliver is nonblocking.
type Endpoint struct {
	Expired, LikesExpired atomic.Uint64
	NotifyPressure        func(*pb.DegradationChanged, <-chan struct{})
	Deliver               func(*pb.InteractionBatch, <-chan struct{})
}

type Member struct {
	*Endpoint
	Joined         uint64
	Host, Watching bool
	Ready          <-chan struct{} // Closed after this subscription’s Joined or LIVE is queued.
	invalid        chan struct{}
}

type record struct {
	at   time.Time
	id   [16]byte
	text string
}

type event struct {
	at       time.Time
	live     string
	audience map[string]Member
	message  *pb.ChatMessage
	total    uint64
	size     int
}

// Hub serializes eligibility changes and admission. Published audiences are immutable.
type Hub struct {
	sampler                  *time.Ticker
	pressure                 pressure
	transitions              [4]uint64
	liveChanged, joined      chan struct{}
	chatBatches, likeBatches batchCounts
	board                    *ranking.Board
	ranks                    *ranking.Service
	room                     uint64
	mu                       sync.Mutex
	live                     string
	members                  map[string]Member
	history, likeHistory     map[string][]record
	total                    uint64
	contributions            map[string]uint64
	likes, events            *ingress
	stop, done               chan struct{}
}

func New(room uint64, ranks *ranking.Service) *Hub {
	return &Hub{joined: make(chan struct{}, 1), liveChanged: make(chan struct{}, 1),
		room: room, ranks: ranks, history: make(map[string][]record), likeHistory: make(map[string][]record),
		contributions: make(map[string]uint64),
		events:        newIngress(32), likes: newIngress(32),
		stop: make(chan struct{}), done: make(chan struct{}),
	}
}

type batchCounts struct{ batches, merged uint64 }

// Report runs after Close has joined both aggregation workers.
func (h *Hub) Report(log *slog.Logger) {
	log.Info("room_pressure", "level_1", h.transitions[1], "level_2", h.transitions[2], "level_3", h.transitions[3], "recoveries", h.transitions[0])
	for name, q := range map[string]*ingress{"chat": h.events, "like": h.likes} {
		log.Info("ingress_summary", "stream", name, "peak_count", q.peakCount, "peak_bytes", q.peakBytes, "max_wait_ms", q.maxWait.Milliseconds(), "full", q.full, "limited", q.limited, "cleared", q.cleared, "remaining", len(q.items), "remaining_bytes", q.bytes)
	}
	for name, c := range map[string]batchCounts{"chat": h.chatBatches, "like": h.likeBatches} {
		log.Info("source_summary", "stream", name, "batches", c.batches, "merged", c.merged)
	}
}

func (h *Hub) Total() uint64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.total
}

// Summary is transferred to the caller at the live boundary, never updated again.
type Summary struct {
	Live          string
	Total         uint64
	Contributions map[string]uint64
}

type Snapshot struct {
	Level    uint32
	Revision uint64
	Total    uint64
	Ended    *Summary
}

// Update takes ownership of next. Watch changes affect sending only.
func (h *Hub) Update(live string, next map[string]Member) Snapshot {
	h.mu.Lock()
	defer h.mu.Unlock()
	for user, old := range h.members {
		m, ok := next[user]
		if ok && h.live == live && old.Endpoint == m.Endpoint && old.Joined == m.Joined {
			m.invalid = old.invalid
			m.Ready = old.Ready
			next[user] = m
		} else {
			close(old.invalid)
		}
	}
	for user, m := range next {
		if m.invalid == nil {
			m.invalid = make(chan struct{})
			if h.live == live && h.pressure.level != normal {
				select {
				case h.joined <- struct{}{}:
				default:
				}
			}
			next[user] = m
		}
	}
	var ended *Summary
	if h.live != live {
		now := time.Now()
		h.events.reset(now)
		h.likes.reset(now)
		h.pressure = pressure{}
		select {
		case h.liveChanged <- struct{}{}:
		default:
		}
		if h.board != nil {
			h.board.End(time.Now())
		}
		h.board = nil
		if live != "" {
			h.board = h.ranks.Start(h.room, live)
		}
		if h.live != "" {
			ended = &Summary{Live: h.live, Total: h.total, Contributions: h.contributions}
			h.contributions = make(map[string]uint64)
		}
		clear(h.history)
		clear(h.likeHistory)
		h.total = 0
	}
	h.live, h.members = live, next
	return Snapshot{Total: h.total, Ended: ended, Level: h.pressure.level, Revision: h.pressure.revision}
}

func (h *Hub) Current() Snapshot {
	h.mu.Lock()
	defer h.mu.Unlock()
	return Snapshot{Total: h.total, Level: h.pressure.level, Revision: h.pressure.revision}
}

const retention = time.Minute

func prune(history map[string][]record, now time.Time) {
	for user, list := range history {
		var n int
		for n < len(list) && now.Sub(list[n].at) >= retention {
			n++
		}
		if n == len(list) {
			delete(history, user)
		} else if n > 0 {
			clear(list[:n])
			history[user] = list[n:]
		}
	}
}

// Access is invalid as soon as this membership or broadcast ends.
type Access struct {
	Board   *ranking.Board
	Invalid <-chan struct{}
}

func (h *Hub) Rank(user string, endpoint *Endpoint, room uint64, live string, joined uint64) (Access, string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	m, code := h.authorize(user, endpoint, room, live, joined)
	if code != "" {
		return Access{}, code
	}
	return Access{h.board, m.invalid}, ""
}
func (h *Hub) authorize(user string, endpoint *Endpoint, room uint64, live string, joined uint64) (Member, string) {
	m, ok := h.members[user]
	switch {
	case room != h.room:
		return Member{}, "ROOM_NOT_FOUND"
	case !ok || m.Endpoint != endpoint:
		return Member{}, "NOT_IN_ROOM"
	case m.Joined != joined:
		return Member{}, "STALE_MEMBERSHIP"
	case h.live == "" || h.live != live:
		return Member{}, "LIVE_NOT_ACTIVE"
	}
	return m, ""
}

type action struct {
	live   string
	joined uint64
	id     []byte
	text   string
	size   int
	isLike bool
}

func (h *Hub) SendLike(user string, endpoint *Endpoint, room uint64, msg *pb.Like) string {
	// Size only known fields. An extension cannot control the batch boundary.
	size := proto.Size(&pb.Like{LiveId: msg.LiveId, JoinedRevision: msg.JoinedRevision, EventId: msg.EventId})
	return h.admit(user, endpoint, room, action{live: msg.LiveId, joined: msg.JoinedRevision, id: msg.EventId, size: size, isLike: true})
}

func (h *Hub) admit(user string, endpoint *Endpoint, room uint64, a action) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	m, code := h.authorize(user, endpoint, room, a.live, a.joined)
	if code != "" {
		return code
	}
	switch {
	case a.isLike && m.Host:
		return "VIEWER_REQUIRED"
	case !m.Host && !m.Watching:
		return "WATCH_REQUIRED"
	case !a.isLike && !validText(a.text):
		return "INVALID_CHAT_TEXT"
	case len(a.id) != 16:
		return "INVALID_ENVELOPE"
	}

	history, queue, limit, kind := h.history, h.events, 3, "CHAT"
	if a.isLike {
		history, queue, limit, kind = h.likeHistory, h.likes, 10, "LIKE"
	}
	now := time.Now()
	prune(history, now)
	id := [16]byte(a.id)
	recent := 0
	for _, prev := range history[user] {
		if prev.id == id {
			if prev.text != a.text {
				return "CHAT_EVENT_CONFLICT"
			}
			return kind + "_DUPLICATE"
		}
		if now.Sub(prev.at) < 5*time.Second {
			recent++
		}
	}
	if recent >= limit {
		return kind + "_RATE_LIMITED"
	}
	if h.pressure.level >= pauseChat || a.isLike && h.pressure.level >= pauseLikes {
		queue.limited++
		return kind + "_BUSY"
	}
	e := event{at: now, live: h.live, audience: h.members, size: a.size}
	if a.isLike {
		e.total = h.total + 1
	} else {
		e.message = &pb.ChatMessage{UserId: user, Text: a.text}
	}
	if !queue.push(e) {
		return kind + "_BUSY"
	}
	history[user] = append(history[user], record{now, id, a.text})
	points := uint64(3)
	if a.isLike {
		h.total = e.total
		h.contributions[user]++
		points = 1
	}
	if !m.Host {
		h.board.Add(user, points, now)
	}
	return kind + "_ACCEPTED"
}
