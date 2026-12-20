//go:build dbtest

package roomstore

import (
	"context"
	"io"
	"testing"

	"github.com/Hex4C59/live-mesh/server/internal/room"
	"github.com/Hex4C59/live-mesh/server/internal/testdb"
	"github.com/jackc/pgx/v5"
)

// Inject the outcome at the commit boundary only. The row lock, update,
// rollback or commit, and subsequent reads run against real PostgreSQL.
type interruptedCommit struct {
	pgx.Tx
	rollback bool
}

func (tx interruptedCommit) Commit(ctx context.Context) error {
	if tx.rollback {
		if err := tx.Tx.Rollback(ctx); err != nil {
			return err
		}
		return pgx.ErrTxCommitRollback
	}
	if err := tx.Tx.Commit(ctx); err != nil {
		return err
	}
	return io.ErrUnexpectedEOF
}

func TestProfileLostCommitAC11(t *testing.T) {
	ctx := t.Context()
	dsn := testdb.New(t)
	if _, err := Init(ctx, dsn); err != nil {
		t.Fatal(err)
	}
	for _, rollback := range []bool{true, false} {
		tx, err := testdb.Connect(t, dsn).Begin(ctx)
		if err != nil {
			t.Fatal("begin failed")
		}
		defer tx.Rollback(ctx)
		_, err = rename(ctx, interruptedCommit{tx, rollback}, 1, "周末直播")
		want, title, version := "UPDATE_UNKNOWN", "周末直播", int64(2)
		if rollback {
			want, title, version = "UPDATE_FAILED", "晚间直播", 1
		}
		if err == nil || err.Error() != want {
			t.Errorf("wanted %s, got %v", want, err)
		}
		p, err := Load(ctx, dsn, room.PresetID, nil)
		if err != nil || p.Version != version || p.Title != title {
			t.Fatalf("unexpected persisted profile %+v, %v", p, err)
		}
	}
	if _, err := Rename(ctx, dsn, 1, "周末直播"); err == nil || err.Error() != "VERSION_CONFLICT" {
		t.Fatalf("replay: %v", err)
	}
	p, err := Load(ctx, dsn, room.PresetID, nil)
	if err != nil || p.Version != 2 {
		t.Fatal("replay changed record")
	}
}
