package room

import (
	"sync"
	"testing"
	"testing/synctest"
	"time"

	pb "github.com/Hex4C59/live-mesh/generated/go/client/v1"
	"github.com/Hex4C59/live-mesh/server/internal/controlstore"
	"github.com/Hex4C59/live-mesh/server/internal/interaction"
	"google.golang.org/protobuf/proto"
)

func newTestActor() *Actor {
	profile := testProfile()
	a := newActor(profile, interaction.New(profile.ID, nil), nil, controlstore.RoomState{RoomID: profile.ID})
	a.idle = make(chan chan struct{})
	return a
}

func TestHotJoinAC03AC04(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := controlledActor()
		defer a.Close()
		join, leave := Command{RoomID: PresetID, Action: Join}, Command{RoomID: PresetID, Action: Leave}
		visit := func(p *Peer, n int) {
			t.Helper()
			for range n {
				if r := a.Apply(p, join, nil); !r.Changed {
					t.Fatal(r.Code)
				}
				if r := a.Apply(p, leave, nil); !r.Changed {
					t.Fatal(r.Code)
				}
			}
		}
		b := &Peer{User: "B"}
		visit(b, 9)
		tenth := a.Apply(b, join, nil)
		if !tenth.Changed || !proto.Equal(a.Apply(b, join, nil).Roster, tenth.Roster) {
			t.Fatal("duplicate join changed roster")
		}
		a.Detach(b, Departure{})
		b = &Peer{User: "B"}
		if r := a.Apply(b, join, nil); r.Code != "ROOM_BUSY" || r.Changed || r.Roster != nil {
			t.Fatalf("identity budget reset: %s", r.Code)
		}
		bad := join
		bad.Nickname = "\n"
		if r := a.Apply(b, bad, nil); r.Code != "INVALID_NICKNAME" {
			t.Fatal(r.Code)
		}
		p, q := &Peer{User: "A"}, &Peer{User: "C"}
		visit(p, 8)
		visit(q, 1)
		replies := make(chan Result, 2)
		for _, peer := range []*Peer{p, q} {
			go func() { replies <- a.Apply(peer, join, nil) }()
		}
		winner, other := <-replies, <-replies
		if other.Changed {
			winner, other = other, winner
		}
		if !winner.Changed || winner.Roster.Revision != 39 || other.Code != "ROOM_BUSY" || other.Changed {
			t.Fatal("last room admission not exclusive")
		}
		time.Sleep(999 * time.Millisecond)
		if a.Apply(b, join, nil).Code != "ROOM_BUSY" {
			t.Fatal("early admission")
		}
		time.Sleep(time.Millisecond)
		if r := a.Apply(b, join, nil); !r.Changed || r.Roster.Revision != 40 {
			t.Fatal("one-second expiry")
		}
	})
}
func TestRecoveryHistoryAC30AC34AC35(t *testing.T) {
	now := time.Unix(10, 0)
	h := history{}
	for range 130 {
		h.record(now, &pb.ControlEvent{Change: &pb.ControlEvent_Room{Room: &pb.RoomSnapshot{}}})
	}
	live := &pb.LiveSnapshot{Phase: pb.LivePhase_LIVE, LiveId: "L1"}
	cursor := &pb.ResumeCursor{LiveId: "L1", EventSeq: 2}
	events := h.recovery(now, cursor, live).GetBatch().GetEvents()
	if len(events) != 128 || events[0].EventSeq != 3 || events[127].EventSeq != 130 {
		t.Fatal("missing full ring")
	}
	cursor.EventSeq = 1
	if h.recovery(now, cursor, live).Mode != pb.Recovery_SNAPSHOT {
		t.Fatal("partial tail")
	}
	cursor.EventSeq = 2
	live.LiveId = "L2"
	if h.recovery(now, cursor, live).Mode != pb.Recovery_SNAPSHOT {
		t.Fatal("cross live")
	}
	h.expire(now.Add(30 * time.Second))
	if h.count != 0 || !h.nextExpiry().IsZero() {
		t.Fatal("idle history retained")
	}
	for _, entry := range h.ring {
		if entry.event != nil {
			t.Fatal("payload retained")
		}
	}
	if h.record(now.Add(time.Minute), &pb.ControlEvent{}) != 131 {
		t.Fatal("sequence reused")
	}
}

func TestJoinOrderAC07AC08(t *testing.T) {
	for _, order := range []string{"AB", "BA", "race"} {
		t.Run(order, func(t *testing.T) {
			a := controlledActor()
			defer a.Close()
			type event struct {
				reply  bool
				roster *pb.Roster
			}
			var got [2][]event
			var peers [2]*Peer
			for i, user := range []string{"A", "B"} {
				peers[i] = &Peer{User: user, Notify: func(u Update) { got[i] = append(got[i], event{false, u.Roster}) }}
			}
			add := func(i int) {
				a.Apply(peers[i], Command{RoomID: PresetID, Action: Join, Nickname: "first"}, func(r Result) { got[i] = append(got[i], event{true, r.Roster}) })
			}
			if order == "race" {
				start := make(chan struct{})
				var wg sync.WaitGroup
				for i := range 2 {
					wg.Go(func() { <-start; add(i) })
				}
				close(start)
				wg.Wait()
			} else {
				for _, user := range order {
					add(int(user - 'A'))
				}
			}
			i := 0
			if len(got[1]) == 2 {
				i = 1
			}
			first, second := got[i], got[1-i]
			if len(first) != 2 || len(second) != 1 || !first[0].reply || first[1].reply || !second[0].reply ||
				first[0].roster.GetRevision() != 1 || len(first[0].roster.Members) != 1 || first[0].roster.Members[0].UserId != peers[i].User ||
				first[1].roster.GetRevision() != 2 || len(first[1].roster.Members) != 2 || !proto.Equal(first[1].roster, second[0].roster) {
				t.Fatal("out of order replies or snapshots")
			}
			r := a.Apply(peers[1], Command{RoomID: PresetID, Action: Join, Nickname: "different"}, nil)
			if !proto.Equal(r.Roster, second[0].roster) || len(got[0])+len(got[1]) != 3 {
				t.Fatal("duplicate notification")
			}
		})
	}
}

func TestRetiredPeerAC13(t *testing.T) {
	a := controlledActor()
	defer a.Close()
	old, next := &Peer{User: "B"}, &Peer{User: "B"}
	a.Apply(old, Command{RoomID: PresetID, Action: Join, Nickname: "before"}, nil)
	a.Detach(old, Departure{})
	a.Apply(next, Command{RoomID: PresetID, Action: Join, Nickname: "after"}, nil)
	for _, action := range []Action{Join, Leave} {
		if a.Apply(old, Command{RoomID: PresetID, Action: action}, nil).Code != "INVALID_SESSION" {
			t.Fatal("stale command")
		}
	}
	r := a.Detach(old, Departure{}).Roster
	if r.Revision != 3 || len(r.Members) != 1 || r.Members[0].Nickname != "after" {
		t.Fatal("late detach")
	}
}

func TestBusyAC18(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// Hold the consumer until both the regular slot and the cleanup slot are in use.
		a := newTestActor()
		a.commands = make(chan command, 1)
		a.cleanup = make(chan command, 1)
		host, viewer := &Peer{User: "A"}, &Peer{User: "B"}
		var first, removed Result
		go func() { first = a.Apply(host, Command{RoomID: PresetID, Action: Join, Nickname: ""}, nil) }()
		synctest.Wait()
		for _, action := range []Action{Join, Leave} {
			var reply Result
			if r := a.Apply(viewer, Command{RoomID: PresetID, Action: action}, func(r Result) { reply = r }); r.Code != "ROOM_BUSY" || reply.Code != r.Code || r.Roster != nil {
				t.Fatal("command not explicitly rejected")
			}
		}
		stale := &Peer{User: "B"}
		go func() { removed = a.Detach(stale, Departure{}) }()
		synctest.Wait()
		if len(a.commands) != 1 || len(a.cleanup) != 1 {
			t.Fatal("cleanup not reserved")
		}
		go func() { a.run(); close(a.stopped) }()
		defer a.Close()
		synctest.Wait()
		if first.Roster.GetRevision() != 1 || removed.Code != "LEFT" || !stale.retired {
			t.Fatal("unexpected side effect")
		}
		if retry := a.Apply(viewer, Command{RoomID: PresetID, Action: Join, Nickname: "new"}, nil); retry.Roster.GetRevision() != 2 || retry.Roster.Members[1].Nickname != "new" {
			t.Fatal("retry not applied exactly once")
		}
	})
}
