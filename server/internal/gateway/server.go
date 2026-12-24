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

	"github.com/Hex4C59/live-mesh/server/internal/admission"
	"github.com/Hex4C59/live-mesh/server/internal/controlstore"
	"github.com/Hex4C59/live-mesh/server/internal/interaction"
	"github.com/Hex4C59/live-mesh/server/internal/observability"
	"github.com/Hex4C59/live-mesh/server/internal/ranking"
	"github.com/Hex4C59/live-mesh/server/internal/room"
	"github.com/coder/websocket"
)

type ProfileQuery func(context.Context, uint64) (room.Profile, string)
type Server struct {
	ranks       *ranking.Service
	query       ProfileQuery
	profile     room.Profile
	lobby       *room.Actor
	hub         *interaction.Hub
	cluster     *clusterCoordinator
	obs         *observability.Metrics
	tracing     *observability.Tracing
	identity    map[string]string
	log         *slog.Logger
	serial      atomic.Uint64
	mu          sync.Mutex
	active      map[string]*session
	owners      map[string]*ownership
	issued      map[string]*ownership // guarded by mu, at most one per preset identity
	now         func() time.Time
	connections int
	upgrades    admission.Window
	pendingAuth int
	stopping    bool
	workers     sync.WaitGroup
}

// Credentials maps preset user IDs to loopback-only test tokens.
type Credentials map[string]string

func New(profile room.Profile, query ProfileQuery, tokens Credentials, log *slog.Logger, media room.Media, ranks *ranking.Service) (*Server, error) {
	return newServer(profile, query, tokens, log, media, ranks, nil, controlstore.RecoverySnapshot{Room: controlstore.RoomState{RoomID: profile.ID}}, time.Now)
}

func NewWithControl(profile room.Profile, query ProfileQuery, tokens Credentials, log *slog.Logger, media room.Media, ranks *ranking.Service, ctrlStore room.ControlStore, ctrlState controlstore.RoomState) (*Server, error) {
	return newServer(profile, query, tokens, log, media, ranks, ctrlStore, controlstore.RecoverySnapshot{Room: ctrlState}, time.Now)
}

func NewWithRecovery(profile room.Profile, query ProfileQuery, tokens Credentials, log *slog.Logger, media room.Media, ranks *ranking.Service, ctrlStore room.ControlStore, recovery controlstore.RecoverySnapshot) (*Server, error) {
	return newServer(profile, query, tokens, log, media, ranks, ctrlStore, recovery, time.Now)
}

// NewWithCluster creates a multi-instance Server coordinated by PostgreSQL room
// leases, Redis route/session directory, and NATS forwarding (M3).
func NewWithCluster(profile room.Profile, query ProfileQuery, tokens Credentials, log *slog.Logger, media room.Media, ranks *ranking.Service, cfg ClusterConfig) (*Server, error) {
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
		if !isAllowedUserID(user) || token == "" || identity[token] != "" {
			return nil, errors.New("invalid or duplicate test credential")
		}
		identity[token] = user
	}
	if cfg.Media == nil {
		cfg.Media = media
	}
	owners := make(map[string]*ownership)
	for _, user := range identity {
		owners[user] = &ownership{user: user}
	}
	s := &Server{
		ranks: ranks, hub: interaction.New(profile.ID, ranks), query: query, profile: profile,
		owners: owners, issued: make(map[string]*ownership), now: time.Now,
		identity: identity, active: make(map[string]*session), log: log,
	}
	coord, err := newClusterCoordinator(s, cfg)
	if err != nil {
		return nil, err
	}
	s.cluster = coord
	return s, nil
}

func (s *Server) currentLobby() (*room.Actor, *interaction.Hub, int64, bool) {
	if s.cluster != nil {
		return s.cluster.ownerState()
	}
	return s.lobby, s.hub, 0, true
}

func (s *Server) ClusterOwnerEpoch() int64 {
	if s.cluster == nil {
		return 0
	}
	return s.cluster.currentEpoch()
}

func (s *Server) IsClusterOwner() bool {
	if s.cluster == nil {
		return true
	}
	_, _, _, ok := s.cluster.ownerState()
	return ok
}

// SetObservability attaches optional Prometheus metrics and OpenTelemetry tracing (M4).
func (s *Server) SetObservability(m *observability.Metrics, tr *observability.Tracing) {
	s.obs = m
	s.tracing = tr
}

// HealthStatus returns a snapshot suitable for GET /healthz.
func (s *Server) HealthStatus() observability.HealthStatus {
	s.mu.Lock()
	activeConns := s.connections
	s.mu.Unlock()
	inst := "single"
	if s.cluster != nil {
		inst = s.cluster.instanceID
	}
	return observability.HealthStatus{
		Status:            "ok",
		InstanceID:        inst,
		IsOwner:           s.IsClusterOwner(),
		OwnerEpoch:        s.ClusterOwnerEpoch(),
		ActiveConnections: activeConns,
	}
}

// isAllowedUserID accepts preset identities A/B/C and loopback loadtest viewers V<digits>.
func isAllowedUserID(user string) bool {
	if user == "A" || user == "B" || user == "C" {
		return true
	}
	if len(user) < 2 || user[0] != 'V' {
		return false
	}
	for i := 1; i < len(user); i++ {
		if user[i] < '0' || user[i] > '9' {
			return false
		}
	}
	return true
}

func newServer(profile room.Profile, query ProfileQuery, tokens Credentials, log *slog.Logger, media room.Media, ranks *ranking.Service, ctrlStore room.ControlStore, recovery controlstore.RecoverySnapshot, now func() time.Time) (*Server, error) {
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
		if !isAllowedUserID(user) || token == "" || identity[token] != "" {
			return nil, errors.New("invalid or duplicate test credential")
		}
		identity[token] = user
	}
	if media == nil {
		return nil, errors.New("missing media adapter")
	}
	if ctrlStore == nil {
		ctrlStore = controlstore.NewMemory(profile.ID)
		recovery = controlstore.RecoverySnapshot{Room: controlstore.RoomState{RoomID: profile.ID}}
	}
	owners := make(map[string]*ownership)
	for _, user := range identity {
		owners[user] = &ownership{user: user}
	}
	interactions := interaction.New(profile.ID, ranks)
	return &Server{
		ranks: ranks, hub: interactions, query: query, profile: profile, lobby: room.NewWithRecovery(profile, media, interactions, now, ctrlStore, recovery),
		owners: owners, issued: make(map[string]*ownership), now: now,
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
	now := time.Now()
	if s.pendingAuth >= 8 || s.upgrades.Delay(now, 20) > 0 {
		s.mu.Unlock()
		w.Header().Set("Retry-After", "1")
		http.Error(w, "busy", http.StatusTooManyRequests)
		return
	}
	s.upgrades.Record(now)
	s.pendingAuth++
	s.workers.Add(1)
	s.mu.Unlock()
	defer s.workers.Done()
	release := sync.OnceFunc(func() {
		s.mu.Lock()
		s.pendingAuth--
		s.mu.Unlock()
	})
	defer release()
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer c.CloseNow()
	c.SetReadLimit(65536)
	s.run(r.Context(), c, release)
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
	if s.cluster != nil {
		if err := s.cluster.Start(workers); err != nil {
			return err
		}
	}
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
		s.clearCredentials()
		if s.cluster != nil {
			s.cluster.Stop()
			done <- 0
			return
		}
		done <- s.lobby.Close()
	}()
	select {
	case remaining := <-done:
		if s.hub != nil {
			s.hub.Report(s.log)
		}
		s.log.Info("ws", "result", "STOPPED", "connections", s.connections, "sessions", len(s.active), "members", remaining, "pending_auth", s.pendingAuth)
		if ctx.Err() != nil && errors.Is(err, net.ErrClosed) {
			return nil
		}
		return err
	case <-time.After(5 * time.Second):
		return errors.New("shutdown deadline exceeded")
	}
}
