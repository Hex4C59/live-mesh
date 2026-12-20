package room

import (
	"sync"
	"testing"
	"testing/synctest"

	pb "github.com/Hex4C59/live-mesh/generated/go/client/v1"
	"github.com/Hex4C59/live-mesh/server/internal/interaction"
	"google.golang.org/protobuf/proto"
)

func newTestActor() *Actor {
	profile := testProfile()
	return newActor(profile, interaction.New(profile.ID, nil))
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
