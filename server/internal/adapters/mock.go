package adapters

import (
	"context"
	"crypto/rand"

	"github.com/Hex4C59/live-mesh/server/internal/room"
)

type Mock string

const (
	Normal     Mock = "normal"
	HoldReady  Mock = "hold-ready"
	HoldRevoke Mock = "hold-revoke"
)

func (m Mock) Valid() bool { return m == Normal || m == HoldReady || m == HoldRevoke }
func (m Mock) Run(ctx context.Context, jobs <-chan room.MediaJob, events chan<- room.MediaEvent) {
	// Withholding a result never ties up a worker or delays a later job.
	cancelled := make(map[string]bool)
	emit := func(e room.MediaEvent) bool {
		select {
		case events <- e:
			return true
		case <-ctx.Done():
			return false
		}
	}
	for {
		select {
		case <-ctx.Done():
			return
		case job := <-jobs:
			if job.Revoke {
				cancelled[job.PublishID] = true
				if m != HoldRevoke && !emit(room.MediaEvent{Job: job, Result: room.Revoked}) {
					return
				}
				continue
			}
			if cancelled[job.PublishID] {
				continue
			}
			ref := rand.Text()
			if !emit(room.MediaEvent{Job: job, Result: room.Granted, Reference: ref, Access: "mock-access-" + rand.Text()}) {
				return
			}
			if m != HoldReady && !emit(room.MediaEvent{Job: job, Result: room.Ready, Reference: ref}) {
				return
			}
		}
	}
}
