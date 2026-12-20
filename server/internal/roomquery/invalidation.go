package roomquery

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/Hex4C59/live-mesh/server/internal/room"
)

// A bare 19-digit string is a floor, not a cached profile. Lexical comparison
// preserves all int64 versions even above Lua's exact numeric range.
const invalidateScript = `
local raw=redis.call('GET',KEYS[1])
local current=raw and string.sub(raw,1,19)
if current and string.len(current)==19 and string.match(current,'^%d+$') then
  if current>ARGV[1] then return 0 end
  if current==ARGV[1] then
    if redis.call('PTTL',KEYS[1])>0 then redis.call('PEXPIRE',KEYS[1],32000,'GT') end
    redis.call('PUBLISH',ARGV[2],ARGV[3])
    return 1
  end
end
redis.call('SET',KEYS[1],ARGV[1],'PX',32000)
redis.call('PUBLISH',ARGV[2],ARGV[3])
return 1
`

func (c *Cache) channel() string { return c.prefix + "changed" }

// Invalidate is called only on a confirmed insert or committed title change.
func (c *Cache) Invalidate(ctx context.Context, v int64) bool {
	if c == nil || v < 1 {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, redisWait)
	defer cancel()
	key := c.key(room.PresetID)
	return c.client.Eval(ctx, invalidateScript, []string{key}, version(v), c.channel(), key+":"+version(v)).Err() == nil
}

func (c *localCache) advance(v int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if v <= c.floor {
		return
	}
	c.floor = v
	if node := c.items[room.PresetID]; node != nil {
		c.remove(node)
	}
}

// Subscribe starts once during service assembly. Lost notifications are bounded
// by entry deadlines. Cancellation closes the dedicated subscription connection.
func (r *Reader) Subscribe() {
	if r.cache == nil {
		return
	}
	r.jobs.Add(1)
	go func() {
		defer r.jobs.Done()
		ctx := r.ctx
		channel := r.cache.channel()
		prefix := r.cache.key(room.PresetID) + ":"
		for ctx.Err() == nil {
			sub := r.cache.client.Subscribe(ctx, channel)
			stop := context.AfterFunc(ctx, func() { sub.Close() })
			for ctx.Err() == nil {
				msg, err := sub.ReceiveMessage(ctx)
				if err != nil {
					break
				}
				raw, ok := strings.CutPrefix(msg.Payload, prefix)
				v, err := strconv.ParseInt(raw, 10, 64)
				if ok && err == nil && v > 0 && raw == version(v) && msg.Channel == channel {
					r.local.advance(v)
				}
			}
			if stop() {
				sub.Close()
			}
			if ctx.Err() != nil {
				return
			}
			r.log.Warn("room cache", "reason", "subscription_interrupted")
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Second):
			}
		}
	}()
}
