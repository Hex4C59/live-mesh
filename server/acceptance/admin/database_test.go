//go:build dbtest || sessiontest

package admin

import (
	"testing"

	"github.com/Hex4C59/live-mesh/server/internal/testdb"
)

func TestProfileIsolation(t *testing.T) {
	a, b := testdb.New(t), testdb.New(t)
	c := testdb.Connect(t, a)
	if _, err := c.Exec(t.Context(), "CREATE TABLE probe (id integer); INSERT INTO probe VALUES (42)"); err != nil {
		t.Fatal("cannot write test schema")
	}
	var value int
	if err := testdb.Connect(t, a).QueryRow(t.Context(), "SELECT id FROM probe").Scan(&value); err != nil || value != 42 {
		t.Fatal("record not visible in same schema")
	}
	var missing bool
	if err := testdb.Connect(t, b).QueryRow(t.Context(), "SELECT to_regclass('probe') IS NULL").Scan(&missing); err != nil || !missing {
		t.Fatal("schemas not isolated")
	}
}

// Construct a clean child environment. Database access belongs to the server only.
