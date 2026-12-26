package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"sync"
	"time"

	pb "github.com/Hex4C59/live-mesh/generated/go/client/v1"
	"github.com/Hex4C59/live-mesh/server/internal/cluster"
	"github.com/Hex4C59/live-mesh/server/internal/controlstore"
	"github.com/Hex4C59/live-mesh/server/internal/interaction"
	"github.com/Hex4C59/live-mesh/server/internal/observability"
	"github.com/Hex4C59/live-mesh/server/internal/room"
	"github.com/nats-io/nats.go"
	"go.opentelemetry.io/otel/attribute"
	"google.golang.org/protobuf/proto"
)

const (
	defaultLeaseTTL = 6 * time.Second
)

// ClusterConfig configures multi-instance routing, PostgreSQL room leases,
// Redis route/session directory, and NATS inter-instance forwarding (M3).
type ClusterConfig struct {
	InstanceID    string
	Bus           *cluster.Bus
	Directory     *cluster.Directory
	LeaseStore    *controlstore.Store
	Media         room.Media
	LeaseTTL      time.Duration
	RenewInterval time.Duration
	GatewayTTL    time.Duration
}

type remotePeer struct {
	gatewayID string
	sessionID string
	userID    string
	peer      *room.Peer
}

type detachPayload struct {
	LostAtUnixNano int64 `json:"lost_at_unix_nano,omitempty"`
}

type clusterCoordinator struct {
	server        *Server
	instanceID    string
	bus           *cluster.Bus
	dir           *cluster.Directory
	leaseStore    *controlstore.Store
	router        *cluster.RoomRouter
	media         room.Media
	leaseTTL      time.Duration
	renewInterval time.Duration
	gatewayTTL    time.Duration

	mu          sync.RWMutex
	actor       *room.Actor
	hub         *interaction.Hub
	ownerEpoch  int64
	leaseUntil  time.Time
	cmdSub      *nats.Subscription
	remotePeers map[string]*remotePeer // key: gatewayID + "|" + sessionID

	directSub    *nats.Subscription
	eventSub     *nats.Subscription
	wakeElection chan struct{}
	cancel       context.CancelFunc
	wg           sync.WaitGroup
}

func newClusterCoordinator(s *Server, cfg ClusterConfig) (*clusterCoordinator, error) {
	if cfg.InstanceID == "" || cfg.Bus == nil || cfg.LeaseStore == nil || cfg.Media == nil {
		return nil, errors.New("INVALID_CLUSTER_CONFIG")
	}
	leaseTTL := cfg.LeaseTTL
	if leaseTTL <= 0 {
		leaseTTL = defaultLeaseTTL
	}
	renewInterval := cfg.RenewInterval
	if renewInterval <= 0 {
		renewInterval = leaseTTL / 3
		if renewInterval < 50*time.Millisecond {
			renewInterval = 50 * time.Millisecond
		}
	}
	gwTTL := cfg.GatewayTTL
	if gwTTL <= 0 {
		gwTTL = leaseTTL
	}
	return &clusterCoordinator{
		server:        s,
		instanceID:    cfg.InstanceID,
		bus:           cfg.Bus,
		dir:           cfg.Directory,
		leaseStore:    cfg.LeaseStore,
		router:        cluster.NewRoomRouter(cfg.Directory, cfg.LeaseStore, leaseTTL),
		media:         cfg.Media,
		leaseTTL:      leaseTTL,
		renewInterval: renewInterval,
		gatewayTTL:    gwTTL,
		remotePeers:   make(map[string]*remotePeer),
		wakeElection:  make(chan struct{}, 1),
	}, nil
}

func (c *clusterCoordinator) Start(parent context.Context) error {
	ctx, cancel := context.WithCancel(parent)
	c.cancel = cancel

	// 1. Register gateway liveness immediately before accepting traffic.
	if c.dir != nil {
		_ = c.dir.HeartbeatGateway(ctx, c.instanceID, c.gatewayTTL)
	}

	// 2. Subscribe to private direct messages and room-level cluster events.
	directSub, err := c.bus.SubscribeDirect(c.handleDirectMessage)
	if err != nil {
		cancel()
		return err
	}
	c.directSub = directSub

	eventSub, err := c.bus.SubscribeRoomEvents(c.server.profile.ID, c.handleRoomEvent)
	if err != nil {
		_ = directSub.Unsubscribe()
		cancel()
		return err
	}
	c.eventSub = eventSub

	// 3. Initial lease attempt so the first instance becomes owner before READY.
	c.tryAcquireOrObserve(ctx)

	// 4. Launch gateway heartbeat and lease watchdog/election loops.
	c.wg.Add(2)
	go c.gatewayHeartbeatLoop(ctx)
	go c.watchdogLoop(ctx)
	return nil
}

func (c *clusterCoordinator) Stop() {
	if c.cancel != nil {
		c.cancel()
	}
	c.wg.Wait()

	if c.directSub != nil {
		_ = c.directSub.Unsubscribe()
	}
	if c.eventSub != nil {
		_ = c.eventSub.Unsubscribe()
	}

	c.mu.Lock()
	actor := c.actor
	epoch := c.ownerEpoch
	cmdSub := c.cmdSub
	c.actor = nil
	c.hub = nil
	c.ownerEpoch = 0
	c.cmdSub = nil
	c.remotePeers = make(map[string]*remotePeer)
	c.mu.Unlock()

	if cmdSub != nil {
		_ = cmdSub.Unsubscribe()
	}
	if actor != nil {
		actor.Close()
	}
	if epoch > 0 {
		relCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = c.leaseStore.ReleaseRoomLease(relCtx, c.server.profile.ID, c.instanceID, epoch)
		if c.dir != nil {
			_ = c.dir.DeleteRoomRoute(relCtx, c.server.profile.ID, epoch)
		}
		cancel()
	}
	if c.dir != nil {
		rmCtx, cancel := context.WithTimeout(context.Background(), time.Second)
		_ = c.dir.RemoveGateway(rmCtx, c.instanceID)
		cancel()
	}
}

func (c *clusterCoordinator) ownerState() (*room.Actor, *interaction.Hub, int64, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.actor == nil || c.actor.Fenced() {
		return nil, nil, c.ownerEpoch, false
	}
	return c.actor, c.hub, c.ownerEpoch, true
}

func (c *clusterCoordinator) currentEpoch() int64 {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.ownerEpoch
}

func (c *clusterCoordinator) triggerElection() {
	select {
	case c.wakeElection <- struct{}{}:
	default:
	}
}

func (c *clusterCoordinator) gatewayHeartbeatLoop(ctx context.Context) {
	defer c.wg.Done()
	interval := c.gatewayTTL / 3
	if interval < 50*time.Millisecond {
		interval = 50 * time.Millisecond
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if c.dir != nil {
				_ = c.dir.HeartbeatGateway(ctx, c.instanceID, c.gatewayTTL)
			}
		}
	}
}

func (c *clusterCoordinator) watchdogLoop(ctx context.Context) {
	defer c.wg.Done()
	interval := c.renewInterval
	if interval > 250*time.Millisecond {
		// Poll standby faster so failover meets the <= 2s takeover budget (AC-84).
	}
	ticker := time.NewTicker(min(interval, 200*time.Millisecond))
	defer ticker.Stop()
	lastRenew := time.Now()
	lastReap := time.Now()
	for {
		select {
		case <-ctx.Done():
			return
		case <-c.wakeElection:
			if _, _, _, isOwner := c.ownerState(); !isOwner {
				c.tryAcquireOrObserve(ctx)
			}
		case now := <-ticker.C:
			_, _, epoch, isOwner := c.ownerState()
			if isOwner {
				if now.Sub(lastRenew) >= c.renewInterval {
					lastRenew = now
					c.renewOwnedLease(ctx, epoch)
				}
				if now.Sub(lastReap) >= c.gatewayTTL/2 {
					lastReap = now
					c.reapDeadGateways(ctx)
				}
			} else {
				c.tryAcquireOrObserve(ctx)
				lastRenew = now
				lastReap = now
			}
		}
	}
}

func (c *clusterCoordinator) tryAcquireOrObserve(ctx context.Context) {
	start := time.Now()
	qctx, cancel := context.WithTimeout(ctx, controlstore.OnlineBudget)
	info, err := c.leaseStore.AcquireRoomLease(qctx, c.server.profile.ID, c.instanceID, c.leaseTTL)
	cancel()
	if err != nil {
		return
	}
	if !info.Acquired {
		if info.Active && info.OwnerID != "" && c.dir != nil {
			ttl := time.Until(info.LeaseUntil)
			if ttl <= 0 || ttl > c.leaseTTL {
				ttl = c.leaseTTL
			}
			_ = c.dir.SetRoomRoute(ctx, cluster.RouteEntry{
				RoomID:     c.server.profile.ID,
				OwnerID:    info.OwnerID,
				OwnerEpoch: info.OwnerEpoch,
				LeaseUntil: info.LeaseUntil,
			}, ttl)
		}
		return
	}

	// Acquired lease with info.OwnerEpoch: recover room state under fence.
	fencedStore := c.leaseStore.WithFence(c.instanceID, info.OwnerEpoch)
	rctx, rcancel := context.WithTimeout(ctx, controlstore.StartupBudget)
	snap, err := fencedStore.RecoverRoom(rctx, c.server.profile.ID, time.Now().UTC())
	rcancel()
	if err != nil {
		c.server.log.Warn("cluster_owner_recover_failed",
			"instance_id", c.instanceID, "owner_epoch", info.OwnerEpoch,
			"room_id", c.server.profile.ID, "error", err.Error())
		relCtx, relCancel := context.WithTimeout(context.Background(), time.Second)
		_ = c.leaseStore.ReleaseRoomLease(relCtx, c.server.profile.ID, c.instanceID, info.OwnerEpoch)
		relCancel()
		return
	}

	hub := interaction.New(c.server.profile.ID, c.server.ranks)
	actor := room.NewWithRecovery(c.server.profile, c.media, hub, c.server.now, fencedStore, snap)
	actor.SetOwnerEpoch(info.OwnerEpoch)

	cmdSub, err := c.bus.SubscribeRoomCommands(c.server.profile.ID, c.handleRemoteCommand)
	if err != nil {
		actor.Close()
		relCtx, relCancel := context.WithTimeout(context.Background(), time.Second)
		_ = c.leaseStore.ReleaseRoomLease(relCtx, c.server.profile.ID, c.instanceID, info.OwnerEpoch)
		relCancel()
		return
	}

	c.mu.Lock()
	c.actor = actor
	c.hub = hub
	c.ownerEpoch = info.OwnerEpoch
	c.leaseUntil = info.LeaseUntil
	c.cmdSub = cmdSub
	c.remotePeers = make(map[string]*remotePeer)
	c.mu.Unlock()

	if c.dir != nil {
		_ = c.dir.SetRoomRoute(ctx, cluster.RouteEntry{
			RoomID:     c.server.profile.ID,
			OwnerID:    c.instanceID,
			OwnerEpoch: info.OwnerEpoch,
			LeaseUntil: info.LeaseUntil,
		}, c.leaseTTL)
	}
	_ = c.bus.PublishRoomEvent(cluster.RoomEvent{
		RoomID:     c.server.profile.ID,
		OwnerID:    c.instanceID,
		OwnerEpoch: info.OwnerEpoch,
		Kind:       "OWNER_TAKEOVER",
	})
	c.server.obs.SetClusterOwnerEpoch(info.OwnerEpoch)
	c.server.obs.IncClusterLeaseEvent("acquired")
	c.server.log.Info("cluster_owner_acquired",
		"instance_id", c.instanceID,
		"owner_epoch", info.OwnerEpoch,
		"room_id", c.server.profile.ID,
		"takeover_ms", time.Since(start).Milliseconds(),
		"unsettled_ops", len(snap.UnsettledOps),
	)
}

func (c *clusterCoordinator) renewOwnedLease(ctx context.Context, epoch int64) {
	rctx, cancel := context.WithTimeout(ctx, controlstore.OnlineBudget)
	until, err := c.leaseStore.RenewRoomLease(rctx, c.server.profile.ID, c.instanceID, epoch, c.leaseTTL)
	cancel()
	if err == nil {
		c.mu.Lock()
		if c.ownerEpoch == epoch {
			c.leaseUntil = until
		}
		c.mu.Unlock()
		if c.dir != nil {
			_ = c.dir.SetRoomRoute(ctx, cluster.RouteEntry{
				RoomID:     c.server.profile.ID,
				OwnerID:    c.instanceID,
				OwnerEpoch: epoch,
				LeaseUntil: until,
			}, c.leaseTTL)
		}
		return
	}
	c.server.obs.IncClusterLeaseEvent("renew_failed")
	c.mu.RLock()
	deadline := c.leaseUntil
	c.mu.RUnlock()
	if errors.Is(err, controlstore.ErrLeaseLost) || !time.Now().UTC().Before(deadline) {
		c.selfFence(epoch, err.Error())
	}
}

// selfFence immediately stops all writes, media callbacks, and NATS handling
// for the fenced epoch and disconnects local room sessions (AC-77).
func (c *clusterCoordinator) selfFence(epoch int64, reason string) {
	c.mu.Lock()
	if c.actor == nil || c.ownerEpoch != epoch {
		c.mu.Unlock()
		return
	}
	actor := c.actor
	cmdSub := c.cmdSub
	c.actor = nil
	c.hub = nil
	c.cmdSub = nil
	c.remotePeers = make(map[string]*remotePeer)
	c.mu.Unlock()

	actor.Fence()
	if cmdSub != nil {
		_ = cmdSub.Unsubscribe()
	}
	_ = c.bus.PublishRoomEvent(cluster.RoomEvent{
		RoomID:     c.server.profile.ID,
		OwnerID:    c.instanceID,
		OwnerEpoch: epoch,
		Kind:       "OWNER_FENCED",
	})
	c.server.obs.SetClusterOwnerEpoch(0)
	c.server.obs.IncClusterLeaseEvent("fenced")
	c.server.log.Warn("cluster_owner_fenced",
		"instance_id", c.instanceID,
		"owner_epoch", epoch,
		"room_id", c.server.profile.ID,
		"reason", reason,
	)

	// Disconnect local sessions so they reconnect cleanly to the new owner.
	c.server.mu.Lock()
	sessions := make([]*session, 0, len(c.server.active))
	for _, s := range c.server.active {
		sessions = append(sessions, s)
	}
	c.server.mu.Unlock()
	for _, sess := range sessions {
		sess.out.cancel(errors.New("OWNER_FENCED"))
	}
	go actor.Close()
}

// reapDeadGateways checks Redis liveness for all remote gateways with active
// proxy peers and batch-detaches members from crashed gateways (AC-83).
func (c *clusterCoordinator) reapDeadGateways(ctx context.Context) {
	if c.dir == nil {
		return
	}
	c.mu.RLock()
	actor := c.actor
	if actor == nil || actor.Fenced() || len(c.remotePeers) == 0 {
		c.mu.RUnlock()
		return
	}
	gwSet := make(map[string]struct{})
	for _, rp := range c.remotePeers {
		gwSet[rp.gatewayID] = struct{}{}
	}
	c.mu.RUnlock()

	for gwID := range gwSet {
		alive, err := c.dir.IsGatewayAlive(ctx, gwID)
		if err != nil || alive {
			continue
		}
		c.mu.Lock()
		var dead []*remotePeer
		for k, rp := range c.remotePeers {
			if rp.gatewayID == gwID {
				dead = append(dead, rp)
				delete(c.remotePeers, k)
			}
		}
		curActor := c.actor
		epoch := c.ownerEpoch
		c.mu.Unlock()

		if curActor == nil || curActor.Fenced() || len(dead) == 0 {
			continue
		}
		now := c.server.now()
		for _, rp := range dead {
			curActor.Detach(rp.peer, room.Departure{LostAt: now})
		}
		c.server.log.Info("cluster_reaped_dead_gateway",
			"instance_id", c.instanceID,
			"owner_epoch", epoch,
			"dead_gateway_id", gwID,
			"detached_members", len(dead),
		)
	}
}

func remotePeerKey(gatewayID, sessionID string) string {
	return gatewayID + "|" + sessionID
}

func (c *clusterCoordinator) getOrCreateRemotePeer(gatewayID, sessionID, userID string, epoch int64) *remotePeer {
	key := remotePeerKey(gatewayID, sessionID)
	c.mu.Lock()
	defer c.mu.Unlock()
	if rp, ok := c.remotePeers[key]; ok {
		return rp
	}
	p := &room.Peer{
		User: userID,
		Notify: func(u room.Update) {
			msg := buildUpdateEnvelope(c.server.profile.ID, sessionID, u)
			if msg == nil {
				return
			}
			raw, err := proto.Marshal(msg)
			if err != nil {
				return
			}
			_ = c.bus.PublishDirect(cluster.DirectMessage{
				RoomID:     c.server.profile.ID,
				OwnerID:    c.instanceID,
				OwnerEpoch: epoch,
				GatewayID:  gatewayID,
				SessionID:  sessionID,
				UserID:     userID,
				RequestID:  msg.RequestId,
				Kind:       "CONTROL",
				Payload:    raw,
			})
		},
	}
	p.Interactions.NotifyPressure = func(status *pb.DegradationChanged, _ <-chan struct{}) {
		msg := &pb.Envelope{
			Version: 1, RequestId: "degradation-" + strconv.FormatUint(status.Revision, 10),
			SessionId: sessionID, RoomId: c.server.profile.ID,
			Payload: &pb.Envelope_DegradationChanged{DegradationChanged: status},
		}
		raw, err := proto.Marshal(msg)
		if err != nil {
			return
		}
		_ = c.bus.PublishDirect(cluster.DirectMessage{
			RoomID: c.server.profile.ID, OwnerID: c.instanceID, OwnerEpoch: epoch,
			GatewayID: gatewayID, SessionID: sessionID, UserID: userID,
			Kind: "DEGRADATION", Payload: raw,
		})
	}
	p.Interactions.Deliver = func(b *pb.InteractionBatch, _ <-chan struct{}) {
		prefix := "batch-"
		if b.Likes != nil {
			prefix = "likes-"
		}
		msg := &pb.Envelope{
			Version: 1, RequestId: prefix + strconv.FormatUint(b.BatchId, 10),
			SessionId: sessionID, RoomId: c.server.profile.ID,
			Payload: &pb.Envelope_InteractionBatch{InteractionBatch: b},
		}
		raw, err := proto.Marshal(msg)
		if err != nil {
			return
		}
		_ = c.bus.PublishDirect(cluster.DirectMessage{
			RoomID: c.server.profile.ID, OwnerID: c.instanceID, OwnerEpoch: epoch,
			GatewayID: gatewayID, SessionID: sessionID, UserID: userID,
			Kind: "INTERACTION", Payload: raw,
		})
	}
	rp := &remotePeer{gatewayID: gatewayID, sessionID: sessionID, userID: userID, peer: p}
	c.remotePeers[key] = rp
	return rp
}

func (c *clusterCoordinator) handleRemoteCommand(req cluster.CommandRequest) cluster.CommandResponse {
	actor, _, epoch, isOwner := c.ownerState()
	if !isOwner || actor == nil {
		return cluster.CommandResponse{NotOwner: true, CurrentEpoch: epoch}
	}
	if req.TargetEpoch > 0 && req.TargetEpoch != epoch {
		return cluster.CommandResponse{NotOwner: true, CurrentOwner: c.instanceID, CurrentEpoch: epoch}
	}
	if req.RoomID != 0 && req.RoomID != c.server.profile.ID {
		return c.marshalErrorResp(req.RequestID, "ROOM_NOT_FOUND")
	}

	if req.Kind == "DETACH" {
		key := remotePeerKey(req.GatewayID, req.SessionID)
		c.mu.Lock()
		rp := c.remotePeers[key]
		delete(c.remotePeers, key)
		c.mu.Unlock()
		if rp != nil {
			var dp detachPayload
			_ = json.Unmarshal(req.Payload, &dp)
			var exit room.Departure
			if dp.LostAtUnixNano > 0 {
				exit.LostAt = time.Unix(0, dp.LostAtUnixNano)
			}
			actor.Detach(rp.peer, exit)
		}
		return cluster.CommandResponse{OK: true}
	}

	var env pb.Envelope
	if err := proto.Unmarshal(req.Payload, &env); err != nil {
		return c.marshalErrorResp(req.RequestID, "INVALID_ENVELOPE")
	}
	rp := c.getOrCreateRemotePeer(req.GatewayID, req.SessionID, req.UserID, epoch)

	// Handle interaction commands (SendChat / SendLike).
	if env.GetSendChat() != nil || env.GetLike() != nil {
		res := &pb.Envelope{Version: 1, RequestId: env.RequestId}
		ack := &pb.InteractionAck{}
		var code string
		if m := env.GetLike(); m != nil {
			code = actor.SendLike(rp.peer, env.RoomId, m)
			ack.Kind, ack.LiveId, ack.JoinedRevision, ack.EventId = pb.InteractionKind_INTERACTION_LIKE, m.LiveId, m.JoinedRevision, m.EventId
		} else {
			m := env.GetSendChat()
			code = actor.SendChat(rp.peer, env.RoomId, m)
			ack.Kind, ack.LiveId, ack.JoinedRevision, ack.EventId = pb.InteractionKind_INTERACTION_CHAT, m.LiveId, m.JoinedRevision, m.EventId
		}
		switch code {
		case "CHAT_ACCEPTED", "CHAT_DUPLICATE", "LIKE_ACCEPTED", "LIKE_DUPLICATE":
			res.SessionId, res.RoomId = req.SessionID, env.RoomId
			ack.Duplicate = code == "CHAT_DUPLICATE" || code == "LIKE_DUPLICATE"
			res.Payload = &pb.Envelope_InteractionAck{InteractionAck: ack}
		default:
			res.Payload = &pb.Envelope_Error{Error: &pb.Error{Code: code}}
		}
		raw, _ := proto.Marshal(res)
		return cluster.CommandResponse{OK: true, Payload: raw}
	}

	// Handle GetRoomRank on Owner.
	if m := env.GetGetRoomRank(); m != nil {
		access, code := actor.Rank(rp.peer, env.RoomId, m)
		if code != "" {
			return c.marshalErrorResp(env.RequestId, code)
		}
		if m.Limit < 1 || m.Limit > 50 {
			return c.marshalErrorResp(env.RequestId, "INVALID_RANK_LIMIT")
		}
		rctx, cancel := context.WithTimeout(context.Background(), time.Second)
		snap, err := access.Board.Read(rctx, req.UserID, int(m.Limit))
		cancel()
		out := &pb.Envelope{Version: 1, RequestId: env.RequestId}
		if err != nil {
			out.Payload = &pb.Envelope_Error{Error: &pb.Error{Code: "RANK_UNAVAILABLE"}}
		} else {
			r := &pb.RankSnapshot{
				LiveId: m.LiveId, JoinedRevision: m.JoinedRevision, Limit: m.Limit,
				Version: snap.Version, AsOfMs: snap.AsOf, LagMs: uint64(max(0, time.Now().UnixMilli()-snap.AsOf)),
			}
			for _, entry := range snap.Top {
				r.Entries = append(r.Entries, rankEntry(entry))
			}
			if snap.Self != nil {
				r.Self = rankEntry(*snap.Self)
			}
			out.SessionId, out.RoomId = req.SessionID, env.RoomId
			out.Payload = &pb.Envelope_RankSnapshot{RankSnapshot: r}
		}
		raw, _ := proto.Marshal(out)
		return cluster.CommandResponse{OK: true, Payload: raw}
	}

	// Handle room control commands (Join, Leave, StartLive, StopLive, Mic, Watch, Query).
	cmd, ok := envelopeToRoomCommand(&env)
	if !ok {
		return c.marshalErrorResp(env.RequestId, "UNEXPECTED_PAYLOAD")
	}
	cmdCtx := observability.ExtractTraceParent(context.Background(), req.TraceParent)
	cmdCtx, roomSpan := c.server.tracing.StartSpan(cmdCtx, "room.actor_exec", attribute.String("gateway_id", req.GatewayID))
	defer roomSpan.End()
	res := actor.Apply(rp.peer, cmd, nil)
	if cmd.Action == room.Leave {
		c.mu.Lock()
		delete(c.remotePeers, remotePeerKey(req.GatewayID, req.SessionID))
		c.mu.Unlock()
	}
	tmpSession := &session{id: req.SessionID, user: req.UserID}
	replyEnv := c.server.buildRoomReply(tmpSession, &env, cmd, res)
	raw, _ := proto.Marshal(replyEnv)
	logAttrs := []any{
		"instance_id", c.instanceID,
		"owner_epoch", epoch,
		"gateway_id", req.GatewayID,
		"request_id", safeDiagnosticID(req.RequestID),
		"command_id", safeCommandID(req.CommandID),
		"room_id", env.RoomId,
		"result", res.Code,
	}
	logAttrs = append(logAttrs, observability.LogFields(cmdCtx)...)
	c.server.log.Info("cluster_owner_command", logAttrs...)
	return cluster.CommandResponse{OK: true, Payload: raw}
}

func (c *clusterCoordinator) marshalErrorResp(requestID, code string) cluster.CommandResponse {
	env := &pb.Envelope{
		Version:   1,
		RequestId: requestID,
		Payload:   &pb.Envelope_Error{Error: &pb.Error{Code: code}},
	}
	raw, _ := proto.Marshal(env)
	return cluster.CommandResponse{OK: true, ErrorCode: code, Payload: raw}
}

func (c *clusterCoordinator) forwardEnvelope(ctx context.Context, x *session, req *pb.Envelope) (*pb.Envelope, error) {
	raw, err := proto.Marshal(req)
	if err != nil {
		return nil, err
	}
	started := time.Now()
	action, _ := classifyEnvelope(req)
	fctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	resp, err := c.bus.ForwardCommand(fctx, c.router, cluster.CommandRequest{
		RequestID:   req.RequestId,
		CommandID:   req.CommandId,
		RoomID:      req.RoomId,
		UserID:      x.user,
		GatewayID:   c.instanceID,
		SessionID:   x.id,
		Kind:        "ENVELOPE",
		Payload:     raw,
		TraceParent: observability.InjectTraceParent(fctx),
	})
	if err != nil {
		c.server.obs.ObserveClusterForward(action, "error", time.Since(started))
		if errors.Is(err, cluster.ErrNoRoomOwner) || errors.Is(err, cluster.ErrForwardTimeout) || errors.Is(err, cluster.ErrNotOwner) {
			c.triggerElection()
		}
		return nil, err
	}
	c.server.obs.ObserveClusterForward(action, "ok", time.Since(started))
	var out pb.Envelope
	if err := proto.Unmarshal(resp.Payload, &out); err != nil {
		return nil, err
	}
	if out.SessionId != "" {
		out.SessionId = x.id
	}
	return &out, nil
}

func (c *clusterCoordinator) forwardDetach(x *session, exit room.Departure) {
	payload, _ := json.Marshal(detachPayload{LostAtUnixNano: exit.LostAt.UnixNano()})
	fctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_, _ = c.bus.ForwardCommand(fctx, c.router, cluster.CommandRequest{
		RoomID:    c.server.profile.ID,
		UserID:    x.user,
		GatewayID: c.instanceID,
		SessionID: x.id,
		Kind:      "DETACH",
		Payload:   payload,
	})
}

func (c *clusterCoordinator) handleDirectMessage(dm cluster.DirectMessage) {
	c.server.mu.Lock()
	x := c.server.active[dm.UserID]
	c.server.mu.Unlock()
	if x == nil || x.id != dm.SessionID {
		return
	}
	var env pb.Envelope
	if err := proto.Unmarshal(dm.Payload, &env); err != nil {
		return
	}
	env.SessionId = x.id

	switch dm.Kind {
	case "INTERACTION":
		if env.GetInteractionBatch() != nil {
			x.out.push(&env, nil)
		}
	case "DEGRADATION":
		if env.GetDegradationChanged() != nil {
			x.out.status(&env, nil)
		}
	default:
		mic := env.GetMicUpdated()
		if mic.GetSubscribeAccess() != "" && (x.user != c.server.profile.Owner || env.RoomId != c.server.profile.ID ||
			mic.Access != "" || mic.GetStatus().GetState() != pb.MicState_MIC_ACTIVE || env.EventSeq != 0) {
			return
		}
		if env.EventSeq > 0 || mic != nil {
			switch x.cursor.Accept(dm.OwnerEpoch, env.EventSeq) {
			case cluster.EventStaleEpoch, cluster.EventDuplicate:
				return
			case cluster.EventGap:
				c.server.log.Warn("cluster_event_gap",
					"instance_id", c.instanceID,
					"owner_epoch", dm.OwnerEpoch,
					"event_seq", env.EventSeq,
				)
			}
		}
		x.out.enqueueControl(delivery{message: &env, remoteHost: x.user == c.server.profile.Owner})
	}
}

func (c *clusterCoordinator) handleRoomEvent(ev cluster.RoomEvent) {
	switch ev.Kind {
	case "OWNER_TAKEOVER":
		if ev.OwnerID != c.instanceID && c.dir != nil {
			_ = c.dir.SetRoomRoute(context.Background(), cluster.RouteEntry{
				RoomID:     ev.RoomID,
				OwnerID:    ev.OwnerID,
				OwnerEpoch: ev.OwnerEpoch,
				LeaseUntil: time.Now().UTC().Add(c.leaseTTL),
			}, c.leaseTTL)
		}
	case "OWNER_FENCED":
		if ev.OwnerID != c.instanceID {
			c.triggerElection()
		}
	}
}

func buildUpdateEnvelope(roomID uint64, sessionID string, u room.Update) *pb.Envelope {
	msg := &pb.Envelope{Version: 1, EventSeq: u.Seq, SessionId: sessionID, RoomId: roomID}
	switch {
	case u.Roster != nil:
		msg.RequestId = "room-event-" + strconv.FormatUint(u.Roster.Revision, 10)
		msg.Payload = &pb.Envelope_RoomSnapshot{RoomSnapshot: &pb.RoomSnapshot{Roster: u.Roster}}
	case u.Live != nil:
		msg.RequestId = "live-event-" + strconv.FormatUint(u.Live.Revision, 10)
		msg.Payload = &pb.Envelope_LiveSnapshot{LiveSnapshot: u.Live}
	case u.Requested != nil:
		msg.RequestId = "mic-request-" + u.Requested.Status.ApplicationId
		msg.Payload = &pb.Envelope_MicRequested{MicRequested: u.Requested}
	case u.Updated != nil:
		m := u.Updated.Status
		msg.RequestId = "mic-update-" + m.ApplicationId + "-" + strconv.FormatUint(m.Revision, 10)
		msg.Payload = &pb.Envelope_MicUpdated{MicUpdated: u.Updated}
	case u.Seat != nil:
		msg.RequestId = "mic-seat-" + u.Seat.LiveId + "-" + strconv.FormatUint(u.Seat.Revision, 10)
		msg.Payload = &pb.Envelope_MicChanged{MicChanged: u.Seat}
	case u.Watch != nil:
		status := u.Watch.Status
		msg.RequestId = "watch-event-" + status.WatchId + "-" + strconv.FormatUint(status.Revision, 10)
		msg.Payload = &pb.Envelope_WatchChanged{WatchChanged: u.Watch}
	case u.Access != nil:
		msg.RequestId = "publish-event-" + u.Access.OperationId
		msg.Payload = &pb.Envelope_PublishAccess{PublishAccess: u.Access}
	default:
		return nil
	}
	return msg
}

func envelopeToRoomCommand(req *pb.Envelope) (room.Command, bool) {
	cmd := room.Command{RoomID: req.RoomId, RequestID: req.RequestId, CommandID: req.CommandId}
	switch v := req.Payload.(type) {
	case *pb.Envelope_JoinRoom:
		cmd.Action, cmd.Nickname = room.Join, v.JoinRoom.Nickname
	case *pb.Envelope_LeaveRoom:
		cmd.Action = room.Leave
	case *pb.Envelope_StartLive:
		cmd.Action = room.Start
	case *pb.Envelope_StopLive:
		cmd.Action, cmd.Target = room.Stop, v.StopLive.LiveId
	case *pb.Envelope_MicQuery:
		cmd.Action, cmd.Target = room.QueryMic, v.MicQuery.ApplicationId
	case *pb.Envelope_DecideMic:
		cmd.Action, cmd.LiveID, cmd.Target = room.ApproveMic, v.DecideMic.LiveId, v.DecideMic.ApplicationId
		if v.DecideMic.Decision == pb.MicDecision_MIC_REJECT {
			cmd.Action = room.RejectMic
		}
	case *pb.Envelope_LeaveMic:
		cmd.Action, cmd.LiveID, cmd.Target = room.LeaveMic, v.LeaveMic.LiveId, v.LeaveMic.ApplicationId
	case *pb.Envelope_ApplyMic:
		cmd.Action, cmd.LiveID = room.ApplyMic, v.ApplyMic.LiveId
	case *pb.Envelope_WatchQuery:
		cmd.Action, cmd.Target = room.QueryWatch, v.WatchQuery.WatchId
	case *pb.Envelope_GetOperation:
		cmd.Action, cmd.Target = room.Query, v.GetOperation.OperationId
	case *pb.Envelope_GetCommandResult:
		cmd.Action, cmd.Target = room.QueryCommandResult, v.GetCommandResult.CommandId
	default:
		return room.Command{}, false
	}
	return cmd, true
}

func safeDiagnosticID(id string) string {
	if diagnosticID.MatchString(id) {
		return id
	}
	return ""
}

func safeCommandID(id string) string {
	if controlstore.ValidCommandID(id) {
		return id
	}
	return ""
}
