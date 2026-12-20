//go:build cachetest

package ranking

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestHeatTargetIsolationAC17(t *testing.T) {
	r, id, c := realStore(t)
	h := OpenHeat(os.Getenv("LIVEMESH_TEST_REDIS_URL"), r.scope, slog.New(slog.DiscardHandler))
	defer h.Close()
	w := newHeatWindow("fault", minute(time.Now()))
	ctx := t.Context()
	if err := r.Apply(ctx, id, Batch{Seq: 1, AsOf: id.Started, Delta: map[string]uint64{"B": 3}}); err != nil {
		t.Fatal(err)
	}
	if err := h.WriteHeat(ctx, w, id, 1, 3); err != nil {
		t.Fatal(err)
	}
	c.Del(ctx, h.keys(w)[0])
	if _, e := h.ReadHeat(ctx, w, []Identity{id}, 1); e == nil {
		t.Fatal("partial heat")
	}
	if p, e := r.Read(ctx, id, "B", 1); e != nil || p.Total != 3 {
		t.Fatal("heat fault broke personal read")
	}
	w2 := newHeatWindow("other", w.Start)
	if e := h.WriteHeat(ctx, w2, id, 1, 3); e != nil {
		t.Fatal(e)
	}
	c.Del(ctx, r.keys(id)[1])
	if _, e := r.Read(ctx, id, "B", 1); e == nil {
		t.Fatal("partial personal")
	}
	if rows, e := h.ReadHeat(ctx, w2, []Identity{id}, 1); e != nil || len(rows) != 1 || rows[0].Score != 3 {
		t.Fatal("personal fault broke heat read")
	}
}

func TestHeatStorageAC05AC08AC13(t *testing.T) {
	personal, id, client := realStore(t)
	h := OpenHeat(os.Getenv("LIVEMESH_TEST_REDIS_URL"), personal.scope, slog.New(slog.DiscardHandler))
	if h == nil {
		t.Fatal("missing heat pool")
	}
	defer h.Close()
	if h.client == personal.client || h.client.Options().PoolSize != 4 || h.client.Options().ReadTimeout != operationWait {
		t.Fatal("pool isolation")
	}
	w := newHeatWindow("one", minute(time.Now()))
	next := newHeatWindow("two", w.Start)
	if w.until-w.Start != 180000 {
		t.Fatal("retention")
	}
	ctx := t.Context()
	list := []Identity{id}
	check := func(win *HeatWindow, count int) {
		t.Helper()
		rows, err := h.ReadHeat(ctx, win, list, 10)
		if err != nil || len(rows) != count {
			t.Fatalf("window %s expected %d got %v %v", win.Run, count, rows, err)
		}
	}
	check(w, 0)
	if err := h.WriteHeat(ctx, w, id, 1, 3); err != nil {
		t.Fatal(err)
	}
	check(next, 0)
	check(w, 1)
	keys := h.keys(w)
	if client.Exists(ctx, keys...).Val() != 2 {
		t.Fatal("old keys lost")
	}
	client.Del(ctx, keys[0])
	if _, err := h.ReadHeat(ctx, w, list, 10); err == nil {
		t.Fatal("missing scores accepted")
	}
	client.Del(ctx, keys[1])
	if _, err := h.ReadHeat(ctx, w, list, 10); err == nil {
		t.Fatal("recreated missing window")
	}
	partial := newHeatWindow("partial", w.Start)
	check(partial, 0)
	client.HSet(ctx, h.keys(partial)[1], "state", "writing")
	if _, err := h.ReadHeat(ctx, partial, list, 1); err == nil {
		t.Fatal("partial write")
	}
	exp := newHeatWindow("expire", w.Start)
	exp.until = time.Now().Add(450 * time.Millisecond).UnixMilli()
	if err := h.WriteHeat(ctx, exp, id, 1, 3); err != nil {
		t.Fatal(err)
	}
	for _, key := range h.keys(exp) {
		if until, err := client.Do(ctx, "PEXPIRETIME", key).Int64(); err != nil || until != exp.until {
			t.Fatalf("ttl %d %v", until, err)
		}
	}
	time.Sleep(500 * time.Millisecond)
	if h.WriteHeat(ctx, exp, id, 1, 3) == nil || client.Exists(ctx, h.keys(exp)...).Val() != 0 {
		t.Fatal("expired window resurrected")
	}
}

func TestHeatOrderAC06AC13AC16(t *testing.T) {
	p, _, _ := realStore(t)
	r := OpenHeat(os.Getenv("LIVEMESH_TEST_REDIS_URL"), p.scope, slog.New(slog.DiscardHandler))
	defer r.Close()
	w := newHeatWindow("test", minute(time.Now()))
	ids := []Identity{{Room: 1001, Live: "L1", Instance: "a"}, {Room: 1010, Live: "L1", Instance: "b"}, {Room: 1002, Live: "L1", Instance: "c"}}
	ctx := t.Context()
	if err := r.WriteHeat(ctx, w, Identity{Room: 99, Live: "L0", Instance: "ended"}, 1, 12); err != nil {
		t.Fatal(err)
	}
	ids = append(ids, Identity{Room: 1003, Live: "L3", Instance: "empty"})
	for i, id := range ids[:3] {
		if err := r.WriteHeat(ctx, w, id, 1, []uint64{5, 8, 8}[i]); err != nil {
			t.Fatal(err)
		}
	}
	check := func(c []Identity, want ...uint64) {
		t.Helper()
		k := len(want)
		if k == 3 {
			k = 10
		}
		got, err := r.ReadHeat(ctx, w, c, k)
		if err != nil || len(got) != len(want) {
			t.Fatal(got, err)
		}
		for i, room := range want {
			if got[i].Room != room || got[i].Score == 0 {
				t.Fatal(got)
			}
		}
	}
	check(ids, 1002)
	check(ids, 1002, 1010)
	check(ids, 1002, 1010, 1001)
	check(ids[:2], 1010, 1001)
	other := []Identity{{Room: 10, Live: "L2", Instance: "x"}, {Room: 2, Live: "L2", Instance: "y"}}
	for _, id := range other {
		if err := r.WriteHeat(ctx, w, id, 1, 1); err != nil {
			t.Fatal(err)
		}
	}
	check(other, 2, 10)
	var wg sync.WaitGroup
	for range 6 {
		wg.Go(func() {
			if err := r.WriteHeat(ctx, w, other[0], 2, 1); err != nil {
				t.Error(err)
			}
		})
	}
	for range 5 {
		rows, err := r.ReadHeat(ctx, w, other, 2)
		if err != nil || len(rows) != 2 || rows[0].Room == 2 && rows[0].Score != 1 || rows[0].Room == 10 && rows[0].Score != 2 || rows[1].Score != 1 {
			t.Error("mixed snapshot", rows, err)
		}
	}
	wg.Wait()
	if err := r.WriteHeat(ctx, w, other[0], 1, 1); err != nil {
		t.Fatal(err)
	}
	got, err := r.ReadHeat(ctx, w, other, 2)
	if err != nil || len(got) != 2 || got[0].Room != 10 || got[0].Score != 2 {
		t.Fatal("replay", got, err)
	}
}

type heatLost struct {
	*HeatRedis
	calls int
	lose  int
}

func (h *heatLost) WriteHeat(ctx context.Context, w *HeatWindow, id Identity, seq, n uint64) error {
	h.calls++
	err := h.HeatRedis.WriteHeat(ctx, w, id, seq, n)
	if err == nil && h.calls <= h.lose {
		return context.DeadlineExceeded
	}
	return err
}

func TestHeatLostAC16AC17(t *testing.T) {
	for _, lose := range []int{0, 1, 5} {
		r, _, _ := realStore(t)
		h := &heatLost{HeatRedis: OpenHeat(os.Getenv("LIVEMESH_TEST_REDIS_URL"), r.scope, slog.New(slog.DiscardHandler)), lose: lose}
		defer h.Close()
		var buf bytes.Buffer
		var p Store = r
		lost := &lostAck{Redis: r}
		if lose == 0 {
			p = lost
		}
		s := New(p, h, slog.New(slog.NewTextHandler(&buf, nil)))
		b := s.Start(1001, "L1")
		at := time.Now()
		b.Add("B", 3, at)
		b.Add("C", 1, at)
		b.End(at)
		if lose == 5 {
			time.Sleep(1700 * time.Millisecond)
		}
		s.Close()
		personal, e := r.Read(t.Context(), b.ID, "B", 2)
		if e != nil || personal.Total != 4 || len(personal.Top) != 2 || personal.Top[0].Score != 3 || personal.Top[1].Score != 1 || personal.Version != 1 || lose == 0 && lost.calls != 2 {
			t.Fatal("personal", personal, e)
		}
		heatRows, readErr := h.ReadHeat(t.Context(), b.heat.frame, []Identity{b.ID}, 1)
		if readErr != nil || len(heatRows) != 1 || heatRows[0].Score != 4 {
			t.Fatal(heatRows, readErr)
		}
		if h.calls != min(5, lose+1) || !strings.Contains(buf.String(), "actual=4 shortfall=0") || !strings.Contains(buf.String(), "heat_summary") || lose == 5 && !strings.Contains(buf.String(), "unconfirmed_points=4") {
			t.Fatal("ack", h.calls, buf.String())
		}
	}
}
