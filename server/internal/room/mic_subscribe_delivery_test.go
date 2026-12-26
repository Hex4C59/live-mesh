package room

import (
	"testing"
	"time"

	pb "github.com/Hex4C59/live-mesh/generated/go/client/v1"
)

// Observe the actual handles given to the outbox, without blocking the actor.
func TestMicSubscribeDeliveryCancellationAC150AC151(t *testing.T) {
	for _, action := range []string{"leave", "remove", "guest-leave", "guest-disconnect", "host-leave", "host-disconnect", "stop"} {
		t.Run(action, func(t *testing.T) {
			f := newMicFixture(t, true)
			f.watch(t, f.b)
			j := f.reserve(t)
			sendEvent(f.a, micGrant(j))
			var host, guest <-chan struct{}
			for _, u := range f.events("A") {
				if u.Updated.GetSubscribeAccess() != "" {
					host = u.Invalid
				}
			}
			for _, u := range f.events("B") {
				if u.Updated.GetAccess() != "" {
					guest = u.Invalid
				}
			}
			if host == nil || guest == nil || host == guest {
				t.Fatal("expected two independent pending deliveries")
			}
			select {
			case <-host:
				t.Fatal("host delivery was already invalid")
			case <-guest:
				t.Fatal("guest delivery was already invalid")
			default:
			}
			before, beforeGuest := len(f.events("A")), len(f.events("B"))
			switch action {
			case "leave":
				f.mic(f.b, LeaveMic, "leave", "Q1")
			case "remove":
				f.mic(f.host, LeaveMic, "remove", "Q1")
			case "guest-leave":
				act(f.a, f.b, Leave, "out", "")
			case "guest-disconnect":
				f.a.Detach(f.b, Departure{LostAt: time.Now()})
			case "host-leave", "host-disconnect":
				if action == "host-leave" {
					act(f.a, f.host, Leave, "out", "")
				} else {
					f.a.Detach(f.host, Departure{LostAt: time.Now()})
					f.host = f.peer("A")
				}
				r := act(f.a, f.host, Join, "back", "")
				if r.Seat.GetUserId() != "B" || r.Live.GetPhase() != pb.LivePhase_LIVE || len(f.a.jobs) != 0 {
					t.Fatal("host departure changed the active seat or triggered a media job")
				}
				notices := f.events("A")[before:]
				if len(notices) != 1 || notices[0].Updated.GetStatus().GetApplicationId() != "Q1" ||
					notices[0].Updated.Status.State != pb.MicState_MIC_ACTIVE || notices[0].Updated.JoinedRevision != r.Roster.Revision {
					t.Fatal("missing management-only update on host rejoin")
				}
			case "stop":
				act(f.a, f.host, Stop, "stop", "L1")
			}
			select {
			case <-host:
			default:
				t.Fatal("pending host access was not cancelled")
			}
			hostAway := action == "host-leave" || action == "host-disconnect"
			select {
			case <-guest:
				if hostAway {
					t.Fatal("host departure cancelled the guest grant")
				}
			default:
				if !hostAway {
					t.Fatal("ended seat retained the guest grant")
				}
			}
			sendEvent(f.a, micGrant(j)) // late confirmation cannot reissue either grant
			for _, u := range append(f.events("A")[before:], f.events("B")[beforeGuest:]...) {
				if u.Updated.GetAccess() != "" || u.Updated.GetSubscribeAccess() != "" {
					t.Fatal("private grant replayed after departure or seat termination")
				}
			}
		})
	}
}

func TestMicWatchLossCancelsBothDeliveriesAC150(t *testing.T) {
	q := &micApplication{id: "Q1", live: "L1", user: "B", phase: pb.MicState_MIC_ACTIVE}
	s := state{profile: testProfile(), members: map[string]member{"A": {peer: &Peer{}}, "B": {peer: &Peer{}}},
		seat: q, micByUser: map[string]*micApplication{"B": q}}
	host, guest := s.delivery("A", speaking), s.delivery("B", speaking)
	s.endWatch(&watch{user: "B"}, pb.WatchState_WATCH_CANCELLED, "", false, false)
	if s.seat != nil || q.reason != "WATCH_REQUIRED" {
		t.Fatal("watch loss did not end the seat")
	}
	for _, ch := range []<-chan struct{}{host, guest} {
		select {
		case <-ch:
		default:
			t.Fatal("watch loss retained private mic delivery")
		}
	}
}
