// Package interaction accepts and batches live chat independently of room commands.
package interaction

import (
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	pb "github.com/Hex4C59/live-mesh/generated/go/client/v1"
)

func validText(s string) bool {
	if len(s) > 300 || !utf8.ValidString(s) || strings.TrimSpace(s) == "" {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) || r == 0x2028 || r == 0x2029 {
			return false
		}
	}
	return true
}

// Endpoint belongs to exactly one authenticated connection. Deliver is nonblocking.
type Endpoint struct {
	Expired atomic.Uint64
	Deliver func(*pb.InteractionBatch, <-chan struct{})
}

type Member struct {
	*Endpoint
	Joined  uint64
	Allowed bool
	Ready   <-chan struct{} // On start, closes once LIVE notifications have been queued.
	invalid chan struct{}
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
}

// Hub serializes eligibility changes and admission. Published audiences are immutable.
type Hub struct {
	room       uint64
	mu         sync.Mutex
	live       string
	members    map[string]Member
	history    map[string][]record
	events     chan event
	stop, done chan struct{}
}

func New(room uint64) *Hub {
	return &Hub{room: room, history: make(map[string][]record), events: make(chan event, 32), stop: make(chan struct{}), done: make(chan struct{})}
}

// Update takes ownership of next. Watch changes affect sending only.
func (h *Hub) Update(live string, next map[string]Member) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for user, old := range h.members {
		m, ok := next[user]
		if ok && h.live == live && old.Endpoint == m.Endpoint && old.Joined == m.Joined {
			m.invalid = old.invalid
			next[user] = m
		} else {
			close(old.invalid)
		}
	}
	for user, m := range next {
		if m.invalid == nil {
			m.invalid = make(chan struct{})
			next[user] = m
		}
	}
	if h.live != live {
		clear(h.history)
	}
	h.live, h.members = live, next
}

const retention = time.Minute

func (h *Hub) prune(now time.Time) {
	for user, list := range h.history {
		var n int
		for n < len(list) && now.Sub(list[n].at) >= retention {
			n++
		}
		if n == len(list) {
			delete(h.history, user)
		} else if n > 0 {
			clear(list[:n])
			h.history[user] = list[n:]
		}
	}
}

func (h *Hub) Send(user string, endpoint *Endpoint, room uint64, chat *pb.SendChat) string {
	valid := validText(chat.Text)
	h.mu.Lock()
	defer h.mu.Unlock()
	if room != h.room {
		return "ROOM_NOT_FOUND"
	}
	m, ok := h.members[user]
	switch {
	case !ok || m.Endpoint != endpoint:
		return "NOT_IN_ROOM"
	case m.Joined != chat.JoinedRevision:
		return "STALE_MEMBERSHIP"
	case h.live == "" || h.live != chat.LiveId:
		return "LIVE_NOT_ACTIVE"
	case !m.Allowed:
		return "WATCH_REQUIRED"
	case !valid:
		return "INVALID_CHAT_TEXT"
	case len(chat.EventId) != 16:
		return "INVALID_ENVELOPE"
	}
	now := time.Now()
	h.prune(now)
	id := [16]byte(chat.EventId)
	recent := 0
	for _, prev := range h.history[user] {
		if prev.id == id {
			if prev.text != chat.Text {
				return "CHAT_EVENT_CONFLICT"
			}
			return "CHAT_DUPLICATE"
		}
		if now.Sub(prev.at) < 5*time.Second {
			recent++
		}
	}
	if recent >= 3 {
		return "CHAT_RATE_LIMITED"
	}
	e := event{now, h.live, h.members, &pb.ChatMessage{UserId: user, Text: chat.Text}}
	select {
	case h.events <- e:
		h.history[user] = append(h.history[user], record{now, id, chat.Text})
		return "CHAT_ACCEPTED"
	default:
		return "CHAT_BUSY"
	}
}
