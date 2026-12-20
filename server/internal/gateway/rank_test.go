package gateway

import (
	"context"
	"log/slog"
	"testing"
	"testing/synctest"
	"time"

	pb "github.com/Hex4C59/live-mesh/generated/go/client/v1"
	"github.com/Hex4C59/live-mesh/server/internal/adapters"
	"github.com/Hex4C59/live-mesh/server/internal/interaction"
	"github.com/Hex4C59/live-mesh/server/internal/ranking"
	"github.com/Hex4C59/live-mesh/server/internal/room"
)

func rankRequest(sid string, n uint64, k uint32) *pb.Envelope {
	return &pb.Envelope{Version: 1, RequestId: "rank-1", RoomId: 1001, SessionId: sid, Payload: &pb.Envelope_GetRoomRank{GetRoomRank: &pb.GetRoomRank{LiveId: "L1", JoinedRevision: n, Limit: k}}}
}

func hotRequest(sid string, k uint32) *pb.Envelope {
	return &pb.Envelope{Version: 1, RequestId: "hot-1", SessionId: sid, Payload: &pb.Envelope_GetHotRooms{GetHotRooms: &pb.GetHotRooms{Limit: k}}}
}

func TestHeatAccessAC09AC10AC14(t *testing.T) {
	testInteractionFrames(t, func(id string) *pb.Envelope { return hotRequest(id, 10) }, "heat-room", "damaged")
	_, url := serve(t)
	reject(t, dial(t, url), hotRequest("", 10), "UNAUTHENTICATED")
	bad := dial(t, url)
	exchange(t, bad, login("alpha"))
	reject(t, bad, hotRequest("wrong", 10), "INVALID_SESSION")
	b := dial(t, url)
	id := exchange(t, b, login("bravo")).SessionId
	for _, k := range []uint32{0, 51, 1, 10, 50} {
		want := "RANK_UNAVAILABLE"
		if k == 0 || k > 50 {
			want = "INVALID_HEAT_LIMIT"
		}
		if got := exchange(t, b, hotRequest(id, k)).GetError().GetCode(); got != want {
			t.Fatal(got)
		}
	}
	checkPong(t, b, id)
}

type heatGate struct {
	ranking.HeatStore
	started, done chan struct{}
}

func (g *heatGate) ReadHeat(ctx context.Context, _ *ranking.HeatWindow, _ []ranking.Identity, k int) ([]ranking.HeatEntry, error) {
	g.started <- struct{}{}
	<-ctx.Done()
	g.done <- struct{}{}
	return nil, ctx.Err()
}

// Hold the source worker before a third subscription becomes ready.
// The stalled handoff runs outside both the actor and the admission lock.
func holdChat(t *testing.T, s *Server, host *virtualSocket, viewer *virtualSocket) chan struct{} {
	t.Helper()
	s.mu.Lock()
	a, b := s.active["A"].peer, s.active["B"].peer
	s.mu.Unlock()
	gate := make(chan struct{})
	s.hub.Update("L1", map[string]interaction.Member{
		"A": {Endpoint: &a.Interactions, Joined: 1, Host: true},
		"B": {Endpoint: &b.Interactions, Joined: 2, Watching: true},
		"C": {Endpoint: &interaction.Endpoint{Deliver: func(*pb.InteractionBatch, <-chan struct{}) {}}, Joined: 3, Ready: gate},
	})
	if host.exchange(chatRequest(host.sid, 1, 1, "first")).GetInteractionAck() == nil {
		t.Fatal("host")
	}
	time.Sleep(50 * time.Millisecond)
	synctest.Wait()
	<-host.output
	<-viewer.output
	if host.exchange(chatRequest(host.sid, 1, 2, "queued")).GetInteractionAck() == nil {
		t.Fatal("queue")
	}
	return gate
}

func TestHotCooldownAC13AC14(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, _ := testGateway("alpha", "bravo", slog.New(slog.DiscardHandler))
		ctx, cancel := context.WithCancel(t.Context())
		a, b := virtualLogin(ctx, s, "alpha", false), virtualLogin(ctx, s, "bravo", false)
		defer func() { cancel(); <-a.done; <-b.done; s.lobby.Close() }()
		a.exchange(join(a.sid, "A"))
		b.exchange(join(b.sid, "B"))
		<-a.output
		s.mu.Lock()
		host, viewer := s.active["A"].peer, s.active["B"].peer
		s.mu.Unlock()
		s.hub.Update("L1", map[string]interaction.Member{
			"A": {Endpoint: &host.Interactions, Joined: 1, Host: true},
			"B": {Endpoint: &viewer.Interactions, Joined: 2, Watching: true},
		})
		gate := holdChat(t, s, a, b)
		time.Sleep(550 * time.Millisecond)
		status := func(v *virtualSocket, level uint32, revision uint64) {
			t.Helper()
			synctest.Wait()
			if len(v.output) == 0 {
				t.Fatalf("missing level %d", level)
			}
			e := <-v.output
			m := e.GetDegradationChanged()
			if m.GetRevision() != revision || m.GetLevel() != level || m.GetLiveId() != "L1" || e.SessionId != v.sid || e.RoomId != 1001 {
				t.Fatal(e)
			}
		}
		status(a, 1, 1)
		status(b, 1, 1)
		check := func(v *virtualSocket, q *pb.Envelope, want string, ms uint32) {
			t.Helper()
			e := v.exchange(q).GetError()
			if e.GetCode() != want || e.GetRetryAfterMs() != ms {
				t.Fatalf("%s got %v want %s %d", q.RequestId, e, want, ms)
			}
		}
		check(b, hotRequest(b.sid, 0), "INVALID_HEAT_LIMIT", 0)
		check(b, rankRequest(b.sid, 2, 51), "INVALID_RANK_LIMIT", 0)
		check(b, rankRequest(b.sid, 2, 1), "RANK_UNAVAILABLE", 0)
		check(b, hotRequest(b.sid, 1), "RANK_UNAVAILABLE", 0)
		check(a, hotRequest(a.sid, 50), "RANK_UNAVAILABLE", 0)
		time.Sleep(999 * time.Millisecond)
		for _, v := range []*virtualSocket{a, b} {
			status(v, 2, 2)
			status(v, 3, 3)
		}
		check(b, rankRequest(b.sid, 2, 50), "ROOM_BUSY", 1)
		check(b, hotRequest(b.sid, 10), "ROOM_BUSY", 1)
		time.Sleep(time.Millisecond)
		check(b, hotRequest(b.sid, 10), "RANK_UNAVAILABLE", 0)
		close(gate)
		time.Sleep(3100 * time.Millisecond)
		synctest.Wait()
		if len(b.output) == 0 || (<-b.output).GetInteractionBatch() == nil {
			t.Fatal("old accepted event lost")
		}
		status(b, 2, 4)
		status(b, 1, 5)
		status(b, 0, 6)
		check(b, hotRequest(b.sid, 10), "RANK_UNAVAILABLE", 0)
		check(b, hotRequest(b.sid, 10), "RANK_UNAVAILABLE", 0)
	})
}

func TestHeatControlAC11AC12AC13(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &heatGate{started: make(chan struct{}, 4), done: make(chan struct{}, 4)}
		log := slog.New(slog.DiscardHandler)
		lookup := func(context.Context, uint64) (room.Profile, string) { return testProfile(), "" }
		s, err := New(testProfile(), lookup, Credentials{"A": "alpha", "B": "bravo"}, log, adapters.Mock{Mode: adapters.Normal, Address: "path"}, ranking.New(nil, r, log))
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		a := virtualLogin(ctx, s, "alpha", false)
		defer func() { cancel(); s.lobby.Close() }()
		if a.exchange(hotRequest(a.sid, 0)).GetError().GetCode() != "INVALID_HEAT_LIMIT" || len(r.started) != 0 {
			t.Fatal("read invalid K")
		}
		a.input <- hotRequest(a.sid, 10)
		<-r.started
		if a.exchange(hotRequest(a.sid, 1)).GetError().GetCode() != "ROOM_BUSY" || a.exchange(ping(a.sid)).GetPong() == nil || a.exchange(query(a.sid, 1001)).GetRoomProfile() == nil {
			t.Fatal("blocked")
		}
		a.exchange(join(a.sid, "a"))
		a.exchange(start(a.sid))
		for range 3 {
			<-a.output
		}
		if a.exchange(rankRequest(a.sid, 1, 10)).GetError().GetCode() != "RANK_UNAVAILABLE" || a.exchange(chatRequest(a.sid, 1, 1, "hello")).GetInteractionAck() == nil {
			t.Fatal("independent read or chat")
		}
		if a.exchange(stopLive(a.sid)).GetOperationStatus() == nil {
			t.Fatal("stop")
		}
		<-a.output
		if a.exchange(leave(a.sid)).GetLeft() == nil {
			t.Fatal("leave")
		}
		time.Sleep(999 * time.Millisecond)
		synctest.Wait()
		if len(r.done) != 0 || len(a.output) != 0 {
			t.Fatal("early timeout")
		}
		time.Sleep(time.Millisecond)
		synctest.Wait()
		if len(r.done) != 1 || (<-a.output).GetError().GetCode() != "RANK_UNAVAILABLE" {
			t.Fatal("late timeout")
		}
		a.input <- hotRequest(a.sid, 1)
		<-r.started
		cancel()
		<-a.done
		if len(r.done) != 2 {
			t.Fatal("cancellation")
		}
	})
}

func TestRankFramesAC17(t *testing.T) {
	testInteractionFrames(t, func(sid string) *pb.Envelope { return rankRequest(sid, 1, 1) }, "room", "rank-live", "rank-join", "damaged")
}

func TestRankAccessAC07AC08AC17(t *testing.T) {
	_, url := serve(t)
	reject(t, dial(t, url), rankRequest("", 1, 1), "UNAUTHENTICATED")
	c := dial(t, url)
	exchange(t, c, login("bravo"))
	reject(t, c, rankRequest("other", 1, 1), "INVALID_SESSION")
	a := dial(t, url)
	defer a.CloseNow()
	sid := exchange(t, a, login("alpha")).SessionId
	q := rankRequest(sid, 1, 1)
	check := func(want string) {
		t.Helper()
		if got := roomRequest(t, a, q).GetError().GetCode(); got != want {
			t.Fatalf("got %s, want %s", got, want)
		}
	}
	q.RoomId = 1002
	check("ROOM_NOT_FOUND")
	q.RoomId = 1001
	check("NOT_IN_ROOM")
	roomRequest(t, a, join(sid, "host"))
	check("LIVE_NOT_ACTIVE")
	q.GetGetRoomRank().JoinedRevision = 2
	check("STALE_MEMBERSHIP")
	checkPong(t, a, sid)
}

type blockedRanks struct {
	ranking.Store
	entered  chan struct{}
	canceled chan struct{}
}

func (r *blockedRanks) Initialize(context.Context, ranking.Identity) error { return nil }

func (r *blockedRanks) Expire(context.Context, ranking.Identity, time.Time) error { return nil }

func (r *blockedRanks) Read(ctx context.Context, _ ranking.Identity, user string, _ int) (ranking.Snapshot, error) {
	if user == "" {
		return ranking.Snapshot{}, nil
	}
	r.entered <- struct{}{}
	<-ctx.Done()
	r.canceled <- struct{}{}
	return ranking.Snapshot{}, ctx.Err()
}

func TestRankControlAC07AC08AC14AC15AC16(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := &blockedRanks{entered: make(chan struct{}, 4), canceled: make(chan struct{}, 4)}
		logger := slog.New(slog.DiscardHandler)
		ctx, cancel := context.WithCancel(t.Context())
		lookup := func(context.Context, uint64) (room.Profile, string) { return testProfile(), "" }
		s, err := New(testProfile(), lookup, Credentials{"A": "alpha", "B": "bravo"}, logger, adapters.Mock{Mode: adapters.Normal, Address: "path"}, ranking.New(store, nil, logger))
		if err != nil {
			t.Fatal(err)
		}
		a := virtualLogin(ctx, s, "alpha", false)
		defer func() { cancel(); <-a.done; s.lobby.Close() }()
		a.exchange(join(a.sid, "a"))
		a.exchange(start(a.sid))
		for range 3 {
			<-a.output
		}
		for _, k := range []uint32{0, 51} {
			if a.exchange(rankRequest(a.sid, 1, k)).GetError().GetCode() != "INVALID_RANK_LIMIT" {
				t.Fatal("K")
			}
		}
		if len(store.entered) > 0 {
			t.Fatal("unauthorized read")
		}
		a.input <- rankRequest(a.sid, 1, 10)
		<-store.entered
		if a.exchange(rankRequest(a.sid, 1, 1)).GetError().GetCode() != "ROOM_BUSY" {
			t.Fatal("busy")
		}
		if a.exchange(ping(a.sid)).GetPong() == nil {
			t.Fatal("ping")
		}
		if a.exchange(query(a.sid, 1001)).GetRoomProfile() == nil || a.exchange(chatRequest(a.sid, 1, 1, "x")).GetInteractionAck() == nil {
			t.Fatal("rank blocked profile or chat")
		}
		time.Sleep(time.Second)
		synctest.Wait()
		if len(a.output) != 2 || (<-a.output).GetInteractionBatch() == nil || (<-a.output).GetError().GetCode() != "RANK_UNAVAILABLE" {
			t.Fatal("timeout")
		}
		<-store.canceled
		a.input <- rankRequest(a.sid, 1, 10)
		<-store.entered
		if a.exchange(stopLive(a.sid)).GetOperationStatus() == nil {
			t.Fatal("stop")
		}
		synctest.Wait()
		if len(store.canceled) != 1 || len(a.output) != 1 || (<-a.output).GetLiveSnapshot().GetPhase() != pb.LivePhase_ENDED {
			t.Fatal("stale result or leak")
		}
	})
}

func TestRankCancelAC16AC22(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := &blockedRanks{entered: make(chan struct{}, 2), canceled: make(chan struct{}, 2)}
		logger := slog.New(slog.DiscardHandler)
		s, err := New(testProfile(), unexpectedQuery, Credentials{"A": "alpha", "B": "bravo"}, logger, adapters.Mock{Mode: adapters.Normal, Address: "path"}, ranking.New(store, nil, logger))
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		a := virtualLogin(ctx, s, "alpha", false)
		a.exchange(join(a.sid, "a"))
		a.exchange(start(a.sid))
		for range 3 {
			<-a.output
		}
		bctx, disconnect := context.WithCancel(ctx)
		defer disconnect()
		b := virtualLogin(bctx, s, "bravo", false)
		for pass := range 2 {
			n := b.exchange(join(b.sid, "b")).GetJoined().GetRoster().GetRevision()
			<-a.output
			for range 2 {
				<-b.output
			}
			b.input <- rankRequest(b.sid, n, 10)
			<-store.entered
			if pass == 0 {
				if b.exchange(leave(b.sid)).GetLeft() == nil {
					t.Fatal("leave")
				}
				<-a.output
			} else {
				disconnect()
				<-b.done
			}
			synctest.Wait()
			if len(store.canceled) != 1 || len(b.output) != 0 {
				t.Fatal("rank read leaked", pass)
			}
			<-store.canceled
		}
		cancel()
		<-a.done
		s.lobby.Close()
	})
}
