//go:build cachetest

package roomquery

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Hex4C59/live-mesh/server/internal/room"
	"github.com/Hex4C59/live-mesh/server/internal/roomstore"
	"github.com/Hex4C59/live-mesh/server/internal/testdb"
)

// Each child uses its own Reader. The parent releases both only after both
// have entered their first database read, before either can populate Redis.
func TestProcessReadsAC10AC11AC23(t *testing.T) {
	if dsn := os.Getenv("LM_QUERY_CHILD_DSN"); dsn != "" {
		runChild(t, dsn)
		return
	}
	dsn, c := fixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 18*time.Second)
	defer cancel()
	db := testdb.Connect(t, dsn)
	// Count rows examined by the real PostgreSQL query, independent of application logs.
	if _, err := db.Exec(ctx, `ALTER TABLE room_profiles RENAME TO originals;
 CREATE SEQUENCE reads; CREATE VIEW room_profiles AS SELECT room_id,
 title || left(nextval('reads')::text,0) AS title, owner_id, profile_version FROM originals`); err != nil {
		t.Fatal("counter fixture")
	}
	type child struct {
		cmd *exec.Cmd
		out *bufio.Scanner
		in  io.WriteCloser
	}
	launch := func(mode string) child {
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestProcessReadsAC10AC11AC23$")
		cmd.Env = append(os.Environ(), "LM_QUERY_CHILD_DSN="+dsn, "LM_QUERY_MODE="+mode, "LM_QUERY_NS="+strings.Split(c.prefix, ":")[0])
		in, _ := cmd.StdinPipe()
		out, _ := cmd.StdoutPipe()
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			in.Close()
			if cmd.ProcessState == nil {
				cmd.Process.Kill()
				cmd.Wait()
			}
		})
		return child{cmd, bufio.NewScanner(out), in}
	}
	wait := func(p child, want string) {
		if !p.out.Scan() || p.out.Text() != want {
			t.Fatalf("wanted %s: %q", want, p.out.Text())
		}
	}
	finish := func(p child, want string) {
		wait(p, want)
		t.Log(p.cmd.Process.Pid, want)
		for p.out.Scan() {
		}
		if err := p.cmd.Wait(); err != nil {
			t.Fatal(err)
		}
	}
	a, b := launch("a"), launch("b")
	for _, p := range []child{a, b} {
		wait(p, "ready")
	}
	for _, p := range []child{a, b} {
		fmt.Fprintln(p.in, "start")
	}
	for _, p := range []child{a, b} {
		wait(p, "miss")
	}
	for _, p := range []child{a, b} {
		fmt.Fprintln(p.in, "go")
	}
	finish(a, "1001=1 1002=1")
	finish(b, "1001=1 1002=0")
	finish(launch("warm"), "1001=0 1002=0")
	// Both child processes have two occupied origin slots at the barrier.
	left, right := launch("budget"), launch("budget")
	for _, p := range []child{left, right} {
		wait(p, "active=2")
	}
	for _, p := range []child{left, right} {
		fmt.Fprintln(p.in, "release")
	}
	for _, p := range []child{left, right} {
		finish(p, "starts=8")
	}
	var reads int
	if err := db.QueryRow(ctx, "select last_value from reads").Scan(&reads); err != nil || reads != 2 {
		t.Fatalf("database reads %d", reads)
	}
}

func runChild(t *testing.T, dsn string) {
	mode := os.Getenv("LM_QUERY_MODE")
	log := slog.New(slog.DiscardHandler)
	c := OpenCache(os.Getenv("LIVEMESH_TEST_REDIS_URL"), os.Getenv("LM_QUERY_NS"), log)
	defer c.Close()
	var logs bytes.Buffer
	r := testReader(t, dsn, c, &logs)
	in := bufio.NewScanner(os.Stdin)
	pause := func(s string) {
		fmt.Println(s)
		if !in.Scan() {
			t.Fatal("parent gone")
		}
	}
	if mode == "budget" {
		measureLimits(t, pause)
		return
	}
	var once sync.Once
	r.load = func(ctx context.Context, id uint64, sql func()) (room.Profile, error) {
		if mode != "warm" && id == 1001 {
			once.Do(func() { pause("miss") })
		}
		return roomstore.Load(ctx, dsn, id, sql)
	}
	if mode != "warm" {
		pause("ready")
	}
	const n = 8
	success := make(chan bool, n)
	for range n {
		go func() { p, code := r.Get(t.Context(), 1001); success <- code == "" && p == profile(1) }()
	}
	for range n {
		if !<-success {
			t.Fatal("child result")
		}
	}
	count := strings.Count(logs.String(), `"sql":1`)
	if mode == "a" {
		if _, code := r.Get(t.Context(), 1002); code != "ROOM_NOT_FOUND" {
			t.Fatal("other room")
		}
	}
	total := strings.Count(logs.String(), `"sql":1`)
	if mode != "warm" && !strings.Contains(logs.String(), "profile wait") {
		t.Fatal("no coalesced reads")
	}
	if mode == "warm" && !strings.Contains(logs.String(), `"source":"l2"`) {
		t.Fatal("no Redis hit")
	}
	fmt.Printf("1001=%d 1002=%d\n", count, total-count)
}

func measureLimits(t *testing.T, pause func(string)) {
	r := reader(t)
	start := time.Now()
	r.now = func() time.Time { return start }
	arrived, release := make(chan struct{}, 2), make(chan struct{})
	attempts := 0
	var mu sync.Mutex
	r.load = func(ctx context.Context, id uint64, sql func()) (room.Profile, error) {
		mu.Lock()
		attempts++
		mu.Unlock()
		if id < 1004 {
			arrived <- struct{}{}
			<-release
		}
		return room.Profile{}, roomstore.ErrNotFound
	}
	done := make(chan string, 2)
	for id := uint64(1002); id < 1004; id++ {
		go func() { _, code := r.Get(t.Context(), id); done <- code }()
	}
	<-arrived
	<-arrived
	if _, code := r.Get(t.Context(), 2000); code != "ROOM_BUSY" {
		t.Fatal("third concurrent admission")
	}
	pause("active=2")
	close(release)
	for range 2 {
		if <-done != "ROOM_NOT_FOUND" {
			t.Fatal("read timeout")
		}
	}
	for id := uint64(1004); id < 1010; id++ {
		if _, code := r.Get(t.Context(), id); code != "ROOM_NOT_FOUND" {
			t.Fatal("unexpected limit")
		}
	}
	if _, code := r.Get(t.Context(), 1010); code != "ROOM_BUSY" {
		t.Fatal("ninth grant")
	}
	fmt.Printf("starts=%d\n", attempts)
}
