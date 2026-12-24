//go:build cachetest

package cluster

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"testing"
	"time"

	"github.com/Hex4C59/live-mesh/server/internal/controlstore"
	"github.com/Hex4C59/live-mesh/server/internal/testdb"
)

type stubLeaseReader struct {
	info controlstore.LeaseInfo
	err  error
}

func (s *stubLeaseReader) GetRoomLease(ctx context.Context, roomID uint64) (controlstore.LeaseInfo, error) {
	return s.info, s.err
}

func openTestDirectory(t *testing.T) *Directory {
	t.Helper()
	_, ns := testdb.Redis(t)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	dir := OpenDirectory(os.Getenv("LIVEMESH_TEST_REDIS_URL"), ns, log)
	if dir == nil {
		t.Fatalf("failed to open cluster directory")
	}
	t.Cleanup(dir.Close)
	return dir
}

func TestRedisRoomRouteAndPostgresFallbackAC78(t *testing.T) {
	ctx := t.Context()
	dir := openTestDirectory(t)
	now := time.Now().UTC()
	pg := &stubLeaseReader{
		info: controlstore.LeaseInfo{
			RoomID:     1001,
			OwnerID:    "I1",
			OwnerEpoch: 2,
			LeaseUntil: now.Add(5 * time.Second),
			Active:     true,
		},
	}
	router := NewRoomRouter(dir, pg, 5*time.Second)

	// 1. Cache miss -> falls back to Postgres and backfills Redis.
	entry, src, err := router.LookupOwner(ctx, 1001)
	if err != nil || src != "postgres" || entry.OwnerID != "I1" || entry.OwnerEpoch != 2 {
		t.Fatalf("miss lookup: entry=%+v src=%q err=%v", entry, src, err)
	}

	// 2. Subsequent lookup hits Redis.
	entry2, src2, err := router.LookupOwner(ctx, 1001)
	if err != nil || src2 != "redis" || entry2.OwnerID != "I1" || entry2.OwnerEpoch != 2 {
		t.Fatalf("hit lookup: entry=%+v src=%q err=%v", entry2, src2, err)
	}

	// 3. Stale lower epoch write cannot overwrite epoch=2 in Redis.
	if err := dir.SetRoomRoute(ctx, RouteEntry{RoomID: 1001, OwnerID: "I0", OwnerEpoch: 1, LeaseUntil: now.Add(5 * time.Second)}, 5*time.Second); err != nil {
		t.Fatalf("stale SetRoomRoute err=%v", err)
	}
	entry3, src3, err := router.LookupOwner(ctx, 1001)
	if err != nil || src3 != "redis" || entry3.OwnerID != "I1" || entry3.OwnerEpoch != 2 {
		t.Fatalf("stale write overwrote cache: entry=%+v src=%q err=%v", entry3, src3, err)
	}

	// 4. Owner changes in Postgres to I2 epoch=3; InvalidateAndLookup refreshes Redis.
	pg.info = controlstore.LeaseInfo{
		RoomID:     1001,
		OwnerID:    "I2",
		OwnerEpoch: 3,
		LeaseUntil: now.Add(5 * time.Second),
		Active:     true,
	}
	refreshed, err := router.InvalidateAndLookup(ctx, 1001, 2)
	if err != nil || refreshed.OwnerID != "I2" || refreshed.OwnerEpoch != 3 {
		t.Fatalf("invalidate lookup: entry=%+v err=%v", refreshed, err)
	}
	entry4, src4, err := router.LookupOwner(ctx, 1001)
	if err != nil || src4 != "redis" || entry4.OwnerID != "I2" || entry4.OwnerEpoch != 3 {
		t.Fatalf("post-refresh Redis hit: entry=%+v src=%q err=%v", entry4, src4, err)
	}

	// 5. Redis unavailable (nil directory) -> still resolves via Postgres.
	noRedisRouter := NewRoomRouter(nil, pg, 5*time.Second)
	entry5, src5, err := noRedisRouter.LookupOwner(ctx, 1001)
	if err != nil || src5 != "postgres" || entry5.OwnerID != "I2" || entry5.OwnerEpoch != 3 {
		t.Fatalf("no-redis fallback: entry=%+v src=%q err=%v", entry5, src5, err)
	}
}

func TestCrossGatewaySessionExclusivityAC79(t *testing.T) {
	ctx := t.Context()
	dir := openTestDirectory(t)

	// I1 acquires session for user A.
	ok, holder, err := dir.AcquireSession(ctx, "A", "I1", "sess-1", 400*time.Millisecond)
	if err != nil || !ok || holder != "I1" {
		t.Fatalf("I1 acquire: ok=%v holder=%q err=%v", ok, holder, err)
	}

	// I2 trying to acquire for user A is rejected while I1 is active.
	ok2, holder2, err := dir.AcquireSession(ctx, "A", "I2", "sess-2", 400*time.Millisecond)
	if err != nil || ok2 || holder2 != "I1" {
		t.Fatalf("I2 should be rejected with holder=I1, got ok=%v holder=%q err=%v", ok2, holder2, err)
	}

	// I2 cannot release I1's session.
	if err := dir.ReleaseSession(ctx, "A", "I2", "sess-2"); err != nil {
		t.Fatalf("I2 release err=%v", err)
	}
	if renewed, err := dir.RenewSession(ctx, "A", "I1", "sess-1", 400*time.Millisecond); err != nil || !renewed {
		t.Fatalf("I1 renew after I2 release attempt: renewed=%v err=%v", renewed, err)
	}

	// I1 releases -> I2 can now acquire.
	if err := dir.ReleaseSession(ctx, "A", "I1", "sess-1"); err != nil {
		t.Fatalf("I1 release err=%v", err)
	}
	ok3, holder3, err := dir.AcquireSession(ctx, "A", "I2", "sess-2", 250*time.Millisecond)
	if err != nil || !ok3 || holder3 != "I2" {
		t.Fatalf("I2 acquire after release: ok=%v holder=%q err=%v", ok3, holder3, err)
	}

	// Wait for I2 session TTL expiry -> I1 can re-acquire.
	time.Sleep(350 * time.Millisecond)
	ok4, holder4, err := dir.AcquireSession(ctx, "A", "I1", "sess-3", 400*time.Millisecond)
	if err != nil || !ok4 || holder4 != "I1" {
		t.Fatalf("I1 acquire after TTL expiry: ok=%v holder=%q err=%v", ok4, holder4, err)
	}

	// Gateway liveness heartbeat & expiry check.
	if err := dir.HeartbeatGateway(ctx, "I2", 200*time.Millisecond); err != nil {
		t.Fatalf("heartbeat err=%v", err)
	}
	alive, err := dir.IsGatewayAlive(ctx, "I2")
	if err != nil || !alive {
		t.Fatalf("expected I2 alive, got alive=%v err=%v", alive, err)
	}
	time.Sleep(300 * time.Millisecond)
	alive2, err := dir.IsGatewayAlive(ctx, "I2")
	if err != nil || alive2 {
		t.Fatalf("expected I2 expired, got alive=%v err=%v", alive2, err)
	}
	_ = errors.Is(ErrDirectoryUnavailable, ErrDirectoryUnavailable)
}
