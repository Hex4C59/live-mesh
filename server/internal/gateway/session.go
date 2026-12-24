package gateway

import (
	"context"

	"errors"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	pb "github.com/Hex4C59/live-mesh/generated/go/client/v1"
	"github.com/Hex4C59/live-mesh/server/internal/cluster"
	"github.com/Hex4C59/live-mesh/server/internal/interaction"
	"github.com/Hex4C59/live-mesh/server/internal/observability"
	"github.com/Hex4C59/live-mesh/server/internal/room"
	"github.com/Hex4C59/live-mesh/server/internal/signaling"
	"github.com/coder/websocket"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

const (
	authWait  = 5 * time.Second
	heartbeat = 5 * time.Second
	idle      = 15 * time.Second
	writeWait = 2 * time.Second
)

// Each connection owns its state. Only the registry and counters are shared.
type session struct {
	rejoin      *rejoin
	querying    atomic.Bool
	heatPending atomic.Bool
	rank        atomic.Pointer[interaction.Access]
	cursor      cluster.EventCursor
	reads       sync.WaitGroup
	out         *outbox
	peer        *room.Peer
	number      uint64
	user, id    string
	deadline    time.Time
}

func (s *Server) bind(x *session, user, id string) {
	x.user, x.id = user, id
	x.peer = &room.Peer{User: user, Notify: func(u room.Update) {
		msg := &pb.Envelope{Version: 1, EventSeq: u.Seq, SessionId: id, RoomId: s.profile.ID}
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
			return
		}
		x.out.enqueue(msg, nil, u.Invalid)
	}}
	x.peer.Interactions.NotifyPressure = func(status *pb.DegradationChanged, invalid <-chan struct{}) {
		x.out.status(&pb.Envelope{Version: 1, RequestId: "degradation-" + strconv.FormatUint(status.Revision, 10), SessionId: id, RoomId: s.profile.ID,
			Payload: &pb.Envelope_DegradationChanged{DegradationChanged: status}}, invalid)
	}
	x.peer.Interactions.Deliver = func(b *pb.InteractionBatch, invalid <-chan struct{}) {
		prefix := "batch-"
		if b.Likes != nil {
			prefix = "likes-"
		}
		x.out.push(&pb.Envelope{Version: 1, RequestId: prefix + strconv.FormatUint(b.BatchId, 10), SessionId: id, RoomId: s.profile.ID,
			Payload: &pb.Envelope_InteractionBatch{InteractionBatch: b}}, invalid)
	}
}

// Wire IDs are opaque. Only short labels and optional one-part suffixes are
// safe to copy into diagnostics. In particular, never log arbitrary suffixes
// or retain private access tokens just to compare them with incoming IDs.
var diagnosticID = regexp.MustCompile("^[a-zA-Z]{1,16}(-[a-zA-Z0-9]{1,20})?$")

func (s *Server) event(x *session, delta int, id, result string, detail ...any) {
	s.mu.Lock()
	s.connections += delta
	count, n := s.connections, len(s.active)
	for _, owner := range s.active {
		if strings.Contains(id, owner.id) {
			id = ""
			break
		}
	}
	s.mu.Unlock()
	if delta != 0 {
		s.obs.SetActiveConnections(count)
	}
	if !diagnosticID.MatchString(id) || (x.id != "" && strings.Contains(id, x.id)) {
		id = ""
	}
	for credential := range s.identity {
		if strings.Contains(id, credential) {
			id = ""
		}
	}
	attrs := []any{"connection", x.number, "request_id", id, "result", result, "connections", count, "sessions", n}
	if s.cluster != nil {
		attrs = append(attrs, "instance_id", s.cluster.instanceID, "owner_epoch", s.cluster.currentEpoch())
	}
	s.log.Info("ws", append(attrs, detail...)...)
}

type disposition struct {
	code   string
	keep   bool
	sent   <-chan struct{}
	fields []any
}

// dispatch authenticates the connection before examining room arguments.
// A terminal protocol violation has no reply. Other rejections must be
// written before the connection is closed or reused.
func classifyEnvelope(req *pb.Envelope) (action string, isInteraction bool) {
	switch {
	case req.GetConnect() != nil:
		return "connect", false
	case req.GetResume() != nil:
		return "resume", false
	case req.GetPing() != nil:
		return "ping", false
	case req.GetJoinRoom() != nil:
		return "join_room", false
	case req.GetLeaveRoom() != nil:
		return "leave_room", false
	case req.GetStartLive() != nil:
		return "start_live", false
	case req.GetStopLive() != nil:
		return "stop_live", false
	case req.GetGetRoom() != nil:
		return "get_room", false
	case req.GetGetRoomRank() != nil:
		return "get_room_rank", false
	case req.GetGetHotRooms() != nil:
		return "get_hot_rooms", false
	case req.GetSendChat() != nil:
		return "chat", true
	case req.GetLike() != nil:
		return "like", true
	case req.GetApplyMic() != nil, req.GetDecideMic() != nil, req.GetLeaveMic() != nil:
		return "mic", false
	case req.GetGetCommandResult() != nil:
		return "get_command_result", false
	default:
		return "other", false
	}
}

func (s *Server) dispatch(ctx context.Context, x *session, req *pb.Envelope, now time.Time) (disp disposition) {
	started := time.Now()
	action, isInteraction := classifyEnvelope(req)
	var span trace.Span
	if !isInteraction && s.tracing != nil && action != "ping" {
		ctx, span = s.tracing.StartSpan(ctx, "gateway.handle_command", attribute.String("action", action))
	}
	defer func() {
		if tf := observability.LogFields(ctx); len(tf) > 0 {
			disp.fields = append(disp.fields, tf...)
		}
		if span != nil {
			span.End()
		}
		if s.obs == nil || action == "" {
			return
		}
		if isInteraction {
			res := "accepted"
			switch disp.code {
			case "CHAT_ACCEPTED", "LIKE_ACCEPTED", "OK":
				res = "accepted"
			case "CHAT_BUSY", "LIKE_BUSY":
				res = "degraded"
			case "RATE_LIMITED":
				res = "rate_limited"
			default:
				res = "rejected"
			}
			s.obs.IncInteraction(action, res)
			return
		}
		res := "ok"
		switch disp.code {
		case "", "OK", "CONNECTED", "RESUMED", "JOINED", "LEFT", "CONTROL_SUBMITTED", "PONG":
			res = "ok"
		case "CONTROL_UNAVAILABLE", "INTERNAL_ERROR", "ROOM_OWNER_UNAVAILABLE":
			res = "error"
		default:
			res = "rejected"
		}
		s.obs.ObserveControl(action, res, time.Since(started))
	}()
	if x.id != "" {
		// Hold only this user's lock through the synchronous admission point.
		owner := s.owners[x.user]
		owner.mu.Lock()
		defer owner.mu.Unlock()
		if owner.active != x || ctx.Err() != nil {
			return disposition{code: "SUPERSEDED"}
		}
	}
	res := &pb.Envelope{Version: 1, RequestId: req.RequestId}
	sent := make(chan struct{})
	reply := func(code string, keep bool) disposition {
		if res.Payload == nil {
			res.Payload = &pb.Envelope_Error{Error: &pb.Error{Code: code}}
		}
		x.out.enqueue(res, sent, nil)
		return disposition{code: code, keep: keep, sent: sent}
	}
	switch {
	case x.id == "":
		if req.GetConnect() == nil && req.GetResume() == nil {
			return reply("UNAUTHENTICATED", false)
		}
		key, code := s.authenticate(x, req)
		if code != "" {
			return reply(code, false)
		}
		x.deadline = now.Add(idle)
		res.SessionId = x.id
		if req.GetResume() != nil {
			res.Payload = &pb.Envelope_Resumed{Resumed: &pb.Resumed{HeartbeatIntervalMs: uint32(heartbeat.Milliseconds()), ResumeCredential: key}}
			return reply("RESUMED", true)
		}
		res.Payload = &pb.Envelope_Connected{Connected: &pb.Connected{HeartbeatIntervalMs: uint32(heartbeat.Milliseconds()), ResumeCredential: key}}
		return reply("CONNECTED", true)
	case req.GetConnect() != nil || req.GetResume() != nil:
		return reply("ALREADY_CONNECTED", true)
	case req.SessionId != x.id:
		return reply("INVALID_SESSION", false)
	case req.GetAckEvents() != nil:
		if !x.out.progress.confirm(req.RoomId, req.GetAckEvents()) {
			return disposition{code: "INVALID_RESUME_CURSOR"}
		}
		return disposition{code: "ACK_EVENTS", keep: true}
	case req.GetJoinRoom().GetRecover() && (x.rejoin == nil || req.RoomId != x.rejoin.room):
		x.rejoin = nil
		return reply("INVALID_RESUME_CURSOR", true)
	case req.GetSendChat() != nil || req.GetLike() != nil:
		if req.RoomId == 0 {
			return disposition{code: "INVALID_ENVELOPE"}
		}
		actor, _, _, isOwner := s.currentLobby()
		if !isOwner && s.cluster != nil {
			out, err := s.cluster.forwardEnvelope(ctx, x, req)
			if err != nil {
				return reply("ROOM_UNAVAILABLE", true)
			}
			x.out.reply(out, sent)
			code := "INTERACTION_FORWARDED"
			if e := out.GetError(); e != nil {
				code = e.Code
			}
			return disposition{keep: true, code: code, sent: sent, fields: []any{"room_id", req.RoomId}}
		}
		if actor == nil {
			return reply("ROOM_UNAVAILABLE", true)
		}
		var code string
		ack := &pb.InteractionAck{}
		if m := req.GetLike(); m != nil {
			code = actor.SendLike(x.peer, req.RoomId, m)
			ack.Kind, ack.LiveId, ack.JoinedRevision, ack.EventId = pb.InteractionKind_INTERACTION_LIKE, m.LiveId, m.JoinedRevision, m.EventId
		} else {
			m := req.GetSendChat()
			code = actor.SendChat(x.peer, req.RoomId, m)
			ack.Kind, ack.LiveId, ack.JoinedRevision, ack.EventId = pb.InteractionKind_INTERACTION_CHAT, m.LiveId, m.JoinedRevision, m.EventId
		}
		fields := []any{"room_id", req.RoomId}
		switch code {
		case "CHAT_ACCEPTED", "CHAT_DUPLICATE", "LIKE_ACCEPTED", "LIKE_DUPLICATE":
			res.SessionId, res.RoomId = x.id, req.RoomId
			ack.Duplicate = code == "CHAT_DUPLICATE" || code == "LIKE_DUPLICATE"
			res.Payload = &pb.Envelope_InteractionAck{InteractionAck: ack}
		default:
			res.Payload = &pb.Envelope_Error{Error: &pb.Error{Code: code}}
		}
		// Only an ID already matched against the active broadcast is safe to log.
		switch code {
		case "CHAT_ACCEPTED", "CHAT_DUPLICATE", "CHAT_EVENT_CONFLICT", "CHAT_RATE_LIMITED",
			"CHAT_BUSY", "WATCH_REQUIRED", "INVALID_CHAT_TEXT", "VIEWER_REQUIRED", "LIKE_ACCEPTED", "LIKE_DUPLICATE", "LIKE_BUSY", "LIKE_RATE_LIMITED":
			fields = append(fields, "live_id", ack.LiveId, "user", x.user, "kind", ack.Kind.String())
		}
		x.out.reply(res, sent)
		return disposition{keep: true, code: code, sent: sent, fields: fields}
	case req.GetGetHotRooms() != nil:
		if k := req.GetGetHotRooms().Limit; k < 1 || k > 50 {
			return reply("INVALID_HEAT_LIMIT", true)
		}
		if !x.heatPending.CompareAndSwap(false, true) {
			return reply("ROOM_BUSY", true)
		}
		_, hub, _, _ := s.currentLobby()
		if hub == nil {
			hub = s.hub
		}
		if wait := hub.ReadDelay(x.user, interaction.Heat, nil); wait > 0 {
			x.heatPending.Store(false)
			res.Payload = &pb.Envelope_Error{Error: businessError("ROOM_BUSY", wait)}
			return reply("ROOM_BUSY", true)
		}
		x.reads.Add(1)
		go s.readHeat(ctx, x, req)
		return disposition{keep: true, code: "HEAT_STARTED"}
	case req.GetGetRoomRank() != nil:
		m := req.GetGetRoomRank()
		actor, hub, _, isOwner := s.currentLobby()
		if !isOwner && s.cluster != nil {
			x.reads.Add(1)
			go func() {
				defer x.reads.Done()
				out, err := s.cluster.forwardEnvelope(ctx, x, req)
				if ctx.Err() != nil {
					return
				}
				if err != nil {
					out = &pb.Envelope{Version: 1, RequestId: req.RequestId, Payload: &pb.Envelope_Error{Error: &pb.Error{Code: "RANK_UNAVAILABLE"}}}
				}
				x.out.enqueue(out, nil, ctx.Done())
			}()
			return disposition{keep: true, code: "RANK_STARTED"}
		}
		if actor == nil {
			return reply("ROOM_UNAVAILABLE", true)
		}
		access, code := actor.Rank(x.peer, req.RoomId, m)
		if code != "" {
			return reply(code, true)
		}
		if m.Limit < 1 || m.Limit > 50 {
			return reply("INVALID_RANK_LIMIT", true)
		}
		if prev := x.rank.Load(); prev != nil {
			select {
			case <-prev.Invalid:
			default:
				return reply("ROOM_BUSY", true)
			}
		}
		if wait := hub.ReadDelay(x.user, interaction.Personal, access.Invalid); wait > 0 {
			res.Payload = &pb.Envelope_Error{Error: businessError("ROOM_BUSY", wait)}
			return reply("ROOM_BUSY", true)
		}
		x.rank.Store(&access)
		x.reads.Add(1)
		go s.readRank(ctx, x, req, &access)
		return disposition{keep: true, code: "RANK_STARTED"}
	case req.GetGetRoom() != nil:
		if req.RoomId == 0 {
			return disposition{code: "INVALID_ENVELOPE"}
		}
		if !x.querying.CompareAndSwap(false, true) {
			return reply("ROOM_BUSY", true)
		}
		x.reads.Add(1)
		go s.readProfile(ctx, x, req.RequestId, req.RoomId)
		return disposition{keep: true, code: "QUERY_STARTED"}
	case req.GetPing() != nil:
		x.deadline = now.Add(idle)
		if s.cluster != nil && s.cluster.dir != nil {
			user, sessID := x.user, x.id
			go s.cluster.dir.RenewSession(context.Background(), user, s.cluster.instanceID, sessID, idle)
		}
		res.SessionId = x.id
		res.Payload = &pb.Envelope_Pong{Pong: &pb.Pong{}}
		return reply("PONG", true)
	default:
		return s.roomCommand(ctx, x, req, sent)
	}
}

// Waiting on storage must never block this connection's control loop.
func (s *Server) readProfile(ctx context.Context, x *session, request string, id uint64) {
	defer x.reads.Done()
	start := time.Now()
	p, code := s.query(ctx, id)
	if ctx.Err() != nil {
		return
	}
	res := &pb.Envelope{Version: 1, RequestId: request}
	if code == "" && p.Valid() && p.ID == id {
		res.RoomId, res.SessionId = id, x.id
		res.Payload = &pb.Envelope_RoomProfile{RoomProfile: &pb.RoomProfile{RoomTitle: p.Title, OwnerId: p.Owner, ProfileVersion: p.Version}}
		code = "ROOM_PROFILE"
	} else {
		if code != "ROOM_BUSY" && code != "ROOM_NOT_FOUND" {
			code = "PROFILE_UNAVAILABLE"
		}
		res.Payload = &pb.Envelope_Error{Error: &pb.Error{Code: code}}
	}
	x.querying.Store(false)
	x.out.enqueue(res, nil, ctx.Done())
	s.event(x, 0, request, code, "room_id", id, "query_us", time.Since(start).Microseconds())
}

func roomFields(id uint64, r room.Result) []any {
	if cr := r.CommandResult; cr != nil {
		return []any{"room_id", id, "action", cr.Action.String(), "outcome", cr.Outcome.String(), "error_code", cr.GetErrorCode()}
	}
	if m := r.Mic; m != nil {
		return []any{"room_id", id, "live_id", m.LiveId, "application_id", m.ApplicationId, "status", m.State.String(), "revoke", m.Revoke.String()}
	}
	if w := r.Watch; w != nil {
		return []any{"room_id", id, "live_id", w.LiveId, "watch_id", w.WatchId, "status", w.State.String(), "generation", w.Generation, "revoke", w.Revoke.String()}
	}
	if op := r.Operation; op != nil {
		return []any{"room_id", id, "live_id", op.LiveId, "operation_id", op.OperationId, "kind", op.Kind.String(), "status", op.Status.String()}
	}
	if r.Roster == nil {
		return []any{"room_id", id}
	}
	return []any{"room_id", id, "revision", r.Roster.Revision, "members", len(r.Roster.Members)}
}

func (s *Server) buildRoomReply(x *session, req *pb.Envelope, cmd room.Command, r room.Result) *pb.Envelope {
	res := &pb.Envelope{Version: 1, RequestId: req.RequestId}
	if r.CommandResult != nil {
		res.SessionId, res.RoomId = x.id, req.RoomId
		res.Payload = &pb.Envelope_CommandResult_{CommandResult_: r.CommandResult}
	} else if r.Mic != nil {
		res.SessionId, res.RoomId = x.id, req.RoomId
		res.Payload = &pb.Envelope_MicStatus{MicStatus: r.Mic}
	} else if r.Watch != nil {
		res.SessionId, res.RoomId = x.id, req.RoomId
		res.Payload = &pb.Envelope_WatchStatus{WatchStatus: r.Watch}
	} else if r.Operation != nil {
		res.SessionId, res.RoomId = x.id, req.RoomId
		res.Payload = &pb.Envelope_OperationStatus{OperationStatus: r.Operation}
	} else if r.Roster == nil {
		res.Payload = &pb.Envelope_Error{Error: businessError(r.Code, r.RetryAfter)}
	} else {
		res.SessionId, res.RoomId = x.id, req.RoomId
		if cmd.Action == room.Join {
			res.EventSeq = r.Seq
			res.Payload = &pb.Envelope_Joined{Joined: &pb.Joined{
				Recovery: r.Recovery, Protection: r.Protection,
				LikeTotal: r.LikeTotal, RoomTitle: s.profile.Title, SelfUserId: x.user, Roster: r.Roster, Live: r.Live, Mic: r.Seat,
			}}
		} else {
			res.Payload = &pb.Envelope_Left{Left: &pb.Left{Revision: r.Roster.Revision}}
		}
	}
	return res
}

func (s *Server) roomCommand(ctx context.Context, x *session, req *pb.Envelope, sent chan struct{}) disposition {
	cmd := room.Command{RoomID: req.RoomId, RequestID: req.RequestId, CommandID: req.CommandId}
	switch v := req.Payload.(type) {
	case *pb.Envelope_JoinRoom:
		cmd.Action, cmd.Nickname = room.Join, v.JoinRoom.Nickname
		if v.JoinRoom.Recover {
			cmd.Recover, cmd.Cursor = true, x.rejoin.cursor
		}
		x.rejoin = nil
	case *pb.Envelope_LeaveRoom:
		cmd.Action = room.Leave
		x.rejoin = nil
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
		return disposition{code: "UNEXPECTED_PAYLOAD"}
	}
	if req.RoomId == 0 || (cmd.Action == room.Stop || cmd.Action == room.Query || cmd.Action == room.QueryWatch || cmd.Action == room.QueryCommandResult) && cmd.Target == "" {
		return disposition{code: "INVALID_ENVELOPE"}
	}
	actor, _, _, isOwner := s.currentLobby()
	if !isOwner && s.cluster != nil {
		if cmd.Action != room.Join && cmd.Action != room.Leave {
			x.reads.Add(1)
			go func() {
				defer x.reads.Done()
				out, err := s.cluster.forwardEnvelope(ctx, x, req)
				if ctx.Err() != nil {
					return
				}
				code := "CLUSTER_FORWARDED"
				if err != nil {
					code = "CONTROL_UNAVAILABLE"
					out = &pb.Envelope{Version: 1, RequestId: req.RequestId, Payload: &pb.Envelope_Error{Error: &pb.Error{Code: code}}}
				} else if e := out.GetError(); e != nil {
					code = e.Code
				}
				x.out.enqueue(out, nil, ctx.Done())
				s.event(x, 0, req.RequestId, code, "room_id", req.RoomId, "command_id", safeCommandID(req.CommandId))
			}()
			return disposition{keep: true, code: "CONTROL_SUBMITTED", fields: []any{"room_id", req.RoomId, "command_id", safeCommandID(req.CommandId)}}
		}
		out, err := s.cluster.forwardEnvelope(ctx, x, req)
		if err != nil {
			res := &pb.Envelope{Version: 1, RequestId: req.RequestId, Payload: &pb.Envelope_Error{Error: &pb.Error{Code: "CONTROL_UNAVAILABLE"}}}
			x.out.enqueue(res, sent, nil)
			return disposition{code: "CONTROL_UNAVAILABLE", keep: true, sent: sent, fields: []any{"room_id", req.RoomId}}
		}
		if out.GetJoined() != nil {
			x.cursor.Reset(s.cluster.currentEpoch(), out.EventSeq)
		}
		x.out.enqueue(out, sent, nil)
		code := "JOINED"
		if cmd.Action == room.Leave {
			code = "LEFT"
		}
		if e := out.GetError(); e != nil {
			code = e.Code
		}
		return disposition{code: code, keep: code != "INVALID_SESSION", sent: sent, fields: []any{"room_id", req.RoomId}}
	}
	if actor == nil {
		res := &pb.Envelope{Version: 1, RequestId: req.RequestId, Payload: &pb.Envelope_Error{Error: &pb.Error{Code: "CONTROL_UNAVAILABLE"}}}
		x.out.enqueue(res, sent, nil)
		return disposition{code: "CONTROL_UNAVAILABLE", keep: true, sent: sent, fields: []any{"room_id", req.RoomId}}
	}
	// Control writes and queries may wait on PostgreSQL; submit non-blockingly so
	// owner.mu and this connection's read loop (Ping, LeaveRoom, Detach) are never blocked.
	if cmd.Action != room.Join && cmd.Action != room.Leave {
		x.reads.Add(1)
		actor.Submit(x.peer, cmd, func(r room.Result) {
			if ctx.Err() != nil {
				x.reads.Done()
				return
			}
			res := s.buildRoomReply(x, req, cmd, r)
			x.out.enqueue(res, nil, ctx.Done())
			go func() {
				defer x.reads.Done()
				if summary := r.LikeSummary; summary != nil {
					log := s.log.With("room_id", req.RoomId, "live_id", summary.Live)
					for user, n := range summary.Contributions {
						log.Info("like_contribution", "user", user, "contribution", n)
					}
					log.Info("like_summary", "total", summary.Total)
				}
				s.event(x, 0, req.RequestId, r.Code, append(roomFields(req.RoomId, r), "command_id", safeCommandID(req.CommandId))...)
			}()
		})
		return disposition{keep: true, code: "CONTROL_SUBMITTED", fields: []any{"room_id", req.RoomId, "command_id", safeCommandID(req.CommandId)}}
	}
	var recoveryFields []any
	result := actor.Apply(x.peer, cmd, func(r room.Result) {
		res := s.buildRoomReply(x, req, cmd, r)
		if res.GetJoined() != nil && !fitJoin(res) {
			x.out.cancel(errors.New("MESSAGE_TOO_LARGE"))
			return
		}
		if recovery := res.GetJoined().GetRecovery(); recovery != nil {
			events := recovery.GetBatch().GetEvents()
			recoveryFields = []any{"recovery_mode", recovery.Mode.String(), "event_seq", res.EventSeq, "replay_count", len(events)}
			if len(events) > 0 {
				recoveryFields = append(recoveryFields, "replay_from", events[0].EventSeq)
			}
		}
		x.out.enqueue(res, sent, nil)
	})
	if summary := result.LikeSummary; summary != nil {
		log := s.log.With("room_id", req.RoomId, "live_id", summary.Live)
		for user, n := range summary.Contributions {
			log.Info("like_contribution", "user", user, "contribution", n)
		}
		log.Info("like_summary", "total", summary.Total)
	}
	return disposition{code: result.Code, keep: result.Code != "INVALID_SESSION", sent: sent, fields: append(roomFields(req.RoomId, result), recoveryFields...)}
}

func businessError(code string, delay time.Duration) *pb.Error {
	e := &pb.Error{Code: code}
	if delay > 0 {
		e.RetryAfterMs = new(uint32((delay + time.Millisecond - 1) / time.Millisecond))
	}
	return e
}

func (s *Server) run(parent context.Context, c socket, releaseSlot func()) (reason string) {
	ctx, stop := context.WithCancelCause(parent)
	x := &session{number: s.serial.Add(1), deadline: time.Now().Add(authWait)}
	x.out = newOutbox(stop, s.log.With("connection", x.number))
	x.out.obs = s.obs
	go x.out.writeLoop(ctx, c)
	s.event(x, 1, "", "OPEN")
	last := ""
	defer func() {
		at := time.Now()
		if parent.Err() != nil {
			reason = "STOPPING"
		} else if ctx.Err() != nil {
			reason = context.Cause(ctx).Error()
			if lost, ok := context.Cause(ctx).(transportLoss); ok {
				at = lost.at
			}
		}
		stop(nil)
		r := s.release(x, reason, at)
		x.reads.Wait()
		<-x.out.done
		x.out.report()
		var detail []any
		if r.Changed {
			detail = roomFields(s.profile.ID, r)
		}
		if x.peer != nil {
			detail = append(detail, "chat_dropped", x.out.chat.dropped.Load(), "chat_expired", x.out.chat.expired.Load()+x.peer.Interactions.Expired.Load(),
				"like_dropped", x.out.likes.dropped.Load(), "like_expired", x.out.likes.expired.Load()+x.peer.Interactions.LikesExpired.Load())
		}
		s.event(x, -1, last, reason, detail...)
	}()
	for {
		read, cancel := context.WithDeadline(ctx, x.deadline)
		kind, data, err := c.Read(read)
		now := time.Now()
		cancel()
		if ctx.Err() != nil {
			return "STOPPING"
		}
		if !now.Before(x.deadline) || errors.Is(err, context.DeadlineExceeded) {
			if x.id == "" {
				return "AUTH_TIMEOUT"
			}
			return "HEARTBEAT_TIMEOUT"
		}
		if errors.Is(err, websocket.ErrMessageTooBig) {
			return "MESSAGE_TOO_LARGE"
		}
		if err != nil {
			if websocket.CloseStatus(err) == websocket.StatusNormalClosure {
				return "CLOSED"
			}
			return "DISCONNECTED"
		}
		if kind != websocket.MessageBinary {
			return "UNSUPPORTED_DATA"
		}
		req, err := signaling.DecodeRequest(data)
		if err != nil {
			return err.Error()
		}
		last = req.RequestId
		if req.GetResume() != nil {
			last = ""
		}
		for _, secret := range []string{req.GetConnect().GetCredential(), req.SessionId} {
			if secret != "" && strings.Contains(last, secret) {
				last = ""
			}
		}
		authenticating := x.id == ""
		response := s.dispatch(ctx, x, req, now)
		if authenticating {
			releaseSlot()
		}
		// A successful admission survives a lost reply. Account for it even
		// when the writer times out before the private receipt reaches its peer.
		if response.keep {
			s.event(x, 0, last, response.code, response.fields...)
			last = ""
		}
		if response.sent != nil {
			select {
			case <-ctx.Done():
				return "STOPPING"
			case <-response.sent:
			}
		}
		if !response.keep {
			return response.code
		}
	}
}
