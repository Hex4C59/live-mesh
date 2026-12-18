package gateway

import (
	"context"
	"crypto/rand"
	"errors"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	pb "github.com/Hex4C59/live-mesh/gen/go/client/v1"
	"github.com/Hex4C59/live-mesh/internal/room"
	"github.com/Hex4C59/live-mesh/internal/signaling"
	"github.com/coder/websocket"
)

const (
	authWait  = 5 * time.Second
	heartbeat = 5 * time.Second
	idle      = 15 * time.Second
	writeWait = 2 * time.Second
)

// Each connection owns its state. Only the registry and counters are shared.
type session struct {
	out      *outbox
	peer     *room.Peer
	number   uint64
	user, id string
	deadline time.Time
}

func (s *Server) claim(x *session, credential string) string {
	user, ok := s.identity[credential]
	if !ok {
		return "AUTH_FAILED"
	}
	id := rand.Text()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.active[user] != nil {
		return "SESSION_IN_USE"
	}
	x.user, x.id = user, id
	x.peer = &room.Peer{User: user, Notify: func(r *pb.Roster) {
		x.out.enqueue(&pb.Envelope{Version: 1, RequestId: "room-event-" + strconv.FormatUint(r.Revision, 10), SessionId: id, RoomId: room.ID,
			Payload: &pb.Envelope_RoomSnapshot{RoomSnapshot: &pb.RoomSnapshot{Roster: r}}}, nil)
	}}
	s.active[user] = x
	return ""
}

func (s *Server) release(x *session) (r room.Result) {
	if x.peer != nil {
		r = s.lobby.Detach(x.peer)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	// A stale callback must never evict a later login of the same user.
	if s.active[x.user] == x {
		delete(s.active, x.user)
	}
	return r
}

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
	if len(id) > 80 || !utf8.ValidString(id) || (x.id != "" && strings.Contains(id, x.id)) {
		id = ""
	}
	for credential := range s.identity {
		if strings.Contains(id, credential) {
			id = ""
		}
	}
	attrs := []any{"connection", x.number, "request_id", id, "result", result, "connections", count, "sessions", n}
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
func (s *Server) dispatch(x *session, req *pb.Envelope, now time.Time) disposition {
	res := &pb.Envelope{Version: 1, RequestId: req.RequestId}
	sent := make(chan struct{})
	reply := func(code string, keep bool) disposition {
		if res.Payload == nil {
			res.Payload = &pb.Envelope_Error{Error: &pb.Error{Code: code}}
		}
		x.out.enqueue(res, sent)
		return disposition{code: code, keep: keep, sent: sent}
	}
	switch {
	case x.id == "":
		if req.GetConnect() == nil {
			return reply("UNAUTHENTICATED", false)
		}
		if code := s.claim(x, req.GetConnect().Credential); code != "" {
			return reply(code, false)
		}
		x.deadline = now.Add(idle)
		res.SessionId = x.id
		res.Payload = &pb.Envelope_Connected{Connected: &pb.Connected{HeartbeatIntervalMs: uint32(heartbeat.Milliseconds())}}
		return reply("CONNECTED", true)
	case req.GetConnect() != nil:
		return reply("ALREADY_CONNECTED", true)
	case req.SessionId != x.id:
		return reply("INVALID_SESSION", false)
	case req.GetPing() != nil:
		x.deadline = now.Add(idle)
		res.SessionId = x.id
		res.Payload = &pb.Envelope_Pong{Pong: &pb.Pong{}}
		return reply("PONG", true)
	case req.GetJoinRoom() != nil || req.GetLeaveRoom() != nil:
		if req.RoomId == 0 {
			return disposition{code: "INVALID_ENVELOPE"}
		}
		return s.roomCommand(x, req, sent)
	default:
		return disposition{code: "UNEXPECTED_PAYLOAD"}
	}
}

func roomFields(id uint64, r room.Result) []any {
	if r.Roster == nil {
		return []any{"room_id", id}
	}
	return []any{"room_id", id, "revision", r.Roster.Revision, "members", len(r.Roster.Members)}
}

func (s *Server) roomCommand(x *session, req *pb.Envelope, sent chan struct{}) disposition {
	join := req.GetJoinRoom() != nil
	result := s.lobby.Apply(x.peer, req.RoomId, join, req.GetJoinRoom().GetNickname(), func(r room.Result) {
		res := &pb.Envelope{Version: 1, RequestId: req.RequestId}
		if r.Roster == nil {
			res.Payload = &pb.Envelope_Error{Error: &pb.Error{Code: r.Code}}
		} else {
			res.SessionId, res.RoomId = x.id, req.RoomId
			if join {
				res.Payload = &pb.Envelope_Joined{Joined: &pb.Joined{RoomTitle: room.Title, SelfUserId: x.user, Roster: r.Roster}}
			} else {
				res.Payload = &pb.Envelope_Left{Left: &pb.Left{Revision: r.Roster.Revision}}
			}
		}
		x.out.enqueue(res, sent)
	})
	return disposition{code: result.Code, keep: result.Code != "INVALID_SESSION", sent: sent, fields: roomFields(req.RoomId, result)}
}

func (s *Server) run(parent context.Context, c socket) (reason string) {
	ctx, stop := context.WithCancelCause(parent)
	x := &session{number: s.serial.Add(1), deadline: time.Now().Add(authWait)}
	x.out = &outbox{queue: make(chan delivery, 16), cancel: stop, done: make(chan struct{})}
	go x.out.writeLoop(ctx, c)
	s.event(x, 1, "", "OPEN")
	last := ""
	defer func() {
		if parent.Err() != nil {
			reason = "STOPPING"
		} else if ctx.Err() != nil {
			reason = context.Cause(ctx).Error()
		}
		stop(nil)
		<-x.out.done
		r := s.release(x)
		var detail []any
		if r.Changed {
			detail = roomFields(room.ID, r)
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
		for _, secret := range []string{req.GetConnect().GetCredential(), req.SessionId} {
			if secret != "" && strings.Contains(last, secret) {
				last = ""
			}
		}
		response := s.dispatch(x, req, now)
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
		s.event(x, 0, last, response.code, response.fields...)
		last = ""
	}
}
