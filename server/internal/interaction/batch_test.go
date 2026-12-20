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

func TestAudienceAC11AC12AC13(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := New(1001)
		var b, c batches
		one := Member{Endpoint: &Endpoint{Deliver: b.collect}, Joined: 2, Allowed: true}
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
