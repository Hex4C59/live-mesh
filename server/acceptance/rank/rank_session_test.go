//go:build cachetest && sessiontest

package rank

import (
	"context"
	"fmt"
	. "github.com/Hex4C59/live-mesh/server/internal/processtest"
	"io"
	"net"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	pb "github.com/Hex4C59/live-mesh/generated/go/client/v1"
	"github.com/Hex4C59/live-mesh/server/internal/testdb"
	"github.com/coder/websocket"
	"google.golang.org/protobuf/proto"
)

func rankEnv(ns string) []string {
	if ns == "" {
		return nil
	}
	return []string{"LIVEMESH_REDIS_URL=" + os.Getenv("LIVEMESH_TEST_REDIS_URL"), "LIVEMESH_CACHE_NAMESPACE=" + ns}
}

func rankRoomAt(t *testing.T, ctx context.Context, dsn, ns string, third bool, liveID, pubOp, watchID string) (string, *Console, *Console, func() string) {
	t.Helper()
	url, stop := StartConfigured(t, ctx, dsn, third, rankEnv(ns))
	t.Cleanup(func() { stop() })
	a, b := StartConsole(t, ctx, url, TestToken), StartConsole(t, ctx, url, SecondToken)
	a.Send(t, "join 1001")
	a.Expect(t, "JOINED")
	b.Send(t, "join 1001")
	b.Expect(t, "JOINED")
	a.Expect(t, "SNAPSHOT", "count=2")
	b.Send(t, "rank")
	b.Expect(t, "REJECTED LIVE_NOT_ACTIVE")
	StartProfileLiveAt(t, a, b, liveID, pubOp, watchID)
	return url, a, b, stop
}

func rankRoom(t *testing.T, ctx context.Context, dsn, ns string, third bool) (string, *Console, *Console, func() string) {
	return rankRoomAt(t, ctx, dsn, ns, third, "L1", "P1", "W1")
}

// Starting before send gives a conservative bound including both console pipes.
func checkRank(t *testing.T, p *Console, command, live string, start time.Time, rows, self string) string {
	t.Helper()
	for {
		p.Send(t, command)
		line := p.Expect(t, "RANK live="+live+" version=", " as_of_ms=", " lag_ms=")
		var v, lag uint64
		var at int64
		var n int
		if _, err := fmt.Sscanf(line, "RANK live="+live+" version=%d as_of_ms=%d lag_ms=%d count=%d", &v, &at, &lag, &n); err != nil || at <= 0 || n < 0 || n > 2 || (n == 0) != (v == 0) {
			t.Fatal("invalid snapshot", line)
		}
		var got []string
		for i := 1; i <= n; i++ {
			got = append(got, p.Expect(t, fmt.Sprint(i)+" "))
		}
		mine := p.Expect(t, "SELF ")
		elapsed := time.Since(start)
		if !start.IsZero() && elapsed >= time.Second {
			t.Fatalf("rank took %v, want %s", elapsed, rows)
		}
		if strings.Join(got, ",") == rows && mine == "SELF "+self {
			if !start.IsZero() {
				t.Logf("visible %s after %dms", rows, elapsed.Milliseconds())
			}
			return strings.Split(line, " lag_ms=")[0]
		}
		if start.IsZero() {
			t.Fatalf("got %v / %s want %s / %s", got, mine, rows, self)
		}
		time.Sleep(25 * time.Millisecond)
	}
}

func rankLike(t *testing.T, live string, total int, who *Console, all ...*Console) time.Time {
	t.Helper()
	start := time.Now()
	who.Send(t, "like")
	who.Expect(t, "LIKE_ACCEPTED")
	for _, p := range all {
		p.Expect(t, "LIKES live="+live, "delta=1", fmt.Sprintf("total=%d", total))
	}
	return start
}

// This peer deliberately withholds the first reply while still answering pings.
func TestHeatLateReplyAC09AC10AC11AC12AC14(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	ws, done := PeerServer(t, ctx, func(ctx context.Context, c *websocket.Conn, hello *pb.Envelope) {
		if err := Send(ctx, c, hello); err != nil {
			t.Error(err)
			return
		}
		var old *pb.Envelope
		var ping bool
		for {
			_, data, err := c.Read(ctx)
			if err != nil {
				return
			}
			var e pb.Envelope
			if proto.Unmarshal(data, &e) != nil || e.SessionId != hello.SessionId || e.RoomId != 0 {
				t.Error("invalid heat framing")
				return
			}
			switch {
			case e.GetPing() != nil:
				ping = true
				e.Payload = &pb.Envelope_Pong{Pong: &pb.Pong{}}
			case e.GetGetHotRooms() != nil:
				k := e.GetGetHotRooms().Limit
				e.Payload = &pb.Envelope_HeatSnapshot{HeatSnapshot: &pb.HeatSnapshot{Limit: k, WindowStartMs: 60000, WindowEndMs: 120000, AsOfMs: 61000}}
				if old == nil {
					if k != 10 || e.RequestId != "hot-1" {
						t.Error("first K")
					}
					old = &e
					continue
				}
				if !ping || k != 50 || e.RequestId != "hot-2" {
					t.Error("lost heartbeat or repeated request")
					return
				}
				if err := Send(ctx, c, old); err != nil {
					t.Error(err)
					return
				}
				old.SessionId = ""
				old.Payload = &pb.Envelope_Error{Error: &pb.Error{Code: "RANK_UNAVAILABLE"}}
				if err := Send(ctx, c, old); err != nil {
					t.Error(err)
					return
				}
				e.GetHeatSnapshot().Entries = []*pb.HeatEntry{{Position: 1, RoomId: 2, LiveId: "L2", Score: 8}, {Position: 2, RoomId: 10, LiveId: "L1", Score: 8}}
			default:
				t.Error("unexpected command")
				return
			}
			if err := Send(ctx, c, &e); err != nil {
				t.Error(err)
				return
			}
		}
	})
	c := StartConsole(t, ctx, ws, TestToken)
	for _, arg := range []string{"0", "51", "-1", "2 3", "4294967297", "x"} {
		c.Send(t, "hot "+arg)
		c.Expect(t, "COMMANDS", "hot [K]")
	}
	start := time.Now()
	c.Send(t, "hot")
	c.Send(t, "hot 1")
	c.Expect(t, "REJECTED HEAT_QUERY_PENDING")
	c.Expect(t, "REJECTED HEAT_QUERY_TIMEOUT")
	if time.Since(start) < 5*time.Second {
		t.Fatal("early timeout")
	}
	c.Send(t, "hot 50")
	c.Expect(t, "HOT start_ms=60000", "count=2")
	c.Expect(t, "1 room=2 live=L2 score=8")
	c.Expect(t, "2 room=10 live=L1 score=8")
	c.Quit(t)
	<-done
}

func checkHeat(t *testing.T, p *Console, live string, score uint64, since time.Time) int64 {
	t.Helper()
	for {
		p.Send(t, "hot 1")
		line := p.Expect(t, "HOT start_ms=")
		var start, end, at int64
		var n int
		if _, err := fmt.Sscanf(line, "HOT start_ms=%d end_ms=%d as_of_ms=%d count=%d", &start, &end, &at, &n); err != nil || start%60000 != 0 || end-start != 60000 || at < start || at >= end || n < 0 || n > 1 {
			t.Fatal("window", line)
		}
		var got uint64
		if n == 1 {
			row := p.Expect(t, "1 room=1001 live="+live+" score=")
			if _, err := fmt.Sscanf(row, "1 room=1001 live="+live+" score=%d", &got); err != nil || got == 0 {
				t.Fatal("row", row)
			}
		}
		if !since.IsZero() && time.Since(since) >= time.Second {
			t.Fatal("visibility deadline", score)
		}
		if score == got {
			if !since.IsZero() {
				t.Log("heat visible", score, time.Since(since))
			}
			return start
		}
		if since.IsZero() {
			t.Fatalf("expected %d got %d", score, got)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// Run in one real minute across two independent processes sharing the same namespace.
func TestHeatWindowsAC01AC03AC07AC08AC18AC19(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 105*time.Second)
	defer cancel()
	dsn := ServiceDatabase(t)
	r, ns := testdb.Redis(t)
	if left := time.Until(time.Now().Truncate(time.Minute).Add(time.Minute)); left < 10*time.Second {
		time.Sleep(left + 50*time.Millisecond)
	}
	url, a, b, stop := rankRoom(t, ctx, dsn, ns, true)
	c := StartConsole(t, ctx, url, ThirdToken)
	first := checkHeat(t, c, "", 0, time.Time{})
	at := rankLike(t, "L1", 1, b, a, b)
	checkHeat(t, c, "L1", 1, at)
	checkRank(t, b, "rank", "L1", at, "1 B 1", "1 B 1")
	StopFirst(t, a, b, "revision=3")
	checkHeat(t, c, "", 0, time.Time{})
	c.Quit(t)
	b.Quit(t)
	a.Expect(t, "SNAPSHOT")
	a.Quit(t)
	stop()
	_, a, b, stop = rankRoomAt(t, ctx, dsn, ns, false, "L2", "P2", "W2")
	defer stop()
	if checkHeat(t, a, "", 0, time.Time{}) != first {
		t.Fatal("restart crossed minute")
	}
	at = rankLike(t, "L2", 1, b, a, b)
	checkHeat(t, b, "L2", 1, at)
	if n := len(r.Keys(ctx, ns+":heat:v1:*:scores").Val()); n != 2 {
		t.Fatalf("expected preserved window keys, got %d", n)
	}
	time.Sleep(time.Until(time.UnixMilli(first+60000)) + 40*time.Millisecond)
	if checkHeat(t, b, "", 0, time.Time{}) != first+60000 {
		t.Fatal("missing cut")
	}
	checkRank(t, b, "rank", "L2", time.Time{}, "1 B 1", "1 B 1")
	at = rankLike(t, "L2", 2, b, a, b)
	checkHeat(t, b, "L2", 1, at)
	checkRank(t, b, "rank", "L2", at, "1 B 2", "1 B 2")
	StopLiveAt(t, a, b, "L2", "S2", "revision=6")
	checkHeat(t, b, "", 0, time.Time{})
}

func TestRankDisabledAC20(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	_, a, b, stop := rankRoom(t, ctx, ServiceDatabase(t), "", false)
	defer stop()
	b.Send(t, "rank")
	b.Expect(t, "REJECTED RANK_UNAVAILABLE")
	rankLike(t, "L1", 1, b, a, b)
	StopFirst(t, a, b, "revision=3")
	if !strings.Contains(stop(), `"msg":"rank","reason":"disabled"`) {
		t.Fatal("expected disabled rank service")
	}
}

func TestRankLateReplyAC08AC14AC15AC17(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	ws, done := PeerServer(t, ctx, func(ctx context.Context, c *websocket.Conn, hello *pb.Envelope) {
		if err := Send(ctx, c, hello); err != nil {
			t.Error(err)
			return
		}
		var old *pb.Envelope
		var ping bool
		for {
			_, data, err := c.Read(ctx)
			if err != nil {
				return
			}
			var e pb.Envelope
			if proto.Unmarshal(data, &e) != nil || e.SessionId != hello.SessionId {
				t.Error("bad request")
				return
			}
			switch {
			case e.GetAckEvents() != nil:
				if e.GetAckEvents().EventSeq != 1 {
					t.Error("unexpected ack")
				}
				continue
			case e.GetJoinRoom() != nil:
				e.EventSeq = 1
				e.Payload = &pb.Envelope_Joined{Joined: &pb.Joined{
					RoomTitle: "room", SelfUserId: "A",
					Roster: &pb.Roster{Revision: 1, Members: []*pb.Member{{UserId: "A", Role: pb.Role_HOST, Nickname: "A"}}},
					Live:   &pb.LiveSnapshot{LiveId: "L1", Phase: pb.LivePhase_LIVE, Revision: 2},
					Mic:    &pb.MicChanged{LiveId: "L1", Revision: 1, Seat: 1}, LikeTotal: proto.Uint64(0),
				}}
			case e.GetPing() != nil:
				ping = true
				e.Payload = &pb.Envelope_Pong{Pong: &pb.Pong{}}
			case e.GetGetRoomRank() != nil:
				k := e.GetGetRoomRank().Limit
				if e.RoomId != 1001 || e.GetGetRoomRank().JoinedRevision != 1 || e.GetGetRoomRank().LiveId != "L1" {
					t.Error("wrong view")
					return
				}
				e.Payload = &pb.Envelope_RankSnapshot{RankSnapshot: &pb.RankSnapshot{LiveId: "L1", JoinedRevision: 1, Limit: k, AsOfMs: 1000}}
				if old == nil {
					if e.RequestId != "rank-1" || k != 10 {
						t.Error("unexpected first request")
						return
					}
					old = &e
					continue
				}
				if !ping || k != 50 || e.RequestId != "rank-2" {
					t.Error("unexpected retry or lost heartbeat")
					return
				}
				if err := Send(ctx, c, old); err != nil {
					t.Error(err)
					return
				}
				e.GetRankSnapshot().AsOfMs = 2000
			default:
				t.Error("unexpected command")
				return
			}
			if err := Send(ctx, c, &e); err != nil {
				t.Error(err)
				return
			}
		}
	})
	a := StartConsole(t, ctx, ws, TestToken)
	a.Send(t, "join 1001")
	a.Expect(t, "JOINED")
	for _, arg := range []string{"-1", "51", "0", "1 1", "4294967297", "1.2"} {
		a.Send(t, "rank "+arg)
		a.Expect(t, "COMMANDS", "rank [K]")
	}
	start := time.Now()
	a.Send(t, "rank")
	a.Send(t, "rank 1")
	a.Expect(t, "REJECTED RANK_QUERY_PENDING")
	a.Expect(t, "REJECTED RANK_QUERY_TIMEOUT")
	if time.Since(start) < 5*time.Second {
		t.Fatal("expired early")
	}
	a.Send(t, "rank 50")
	a.Expect(t, "RANK live=L1 version=0 as_of_ms=2000")
	a.Expect(t, "SELF UNRANKED")
	a.Quit(t)
	<-done
}

func TestRankRestartAC12AC23(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	r, ns := testdb.Redis(t)
	var old string
	// Preserve same-live-name (L1 vs L1) isolation across two independent databases sharing one Redis namespace.
	for i, score := range []int{5, 1} {
		dsn := ServiceDatabase(t)
		_, a, b, stop := rankRoom(t, ctx, dsn, ns, false)
		checkRank(t, b, "rank", "L1", time.Time{}, "", "UNRANKED")
		for n := 1; n <= score; n++ {
			at := rankLike(t, "L1", n, b, a, b)
			row := fmt.Sprintf("1 B %d", n)
			checkRank(t, b, "rank", "L1", at, row, row)
		}
		StopFirst(t, a, b, "revision=3")
		b.Quit(t)
		a.Expect(t, "SNAPSHOT", "count=1")
		a.Quit(t)
		log := stop()
		if !strings.Contains(log, fmt.Sprintf(`"expected":%d,"actual":%d,"shortfall":0`, score, score)) {
			t.Fatal("rank summary missing")
		}
		keys, err := r.Keys(ctx, ns+":rank:v1:*:scores").Result()
		if err != nil || len(keys) != i+1 {
			t.Fatal("L1 keys", len(keys))
		}
		if i == 0 {
			old = keys[0]
		}
		for _, key := range keys {
			want := -1.0
			if key == old {
				want = -5
			}
			if got, err := r.ZScore(ctx, key, "B").Result(); err != nil || got != want {
				t.Fatal("L1 score", got)
			}
			ttl := r.PTTL(ctx, key).Val()
			if ttl > 24*time.Hour || ttl < 24*time.Hour-time.Minute {
				t.Fatal("wrong TTL", ttl)
			}
			t.Log("isolated L1 score", -want, "ttl", ttl)
		}
	}
}

// AC-12, AC-23: same database + same Redis namespace settles L1, restarts, and advances to L2
// while preserving L1's rank key and 24-hour retention.
func TestRankRestartSameDBAC12AC23(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 35*time.Second)
	defer cancel()
	dsn := ServiceDatabase(t)
	r, ns := testdb.Redis(t)
	var old string
	rounds := []struct {
		live, pub, watch, stopOp, rev string
		score                         int
	}{
		{"L1", "P1", "W1", "S1", "revision=3", 5},
		{"L2", "P2", "W2", "S2", "revision=6", 1},
	}
	for i, rd := range rounds {
		_, a, b, stop := rankRoomAt(t, ctx, dsn, ns, false, rd.live, rd.pub, rd.watch)
		checkRank(t, b, "rank", rd.live, time.Time{}, "", "UNRANKED")
		for n := 1; n <= rd.score; n++ {
			at := rankLike(t, rd.live, n, b, a, b)
			row := fmt.Sprintf("1 B %d", n)
			checkRank(t, b, "rank", rd.live, at, row, row)
		}
		StopLiveAt(t, a, b, rd.live, rd.stopOp, rd.rev)
		b.Quit(t)
		a.Expect(t, "SNAPSHOT", "count=1")
		a.Quit(t)
		log := stop()
		if !strings.Contains(log, fmt.Sprintf(`"expected":%d,"actual":%d,"shortfall":0`, rd.score, rd.score)) {
			t.Fatal("rank summary missing")
		}
		keys, err := r.Keys(ctx, ns+":rank:v1:*:scores").Result()
		if err != nil || len(keys) != i+1 {
			t.Fatal("rank keys", len(keys))
		}
		if i == 0 {
			old = keys[0]
		}
		for _, key := range keys {
			want := -1.0
			if key == old {
				want = -5
			}
			if got, err := r.ZScore(ctx, key, "B").Result(); err != nil || got != want {
				t.Fatal("rank score", got)
			}
			ttl := r.PTTL(ctx, key).Val()
			if ttl > 24*time.Hour || ttl < 24*time.Hour-time.Minute {
				t.Fatal("wrong TTL", ttl)
			}
		}
	}
}

func TestRankWindowsAC01AC04AC05AC08AC11AC19AC23(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 35*time.Second)
	defer cancel()
	_, ns := testdb.Redis(t)
	url, a, b, stop := rankRoom(t, ctx, ServiceDatabase(t), ns, true)
	defer stop()
	c := StartConsole(t, ctx, url, ThirdToken)
	for _, arg := range []string{"0", "51", "-1", "NaN", "1.1", "4294967297", "1 2"} {
		c.Send(t, "rank "+arg)
		c.Expect(t, "COMMANDS", "rank [K]")
	}
	c.Send(t, "rank")
	c.Expect(t, "REJECTED NOT_IN_ROOM")
	join := func(w string) {
		c.Send(t, "join 1001")
		c.Expect(t, "JOINED", "self=C")
		ExpectGrant(t, c, w, "L1", "1")
		for _, p := range []*Console{a, b} {
			p.Expect(t, "SNAPSHOT", "count=3")
		}
	}
	join("W2")
	all := []*Console{a, b, c}
	checkRank(t, c, "rank 50", "L1", time.Time{}, "", "UNRANKED")
	for n := 1; n <= 5; n++ {
		start := rankLike(t, "L1", n, c, all...)
		row := fmt.Sprintf("1 C %d", n)
		checkRank(t, c, "rank 1", "L1", start, row, row)
	}
	checkRank(t, b, "rank", "L1", time.Time{}, "1 C 5", "UNRANKED")
	start := time.Now()
	b.Send(t, "chat 榜单测试")
	b.Expect(t, "CHAT_ACCEPTED")
	for _, p := range all {
		p.Expect(t, "CHAT live=L1 batch=1 user=B", "榜单测试")
	}
	checkRank(t, b, "rank", "L1", start, "1 C 5,2 B 3", "2 B 3")
	start = rankLike(t, "L1", 6, b, all...)
	checkRank(t, b, "rank", "L1", start, "1 C 5,2 B 4", "2 B 4")
	start = rankLike(t, "L1", 7, b, all...)
	checkRank(t, c, "rank 1", "L1", start, "1 B 5", "2 C 5")
	same := checkRank(t, b, "rank", "L1", time.Time{}, "1 B 5,2 C 5", "1 B 5")
	if same != checkRank(t, a, "rank", "L1", time.Time{}, "1 B 5,2 C 5", "UNRANKED") {
		t.Fatal("read changed version or time")
	}
	start = rankLike(t, "L1", 8, c, all...)
	checkRank(t, c, "rank", "L1", start, "1 C 6,2 B 5", "1 C 6")
	c.Send(t, "leave 1001")
	c.Expect(t, "LEFT")
	for _, p := range []*Console{a, b} {
		p.Expect(t, "SNAPSHOT", "count=2")
	}
	join("W3")
	checkRank(t, c, "rank 1", "L1", time.Time{}, "1 C 6", "1 C 6")
	StopFirst(t, a, b, "revision=3")
	c.Expect(t, "LIVE id=L1 phase=ENDED")
	a.Send(t, "start")
	a.Expect(t, "OP start L2 P2")
	for _, p := range all {
		p.Expect(t, "LIVE id=L2 phase=PREPARING")
	}
	a.Expect(t, "ACCESS_GRANTED")
	for _, p := range all {
		p.Expect(t, "LIVE id=L2 phase=LIVE")
	}
	for _, p := range []*Console{b, c} {
		p.Expect(t, "WATCH ", "L2 REQUESTING")
		p.Expect(t, "WATCH ", "L2 GRANTED")
	}
	checkRank(t, b, "rank", "L2", time.Time{}, "", "UNRANKED")
	checkHeat(t, b, "", 0, time.Time{})
	start = rankLike(t, "L2", 1, b, all...)
	checkRank(t, b, "rank", "L2", start, "1 B 1", "1 B 1")
	checkHeat(t, b, "L2", 1, start)
	c.Quit(t)
	for _, p := range []*Console{a, b} {
		p.Expect(t, "SNAPSHOT", "count=2")
	}
	b.Quit(t)
	a.Expect(t, "SNAPSHOT", "count=1")
	a.Quit(t)
	log := stop()
	if !strings.Contains(log, `"expected":11,"actual":11,"shortfall":0`) || strings.Contains(log, "榜单测试") {
		t.Fatal("unsafe or wrong rank summary")
	}
}

// Only this server's test connections pass through the switch. Other tests and
// the observer continue using the isolated Redis instance directly.
func rankSwitch(t *testing.T, ns string) ([]string, func(bool)) {
	t.Helper()
	u, err := url.Parse(os.Getenv("LIVEMESH_TEST_REDIS_URL"))
	if err != nil {
		t.Fatal("test URL")
	}
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	target := u.Host
	u.Host = l.Addr().String()
	var mu sync.Mutex
	var wg sync.WaitGroup
	enabled := true
	conns := map[net.Conn]bool{}
	set := func(up bool) {
		mu.Lock()
		defer mu.Unlock()
		enabled = up
		if !up {
			for c := range conns {
				c.Close()
			}
		}
	}
	serve := func(c net.Conn) {
		defer func() { mu.Lock(); delete(conns, c); mu.Unlock(); c.Close() }()
		upstream, err := net.DialTimeout("tcp4", target, time.Second)
		if err != nil {
			return
		}
		defer upstream.Close()
		wg.Go(func() { io.Copy(upstream, c); upstream.Close() })
		io.Copy(c, upstream)
	}
	wg.Go(func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			if enabled {
				conns[c] = true
				wg.Go(func() { serve(c) })
			} else {
				c.Close()
			}
			mu.Unlock()
		}
	})
	t.Cleanup(func() { l.Close(); set(false); wg.Wait() })
	return []string{"LIVEMESH_REDIS_URL=" + u.String(), "LIVEMESH_CACHE_NAMESPACE=" + ns}, set
}

func TestRankOutageAC20AC21AC22(t *testing.T) {
	if left := time.Until(time.Now().Truncate(time.Minute).Add(time.Minute)); left < 10*time.Second {
		time.Sleep(left + 100*time.Millisecond)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	r, ns := testdb.Redis(t)
	env, set := rankSwitch(t, ns)
	ws, stop := StartConfigured(t, ctx, ServiceDatabase(t), false, env, "-mock-rtc", "normal")
	defer stop()
	a, b := StartConsole(t, ctx, ws, TestToken), StartConsole(t, ctx, ws, SecondToken)
	a.Send(t, "join 1001")
	a.Expect(t, "JOINED")
	b.Send(t, "join 1001")
	b.Expect(t, "JOINED")
	a.Expect(t, "SNAPSHOT")
	StartProfileLive(t, a, b)
	checkRank(t, b, "rank", "L1", time.Time{}, "", "UNRANKED")
	outage := func() {
		set(false)
		b.Send(t, "hot")
		b.Expect(t, "REJECTED RANK_UNAVAILABLE")
		b.Send(t, "rank")
		b.Expect(t, "REJECTED RANK_UNAVAILABLE")
	}
	outage()
	rankLike(t, "L1", 1, b, a, b)
	time.Sleep(360 * time.Millisecond)
	set(true)
	// Faults use the bounded retry budget, not the healthy-path one second target.
	deadline := time.Now().Add(2200 * time.Millisecond)
	for {
		keys, err := r.Keys(ctx, ns+":rank:v1:*:scores").Result()
		if err != nil || time.Now().After(deadline) {
			t.Fatal("rank did not recover")
		}
		if len(keys) == 1 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	checkRank(t, b, "rank", "L1", time.Time{}, "1 B 1", "1 B 1")
	checkHeat(t, b, "L1", 1, time.Now())
	outage()
	b.Send(t, "chat 不保存正文")
	b.Expect(t, "CHAT_ACCEPTED")
	for _, p := range []*Console{a, b} {
		p.Expect(t, "CHAT live=L1", "不保存正文")
	}
	b.Send(t, "get-room 1001")
	b.Expect(t, "ROOM_PROFILE", "owner=A")
	ApplyMic(t, a, b, "Q1", "B")
	time.Sleep(2300 * time.Millisecond)
	set(true)
	checkRank(t, b, "rank", "L1", time.Time{}, "1 B 1", "1 B 1")
	start := rankLike(t, "L1", 2, b, a, b)
	checkRank(t, b, "rank", "L1", start, "1 B 2", "1 B 2")
	checkHeat(t, b, "L1", 2, start)
	a.Send(t, "stop L1")
	a.Expect(t, "MOCK_MIC Q1 L1 ENDED", "LIVE_ENDED")
	a.Expect(t, "OP stop L1")
	// Wait for both keys to be sealed before shutting down the process.
	deadline = time.Now().Add(2 * time.Second)
	for {
		keys, err := r.Keys(ctx, ns+":rank:v1:*").Result()
		if err != nil || len(keys) != 2 || time.Now().After(deadline) {
			t.Fatal("missing seal")
		}
		sealed := true
		for _, key := range keys {
			ttl := r.PTTL(ctx, key).Val()
			if ttl > 24*time.Hour || ttl < 24*time.Hour-time.Minute {
				sealed = false
			}
			blob, err := r.Dump(ctx, key).Result()
			if err != nil || strings.Contains(blob, "不保存正文") || strings.Contains(blob, SecondToken) {
				t.Fatal("unsafe rank storage")
			}
		}
		if sealed {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	log := stop()
	if !strings.Contains(log, `"expected":5,"actual":2,"shortfall":3,"dropped_events":0,"dropped_points":0,"unconfirmed_points":3,"sealed":true`) {
		t.Fatal("cannot reconcile recovery")
	}
	for _, v := range []string{"不保存正文", "redis://", "postgres://", "mock-secret"} {
		if strings.Contains(log, v) {
			t.Fatal("unsafe diagnostics")
		}
	}
	if !strings.Contains(log, `"msg":"heat_summary"`) || strings.Count(log, `"expected":5,"actual":2,"shortfall":3`) != 2 {
		t.Fatal("unreconciled heat")
	}
	t.Log("recovered first like once, missing 3 points after retry budget, second like persisted")
}
func TestRecoveryRankAC29AC35AC39AC42(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	_, ns := testdb.Redis(t)
	url, stop := StartConfigured(t, ctx, ServiceDatabase(t), true, rankEnv(ns))
	defer stop()
	a := StartConsole(t, ctx, url, TestToken)
	via, links := ProxyRecovery(t, ctx, url)
	b := StartConsole(t, ctx, via, SecondToken)
	a.Send(t, "join 1001")
	a.Expect(t, "JOINED")
	b.Send(t, "join 1001")
	b.Expect(t, "JOINED")
	a.Expect(t, "SNAPSHOT")
	StartProfileLive(t, a, b)
	if remaining := time.Until(time.Now().Truncate(time.Minute).Add(time.Minute)); remaining < 5*time.Second {
		time.Sleep(remaining + 10*time.Millisecond)
	}
	at := rankLike(t, "L1", 1, b, a, b)
	checkRank(t, b, "rank", "L1", at, "1 B 1", "1 B 1")
	checkHeat(t, b, "L1", 1, time.Time{})
	link := <-links
	link.Up.Close()
	a.Expect(t, "SNAPSHOT", "count=1")
	link.Down.Close()
	b.Expect(t, "RECONNECTING")
	b.Expect(t, "SESSION_RESUMED")
	b.Expect(t, "RECOVERED mode=REPLAY", "total=1")
	a.Expect(t, "SNAPSHOT", "count=2")
	ExpectGrant(t, b, "W1", "L1", "2")
	checkRank(t, b, "rank", "L1", time.Time{}, "1 B 1", "1 B 1")
	checkHeat(t, b, "L1", 1, time.Time{})
	link = <-links
	link.Up.Close()
	a.Expect(t, "SNAPSHOT", "count=1")
	a.Send(t, "stop L1")
	a.Expect(t, "OP stop")
	a.Expect(t, "LIVE id=L1 phase=ENDED")
	a.Send(t, "start")
	a.Expect(t, "OP start L2")
	a.Expect(t, "LIVE id=L2 phase=PREPARING")
	a.Expect(t, "ACCESS_GRANTED")
	a.Expect(t, "LIVE id=L2 phase=LIVE")
	link.Down.Close()
	b.Expect(t, "RECONNECTING")
	b.Expect(t, "SESSION_RESUMED")
	b.Expect(t, "RECOVERED mode=SNAPSHOT", "id=L2", "total=0")
	a.Expect(t, "SNAPSHOT", "count=2")
	ExpectGrant(t, b, "W2", "L2", "1")
	checkRank(t, b, "rank", "L2", time.Time{}, "", "UNRANKED")
	b.Quit(t)
	a.Expect(t, "SNAPSHOT", "count=1")
	a.Quit(t)
	logs := stop()
	if !strings.Contains(logs, "\"recovery_mode\":\"REPLAY\"") || !strings.Contains(logs, "\"recovery_mode\":\"SNAPSHOT\"") || !strings.Contains(logs, "\"event_seq\":6") {
		t.Fatal("missing recovery diagnostics")
	}
}

func TestRestartRecoveryLiveInteractionAndRankAC72(t *testing.T) {
	if remaining := time.Until(time.Now().Truncate(time.Minute).Add(time.Minute)); remaining < 8*time.Second {
		time.Sleep(remaining + 100*time.Millisecond)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	_, ns := testdb.Redis(t)
	dsn := ServiceDatabase(t)

	first, stop1 := StartConfigured(t, ctx, dsn, false, rankEnv(ns))
	a := StartConsole(t, ctx, first, TestToken)
	b := StartConsole(t, ctx, first, SecondToken)
	a.Send(t, "join 1001")
	a.Expect(t, "JOINED")
	b.Send(t, "join 1001")
	b.Expect(t, "JOINED")
	a.Expect(t, "SNAPSHOT", "count=2")
	StartProfileLive(t, a, b)
	at1 := rankLike(t, "L1", 1, b, a, b)
	checkRank(t, b, "rank", "L1", at1, "1 B 1", "1 B 1")
	stop1()

	// Restart while L1 is LIVE: like_total starts fresh at 0, while chat, like, rank, and hot all work on recovered L1.
	second, stop2 := StartConfigured(t, ctx, dsn, false, rankEnv(ns))
	defer stop2()
	b2 := StartConsole(t, ctx, second, SecondToken)
	b2.Send(t, "join 1001")
	b2.Expect(t, "JOINED", "count=1", "id=L1 phase=LIVE", "LIKES live=L1 total=0")
	ExpectGrant(t, b2, "W2", "L1", "1")

	a2 := StartConsole(t, ctx, second, TestToken)
	a2.Send(t, "join 1001")
	a2.Expect(t, "JOINED", "count=2", "id=L1 phase=LIVE")
	b2.Expect(t, "SNAPSHOT", "count=2")

	b2.Send(t, "chat 重启后继续互动")
	b2.Expect(t, "CHAT_ACCEPTED")
	for _, p := range []*Console{a2, b2} {
		p.Expect(t, "CHAT live=L1", "重启后继续互动")
	}

	at2 := rankLike(t, "L1", 1, b2, a2, b2)
	// Recovered LIVE binds a fresh ranking instance (AC-72): chat (3) + 1 like = 4 points.
	checkRank(t, b2, "rank", "L1", at2, "1 B 4", "1 B 4")
	checkHeat(t, b2, "L1", 4, at2)

	StopLiveAt(t, a2, b2, "L1", "S1", "revision=3")
	b2.Quit(t)
	a2.Expect(t, "SNAPSHOT", "count=1")
	a2.Quit(t)
}
