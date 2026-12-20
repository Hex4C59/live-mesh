package interaction

import (
	"sync"
	"testing"
	"testing/synctest"
	"time"

	pb "github.com/Hex4C59/live-mesh/generated/go/client/v1"
)

func like(h *Hub, user string, n byte) string {
	m := h.members[user]
	id := make([]byte, 16)
	id[0] = n
	return h.SendLike(user, m.Endpoint, h.room, &pb.Like{LiveId: h.live, JoinedRevision: m.Joined, EventId: id})
}

func TestLikeReplayAC01AC09AC11(t *testing.T) {
	h := fixture()
	if send(h, "B", 1, "abc") != "CHAT_ACCEPTED" {
		t.Fatal("chat")
	}
	var wg sync.WaitGroup
	results := make(chan string, 10)
	for range 10 {
		wg.Go(func() { results <- like(h, "B", 1) })
	}
	wg.Wait()
	close(results)
	count := map[string]int{}
	for code := range results {
		count[code]++
	}
	if count["LIKE_ACCEPTED"] != 1 || count["LIKE_DUPLICATE"] != 9 || len(h.likes.items) != 1 {
		t.Fatal(count)
	}
	if like(h, "C", 1) != "LIKE_ACCEPTED" || send(h, "B", 1, "abc") != "CHAT_DUPLICATE" || send(h, "B", 1, "def") != "CHAT_EVENT_CONFLICT" {
		t.Fatal("cross-user or type")
	}
	if h.board.Expected() != 5 || h.total != 2 || h.contributions["B"] != 1 || h.contributions["C"] != 1 {
		t.Fatal("wrong contributions")
	}
}

func TestLikeHistoryAC10(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := fixture()
		go h.Run()
		defer h.Close()
		for n := range 12 {
			if n > 0 {
				time.Sleep(5 * time.Second)
			}
			for k := range 10 {
				for _, who := range []string{"B", "C"} {
					if code := like(h, who, byte(n*10+k)); code != "LIKE_ACCEPTED" {
						t.Fatalf("%d/%d %s", n, k, code)
					}
				}
			}
			synctest.Wait()
		}
		h.mu.Lock()
		size := len(h.likeHistory["B"]) + len(h.likeHistory["C"])
		h.mu.Unlock()
		if size != 240 {
			t.Fatal(size)
		}
		time.Sleep(time.Minute)
		synctest.Wait()
		h.mu.Lock()
		defer h.mu.Unlock()
		if len(h.likeHistory) != 0 || h.total != 240 || h.contributions["C"] != 120 {
			t.Fatal("idle cleanup")
		}
	})
}

func TestLikeWindowAC08AC09AC10AC11(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := fixture()
		check := func(k byte, want string) {
			t.Helper()
			if got := like(h, "B", k); got != want {
				t.Fatalf("%d got %s want %s", k, got, want)
			}
		}
		check(1, "LIKE_ACCEPTED")
		time.Sleep(time.Second)
		for n := byte(2); n <= 9; n++ {
			check(n, "LIKE_ACCEPTED")
		}
		time.Sleep(time.Second)
		results := make(chan string, 10)
		for n := range 10 {
			go func() { results <- like(h, "B", byte(n+10)) }()
		}
		if like(h, "C", 1) != "LIKE_ACCEPTED" {
			t.Fatal("C")
		}
		count := map[string]int{}
		for range 10 {
			count[<-results]++
		}
		if count["LIKE_ACCEPTED"] != 1 || count["LIKE_RATE_LIMITED"] != 9 {
			t.Fatal(count)
		}
		check(1, "LIKE_DUPLICATE")
		for n := range 3 {
			if send(h, "B", byte(n), "x") != "CHAT_ACCEPTED" {
				t.Fatal("chat quota")
			}
		}
		if send(h, "B", 4, "x") != "CHAT_RATE_LIMITED" {
			t.Fatal("chat limit")
		}
		h.Update("L1", nil)
		h.Update("L1", map[string]Member{"B": {Endpoint: &Endpoint{}, Joined: 4, Watching: true}})
		check(1, "LIKE_DUPLICATE")
		time.Sleep(3*time.Second - time.Nanosecond)
		check(20, "LIKE_RATE_LIMITED")
		time.Sleep(time.Nanosecond)
		check(20, "LIKE_ACCEPTED")
		check(21, "LIKE_RATE_LIMITED")
		time.Sleep(55*time.Second - time.Nanosecond)
		check(1, "LIKE_DUPLICATE")
		time.Sleep(time.Nanosecond)
		check(1, "LIKE_ACCEPTED")
		if h.total != 13 || h.contributions["B"] != 12 {
			t.Fatal(h.total, h.contributions)
		}
	})
}

func TestLikeBusyAC20AC23(t *testing.T) {
	h := fixture()
	if cap(h.likes.items) != 32 || cap(h.events.items) != 32 {
		t.Fatal("default capacity")
	}
	h.likes = newIngress(1)
	if like(h, "B", 1) != "LIKE_ACCEPTED" || like(h, "B", 2) != "LIKE_BUSY" || h.total != 1 || h.contributions["B"] != 1 {
		t.Fatal("admission")
	}
	h.events = newIngress(1)
	if send(h, "B", 1, "chat") != "CHAT_ACCEPTED" || send(h, "B", 2, "chat") != "CHAT_BUSY" {
		t.Fatal("chat queue")
	}
	h.likes.pop(time.Now())
	for k := byte(2); k <= 10; k++ {
		if got := like(h, "B", k); got != "LIKE_ACCEPTED" {
			t.Fatalf("charged refused event %d: %s", k, got)
		}
		h.likes.pop(time.Now())
	}
	if h.board.HeatExpected(time.Now()) != 13 || h.board.Expected() != 13 {
		t.Fatal("busy event scored", h.board.Expected())
	}
	if h.total != 10 || len(h.likes.items) != 0 {
		t.Fatal("deferred effect")
	}
}
