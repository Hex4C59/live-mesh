//go:build cachetest

package interaction

import (
	"log/slog"
	"os"
	"testing"
	"time"

	pb "github.com/Hex4C59/live-mesh/generated/go/client/v1"
	"github.com/Hex4C59/live-mesh/server/internal/ranking"
	"github.com/Hex4C59/live-mesh/server/internal/testdb"
)

// Stall after the first successful deliveries. C misses only the second viewer chat.
func TestHotBothAC16(t *testing.T) {
	if remaining := time.Until(time.Now().Truncate(time.Minute).Add(time.Minute)); remaining < 9*time.Second {
		time.Sleep(remaining + 5*time.Millisecond)
	}
	ctx := t.Context()
	_, ns := testdb.Redis(t)
	log := slog.New(slog.DiscardHandler)
	p := ranking.Open(os.Getenv("LIVEMESH_TEST_REDIS_URL"), ns, log)
	heat := ranking.OpenHeat(os.Getenv("LIVEMESH_TEST_REDIS_URL"), ns, log)
	defer p.Close()
	defer heat.Close()
	s := ranking.New(p, heat, log)
	h := New(1001, s)
	gate := make(chan struct{})
	levels := make(chan uint32, 10)
	received := make(chan *pb.InteractionBatch, 8)
	missed := make(chan uint64, 1)
	viewer := &Endpoint{Deliver: func(b *pb.InteractionBatch, _ <-chan struct{}) {
		if len(b.Chats) > 0 && b.Chats[0].Text == "two" {
			missed <- b.BatchId
			return
		}
		received <- b
	}}
	host := &Endpoint{NotifyPressure: func(m *pb.DegradationChanged, _ <-chan struct{}) { levels <- m.GetLevel() }}
	// Block the next source batch after C, outside the admission mutex.
	h.Update("L1", map[string]Member{
		"A":    {Endpoint: host, Host: true, Joined: 1},
		"B":    {Endpoint: &Endpoint{}, Watching: true, Joined: 2},
		"C":    {Endpoint: viewer, Watching: true, Joined: 3},
		"last": {Endpoint: &Endpoint{Deliver: func(*pb.InteractionBatch, <-chan struct{}) {}}, Ready: gate, Joined: 4},
	})
	go h.Run()
	defer h.Close()
	expectLevel := func(want uint32) {
		t.Helper()
		select {
		case got := <-levels:
			if got != want {
				t.Fatalf("level %d, want %d", got, want)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("missing level %d", want)
		}
	}
	receive := func() *pb.InteractionBatch {
		t.Helper()
		select {
		case b := <-received:
			return b
		case <-time.After(time.Second):
			t.Fatal("missing broadcast")
			return nil
		}
	}
	check := func(got, want string) {
		t.Helper()
		if got != want {
			t.Fatalf("got %s, want %s", got, want)
		}
	}
	check(send(h, "B", 1, "one"), "CHAT_ACCEPTED")
	check(like(h, "B", 1), "LIKE_ACCEPTED")
	first, second := receive(), receive()
	if first.GetLikes() != nil {
		first, second = second, first
	}
	if len(first.Chats) != 1 || first.Chats[0].Text != "one" || second.GetLikes().GetTotal() != 1 {
		t.Fatal("initial delivery")
	}
	check(send(h, "B", 1, "one"), "CHAT_DUPLICATE")
	check(like(h, "B", 1), "LIKE_DUPLICATE")
	check(send(h, "A", 1, "host"), "CHAT_ACCEPTED")
	expectLevel(1)
	expectLevel(2)
	check(send(h, "B", 2, "two"), "CHAT_ACCEPTED")
	check(like(h, "B", 2), "LIKE_BUSY")
	expectLevel(3)
	check(send(h, "C", 1, "blocked"), "CHAT_BUSY")
	check(like(h, "C", 1), "LIKE_BUSY")
	close(gate)
	if hostChat := receive(); len(hostChat.Chats) != 1 || hostChat.Chats[0].UserId != "A" {
		t.Fatal("host batch")
	}
	select {
	case id := <-missed:
		if id != 3 {
			t.Fatal("wrong dropped batch")
		}
	case <-time.After(time.Second):
		t.Fatal("no drop")
	}
	expectLevel(2)
	expectLevel(1)
	expectLevel(0)
	start := time.Now()
	check(like(h, "B", 2), "LIKE_ACCEPTED")
	if receive().GetLikes().GetTotal() != 2 {
		t.Fatal("wrong cumulative likes after recovery")
	}
	if h.total != 2 || h.board.Expected() != 8 || h.board.HeatExpected(start) != 8 || h.events.limited != 1 || h.likes.limited != 2 {
		t.Fatal("accepted counts")
	}
	for time.Since(start) < time.Second {
		r, e := h.board.Read(ctx, "B", 10)
		v, err := s.Hot(ctx, 10)
		if e == nil && err == nil && len(r.Top) == 1 && r.Top[0].User == "B" && r.Top[0].Score == 8 && len(v.Top) == 1 && v.Top[0].Score == 8 && v.Top[0].Live == "L1" {
			t.Logf("B=8, C=0, heat=8, likes=2 after %s", time.Since(start))
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("both targets must become visible within one second")
}
