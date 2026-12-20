package room

import (
	pb "github.com/Hex4C59/live-mesh/generated/go/client/v1"
	"github.com/Hex4C59/live-mesh/server/internal/interaction"
)

type audiencePublisher interface {
	Update(string, map[string]interaction.Member)
}

// SendChat never waits for a turn on the room command queue.
func (a *Actor) SendChat(p *Peer, room uint64, m *pb.SendChat) string {
	return a.chat.Send(p.User, &p.Chat, room, m)
}

func (s *state) hasWatch(user, live string) bool {
	w := s.activeWatchByUser[user]
	return w != nil && w.job.LiveID == live && w.joined == s.members[user].joined && w.state == pb.WatchState_WATCH_GRANTED
}

// Only the actor reads the mutable roster and grants.
func (s *state) publishAudience(ready <-chan struct{}) {
	var live string
	if s.live.current.GetPhase() == pb.LivePhase_LIVE {
		live = s.live.current.LiveId
	}
	members := make(map[string]interaction.Member, len(s.members))
	for user, m := range s.members {
		members[user] = interaction.Member{
			Endpoint: &m.peer.Chat, Joined: m.joined, Ready: ready,
			Allowed: user == s.profile.Owner || s.hasWatch(user, live),
		}
	}
	s.chat.Update(live, members)
}
