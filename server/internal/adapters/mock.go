package adapters

import (
	"context"
	"crypto/rand"

	"github.com/Hex4C59/live-mesh/server/internal/room"
)

type Mock struct {
	RTC     string
	Mode    string
	Address string
	Seeded  map[string]string
}

// WithSeededLive returns a copy of Mock pre-seeded with a recovered active
// broadcast's media reference (no Publish call or event is emitted).
func (m Mock) WithSeededLive(liveID, mediaRef string) room.Media {
	if liveID == "" || mediaRef == "" {
		return m
	}
	cp := make(map[string]string, len(m.Seeded)+1)
	for k, v := range m.Seeded {
		cp[k] = v
	}
	cp[liveID] = mediaRef
	m.Seeded = cp
	return m
}

const (
	Normal     = "normal"
	HoldReady  = "hold-ready"
	HoldRevoke = "hold-revoke"
	DenyWatch  = "deny-watch"
	DenyRevoke = "deny-revoke"
)

func (m Mock) SupportsRTC() bool {
	switch m.RTC {
	case Normal, "hold-grant", "deny-grant", DenyRevoke, HoldRevoke:
		return true
	}
	return false
}

func (m Mock) Valid() bool {
	if m.RTC != "" && m.RTC != "off" && !m.SupportsRTC() {
		return false
	}
	switch m.Mode {
	case Normal, HoldReady, HoldRevoke, DenyWatch, DenyRevoke:
		return m.Address == "path" || m.Address == "query"
	}
	return false
}

type simulatedWatch struct {
	live       string
	generation uint64
}

// Only the current generation is valid. No access string needs to survive delivery.
type simulation struct {
	Mock
	live      map[string]string
	mics      map[string]string
	watches   map[string]simulatedWatch
	cancelled map[string]bool
}

func newSimulation(m Mock) *simulation {
	live := make(map[string]string, len(m.Seeded))
	for k, v := range m.Seeded {
		live[k] = v
	}
	return &simulation{
		Mock:      m,
		live:      live,
		mics:      make(map[string]string),
		watches:   make(map[string]simulatedWatch),
		cancelled: make(map[string]bool),
	}
}

func (s *simulation) access(kind string) string {
	if s.Address == "query" {
		return "mock://two.invalid/access?kind=" + kind + "&ticket=" + rand.Text()
	}
	return "mock://one.invalid/" + kind + "/" + rand.Text()
}

func (s *simulation) process(j room.MediaJob) []room.MediaEvent {
	event := room.MediaEvent{Job: j}
	switch j.Action {
	case room.RevokeLive, room.RevokeWatch:
		if s.Mode == DenyRevoke {
			event.Result = room.RevokeDenied
			break
		}
		if j.Action == room.RevokeLive {
			s.cancelled[j.LiveID] = true
			delete(s.live, j.LiveID)
			for id, live := range s.mics {
				if live == j.LiveID {
					delete(s.mics, id)
				}
			}
			for id, w := range s.watches {
				if w.live == j.LiveID {
					delete(s.watches, id)
				}
			}
		} else {
			s.cancelled[j.WatchID] = true
			delete(s.watches, j.WatchID)
		}
		if s.Mode == HoldRevoke {
			return nil
		}
		event.Result = room.Revoked
	case room.RequestMic:
		if s.cancelled[j.ApplicationID] || s.cancelled[j.LiveID] || s.mics[j.ApplicationID] != "" {
			return nil
		}
		event.Reference = j.Reference
		if !s.SupportsRTC() || s.RTC == "deny-grant" || j.Reference == "" || s.live[j.LiveID] != j.Reference {
			event.Result = room.MicDenied
			break
		}
		s.mics[j.ApplicationID] = j.LiveID
		if s.RTC == "hold-grant" {
			return nil
		}
		event.Result, event.Access = room.Granted, s.access("mic")
	case room.RevokeMic:
		if s.RTC == DenyRevoke {
			event.Result = room.RevokeDenied
			break
		}
		s.cancelled[j.ApplicationID] = true
		delete(s.mics, j.ApplicationID)
		if s.RTC == HoldRevoke {
			return nil
		}
		event.Result = room.Revoked
	case room.Publish:
		if s.cancelled[j.LiveID] || s.live[j.LiveID] != "" {
			return nil
		}
		ref := rand.Text()
		s.live[j.LiveID] = ref
		event.Result, event.Reference, event.Access = room.Granted, ref, s.access("publish")
		if s.Mode != HoldReady {
			return []room.MediaEvent{event, {Job: j, Result: room.Ready, Reference: ref}}
		}
	case room.RequestWatch, room.RenewWatch:
		if s.cancelled[j.WatchID] || s.cancelled[j.LiveID] {
			return nil
		}
		old, ok := s.watches[j.WatchID]
		if (j.Action == room.RequestWatch && (ok || j.Generation != 1)) ||
			(j.Action == room.RenewWatch && (!ok || old.live != j.LiveID || old.generation+1 != j.Generation)) {
			return nil
		}
		event.Reference = j.Reference
		if s.Mode == DenyWatch || j.Reference == "" || s.live[j.LiveID] != j.Reference {
			event.Result = room.WatchDenied
			break
		}
		s.watches[j.WatchID] = simulatedWatch{j.LiveID, j.Generation}
		event.Result, event.Access = room.Granted, s.access("watch")
	default:
		return nil
	}
	return []room.MediaEvent{event}
}

func (m Mock) Run(ctx context.Context, jobs <-chan room.MediaJob, events chan<- room.MediaEvent) {
	sim := newSimulation(m)
	for {
		select {
		case <-ctx.Done():
			return
		case j, ok := <-jobs:
			if !ok {
				return
			}
			for _, e := range sim.process(j) {
				select {
				case <-ctx.Done():
					return
				case events <- e:
				}
			}
		}
	}
}
