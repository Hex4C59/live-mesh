package interaction

import (
	"bytes"
	pb "github.com/Hex4C59/live-mesh/generated/go/client/v1"
	"log/slog"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// Stall a source worker before it hands off a batch. No socket is blocked.
func stalled(t *testing.T, likes bool) *Hub {
	h := fixture()
	block := make(chan struct{})
	m := h.members["B"]
	m.Ready = block
	m.Deliver = (&batches{}).collect
	h.members["B"] = m
	go h.Run()
	synctest.Wait()
	if likes {
		like(h, "B", 1)
	} else {
		send(h, "B", 1, "first")
	}
	time.Sleep(100 * time.Millisecond)
	synctest.Wait()
	if likes {
		like(h, "B", 2)
	} else {
		send(h, "B", 2, "queued")
	}
	synctest.Wait()
	return h
}

func TestHotJoinedAC17(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := stalled(t, false)
		defer h.Close()
		time.Sleep(850 * time.Millisecond)
		synctest.Wait()
		ready := make(chan struct{})
		got := make(chan *pb.DegradationChanged, 2)
		late := Member{Endpoint: &Endpoint{NotifyPressure: func(s *pb.DegradationChanged, _ <-chan struct{}) { got <- s }}, Joined: 8, Ready: ready}
		cut := h.Update("L1", map[string]Member{"B": h.members["B"], "C": late})
		if cut.Level != 2 || cut.Revision == 0 || h.Current().Revision != cut.Revision {
			t.Fatal("missing join protection")
		}
		synctest.Wait()
		if len(got) != 0 {
			t.Fatal("before Joined")
		}
		close(ready)
		synctest.Wait()
		if len(got) != 1 {
			t.Fatal("missing initial status")
		}
		if m := <-got; m.GetLevel() != 2 || m.JoinedRevision != 8 {
			t.Fatal(m)
		}
		h.Update("", nil)
		time.Sleep(time.Second)
		synctest.Wait()
		if len(got) != 0 {
			t.Fatal("old notice")
		}
	})
}

func TestHotObserveAC09AC10(t *testing.T) {
	for _, likes := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			h := stalled(t, likes)
			time.Sleep(2 * time.Second)
			synctest.Wait()
			h.Close()
			var buf bytes.Buffer
			h.Report(slog.New(slog.NewTextHandler(&buf, nil)))
			want := "level_1=1 level_2=1 level_3=1"
			if likes {
				want = "level_1=1 level_2=1 level_3=0"
			}
			if !strings.Contains(buf.String(), want) {
				t.Fatal("missing expected transitions", buf.String())
			}
		})
	}
}
func TestHotCooldownIdentityAC13(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := fixture()
		h.pressure.level = coolRank
		if h.ReadDelay("B", Personal, h.members["B"].invalid) != 0 || h.ReadDelay("B", Heat, nil) != 0 {
			t.Fatal("independent first queries")
		}
		h.Update("L1", nil)
		time.Sleep(time.Millisecond)
		if got := h.ReadDelay("B", Heat, nil); got != 999*time.Millisecond {
			t.Fatal("reconnect bypass", got)
		}
		h.Update("L1", map[string]Member{"B": {Endpoint: &Endpoint{}, Joined: 7}})
		if h.ReadDelay("B", Personal, h.members["B"].invalid) != 999*time.Millisecond {
			t.Fatal("rejoin bypass")
		}
		h.Update("L2", nil)
		h.pressure.level = coolRank
		if h.ReadDelay("B", Heat, nil) != 0 {
			t.Fatal("new live inherited cooldown")
		}
	})
}

func TestHotRetryAC15(t *testing.T) {
	h := fixture()
	for n := range byte(3) {
		send(h, "B", n, "ok")
	}
	like(h, "C", 1)
	h.pressure.level = pauseChat
	if send(h, "B", 4, "next") != "CHAT_RATE_LIMITED" || like(h, "C", 1) != "LIKE_DUPLICATE" {
		t.Fatal("overrode limit or replay")
	}
	if like(h, "B", 4) != "LIKE_BUSY" || send(h, "C", 4, "ok") != "CHAT_BUSY" || h.board.Expected() != 10 {
		t.Fatal("busy affected scores")
	}
	h.Update("L1", map[string]Member{"C": {Endpoint: &Endpoint{}, Joined: 7}})
	if like(h, "C", 4) != "WATCH_REQUIRED" || h.pressure.level != pauseChat {
		t.Fatal("join reset or shadowed watch error")
	}
	h.Update("L1", map[string]Member{"C": {Endpoint: h.members["C"].Endpoint, Joined: 7, Watching: true}})
	h.pressure.level = normal
	if like(h, "C", 4) != "LIKE_ACCEPTED" || send(h, "C", 4, "ok") != "CHAT_ACCEPTED" || like(h, "C", 4) != "LIKE_DUPLICATE" || h.board.Expected() != 14 {
		t.Fatal("retry must count once")
	}
}

func TestHotAdmissionAC12AC15(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := stalled(t, false)
		defer h.Close()
		time.Sleep(850 * time.Millisecond)
		synctest.Wait()
		if got := like(h, "B", 1); got != "LIKE_BUSY" {
			t.Errorf("at 2 got %s", got)
		}
		if got := send(h, "C", 1, "still"); got != "CHAT_ACCEPTED" {
			t.Fatal(got)
		}
		time.Sleep(300 * time.Millisecond)
		synctest.Wait()
		if got := send(h, "C", 2, "retry"); got != "CHAT_BUSY" {
			t.Errorf("at 3 got %s", got)
		}
		if send(h, "B", 1, "first") != "CHAT_DUPLICATE" || send(h, "B", 1, "changed") != "CHAT_EVENT_CONFLICT" || send(h, "B", 3, " ") != "INVALID_CHAT_TEXT" {
			t.Fatal("validation order")
		}
		if h.Total() != 0 {
			t.Fatal("busy counted")
		}
		h.Update("", nil)
		h.Update("L2", map[string]Member{"C": {Endpoint: &Endpoint{}, Joined: 4, Watching: true}})
		if send(h, "C", 2, "retry") != "CHAT_ACCEPTED" || like(h, "C", 1) != "LIKE_ACCEPTED" {
			t.Fatal("inherited restrictions")
		}
	})
}
func TestHotThresholdAC09AC10AC11(t *testing.T) {
	start := time.Now()
	q := newIngress(32)
	for n := range 16 {
		q.push(event{at: start})
		want := low
		if n >= 8 {
			want = medium
		}
		if n == 15 {
			want = high
		}
		if q.water(start) != want {
			t.Fatal("count", n+1)
		}
	}
	q.reset(start)
	q.push(event{at: start})
	for n, want := range map[int]water{100: low, 101: medium, 199: medium, 200: high} {
		if q.water(start.Add(time.Duration(n)*time.Millisecond)) != want {
			t.Fatal(n)
		}
	}
	var p pressure
	check := func(ms int, c, l water, want uint32) {
		t.Helper()
		p.sample(start.Add(time.Duration(ms)*time.Millisecond), c, l)
		if p.level != want {
			t.Fatalf("at %d level %d, want %d", ms, p.level, want)
		}
	}
	check(0, high, low, 0)
	check(250, medium, low, 0)
	check(300, high, low, 0)
	check(550, high, low, 0)
	check(600, high, low, 1)
	check(900, high, low, 2)
	check(1200, high, low, 3)
	check(1250, low, high, 3)
	check(2200, medium, high, 3)
	check(2250, low, high, 3)
	check(3250, low, high, 2)
	check(3300, low, low, 2)
	check(4250, low, low, 2)
	check(4300, low, low, 1)
	check(5300, low, low, 0)
	check(5350, low, high, 0)
	check(8350, low, high, 1)
	check(8650, low, high, 2)
	check(9000, low, high, 2)
	check(9350, high, low, 2)
	check(9650, high, low, 3)
	for n := 0; n <= 3000; n += 50 {
		check(9700+n, low, low, uint32(3-n/1000))
	}
}
