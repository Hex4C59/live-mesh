//go:build dbtest || sessiontest || cachetest || rtc_it

package testdb

import (
	"context"
	"crypto/rand"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// Each test owns one empty namespace, independent of the demo database.
func New(t *testing.T) string {
	t.Helper()
	u, err := url.Parse(os.Getenv("LIVEMESH_TEST_DATABASE_URL"))
	if err != nil || u.Hostname() != "127.0.0.1" || u.Path == "" || u.Path == "/" || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
		t.Fatal("LIVEMESH_TEST_DATABASE_URL must name a dedicated local test database on 127.0.0.1")
	}
	c := Connect(t, u.String())
	name := "lm_" + strings.ToLower(rand.Text())
	schema := pgx.Identifier{name}.Sanitize()
	if _, err = c.Exec(t.Context(), "CREATE SCHEMA "+schema); err != nil {
		t.Fatal("cannot create test schema")
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := c.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE"); err != nil {
			t.Error("cannot release test schema")
		}
	})
	q := u.Query()
	q.Set("search_path", name)
	u.RawQuery = q.Encode()
	return u.String()
}

func Connect(t *testing.T, dsn string) *pgx.Conn {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	c, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal("cannot connect to isolated PostgreSQL")
	}
	t.Cleanup(func() { c.Close(context.Background()) })
	return c
}
