package roomquery

import (
	"container/list"
	"sync"
	"time"

	"github.com/Hex4C59/live-mesh/server/internal/room"
)

// A zero version denotes a confirmed absence, never an error.
type entry struct {
	id      uint64
	profile room.Profile
	until   time.Time
}

func (e entry) result() (room.Profile, string) {
	if e.profile.Version == 0 {
		return room.Profile{}, "ROOM_NOT_FOUND"
	}
	return e.profile, ""
}

type localCache struct {
	mu    sync.Mutex
	items map[uint64]*list.Element
	order list.List
	// The sole public room's floor survives eviction, but cannot serve a hit.
	floor int64
	known room.Profile
}

func (c *localCache) remove(node *list.Element) {
	delete(c.items, node.Value.(entry).id)
	c.order.Remove(node)
}

func (c *localCache) get(id uint64, now time.Time) (entry, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if node := c.items[id]; node != nil {
		e := node.Value.(entry)
		if now.Before(e.until) {
			c.order.MoveToFront(node)
			return e, true
		}
		c.remove(node)
	}
	return entry{}, false
}

func (c *localCache) accepts(e entry) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.valid(e)
}

func (c *localCache) valid(e entry) bool {
	p := e.profile
	if e.id != room.PresetID {
		return true
	}
	if p.Version < c.floor {
		return false
	}
	return p.Version == 0 || p.Version != c.known.Version || p == c.known
}

func (c *localCache) put(e entry, now time.Time) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e.id == room.PresetID {
		p := e.profile
		if !c.valid(e) {
			return false
		}
		c.floor, c.known = p.Version, p
	}
	if !now.Before(e.until) {
		return true
	}
	if node := c.items[e.id]; node != nil {
		c.remove(node)
	}
	if c.order.Len() >= 256 {
		c.remove(c.order.Back())
	}
	c.items[e.id] = c.order.PushFront(e)
	return true
}
