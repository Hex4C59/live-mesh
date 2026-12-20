package roomquery

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/url"
	"regexp"
	"strconv"
	"time"

	"github.com/Hex4C59/live-mesh/server/internal/room"
	"github.com/redis/go-redis/v9"
)

const redisWait = 100 * time.Millisecond

type Cache struct {
	client *redis.Client
	prefix string
}

var namespace = regexp.MustCompile("^[a-zA-Z0-9_-]{1,64}$")

// The driver can report raw upstream errors; use the classified events below instead.
type quietDriver struct{}

func (quietDriver) Printf(context.Context, string, ...interface{}) {}

func OpenCache(raw, scope string, log *slog.Logger) *Cache {
	if raw == "" && scope == "" {
		log.Info("room cache", "reason", "disabled")
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.RawQuery != "" || u.Fragment != "" || !namespace.MatchString(scope) {
		log.Warn("room cache", "reason", "invalid_config")
		return nil
	}
	opts, err := redis.ParseURL(raw)
	if err != nil || opts.Network != "tcp" {
		log.Warn("room cache", "reason", "invalid_config")
		return nil
	}
	redis.SetLogger(quietDriver{})
	opts.MaxRetries = -1
	opts.DialerRetries = 1
	opts.ReadTimeout, opts.WriteTimeout, opts.DialTimeout, opts.PoolTimeout = redisWait, redisWait, redisWait, redisWait
	opts.ContextTimeoutEnabled = true
	opts.DisableIdentity = true
	return &Cache{client: redis.NewClient(opts), prefix: scope + ":room:v1:"}
}

func (c *Cache) Close() {
	if c != nil {
		c.client.Close()
	}
}

func (c *Cache) key(id uint64) string { return c.prefix + strconv.FormatUint(id, 10) }

// Compare the exact Redis bytes on repair so a concurrent update wins.
// PTTL and value must describe the same record.
const fetchScript = `
local v=redis.call('GET',KEYS[1])
return {v or '',redis.call('PTTL',KEYS[1])}
`
const storeScript = `
local cur=redis.call('GET',KEYS[1])
if cur and cur~=ARGV[1] then return 0 end
-- The payload has its own deadline. A newer fill must not shorten the
-- minimum-version guard. Only timestamps (never versions) become Lua numbers.
local deadline=tonumber(ARGV[3])
if cur and ARGV[4]=='guard' then
  deadline=math.max(deadline,redis.call('PEXPIRETIME',KEYS[1]))
end
redis.call('SET',KEYS[1],ARGV[2],'PXAT',deadline)
return 1
`

type record struct {
	Key     string
	ID      uint64
	Profile room.Profile
	Expires int64
}

type lookup struct {
	raw    string
	reason string
	entry  entry
	floor  int64
}

func version(v int64) string { return fmt.Sprintf("%019d", v) }

func (c *Cache) fetch(ctx context.Context, id uint64, start time.Time) lookup {
	if c == nil {
		return lookup{reason: "disabled"}
	}
	ctx, cancel := context.WithTimeout(ctx, redisWait)
	defer cancel()
	key := c.key(id)
	values, err := c.client.Eval(ctx, fetchScript, []string{key}).Slice()
	if err != nil || len(values) != 2 {
		return lookup{reason: "redis_unavailable"}
	}
	raw, _ := values[0].(string)
	ms, _ := values[1].(int64)
	if ms == -2 {
		return lookup{reason: "miss"}
	}
	bad := lookup{raw: raw, reason: "invalid"}
	if ms <= 0 || ms > 32000 || len(raw) < 19 {
		return bad
	}
	v, err := strconv.ParseInt(raw[:19], 10, 64)
	if err != nil || v < 0 || version(v) != raw[:19] {
		return bad
	}
	if len(raw) == 19 && v > 0 && id == room.PresetID {
		return lookup{raw: raw, floor: v, reason: "invalidated"}
	}
	var rec record
	if json.Unmarshal([]byte(raw[19:]), &rec) != nil || rec.Key != key || rec.ID != id || rec.Profile.Version != v {
		return bad
	}
	ttl := 30 * time.Second
	if v == 0 {
		if rec.Profile != (room.Profile{}) {
			return bad
		}
		ttl = time.Second
	} else if !rec.Profile.Valid() || rec.Profile.ID != id {
		return bad
	}
	until := time.UnixMilli(rec.Expires)
	if v > 0 && !until.After(start) {
		return lookup{raw: raw, floor: v, reason: "invalidated"}
	}
	if !until.After(start) || until.Sub(start) > ttl || v == 0 && ms > ttl.Milliseconds() {
		return bad
	}
	if limit := start.Add(time.Duration(ms) * time.Millisecond); limit.Before(until) {
		until = limit
	}
	return lookup{raw: raw, reason: "hit", entry: entry{id: id, profile: rec.Profile, until: until}}
}

func (c *Cache) store(ctx context.Context, prev lookup, e entry) string {
	if c == nil || prev.reason == "redis_unavailable" {
		return "skipped"
	}
	ctx, cancel := context.WithTimeout(ctx, redisWait)
	defer cancel()
	key := c.key(e.id)
	body, err := json.Marshal(record{key, e.id, e.profile, e.until.UnixMilli()})
	if err != nil {
		return "invalid"
	}
	guard := ""
	if prev.floor > 0 {
		if e.profile.Version < prev.floor {
			return "changed"
		}
		guard = "guard"
	}
	saved, err := c.client.Eval(ctx, storeScript, []string{key}, prev.raw, version(e.profile.Version)+string(body), e.until.UnixMilli(), guard).Int()
	if err != nil {
		return "redis_unavailable"
	}
	if saved == 0 {
		return "changed"
	}
	return "stored"
}
