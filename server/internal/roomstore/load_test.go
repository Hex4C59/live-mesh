//go:build dbtest

package roomstore

import (
	"errors"
	"testing"
	"time"

	"github.com/Hex4C59/live-mesh/server/internal/testdb"
)

func TestLookupAC07AC08AC21AC23(t *testing.T) {
	dsn := testdb.New(t)
	ctx := t.Context()
	calls := 0
	load := func(id uint64, want string) {
		t.Helper()
		p, err := Load(ctx, dsn, id, func() { calls++ })
		if want == "" {
			if err != nil || p.ID != id || p.Version != 1 {
				t.Fatal("bad profile")
			}
			return
		}
		if err == nil || err.Error() != want || errors.Is(err, ErrNotFound) != (want == "ROOM_NOT_FOUND") {
			t.Fatalf("want %s got %v", want, err)
		}
	}
	load(1001, "PROFILE_NOT_INITIALIZED")
	if _, err := Init(ctx, dsn); err != nil {
		t.Fatal(err)
	}
	c := testdb.Connect(t, dsn)
	start := time.Now()
	for range 4 {
		load(1001, "")
	}
	t.Logf("direct: 4 statements in %s", time.Since(start))
	load(1002, "ROOM_NOT_FOUND")
	if _, err := c.Exec(ctx, "insert into room_profiles values (1002,'private','A',1);update room_profiles set title='' where room_id=1001"); err != nil {
		t.Fatal("seed failed")
	}
	load(1002, "ROOM_NOT_FOUND")
	load(1001, "INVALID_PROFILE")
	load(^uint64(0), "ROOM_NOT_FOUND")
	if calls != 8 {
		t.Fatalf("SQL count %d", calls)
	}
}
