//go:build dbtest || sessiontest

package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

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
func childEnv() []string {
	var env []string
	for _, v := range os.Environ() {
		key := strings.ToUpper(strings.SplitN(v, "=", 2)[0])
		if strings.HasPrefix(key, "LIVEMESH_") || strings.HasPrefix(key, "PG") {
			continue
		}
		env = append(env, v)
	}
	return env
}

func maintenance(t *testing.T, bin, dsn string, args ...string) *exec.Cmd {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 9*time.Second)
	t.Cleanup(cancel)
	cmd := exec.CommandContext(ctx, bin, append([]string{"room"}, args...)...)
	cmd.Env = append(childEnv(), "LIVEMESH_DATABASE_URL="+dsn)
	return cmd
}

func expectResult(t *testing.T, out []byte, err error, success bool, parts ...string) {
	t.Helper()
	if (err == nil) != success || bytes.Contains(out, []byte("READY")) {
		t.Fatalf("unexpected management exit (%v), success wanted: %v", err, success)
	}
	for _, part := range parts {
		if !bytes.Contains(out, []byte(part)) {
			t.Fatalf("missing management result %q", part)
		}
	}
}

func initProfile(t *testing.T, bin, dsn string) {
	t.Helper()
	out, err := maintenance(t, bin, dsn, "init").CombinedOutput()
	expectResult(t, out, err, true, "CREATED")
}
