// Package gateway owns local authentication and live WebSocket connections.
package gateway

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Hex4C59/live-mesh/server/internal/interaction"
	"github.com/Hex4C59/live-mesh/server/internal/ranking"
	"github.com/Hex4C59/live-mesh/server/internal/room"
	"github.com/coder/websocket"
)

type ProfileQuery func(context.Context, uint64) (room.Profile, string)
type Server struct {
	query       ProfileQuery
	profile     room.Profile
	lobby       *room.Actor
	identity    map[string]string
	log         *slog.Logger
	serial      atomic.Uint64
	mu          sync.Mutex
	active      map[string]*session
	connections int
	stopping    bool
	workers     sync.WaitGroup
}

// Credentials maps preset user IDs to loopback-only test tokens.
type Credentials map[string]string

func New(profile room.Profile, query ProfileQuery, tokens Credentials, log *slog.Logger, media room.Media, ranks *ranking.Service) (*Server, error) {
	if query == nil {
		return nil, errors.New("missing profile query")
	}
	if !profile.Valid() {
		return nil, errors.New("INVALID_PROFILE")
	}
	identity := make(map[string]string, len(tokens))
	if tokens["A"] == "" || tokens["B"] == "" {
		return nil, errors.New("missing host or viewer credential")
	}
	for user, token := range tokens {
		if (user != "A" && user != "B" && user != "C") || token == "" || identity[token] != "" {
			return nil, errors.New("invalid or duplicate test credential")
		}
		identity[token] = user
	}
	if media == nil {
		return nil, errors.New("missing media adapter")
	}
	interactions := interaction.New(profile.ID, ranks)
	return &Server{
		query: query, profile: profile, lobby: room.New(profile, media, interactions),
		identity: identity, active: make(map[string]*session), log: log,
	}, nil
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/ws" || r.URL.RawQuery != "" {
		http.NotFound(w, r)
		return
	}
	if r.Header.Values("Origin") != nil {
		http.Error(w, "native clients only", http.StatusForbidden)
		return
	}
	s.mu.Lock()
	if s.stopping {
		s.mu.Unlock()
		http.Error(w, "stopping", http.StatusServiceUnavailable)
		return
	}
	s.workers.Add(1)
	s.mu.Unlock()
	defer s.workers.Done()
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer c.CloseNow()
	c.SetReadLimit(65536)
	s.run(r.Context(), c)
}

type socket interface {
	Read(context.Context) (websocket.MessageType, []byte, error)
	Write(context.Context, websocket.MessageType, []byte) error
}

// Listen only exposes the local test endpoint. Never resolve hostnames or wildcards.
func Listen(addr string) (net.Listener, error) {
	host, _, err := net.SplitHostPort(addr)
	if err != nil || host != "127.0.0.1" {
		return nil, errors.New("expected 127.0.0.1:port")
	}
	return net.Listen("tcp4", addr)
}

func (s *Server) Serve(ctx context.Context, l net.Listener) error {
	workers, cancel := context.WithCancel(ctx)
	defer cancel()
	h := http.Server{Handler: s, ReadHeaderTimeout: authWait, BaseContext: func(net.Listener) context.Context { return workers }}
	stop := context.AfterFunc(ctx, func() { l.Close() })
	err := h.Serve(l)
	stop()
	// HTTP no longer owns upgraded connections. Close admission before waiting
	// so no handler can register work once the last worker has exited.
	s.mu.Lock()
	s.stopping = true
	s.mu.Unlock()
	cancel()
	done := make(chan int, 1)
	go func() {
		h.Close()
		s.workers.Wait()
		done <- s.lobby.Close()
	}()
	select {
	case remaining := <-done:
		s.log.Info("ws", "result", "STOPPED", "connections", s.connections, "sessions", len(s.active), "members", remaining)
		if ctx.Err() != nil && errors.Is(err, net.ErrClosed) {
			return nil
		}
		return err
	case <-time.After(5 * time.Second):
		return errors.New("shutdown deadline exceeded")
	}
}
