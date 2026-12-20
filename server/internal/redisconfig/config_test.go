package redisconfig

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
	"time"
)

func TestIndependentPoolsAC20AC22(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&buf, nil))
	for _, url := range []string{"", "http://localhost", "redis://:mysecret@localhost?q=1"} {
		if Open(url, "my_demo", "rank", log, 100*time.Millisecond, 4) != nil {
			t.Fatal("accepted invalid config")
		}
	}
	if strings.Contains(buf.String(), "mysecret") {
		t.Fatal("leaked secret")
	}
	a := Open("redis://127.0.0.1:1", "demo", "profile", log, time.Second, 0)
	b := Open("redis://127.0.0.1:1", "demo", "rank", log, 100*time.Millisecond, 4)
	if a == nil || b == nil || a == b || b.Options().PoolSize != 4 || a.Options().ReadTimeout != time.Second || b.Options().ReadTimeout != 100*time.Millisecond {
		t.Fatal("not isolated")
	}
	a.Close()
	b.Close()
}
