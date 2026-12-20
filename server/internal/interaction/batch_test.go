package interaction

import (
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	pb "github.com/Hex4C59/live-mesh/generated/go/client/v1"
)

type batches struct {
	sync.Mutex
	data []*pb.InteractionBatch
}

func (b *batches) collect(m *pb.InteractionBatch, invalid <-chan struct{}) {
	select {
	case <-invalid:
		panic("obsolete delivery")
	default:
	}
	b.Lock()
	defer b.Unlock()
	b.data = append(b.data, m)
}
func (holder *batches) check(t *testing.T, id int, want ...string) {
	t.Helper()
	holder.Lock()
	defer holder.Unlock()
	b := holder.data
	if len(b) != id {
		t.Fatalf("expected %d batches, got %v", id, b)
	}
	if id == 0 {
		return
	}
	m := b[id-1]
	if len(m.Chats) != len(want) || m.BatchId != uint64(id) {
		t.Fatal(m)
	}
	for n, v := range want {
		if m.Chats[n].Text != v {
			t.Fatal(m)
		}
	}
}

func TestHotRoundAC08(t *testing.T) {
	h := New(1001, nil)
	h.Update("L1", map[string]Member{"A": {Endpoint: &Endpoint{}, Joined: 1}, "B": {Endpoint: &Endpoint{}, Joined: 2}, "C": {Endpoint: &Endpoint{}, Joined: 3}})
	var order string
	for _, user := range []string{"A", "B", "C"} {
		h.members[user].Deliver = func(*pb.InteractionBatch, <-chan struct{}) { order += user }
	}
	batch := func() fanout {
		return prepareBroadcast("L1", 1, []event{{audience: h.members, message: &pb.ChatMessage{Text: "sample"}}})
	}
	remaining := batch().round(h.stop)
	if order != "AB" {
		t.Fatalf("first round delivered to %q, expected A and B", order)
	}
	if len(remaining.round(h.stop)) != 0 || order != "ABC" {
		t.Fatal("missing continuation")
	}
	order = ""
	remaining = batch().round(h.stop)
	old := h.members["C"]
	h.Update("L1", map[string]Member{"A": h.members["A"], "B": h.members["B"], "C": {Endpoint: old.Endpoint, Joined: 5}})
	remaining.round(h.stop)
	if order != "AB" || old.Expired.Load() != 1 {
		t.Fatal("old delivery reached new membership")
	}
	order = ""
	remaining = batch().round(h.stop)
	h.Update("", nil)
	remaining.round(h.stop)
	if order != "AB" || old.Expired.Load() != 2 {
		t.Fatal("late delivery after stop")
	}
}

func TestHotSourceTotalsAC21(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := fixture()
		var b, c batches
		h.members["B"].Deliver = b.collect
		h.members["C"].Deliver = c.collect
		go h.Run()
		for n := range byte(3) {
			like(h, "B", n+1)
			send(h, "B", n+1, "ok")
		}
		time.Sleep(100 * time.Millisecond)
		synctest.Wait()
		h.Close()
		if h.chatBatches != (batchCounts{1, 2}) || h.likeBatches != (batchCounts{1, 2}) || len(b.data) != 2 || len(c.data) != 2 {
			t.Fatal("source counted per recipient")
		}
	})
}

func TestFlushAC10(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := fixture()
		var b batches
		h.members["B"].Deliver = b.collect
		go h.Run()
		defer h.Close()
		send(h, "B", 1, "1")
		time.Sleep(49 * time.Millisecond)
		send(h, "C", 1, "2")
		synctest.Wait()
		b.check(t, 0)
		time.Sleep(time.Millisecond)
		synctest.Wait()
		b.check(t, 1, "1", "2")
		for n, user := range []string{"C", "B", "C", "B"} {
			send(h, user, byte(n+2), user)
		}
		synctest.Wait()
		b.check(t, 2, "C", "B", "C", "B")
		time.Sleep(5 * time.Second)
		exact := strings.Repeat("x", 256)
		for n := range 3 {
			send(h, "B", byte(10+n), exact)
		}
		synctest.Wait()
		b.check(t, 3, exact, exact, exact)
		large := strings.Repeat("好", 100)
		for n := range 3 {
			send(h, "C", byte(10+n), large)
		}
		synctest.Wait()
		b.check(t, 4, large, large)
		time.Sleep(50 * time.Millisecond)
		synctest.Wait()
		b.check(t, 5, large)
		time.Sleep(time.Minute)
		synctest.Wait()
		if len(h.history) != 0 {
			t.Fatal("expired text retained")
		}
	})
}

// If the consumer was delayed, the enqueue times still decide the batch boundary.
func TestLikeDelayedFlushAC12AC13(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := fixture()
		var b batches
		h.members["B"].Deliver = b.collect
		for k := range 5 {
			like(h, "B", byte(k))
		}
		time.Sleep(99 * time.Millisecond)
		for k := 5; k < 10; k++ {
			like(h, "B", byte(k))
		}
		time.Sleep(200 * time.Millisecond)
		go h.Run()
		defer h.Close()
		b.checkLikes(t, 1, 10, 10)
	})
}

func (b *batches) checkLikes(t *testing.T, id int, delta uint32, total uint64) {
	t.Helper()
	synctest.Wait()
	b.Lock()
	defer b.Unlock()
	if len(b.data) != id {
		t.Fatalf("wanted %d batches, got %d", id, len(b.data))
	}
	if id == 0 {
		return
	}
	m := b.data[id-1]
	if m.BatchId != uint64(id) || len(m.Chats) != 0 || m.GetLikes().GetDelta() != delta || m.GetLikes().GetTotal() != total {
		t.Fatal(m)
	}
}

func TestLikeFlushAC01AC12AC13(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := fixture()
		var b batches
		h.members["B"].Deliver = b.collect
		go h.Run()
		defer h.Close()
		like(h, "B", 1)
		time.Sleep(99 * time.Millisecond)
		like(h, "C", 1)
		b.checkLikes(t, 0, 0, 0)
		time.Sleep(time.Millisecond)
		b.checkLikes(t, 1, 2, 2)
		for k := byte(2); k <= 6; k++ {
			like(h, "B", k)
			like(h, "C", k)
		}
		b.checkLikes(t, 2, 10, 12)
		like(h, "B", 7)
		time.Sleep(100 * time.Millisecond)
		like(h, "C", 7)
		b.checkLikes(t, 3, 1, 13)
		time.Sleep(100 * time.Millisecond)
		b.checkLikes(t, 4, 1, 14)
	})
	for _, extra := range []int{0, 1} {
		synctest.Test(t, func(t *testing.T) {
			h := New(1001, nil)
			var b batches
			h.Update("L12345", map[string]Member{
				"B": {Endpoint: &Endpoint{Deliver: b.collect}, Joined: 1, Watching: true},
				"C": {Endpoint: &Endpoint{}, Joined: 128, Watching: true},
			})
			// Queue before starting the consumer to expose accidental reads of a later total.
			for k := range 10 {
				user := "B"
				if k >= 5-extra {
					user = "C"
				}
				if like(h, user, byte(k)) != "LIKE_ACCEPTED" {
					t.Fatal(k)
				}
			}
			go h.Run()
			defer h.Close()
			n := 9 - extra
			b.checkLikes(t, 1, uint32(n), uint64(n))
			time.Sleep(100 * time.Millisecond)
			b.checkLikes(t, 2, uint32(10-n), 10)
		})
	}
}

func TestLikeAudienceAC11AC14AC15AC17(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := New(1001, nil)
		var b, c batches
		bob := Member{Endpoint: &Endpoint{Deliver: b.collect}, Joined: 2, Watching: true}
		carol := Member{Endpoint: &Endpoint{Deliver: c.collect}, Joined: 3}
		h.Update("L1", map[string]Member{"B": bob})
		go h.Run()
		defer h.Close()
		like(h, "B", 1)
		like(h, "B", 2)
		if got := h.Update("L1", map[string]Member{"B": bob, "C": carol}); got.Total != 2 {
			t.Fatal(got)
		}
		like(h, "B", 3)
		send(h, "B", 1, "chat")
		time.Sleep(50 * time.Millisecond)
		synctest.Wait()
		b.check(t, 1, "chat")
		c.check(t, 1, "chat")
		h.Update("L1", map[string]Member{"C": carol})
		time.Sleep(50 * time.Millisecond)
		synctest.Wait()
		if len(c.data) != 2 || c.data[1].BatchId != 1 || c.data[1].GetLikes().GetDelta() != 1 || c.data[1].GetLikes().GetTotal() != 3 || len(b.data) != 1 {
			t.Fatal("membership cut", c.data, b.data)
		}
		h.Update("L1", map[string]Member{"B": bob, "C": carol})
		like(h, "B", 4)
		h.Update("", nil)
		h.Update("L2", map[string]Member{"B": bob, "C": carol})
		if like(h, "B", 1) != "LIKE_ACCEPTED" {
			t.Fatal("stale dedupe")
		}
		time.Sleep(100 * time.Millisecond)
		synctest.Wait()
		if len(c.data) != 3 || c.data[2].LiveId != "L2" || c.data[2].BatchId != 1 || c.data[2].GetLikes().GetTotal() != 1 {
			t.Fatal(c.data)
		}
	})
}

func TestAudienceAC11AC12AC13(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := New(1001, nil)
		var b, c batches
		one := Member{Endpoint: &Endpoint{Deliver: b.collect}, Joined: 2, Watching: true}
		two := Member{Endpoint: &Endpoint{Deliver: c.collect}, Joined: 3}
		go h.Run()
		defer h.Close()
		h.Update("L1", map[string]Member{"B": one})
		send(h, "B", 1, "before")
		h.Update("L1", map[string]Member{"B": one, "C": two})
		send(h, "B", 2, "after")
		time.Sleep(50 * time.Millisecond)
		synctest.Wait()
		b.check(t, 1, "before", "after")
		c.check(t, 1, "after")
		if c.data[0].JoinedRevision != 3 || c.data[0].Chats[0].UserId != "B" {
			t.Fatal(c.data)
		}
		send(h, "B", 3, "old")
		h.Update("L1", map[string]Member{"B": one})
		two.Joined = 5
		h.Update("L1", map[string]Member{"B": one, "C": two})
		time.Sleep(50 * time.Millisecond)
		synctest.Wait()
		b.check(t, 2, "old")
		c.check(t, 1, "after")
		time.Sleep(5 * time.Second)
		send(h, "B", 4, "cancel")
		h.Update("", nil)
		h.Update("L2", map[string]Member{"B": one, "C": two})
		if send(h, "B", 1, "new") != "CHAT_ACCEPTED" {
			t.Fatal("old dedupe")
		}
		time.Sleep(50 * time.Millisecond)
		synctest.Wait()
		if len(c.data) != 2 || c.data[1].JoinedRevision != 5 || c.data[1].LiveId != "L2" || c.data[1].BatchId != 1 || len(c.data[1].Chats) != 1 || c.data[1].Chats[0].Text != "new" {
			t.Fatal(c.data)
		}
	})
}
