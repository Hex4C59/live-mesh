package adapters

import (
	"context"
	"testing"
	"testing/synctest"

	"github.com/Hex4C59/live-mesh/server/internal/room"
)

func TestMockOrderAC06AC07AC10AC13(t *testing.T) {
	for _, mode := range []Mock{Normal, HoldReady, HoldRevoke} {
		t.Run(string(mode), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				jobs := make(chan room.MediaJob, 4)
				events := make(chan room.MediaEvent, 8)
				go mode.Run(ctx, jobs, events)
				jobs <- room.MediaJob{LiveID: "L1", OperationID: "S1", PublishID: "P1", Revoke: true}
				jobs <- room.MediaJob{LiveID: "L1", OperationID: "P1", PublishID: "P1"}
				jobs <- room.MediaJob{LiveID: "L2", OperationID: "P2", PublishID: "P2"}
				synctest.Wait()
				expect := func(want room.MediaResult, op string) room.MediaEvent {
					t.Helper()
					select {
					case e := <-events:
						if e.Result != want || e.Job.OperationID != op {
							t.Fatal("unexpected event")
						}
						return e
					default:
						t.Fatal("missing event")
						return room.MediaEvent{}
					}
				}
				if mode != HoldRevoke {
					expect(room.Revoked, "S1")
				}
				granted := expect(room.Granted, "P2")
				if granted.Reference == "" || granted.Access == "" {
					t.Fatal("empty access")
				}
				if mode != HoldReady && expect(room.Ready, "P2").Reference != granted.Reference {
					t.Fatal("wrong reference")
				}
				if len(events) != 0 {
					t.Fatal("extra event")
				}
			})
		})
	}
}

func TestMockShutdownAC22(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		jobs := make(chan room.MediaJob)
		events := make(chan room.MediaEvent)
		done := make(chan struct{})
		go func() { Normal.Run(ctx, jobs, events); close(done) }()
		jobs <- room.MediaJob{LiveID: "L1", OperationID: "P1", PublishID: "P1"}
		synctest.Wait()
		// Nobody can receive this event during shutdown.
		cancel()
		synctest.Wait()
		select {
		case <-done:
		default:
			t.Fatal("adapter stuck sending a result")
		}
	})
}
