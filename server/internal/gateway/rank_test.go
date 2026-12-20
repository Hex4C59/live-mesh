package gateway

import (
	"context"
	"log/slog"
	"testing"
	"testing/synctest"
	"time"

	pb "github.com/Hex4C59/live-mesh/generated/go/client/v1"
	"github.com/Hex4C59/live-mesh/server/internal/adapters"
	"github.com/Hex4C59/live-mesh/server/internal/ranking"
	"github.com/Hex4C59/live-mesh/server/internal/room"
)

func rankRequest(sid string, n uint64, k uint32) *pb.Envelope {
	return &pb.Envelope{Version: 1, RequestId: "rank-1", RoomId: 1001, SessionId: sid, Payload: &pb.Envelope_GetRoomRank{GetRoomRank: &pb.GetRoomRank{LiveId: "L1", JoinedRevision: n, Limit: k}}}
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
		s, err := New(testProfile(), lookup, Credentials{"A": "alpha", "B": "bravo"}, logger, adapters.Mock{Mode: adapters.Normal, Address: "path"}, ranking.New(store, logger))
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
		s, err := New(testProfile(), unexpectedQuery, Credentials{"A": "alpha", "B": "bravo"}, logger, adapters.Mock{Mode: adapters.Normal, Address: "path"}, ranking.New(store, logger))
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
