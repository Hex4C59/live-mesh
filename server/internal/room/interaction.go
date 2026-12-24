package room

import (
	pb "github.com/Hex4C59/live-mesh/generated/go/client/v1"
	"github.com/Hex4C59/live-mesh/server/internal/interaction"
)

type audiencePublisher interface {
	Update(string, map[string]interaction.Member) interaction.Snapshot
	Current() interaction.Snapshot
}

// SendChat never waits for a turn on the room command queue.
func (a *Actor) SendChat(p *Peer, room uint64, m *pb.SendChat) string {
	if a.fenced.Load() {
		return "ROOM_UNAVAILABLE"
	}
	return a.interactions.SendChat(p.User, &p.Interactions, room, m)
}

func (a *Actor) SendLike(p *Peer, room uint64, m *pb.Like) string {
	if a.fenced.Load() {
		return "ROOM_UNAVAILABLE"
	}
	return a.interactions.SendLike(p.User, &p.Interactions, room, m)
}

func (s *state) hasWatch(user, live string) bool {
	w := s.activeWatchByUser[user]
	return w != nil && w.job.LiveID == live && w.joined == s.members[user].joined && w.state == pb.WatchState_WATCH_GRANTED
}

// Only the actor reads the mutable roster and grants.
func (s *state) publishAudience(ready <-chan struct{}) interaction.Snapshot {
	var live string
	if s.live.current.GetPhase() == pb.LivePhase_LIVE {
		live = s.live.current.LiveId
	}
	members := make(map[string]interaction.Member, len(s.members))
	for user, m := range s.members {
		members[user] = interaction.Member{
			Endpoint: &m.peer.Interactions, Joined: m.joined, Ready: ready,
			Host: user == s.profile.Owner, Watching: s.hasWatch(user, live),
		}
	}
	return s.interactions.Update(live, members)
}

func (a *Actor) Rank(p *Peer, room uint64, m *pb.GetRoomRank) (interaction.Access, string) {
	if a.fenced.Load() {
		return interaction.Access{}, "ROOM_UNAVAILABLE"
	}
	return a.interactions.Rank(p.User, &p.Interactions, room, m.LiveId, m.JoinedRevision)
}
