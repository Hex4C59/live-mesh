package interaction

import (
	"testing"
	"testing/synctest"
	"time"
)

func TestHeatWindowAC03AC04(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := fixture()
		start := time.Now().Truncate(time.Minute).Add(time.Minute)
		time.Sleep(time.Until(start) - time.Millisecond)
		if send(h, "B", 1, "before") != "CHAT_ACCEPTED" {
			t.Fatal("chat")
		}
		if h.board.HeatExpected(time.Now()) != 3 {
			t.Fatal("missing minute contribution")
		}
		time.Sleep(time.Millisecond)
		if send(h, "B", 1, "before") != "CHAT_DUPLICATE" || h.board.HeatExpected(start) != 0 {
			t.Fatal("cross-window replay")
		}
		if like(h, "C", 1) != "LIKE_ACCEPTED" || h.board.HeatExpected(start) != 1 || h.board.Expected() != 4 {
			t.Fatal("cross-minute accounting")
		}
		time.Sleep(time.Minute - time.Millisecond)
		if like(h, "C", 1) != "LIKE_DUPLICATE" {
			t.Fatal("early expiry")
		}
		time.Sleep(time.Millisecond)
		if like(h, "C", 1) != "LIKE_ACCEPTED" || h.board.HeatExpected(time.Now()) != 1 || h.board.Expected() != 5 {
			t.Fatal("retention")
		}
	})
}

func TestRankIdentityAC11AC12(t *testing.T) {
	h := fixture()
	first := h.board.ID
	h.Update("L1", nil)
	if first.Instance == "" || first.Live != "L1" || first.Room != 1001 || h.board.ID != first {
		t.Fatal("binding lost")
	}
	h.Update("", nil)
	if h.board != nil {
		t.Fatal("retained old board")
	}
	h.Update("L2", nil)
	if h.board.ID.Instance == first.Instance || fixture().board.ID.Instance == first.Instance {
		t.Fatal("score key reused")
	}
}

func TestRankAdmissionAC01AC02AC03AC04AC07(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := fixture()
		b, c := h.members["B"], h.members["C"]
		host := Member{Host: true, Joined: 1, Endpoint: &Endpoint{}}
		h.Update("L1", map[string]Member{"A": host, "B": b, "C": c})
		if send(h, "A", 1, "host") != "CHAT_ACCEPTED" || like(h, "A", 1) != "VIEWER_REQUIRED" {
			t.Fatal("host")
		}
		if send(h, "B", 1, "hello") != "CHAT_ACCEPTED" || send(h, "B", 1, "changed") != "CHAT_EVENT_CONFLICT" {
			t.Fatal("chat")
		}
		for n := range 5 {
			like(h, "C", byte(n))
		}
		for n := range 2 {
			like(h, "B", byte(n))
		}
		send(h, "B", 1, "hello")
		like(h, "B", 1)
		if h.board.HeatExpected(time.Now()) != 10 {
			t.Fatal("missing audience heat")
		}
		if h.board.Expected() != 10 {
			t.Fatal(h.board.Expected())
		}
		access, code := h.Rank("B", b.Endpoint, 1001, "L1", 2)
		if code != "" || access.Board != h.board {
			t.Fatal(code)
		}
		h.Update("L1", map[string]Member{"A": host, "C": c})
		select {
		case <-access.Invalid:
		default:
			t.Fatal("stale")
		}
		b.Watching = false
		b.Joined = 5
		h.Update("L1", map[string]Member{"B": b})
		if _, code := h.Rank("B", b.Endpoint, 1001, "L1", 5); code != "" {
			t.Fatal("waiting observer", code)
		}
		if like(h, "B", 1) != "WATCH_REQUIRED" || h.board.Expected() != 10 {
			t.Fatal("denied")
		}
		b.Watching = true
		h.Update("L1", map[string]Member{"B": b})
		if like(h, "B", 1) != "LIKE_DUPLICATE" {
			t.Fatal("replay")
		}
		time.Sleep(time.Minute)
		if like(h, "B", 1) != "LIKE_ACCEPTED" || h.board.Expected() != 11 {
			t.Fatal("expiry")
		}
	})
}
