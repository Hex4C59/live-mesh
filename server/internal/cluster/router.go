package cluster

import (
	"context"
	"errors"
	"time"

	"github.com/Hex4C59/live-mesh/server/internal/controlstore"
)

var ErrNoRoomOwner = errors.New("NO_ROOM_OWNER")

// LeaseReader provides authoritative room lease lookups from PostgreSQL.
type LeaseReader interface {
	GetRoomLease(ctx context.Context, roomID uint64) (controlstore.LeaseInfo, error)
}

// RoomRouter locates the current owner of a room using Redis as a fast cache
// and PostgreSQL room_controls as the authoritative fallback (AC-78).
type RoomRouter struct {
	dir    *Directory
	leases LeaseReader
	ttl    time.Duration
}

func NewRoomRouter(dir *Directory, leases LeaseReader, cacheTTL time.Duration) *RoomRouter {
	if cacheTTL <= 0 {
		cacheTTL = 6 * time.Second
	}
	return &RoomRouter{dir: dir, leases: leases, ttl: cacheTTL}
}

// LookupOwner returns the room's current owner route and whether it came from
// "redis" or "postgres". When Redis is empty, expired, or unavailable, it
// falls back to PostgreSQL and best-effort backfills Redis (AC-78).
func (r *RoomRouter) LookupOwner(ctx context.Context, roomID uint64) (RouteEntry, string, error) {
	if r.dir != nil {
		if entry, ok, err := r.dir.GetRoomRoute(ctx, roomID); err == nil && ok {
			if entry.LeaseUntil.IsZero() || entry.LeaseUntil.After(time.Now().UTC()) {
				return entry, "redis", nil
			}
		}
	}
	return r.lookupFromPostgres(ctx, roomID)
}

// InvalidateAndLookup drops any stale Redis route at or below staleEpoch and
// queries PostgreSQL for the authoritative owner, backfilling Redis (AC-78).
func (r *RoomRouter) InvalidateAndLookup(ctx context.Context, roomID uint64, staleEpoch int64) (RouteEntry, error) {
	if r.dir != nil && staleEpoch > 0 {
		_ = r.dir.DeleteRoomRoute(ctx, roomID, staleEpoch)
	}
	entry, _, err := r.lookupFromPostgres(ctx, roomID)
	return entry, err
}

func (r *RoomRouter) lookupFromPostgres(ctx context.Context, roomID uint64) (RouteEntry, string, error) {
	if r.leases == nil {
		return RouteEntry{}, "", ErrNoRoomOwner
	}
	info, err := r.leases.GetRoomLease(ctx, roomID)
	if err != nil {
		return RouteEntry{}, "", err
	}
	if !info.Active || info.OwnerID == "" {
		return RouteEntry{}, "postgres", ErrNoRoomOwner
	}
	entry := RouteEntry{
		RoomID:     roomID,
		OwnerID:    info.OwnerID,
		OwnerEpoch: info.OwnerEpoch,
		LeaseUntil: info.LeaseUntil,
	}
	if r.dir != nil {
		ttl := time.Until(info.LeaseUntil)
		if ttl <= 0 || ttl > r.ttl {
			ttl = r.ttl
		}
		_ = r.dir.SetRoomRoute(ctx, entry, ttl)
	}
	return entry, "postgres", nil
}
