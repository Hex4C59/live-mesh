//go:build sessiontest && cachetest

package gateway

import (
	"context"

	"github.com/Hex4C59/live-mesh/server/internal/interaction"
)

func (s *Server) InteractionFixture() *interaction.Hub { return s.hub }

// PendingFixture observes the overlap before the test signals shutdown.
func (s *Server) PendingFixture() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pendingAuth != 1 || s.active["C"] == nil {
		return false
	}
	out := s.active["C"].out
	out.mu.Lock()
	defer out.mu.Unlock()
	return len(out.notice.items) == 1
}

// RunFixture supplies the controlled transport for the third viewer only.
// Include this connection in the server's normal shutdown barrier.
func (s *Server) RunFixture(ctx context.Context, c socket) {
	s.mu.Lock()
	if s.stopping {
		s.mu.Unlock()
		return
	}
	s.workers.Add(1)
	s.mu.Unlock()
	defer s.workers.Done()
	s.run(ctx, c, func() {})
}
