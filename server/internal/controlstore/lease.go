package controlstore

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

type leaseFenceCtxKey struct{}

func withLeaseFenceCtx(ctx context.Context, fence LeaseFence) context.Context {
	if fence.OwnerID == "" {
		return ctx
	}
	return context.WithValue(ctx, leaseFenceCtxKey{}, fence)
}

func leaseFenceFromCtx(ctx context.Context) LeaseFence {
	if v, ok := ctx.Value(leaseFenceCtxKey{}).(LeaseFence); ok {
		return v
	}
	return LeaseFence{}
}

// WithFence returns a shallow Store view bound to a fixed (owner_id, owner_epoch)
// lease fence sharing the same underlying PostgreSQL connection pool.
func (s *Store) WithFence(ownerID string, ownerEpoch int64) *Store {
	if s == nil {
		return nil
	}
	return &Store{
		pool:  s.pool,
		fence: LeaseFence{OwnerID: ownerID, OwnerEpoch: ownerEpoch},
	}
}

// SetLeaseFence updates the active fencing token on this Store handle.
func (s *Store) SetLeaseFence(ownerID string, ownerEpoch int64) {
	if s == nil {
		return
	}
	s.fenceMu.Lock()
	s.fence = LeaseFence{OwnerID: ownerID, OwnerEpoch: ownerEpoch}
	s.fenceMu.Unlock()
}

// ClearLeaseFence removes any active fencing token (restoring single-instance behavior).
func (s *Store) ClearLeaseFence() {
	if s == nil {
		return
	}
	s.fenceMu.Lock()
	s.fence = LeaseFence{}
	s.fenceMu.Unlock()
}

// LeaseFence returns the currently configured fencing token.
func (s *Store) LeaseFence() LeaseFence {
	if s == nil {
		return LeaseFence{}
	}
	s.fenceMu.RLock()
	f := s.fence
	s.fenceMu.RUnlock()
	return f
}

func (s *Store) beginWriteTx(ctx context.Context) (context.Context, pgx.Tx, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return ctx, nil, ErrControlUnavailable
	}
	return withLeaseFenceCtx(ctx, s.LeaseFence()), tx, nil
}

// checkFenceTx verifies inside a write transaction that the room lease still
// belongs to the fenced (owner_id, owner_epoch) and has not expired according
// to PostgreSQL server time NOW().
func checkFenceTx(ctx context.Context, tx pgx.Tx, roomID uint64) error {
	fence := leaseFenceFromCtx(ctx)
	if fence.OwnerID == "" {
		return nil
	}
	var ownerID string
	var ownerEpoch int64
	var leaseActive bool
	err := tx.QueryRow(ctx, `SELECT owner_id, owner_epoch, (lease_until > NOW())
		FROM room_controls WHERE room_id = $1 FOR UPDATE`, int64(roomID)).Scan(
		&ownerID, &ownerEpoch, &leaseActive,
	)
	if errors.Is(err, pgx.ErrNoRows) || isUndefinedTable(err) || isUndefinedColumn(err) {
		return ErrNotInitialized
	}
	if err != nil {
		return ErrControlUnavailable
	}
	if ownerID != fence.OwnerID || ownerEpoch != fence.OwnerEpoch || !leaseActive {
		return ErrLeaseLost
	}
	return nil
}

// AcquireRoomLease attempts to atomically acquire or take over the room lease
// when the room is unowned or its previous lease has expired (AC-75).
// On success, owner_epoch is incremented by 1 and Acquired is true.
// If another instance currently holds an active lease, Acquired is false and
// the returned LeaseInfo identifies the current owner and epoch.
func (s *Store) AcquireRoomLease(ctx context.Context, roomID uint64, ownerID string, ttl time.Duration) (LeaseInfo, error) {
	if ownerID == "" || ttl <= 0 {
		return LeaseInfo{}, ErrInvalidConfig
	}
	ttlMs := ttl.Milliseconds()
	if ttlMs <= 0 {
		ttlMs = 1
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return LeaseInfo{}, ErrStorageUnavailable
	}
	defer tx.Rollback(ctx)

	var info LeaseInfo
	info.RoomID = roomID
	err = tx.QueryRow(ctx, `UPDATE room_controls
		SET owner_id = $2,
		    owner_epoch = owner_epoch + 1,
		    lease_until = NOW() + ($3 * INTERVAL '1 millisecond')
		WHERE room_id = $1
		  AND (owner_id = '' OR lease_until <= NOW())
		RETURNING owner_id, owner_epoch, lease_until, control_version`,
		int64(roomID), ownerID, ttlMs,
	).Scan(&info.OwnerID, &info.OwnerEpoch, &info.LeaseUntil, &info.ControlVersion)
	if err == nil {
		if err := commitTx(ctx, tx); err != nil {
			return LeaseInfo{}, err
		}
		info.Acquired = true
		info.Active = true
		return info, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		if isUndefinedTable(err) || isUndefinedColumn(err) {
			return LeaseInfo{}, ErrNotInitialized
		}
		return LeaseInfo{}, ErrStorageUnavailable
	}

	// Someone else currently holds an active lease (or room row does not exist).
	err = tx.QueryRow(ctx, `SELECT owner_id, owner_epoch, lease_until, control_version, (owner_id <> '' AND lease_until > NOW())
		FROM room_controls WHERE room_id = $1`, int64(roomID)).Scan(
		&info.OwnerID, &info.OwnerEpoch, &info.LeaseUntil, &info.ControlVersion, &info.Active,
	)
	if errors.Is(err, pgx.ErrNoRows) || isUndefinedTable(err) || isUndefinedColumn(err) {
		return LeaseInfo{}, ErrNotInitialized
	}
	if err != nil {
		return LeaseInfo{}, ErrStorageUnavailable
	}
	info.Acquired = false
	return info, nil
}

// RenewRoomLease extends lease_until for the active (ownerID, ownerEpoch).
// Returns ErrLeaseLost if the lease has expired or been taken over (AC-75, AC-77).
func (s *Store) RenewRoomLease(ctx context.Context, roomID uint64, ownerID string, ownerEpoch int64, ttl time.Duration) (time.Time, error) {
	if ownerID == "" || ownerEpoch <= 0 || ttl <= 0 {
		return time.Time{}, ErrInvalidConfig
	}
	ttlMs := ttl.Milliseconds()
	if ttlMs <= 0 {
		ttlMs = 1
	}
	var leaseUntil time.Time
	err := s.pool.QueryRow(ctx, `UPDATE room_controls
		SET lease_until = NOW() + ($4 * INTERVAL '1 millisecond')
		WHERE room_id = $1
		  AND owner_id = $2
		  AND owner_epoch = $3
		  AND lease_until > NOW()
		RETURNING lease_until`,
		int64(roomID), ownerID, ownerEpoch, ttlMs,
	).Scan(&leaseUntil)
	if errors.Is(err, pgx.ErrNoRows) {
		return time.Time{}, ErrLeaseLost
	}
	if isUndefinedTable(err) || isUndefinedColumn(err) {
		return time.Time{}, ErrNotInitialized
	}
	if err != nil {
		return time.Time{}, ErrStorageUnavailable
	}
	return leaseUntil, nil
}

// ReleaseRoomLease voluntarily clears owner_id and expires lease_until during
// graceful shutdown while preserving owner_epoch (monotonically increasing).
func (s *Store) ReleaseRoomLease(ctx context.Context, roomID uint64, ownerID string, ownerEpoch int64) error {
	if ownerID == "" || ownerEpoch <= 0 {
		return nil
	}
	_, err := s.pool.Exec(ctx, `UPDATE room_controls
		SET owner_id = '',
		    lease_until = TIMESTAMPTZ 'epoch'
		WHERE room_id = $1
		  AND owner_id = $2
		  AND owner_epoch = $3`,
		int64(roomID), ownerID, ownerEpoch,
	)
	if err != nil {
		return ErrStorageUnavailable
	}
	return nil
}

// GetRoomLease returns the authoritative lease state from PostgreSQL.
func (s *Store) GetRoomLease(ctx context.Context, roomID uint64) (LeaseInfo, error) {
	var info LeaseInfo
	info.RoomID = roomID
	err := s.pool.QueryRow(ctx, `SELECT owner_id, owner_epoch, lease_until, control_version, (owner_id <> '' AND lease_until > NOW())
		FROM room_controls WHERE room_id = $1`, int64(roomID)).Scan(
		&info.OwnerID, &info.OwnerEpoch, &info.LeaseUntil, &info.ControlVersion, &info.Active,
	)
	if errors.Is(err, pgx.ErrNoRows) || isUndefinedTable(err) || isUndefinedColumn(err) {
		return LeaseInfo{}, ErrNotInitialized
	}
	if err != nil {
		return LeaseInfo{}, ErrStorageUnavailable
	}
	if !info.Active {
		info.OwnerID = ""
	}
	return info, nil
}
