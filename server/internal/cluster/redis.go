// Package cluster coordinates multi-instance room routing, cross-gateway
// session exclusivity, gateway liveness, and inter-instance messaging (M3).
package cluster

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/Hex4C59/live-mesh/server/internal/redisconfig"
	"github.com/redis/go-redis/v9"
)

const redisOpTimeout = 200 * time.Millisecond

var ErrDirectoryUnavailable = errors.New("CLUSTER_DIRECTORY_UNAVAILABLE")

// RouteEntry caches the room's current owner and monotonically increasing epoch.
type RouteEntry struct {
	RoomID     uint64
	OwnerID    string
	OwnerEpoch int64
	LeaseUntil time.Time
}

// Directory wraps Redis keys used for room routing cache, cross-gateway
// single-session exclusivity, and gateway liveness heartbeats.
type Directory struct {
	client *redis.Client
	prefix string
	log    *slog.Logger
}

// OpenDirectory creates a Redis-backed cluster directory using the shared
// redisconfig validation rules. Returns nil when Redis is not configured.
func OpenDirectory(raw, scope string, log *slog.Logger) *Directory {
	client := redisconfig.Open(raw, scope, "cluster directory", log, redisOpTimeout, 0)
	if client == nil {
		return nil
	}
	return &Directory{
		client: client,
		prefix: scope + ":cluster:v1:",
		log:    log,
	}
}

// NewDirectoryWithClient wraps an existing redis.Client (useful for tests).
func NewDirectoryWithClient(client *redis.Client, scope string, log *slog.Logger) *Directory {
	if client == nil {
		return nil
	}
	return &Directory{
		client: client,
		prefix: scope + ":cluster:v1:",
		log:    log,
	}
}

func (d *Directory) Close() {
	if d != nil && d.client != nil {
		d.client.Close()
	}
}

func (d *Directory) routeKey(roomID uint64) string {
	return d.prefix + "route:room:" + strconv.FormatUint(roomID, 10)
}

func (d *Directory) sessionKey(userID string) string {
	return d.prefix + "session:user:" + userID
}

func (d *Directory) gatewayKey(instanceID string) string {
	return d.prefix + "gw:alive:" + instanceID
}

// setRouteScript only updates the cached room route if the incoming owner_epoch
// is greater than or equal to the cached epoch, preventing stale writes.
const setRouteScript = `
local cur = redis.call('HGET', KEYS[1], 'owner_epoch')
if cur and tonumber(cur) > tonumber(ARGV[2]) then
  return 0
end
redis.call('HSET', KEYS[1], 'owner_id', ARGV[1], 'owner_epoch', ARGV[2], 'lease_until_ms', ARGV[3])
redis.call('PEXPIRE', KEYS[1], tonumber(ARGV[4]))
return 1
`

// delRouteScript only removes a cached room route if its epoch <= ARGV[1].
const delRouteScript = `
local cur = redis.call('HGET', KEYS[1], 'owner_epoch')
if not cur then return 0 end
if tonumber(cur) <= tonumber(ARGV[1]) then
  redis.call('DEL', KEYS[1])
  return 1
end
return 0
`

// GetRoomRoute reads the cached room owner route from Redis.
func (d *Directory) GetRoomRoute(ctx context.Context, roomID uint64) (RouteEntry, bool, error) {
	if d == nil || d.client == nil {
		return RouteEntry{}, false, ErrDirectoryUnavailable
	}
	rctx, cancel := context.WithTimeout(ctx, redisOpTimeout)
	defer cancel()
	m, err := d.client.HGetAll(rctx, d.routeKey(roomID)).Result()
	if err != nil {
		return RouteEntry{}, false, ErrDirectoryUnavailable
	}
	if len(m) == 0 || m["owner_id"] == "" {
		return RouteEntry{}, false, nil
	}
	epoch, err := strconv.ParseInt(m["owner_epoch"], 10, 64)
	if err != nil || epoch <= 0 {
		return RouteEntry{}, false, nil
	}
	untilMs, _ := strconv.ParseInt(m["lease_until_ms"], 10, 64)
	return RouteEntry{
		RoomID:     roomID,
		OwnerID:    m["owner_id"],
		OwnerEpoch: epoch,
		LeaseUntil: time.UnixMilli(untilMs).UTC(),
	}, true, nil
}

// SetRoomRoute stores the room route in Redis with monotonic epoch protection.
func (d *Directory) SetRoomRoute(ctx context.Context, entry RouteEntry, ttl time.Duration) error {
	if d == nil || d.client == nil || entry.OwnerID == "" || entry.OwnerEpoch <= 0 {
		return nil
	}
	ttlMs := ttl.Milliseconds()
	if ttlMs <= 0 {
		ttlMs = 1000
	}
	rctx, cancel := context.WithTimeout(ctx, redisOpTimeout)
	defer cancel()
	_, err := d.client.Eval(rctx, setRouteScript, []string{d.routeKey(entry.RoomID)},
		entry.OwnerID,
		strconv.FormatInt(entry.OwnerEpoch, 10),
		strconv.FormatInt(entry.LeaseUntil.UnixMilli(), 10),
		strconv.FormatInt(ttlMs, 10),
	).Result()
	if err != nil {
		return ErrDirectoryUnavailable
	}
	return nil
}

// DeleteRoomRoute invalidates a cached room route if its epoch <= maxStaleEpoch.
func (d *Directory) DeleteRoomRoute(ctx context.Context, roomID uint64, maxStaleEpoch int64) error {
	if d == nil || d.client == nil {
		return nil
	}
	rctx, cancel := context.WithTimeout(ctx, redisOpTimeout)
	defer cancel()
	_, err := d.client.Eval(rctx, delRouteScript, []string{d.routeKey(roomID)},
		strconv.FormatInt(maxStaleEpoch, 10),
	).Result()
	if err != nil {
		return ErrDirectoryUnavailable
	}
	return nil
}

// acquireSessionScript enforces cross-gateway single-session exclusivity (AC-79).
// Value format: "<instance_id>|<session_id>".
const acquireSessionScript = `
local cur = redis.call('GET', KEYS[1])
if not cur or cur == ARGV[1] then
  redis.call('SET', KEYS[1], ARGV[1], 'PX', tonumber(ARGV[2]))
  return {1, ''}
end
return {0, cur}
`

const renewSessionScript = `
local cur = redis.call('GET', KEYS[1])
if cur == ARGV[1] then
  redis.call('PEXPIRE', KEYS[1], tonumber(ARGV[2]))
  return 1
end
return 0
`

const releaseSessionScript = `
local cur = redis.call('GET', KEYS[1])
if cur == ARGV[1] then
  redis.call('DEL', KEYS[1])
  return 1
end
return 0
`

func sessionValue(instanceID, sessionID string) string {
	return instanceID + "|" + sessionID
}

// AcquireSession atomically claims the active session slot for userID across all
// gateways (AC-79). Returns acquired=false and the holding instance ID when
// another gateway already holds an active session for this user.
func (d *Directory) AcquireSession(ctx context.Context, userID, instanceID, sessionID string, ttl time.Duration) (bool, string, error) {
	if d == nil || d.client == nil {
		return false, "", ErrDirectoryUnavailable
	}
	ttlMs := ttl.Milliseconds()
	if ttlMs <= 0 {
		ttlMs = 15000
	}
	rctx, cancel := context.WithTimeout(ctx, redisOpTimeout)
	defer cancel()
	res, err := d.client.Eval(rctx, acquireSessionScript, []string{d.sessionKey(userID)},
		sessionValue(instanceID, sessionID),
		strconv.FormatInt(ttlMs, 10),
	).Slice()
	if err != nil || len(res) < 2 {
		return false, "", ErrDirectoryUnavailable
	}
	okInt, _ := res[0].(int64)
	if okInt == 1 {
		return true, instanceID, nil
	}
	holderRaw, _ := res[1].(string)
	holderInst, _, _ := strings.Cut(holderRaw, "|")
	return false, holderInst, nil
}

const takeoverDeadSessionScript = `
local cur = redis.call('GET', KEYS[1])
if not cur or string.sub(cur, 1, #ARGV[1]) == ARGV[1] then
  if redis.call('EXISTS', KEYS[2]) == 0 then
    redis.call('SET', KEYS[1], ARGV[2], 'PX', tonumber(ARGV[3]))
    return 1
  end
end
return 0
`

// TakeoverDeadGatewaySession atomically claims the session lock when the previous
// holding gateway's heartbeat key has expired in Redis.
func (d *Directory) TakeoverDeadGatewaySession(ctx context.Context, userID, deadInstanceID, newInstanceID, newSessionID string, ttl time.Duration) (bool, error) {
	if d == nil || d.client == nil || deadInstanceID == "" {
		return false, ErrDirectoryUnavailable
	}
	ttlMs := ttl.Milliseconds()
	if ttlMs <= 0 {
		ttlMs = 15000
	}
	rctx, cancel := context.WithTimeout(ctx, redisOpTimeout)
	defer cancel()
	n, err := d.client.Eval(rctx, takeoverDeadSessionScript,
		[]string{d.sessionKey(userID), d.gatewayKey(deadInstanceID)},
		deadInstanceID+"|",
		sessionValue(newInstanceID, newSessionID),
		strconv.FormatInt(ttlMs, 10),
	).Int64()
	if err != nil {
		return false, ErrDirectoryUnavailable
	}
	return n == 1, nil
}

// RenewSession extends the cross-gateway session TTL if still owned by (instanceID, sessionID).
func (d *Directory) RenewSession(ctx context.Context, userID, instanceID, sessionID string, ttl time.Duration) (bool, error) {
	if d == nil || d.client == nil {
		return false, ErrDirectoryUnavailable
	}
	ttlMs := ttl.Milliseconds()
	if ttlMs <= 0 {
		ttlMs = 15000
	}
	rctx, cancel := context.WithTimeout(ctx, redisOpTimeout)
	defer cancel()
	n, err := d.client.Eval(rctx, renewSessionScript, []string{d.sessionKey(userID)},
		sessionValue(instanceID, sessionID),
		strconv.FormatInt(ttlMs, 10),
	).Int64()
	if err != nil {
		return false, ErrDirectoryUnavailable
	}
	return n == 1, nil
}

// ReleaseSession deletes the cross-gateway session lock if owned by (instanceID, sessionID).
func (d *Directory) ReleaseSession(ctx context.Context, userID, instanceID, sessionID string) error {
	if d == nil || d.client == nil {
		return nil
	}
	rctx, cancel := context.WithTimeout(ctx, redisOpTimeout)
	defer cancel()
	_, err := d.client.Eval(rctx, releaseSessionScript, []string{d.sessionKey(userID)},
		sessionValue(instanceID, sessionID),
	).Result()
	if err != nil {
		return ErrDirectoryUnavailable
	}
	return nil
}

// HeartbeatGateway refreshes this gateway's liveness key in Redis.
func (d *Directory) HeartbeatGateway(ctx context.Context, instanceID string, ttl time.Duration) error {
	if d == nil || d.client == nil || instanceID == "" {
		return ErrDirectoryUnavailable
	}
	rctx, cancel := context.WithTimeout(ctx, redisOpTimeout)
	defer cancel()
	if err := d.client.Set(rctx, d.gatewayKey(instanceID), strconv.FormatInt(time.Now().UnixMilli(), 10), ttl).Err(); err != nil {
		return ErrDirectoryUnavailable
	}
	return nil
}

// IsGatewayAlive reports whether instanceID currently has an active heartbeat key.
func (d *Directory) IsGatewayAlive(ctx context.Context, instanceID string) (bool, error) {
	if d == nil || d.client == nil || instanceID == "" {
		return false, ErrDirectoryUnavailable
	}
	rctx, cancel := context.WithTimeout(ctx, redisOpTimeout)
	defer cancel()
	n, err := d.client.Exists(rctx, d.gatewayKey(instanceID)).Result()
	if err != nil {
		return false, ErrDirectoryUnavailable
	}
	return n > 0, nil
}

// RemoveGateway deletes a gateway's liveness key during graceful shutdown.
func (d *Directory) RemoveGateway(ctx context.Context, instanceID string) error {
	if d == nil || d.client == nil || instanceID == "" {
		return nil
	}
	rctx, cancel := context.WithTimeout(ctx, redisOpTimeout)
	defer cancel()
	if err := d.client.Del(rctx, d.gatewayKey(instanceID)).Err(); err != nil {
		return ErrDirectoryUnavailable
	}
	return nil
}
