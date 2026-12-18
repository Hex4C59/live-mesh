package gateway

import (
	"context"
	"crypto/rand"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	pb "github.com/Hex4C59/live-mesh/gen/go/client/v1"
	"github.com/Hex4C59/live-mesh/internal/signaling"
	"github.com/coder/websocket"
	"google.golang.org/protobuf/proto"
)

const (
	authWait  = 5 * time.Second
	heartbeat = 5 * time.Second
	idle      = 15 * time.Second
	writeWait = 2 * time.Second
)

// Each connection owns its state. Only the registry and counters are shared.
type session struct {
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
	s.active[user] = x
	return ""
}

func (s *Server) release(x *session) {
	s.mu.Lock()
	defer s.mu.Unlock()
	// A stale callback must never evict a later login of the same user.
	if s.active[x.user] == x {
		delete(s.active, x.user)
	}
}

func (s *Server) event(x *session, delta int, id, result string) {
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
	s.log.Info("ws", "connection", x.number, "request_id", id, "result", result, "connections", count, "sessions", n)
}

func (s *Server) handle(x *session, req *pb.Envelope, now time.Time) (*pb.Envelope, string, bool) {
	res := &pb.Envelope{Version: 1, RequestId: req.RequestId}
	code := ""
	switch {
	case x.id == "":
		if req.GetConnect() == nil {
			code = "UNAUTHENTICATED"
		} else {
			code = s.claim(x, req.GetConnect().Credential)
		}
		if code == "" {
			x.deadline = now.Add(idle)
			res.SessionId = x.id
			res.Payload = &pb.Envelope_Connected{Connected: &pb.Connected{HeartbeatIntervalMs: uint32(heartbeat.Milliseconds())}}
			return res, "CONNECTED", true
		}
	case req.GetConnect() != nil:
		code = "ALREADY_CONNECTED"
	case req.GetPing() != nil:
		if req.SessionId != x.id {
			code = "INVALID_SESSION"
			break
		}
		x.deadline = now.Add(idle)
		res.SessionId = x.id
		res.Payload = &pb.Envelope_Pong{Pong: &pb.Pong{}}
		return res, "PONG", true
	default:
		return nil, "UNEXPECTED_PAYLOAD", false
	}
	res.Payload = &pb.Envelope_Error{Error: &pb.Error{Code: code}}
	return res, code, code == "ALREADY_CONNECTED"
}

func (s *Server) run(ctx context.Context, c socket) (reason string) {
	x := &session{number: s.serial.Add(1), deadline: time.Now().Add(authWait)}
	s.event(x, 1, "", "OPEN")
	last := ""
	defer func() { s.release(x); s.event(x, -1, last, reason) }()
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
		res, result, keep := s.handle(x, req, now)
		if res == nil {
			return result
		}
		out, err := proto.Marshal(res)
		if err != nil {
			return "ENCODE_FAILED"
		}
		write, finish := context.WithTimeout(ctx, writeWait)
		err = c.Write(write, websocket.MessageBinary, out)
		finish()
		if err != nil {
			return "WRITE_FAILED"
		}
		if !keep {
			return result
		}
		s.event(x, 0, last, result)
		last = ""
	}
}
