// Package roomstore reads public profiles and handles offline maintenance.
package roomstore

import (
	"context"
	"errors"
	"math"
	"net/url"
	"time"

	"github.com/Hex4C59/live-mesh/server/internal/controlstore"
	"github.com/Hex4C59/live-mesh/server/internal/room"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const Budget = 5 * time.Second

var (
	ErrNotFound      = errors.New("ROOM_NOT_FOUND")
	errStorage       = errors.New("STORAGE_UNAVAILABLE")
	ErrUpdateUnknown = errors.New("UPDATE_UNKNOWN")
)

func connect(ctx context.Context, dsn string) (*pgx.Conn, error) {
	invalid := errors.New("INVALID_DATABASE_CONFIG")
	u, err := url.Parse(dsn)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") || u.Hostname() == "" || len(u.Path) < 2 || u.Fragment != "" {
		return nil, invalid
	}
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		return nil, invalid
	}
	c, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return nil, errStorage
	}
	return c, nil
}

func Init(ctx context.Context, dsn string) (bool, error) {
	c, err := connect(ctx, dsn)
	if err != nil {
		return false, err
	}
	defer c.Close(ctx)
	tx, err := c.Begin(ctx)
	if err != nil {
		return false, errStorage
	}
	defer tx.Rollback(ctx)
	_, err = tx.Exec(ctx, `CREATE TABLE IF NOT EXISTS room_profiles (
		room_id bigint PRIMARY KEY CHECK(room_id > 0),
		title text NOT NULL,
		owner_id text NOT NULL,
		profile_version bigint NOT NULL CHECK(profile_version > 0)
	)`)
	if err != nil {
		return false, errStorage
	}
	tag, err := tx.Exec(ctx, `INSERT INTO room_profiles (room_id, title, owner_id, profile_version)
  VALUES ($1, '晚间直播', 'A', 1) ON CONFLICT (room_id) DO NOTHING`, room.PresetID)
	if err != nil {
		return false, errStorage
	}
	if _, err := read(tx.QueryRow(ctx, selectProfile, room.PresetID)); err != nil {
		return false, err
	}
	if err := controlstore.InitTx(ctx, tx, room.PresetID); err != nil {
		return false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return false, errors.New("INIT_UNKNOWN")
	}
	return tag.RowsAffected() == 1, nil
}

const selectProfile = `SELECT room_id, title, owner_id, profile_version FROM room_profiles WHERE room_id = $1`

func read(row pgx.Row) (room.Profile, error) {
	var p room.Profile
	err := row.Scan(&p.ID, &p.Title, &p.Owner, &p.Version)
	if errors.Is(err, pgx.ErrNoRows) {
		return room.Profile{}, ErrNotFound
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "42P01" {
		return room.Profile{}, errors.New("PROFILE_NOT_INITIALIZED")
	}
	if err != nil {
		return room.Profile{}, errStorage
	}
	if !p.Valid() {
		return room.Profile{}, errors.New("INVALID_PROFILE")
	}
	return p, nil
}

// Load restricts the public projection to the preset room. Count only SQL attempts.
func Load(ctx context.Context, dsn string, id uint64, onQuery func()) (room.Profile, error) {
	if id > math.MaxInt64 {
		return room.Profile{}, ErrNotFound
	}
	c, err := connect(ctx, dsn)
	if err != nil {
		return room.Profile{}, err
	}
	defer c.Close(ctx)
	if onQuery != nil {
		onQuery()
	}
	return read(c.QueryRow(ctx, selectProfile+" AND room_id = $2", id, room.PresetID))
}

type Change struct {
	Version int64
	Updated bool
}

func Rename(ctx context.Context, dsn string, expected int64, title string) (Change, error) {
	if expected <= 0 {
		return Change{}, errors.New("INVALID_VERSION")
	}
	if !room.ValidTitle(title) {
		return Change{}, errors.New("INVALID_TITLE")
	}
	c, err := connect(ctx, dsn)
	if err != nil {
		return Change{}, err
	}
	defer c.Close(ctx)
	tx, err := c.Begin(ctx)
	if err != nil {
		return Change{}, errStorage
	}
	defer tx.Rollback(ctx)
	return rename(ctx, tx, expected, title)
}

func rename(ctx context.Context, tx pgx.Tx, expected int64, title string) (Change, error) {
	p, err := read(tx.QueryRow(ctx, selectProfile+" FOR UPDATE", room.PresetID))
	if err != nil {
		return Change{}, err
	}
	if p.Version != expected {
		return Change{}, errors.New("VERSION_CONFLICT")
	}
	if p.Title == title {
		return Change{Version: p.Version}, nil
	}
	if p.Version == math.MaxInt64 {
		return Change{}, errors.New("VERSION_EXHAUSTED")
	}
	var next int64
	err = tx.QueryRow(ctx, `UPDATE room_profiles SET title = $1, profile_version = profile_version + 1
  WHERE room_id = $2 AND profile_version = $3 RETURNING profile_version`, title, p.ID, expected).Scan(&next)
	if err != nil {
		return Change{}, errors.New("UPDATE_FAILED")
	}
	if err := tx.Commit(ctx); err != nil {
		var pgErr *pgconn.PgError
		if errors.Is(err, pgx.ErrTxCommitRollback) || (errors.As(err, &pgErr) && pgErr.Severity == "ERROR") {
			return Change{}, errors.New("UPDATE_FAILED")
		}
		// A transport failure after COMMIT does not tell us whether it succeeded.
		return Change{}, ErrUpdateUnknown
	}
	return Change{Version: next, Updated: true}, nil
}
