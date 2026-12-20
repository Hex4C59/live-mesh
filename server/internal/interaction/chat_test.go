package interaction

import (
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	pb "github.com/Hex4C59/live-mesh/generated/go/client/v1"
)

func TestTextAC06(t *testing.T) {
	for _, s := range []string{strings.Repeat("好", 100), strings.Repeat("a", 292) + " 你好!", "  👋  "} {
		if !validText(s) {
			t.Errorf("rejected %q", s)
		}
	}
	for _, s := range []string{"", " \u3000", "abc\t", "a\n", "\x1b[0m", "ok\u2028", "hi\u2029", "a\x80", strings.Repeat("好", 100) + "a"} {
		if validText(s) {
			t.Errorf("accepted %q", s)
		}
	}
}

func send(h *Hub, user string, n byte, s string) string {
	id := make([]byte, 16)
	id[0] = n
	m := h.members[user]
	return h.SendChat(user, m.Endpoint, h.room, &pb.SendChat{JoinedRevision: m.Joined, LiveId: h.live, EventId: id, Text: s})
}

func fixture() *Hub {
	h := New(1001, nil)
	h.Update("L1", map[string]Member{
		"B": {Endpoint: &Endpoint{}, Joined: 2, Watching: true},
		"C": {Endpoint: &Endpoint{}, Joined: 3, Watching: true},
	})
	return h
}

func TestReplayAC07AC08AC09(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := fixture()
		check := func(want string, n byte, text string) {
			t.Helper()
			if got := send(h, "B", n, text); got != want {
				t.Fatalf("want %s got %s", want, got)
			}
		}
		for _, bad := range []string{"", "\n", strings.Repeat("a", 301)} {
			check("INVALID_CHAT_TEXT", 1, bad)
		}
		check("CHAT_ACCEPTED", 1, "好")
		time.Sleep(time.Second)
		check("CHAT_ACCEPTED", 2, "好")
		time.Sleep(time.Second)
		var wg sync.WaitGroup
		got := make(chan string, 10)
		for x := range 10 {
			wg.Go(func() { got <- send(h, "B", byte(x+3), "x") })
		}
		wg.Wait()
		close(got)
		counts := map[string]int{}
		for v := range got {
			counts[v]++
		}
		if counts["CHAT_ACCEPTED"] != 1 || counts["CHAT_RATE_LIMITED"] != 9 {
			t.Fatal(counts)
		}
		check("CHAT_DUPLICATE", 1, "好")
		check("CHAT_EVENT_CONFLICT", 1, "改")
		if send(h, "C", 1, "好") != "CHAT_ACCEPTED" {
			t.Fatal("cross user")
		}
		time.Sleep(3*time.Second - time.Nanosecond)
		check("CHAT_RATE_LIMITED", 15, "x")
		time.Sleep(time.Nanosecond)
		check("CHAT_ACCEPTED", 15, "x")
		check("CHAT_RATE_LIMITED", 16, "x")
		time.Sleep(55*time.Second - time.Nanosecond)
		check("CHAT_DUPLICATE", 1, "好")
		time.Sleep(time.Nanosecond)
		check("CHAT_ACCEPTED", 1, "好")
		if len(h.events.items) != 6 {
			t.Fatal("wrong accepted count", len(h.events.items))
		}
	})
}

func TestConcurrentReplayAC08(t *testing.T) {
	h := fixture()
	var wg sync.WaitGroup
	ch := make(chan string, 10)
	for range 10 {
		wg.Go(func() { ch <- send(h, "B", 1, "one") })
	}
	wg.Wait()
	close(ch)
	counts := map[string]int{}
	for c := range ch {
		counts[c]++
	}
	if counts["CHAT_ACCEPTED"] != 1 || counts["CHAT_DUPLICATE"] != 9 || len(h.events.items) != 1 {
		t.Fatal(counts)
	}
}

func TestHotIngressIsolationAC09AC12(t *testing.T) {
	h := fixture()
	send(h, "B", 1, "old")
	like(h, "B", 1)
	h.Update("", nil)
	if len(h.events.items) != 0 || len(h.likes.items) != 0 {
		t.Fatal("closed live still occupies new ingress capacity")
	}
}

func TestIngressAgeAC09(t *testing.T) {
	q := newIngress(32)
	start := time.Now()
	for n := range 32 {
		if !q.push(event{at: start.Add(time.Duration(n) * time.Millisecond), size: 3}) {
			t.Fatal(n)
		}
	}
	now := start.Add(200 * time.Millisecond)
	if q.push(event{}) || q.bytes != 96 || q.full != 1 || q.age(now) != 200*time.Millisecond {
		t.Fatal("bad full queue")
	}
	q.pop(now)
	if q.bytes != 93 || q.age(now) != 199*time.Millisecond {
		t.Fatal("incorrect head")
	}
	q.reset(now)
	if q.bytes != 0 || q.age(now) != 0 || q.peakCount != 32 || q.peakBytes != 96 || q.maxWait != 200*time.Millisecond {
		t.Fatal("bad summary")
	}
}

func TestBusyAC22(t *testing.T) {
	h := fixture()
	if cap(h.events.items) != 32 {
		t.Fatal(cap(h.events.items))
	}
	h.events = newIngress(1)
	if send(h, "B", 1, "a") != "CHAT_ACCEPTED" || send(h, "B", 2, "b") != "CHAT_BUSY" {
		t.Fatal("admission")
	}
	h.events.pop(time.Now())
	if send(h, "B", 2, "b") != "CHAT_ACCEPTED" {
		t.Fatal("retry")
	}
	h.events.pop(time.Now())
	if send(h, "B", 3, "c") != "CHAT_ACCEPTED" {
		t.Fatal("busy charged")
	}
}
