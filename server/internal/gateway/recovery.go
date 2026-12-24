package gateway

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"sync"
	"time"

	pb "github.com/Hex4C59/live-mesh/generated/go/client/v1"
	"github.com/Hex4C59/live-mesh/server/internal/room"
)

// The registry lock is only used for lookup and diagnostics. Never hold it
// during actor calls, or while acquiring the per-identity admission lock.
type ownership struct {
	progress *subscription
	mu       sync.Mutex
	user, id string
	active   *session
	digest   [32]byte
	expires  time.Time
	timer    *time.Timer
}

func (s *Server) forget(o *ownership) {
	if o.timer != nil {
		o.timer.Stop()
		o.timer = nil
	}
	s.mu.Lock()
	delete(s.issued, o.id)
	s.mu.Unlock()
	o.progress = nil
	o.id = ""
	o.digest = [32]byte{}
	o.expires = time.Time{}
}

func (s *Server) clearCredentials() {
	for _, o := range s.owners {
		o.mu.Lock()
		s.forget(o)
		o.mu.Unlock()
	}
}

func (s *Server) authenticate(x *session, req *pb.Envelope) ([]byte, string) {
	resume := req.GetResume()
	o := s.owners[s.identity[req.GetConnect().GetCredential()]]
	if resume != nil {
		s.mu.Lock()
		o = s.issued[resume.PreviousSessionId]
		s.mu.Unlock()
		if o == nil {
			return nil, "REAUTH_REQUIRED"
		}
	} else if o == nil {
		return nil, "AUTH_FAILED"
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	now := s.now()
	if !x.deadline.IsZero() && !time.Now().Before(x.deadline) {
		return nil, "AUTH_TIMEOUT"
	}
	if resume != nil {
		digest := sha256.Sum256(resume.ResumeCredential)
		if resume.PreviousSessionId != o.id || subtle.ConstantTimeCompare(o.digest[:], digest[:]) != 1 || (!o.expires.IsZero() && !now.Before(o.expires)) {
			return nil, "REAUTH_REQUIRED"
		}
		intent, valid := o.progress.restore(resume.Cursor)
		if !valid {
			return nil, "INVALID_RESUME_CURSOR"
		}
		x.rejoin = intent
		if prev := o.active; prev != nil {
			prev.out.cancel(errors.New("SUPERSEDED"))
			if actor, _, _, isOwner := s.currentLobby(); isOwner && actor != nil {
				actor.Detach(prev.peer, room.Departure{LostAt: now})
			} else if s.cluster != nil {
				s.cluster.forwardDetach(prev, room.Departure{LostAt: now})
			}
		}
	} else if o.active != nil {
		return nil, "SESSION_IN_USE"
	}
	newID := rand.Text()
	if s.cluster != nil && s.cluster.dir != nil && resume == nil {
		acquired, holderInst, err := s.cluster.dir.AcquireSession(context.Background(), o.user, s.cluster.instanceID, newID, idle)
		if err != nil {
			return nil, "CONTROL_UNAVAILABLE"
		}
		if !acquired && holderInst != "" && holderInst != s.cluster.instanceID {
			acquired, err = s.cluster.dir.TakeoverDeadGatewaySession(context.Background(), o.user, holderInst, s.cluster.instanceID, newID, idle)
			if err != nil {
				return nil, "CONTROL_UNAVAILABLE"
			}
		}
		if !acquired {
			return nil, "SESSION_IN_USE"
		}
	}
	s.forget(o)
	key := make([]byte, 32)
	rand.Read(key)
	o.digest = sha256.Sum256(key)
	o.id = newID
	s.bind(x, o.user, o.id)
	o.active = x
	o.progress = x.out.progress
	s.mu.Lock()
	s.active[o.user] = x
	s.issued[o.id] = o
	s.mu.Unlock()
	return key, ""
}

func (s *Server) release(x *session, reason string, at time.Time) (r room.Result) {
	o := s.owners[x.user]
	if o == nil {
		return r
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.active != x {
		return r
	}
	o.active = nil
	var exit room.Departure
	switch reason {
	case "HEARTBEAT_TIMEOUT", "DISCONNECTED", "SLOW_CONSUMER", "WRITE_FAILED":
		exit.LostAt = s.now().Add(-time.Since(at))
		o.expires = exit.LostAt.Add(time.Minute)
		id := o.id
		o.timer = time.AfterFunc(o.expires.Sub(s.now()), func() {
			o.mu.Lock()
			defer o.mu.Unlock()
			if o.id == id && o.active == nil {
				s.forget(o)
			}
		})
	default:
		s.forget(o)
	}
	if s.cluster != nil && s.cluster.dir != nil {
		_ = s.cluster.dir.ReleaseSession(context.Background(), x.user, s.cluster.instanceID, x.id)
	}
	if actor, _, _, isOwner := s.currentLobby(); isOwner && actor != nil {
		r = actor.Detach(x.peer, exit)
	} else if s.cluster != nil {
		s.cluster.forwardDetach(x, exit)
	}
	s.mu.Lock()
	delete(s.active, x.user)
	s.mu.Unlock()
	return r
}
