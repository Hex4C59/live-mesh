package adapters

import (
	"context"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/Hex4C59/live-mesh/server/internal/room"
)

func TestMockOrderAC06AC07AC10AC13(t *testing.T) {
	for _, mode := range []string{Normal, HoldReady, HoldRevoke} {
		t.Run(string(mode), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				jobs := make(chan room.MediaJob, 4)
				events := make(chan room.MediaEvent, 8)
				go (Mock{Mode: mode, Address: "path"}).Run(ctx, jobs, events)
				jobs <- room.MediaJob{LiveID: "L1", OperationID: "S1", PublishID: "P1", Action: room.RevokeLive}
				jobs <- room.MediaJob{Action: room.Publish, LiveID: "L1", OperationID: "P1", PublishID: "P1"}
				jobs <- room.MediaJob{Action: room.Publish, LiveID: "L2", OperationID: "P2", PublishID: "P2"}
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
		go func() { (Mock{Mode: Normal, Address: "path"}).Run(ctx, jobs, events); close(done) }()
		jobs <- room.MediaJob{Action: room.Publish, LiveID: "L1", OperationID: "P1", PublishID: "P1"}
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

func TestWatchUnknownActionAC01AC02AC13(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		jobs := make(chan room.MediaJob, 1)
		events := make(chan room.MediaEvent, 2)
		go (Mock{Mode: Normal, Address: "path"}).Run(ctx, jobs, events)
		jobs <- room.MediaJob{RoomID: room.PresetID, LiveID: "L1", OperationID: "P1", PublishID: "P1"}
		synctest.Wait()
		if len(events) > 0 {
			t.Fatal("missing purpose produced media access")
		}
	})
}

func TestWatchGrantAC06AC12AC20(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		jobs := make(chan room.MediaJob, 1)
		events := make(chan room.MediaEvent, 4)
		go (Mock{Mode: Normal, Address: "path"}).Run(ctx, jobs, events)
		pub := room.MediaJob{Action: room.Publish, LiveID: "L1", OperationID: "P1", PublishID: "P1"}
		jobs <- pub
		synctest.Wait()
		ref := (<-events).Reference
		<-events
		watch := room.MediaJob{Action: room.RequestWatch, LiveID: "L1", WatchID: "W1", OperationID: "W1", Generation: 1, Reference: ref}
		jobs <- watch
		synctest.Wait()
		if len(events) != 1 {
			t.Fatal("no watch grant")
		}
		first := <-events
		watch.Action = room.RenewWatch
		watch.Generation++
		jobs <- watch
		synctest.Wait()
		if len(events) != 1 {
			t.Fatal("no renewal")
		}
		next := <-events
		if next.Access == "" || first.Access == "" || first.Access == next.Access || next.Job != watch {
			t.Fatal("access not rotated")
		}
	})
}

func TestWatchMockRulesAC06AC12AC20(t *testing.T) {
	if (Mock{Mode: "other", Address: "path"}).Valid() || (Mock{Mode: Normal, Address: "other"}).Valid() {
		t.Fatal("invalid config")
	}
	for format, prefix := range map[string]string{"path": "mock://one.invalid/", "query": "mock://two.invalid/access?kind="} {
		for _, mode := range []string{Normal, DenyWatch, DenyRevoke} {
			conf := Mock{Mode: mode, Address: format}
			if !conf.Valid() {
				t.Fatal("invalid mode")
			}
			sim := newSimulation(conf)
			pub := room.MediaJob{Action: room.Publish, LiveID: "L1", OperationID: "P1", PublishID: "P1"}
			grant := sim.process(pub)[0]
			if !strings.HasPrefix(grant.Access, prefix+"publish") {
				t.Fatal("publish format")
			}
			watch := room.MediaJob{Action: room.RequestWatch, LiveID: "L1", WatchID: "W1", OperationID: "W1", Generation: 1, Reference: grant.Reference}
			first := sim.process(watch)[0]
			if mode == DenyWatch {
				if first.Result != room.WatchDenied || first.Access != "" {
					t.Fatal("grant despite denial")
				}
				continue
			}
			if !strings.HasPrefix(first.Access, prefix+"watch") {
				t.Fatal("watch format")
			}
			watch.Action = room.RenewWatch
			watch.Generation++
			second := sim.process(watch)[0]
			if sim.watches["W1"].generation != 2 || first.Access == second.Access || len(sim.process(watch)) != 0 {
				t.Fatal("renewal replay")
			}
			watch.Action = room.RevokeWatch
			result := sim.process(watch)[0]
			if mode == DenyRevoke {
				if result.Result != room.RevokeDenied {
					t.Fatal("injected revoke denial lost")
				}
				continue
			}
			if result.Result != room.Revoked {
				t.Fatal("missing revoke")
			}
			watch.Action = room.RequestWatch
			watch.Generation = 1
			if len(sim.process(watch)) != 0 || len(sim.watches) != 0 {
				t.Fatal("late watch survived cancellation")
			}
		}
	}
}

func TestMicCapabilityAC03AC30(t *testing.T) {
	for _, mode := range []string{"", "off", "normal", "hold-grant", "deny-grant", "deny-revoke", "hold-revoke", "unknown"} {
		m := Mock{Mode: Normal, Address: "path", RTC: mode}
		if m.Valid() != (mode != "unknown") || m.SupportsRTC() != (mode != "" && mode != "off" && mode != "unknown") {
			t.Errorf("bad mode %q", mode)
		}
	}
}

func TestMockMicAC12AC13AC14AC19(t *testing.T) {
	for _, format := range []string{"path", "query"} {
		for _, mode := range []string{Normal, "hold-grant", "deny-grant", HoldRevoke, DenyRevoke} {
			s := newSimulation(Mock{Mode: Normal, RTC: mode, Address: format})
			ref := s.process(room.MediaJob{Action: room.Publish, LiveID: "L1"})[0].Reference
			j := room.MediaJob{LiveID: "L1", Action: room.RequestMic, ApplicationID: "Q1", Reference: ref}
			e := s.process(j)
			switch mode {
			case "deny-grant":
				if len(e) != 1 || e[0].Result != room.MicDenied {
					t.Fatal("no denial")
				}
				continue
			case "hold-grant":
				if len(e) != 0 {
					t.Fatal("not held")
				}
			default:
				if len(e) != 1 || e[0].Access == "" || e[0].SubscribeAccess != "" || e[0].Result != room.Granted || strings.Contains(e[0].Access, "?") != (format == "query") {
					t.Fatal("no private grant")
				}
			}
			r := j
			r.Action = room.RevokeMic
			e = s.process(r)
			if mode == HoldRevoke {
				if len(e) != 0 {
					t.Fatal("not held")
				}
			} else if len(e) != 1 || (e[0].Result == room.RevokeDenied) != (mode == DenyRevoke) {
				t.Fatal("wrong revoke")
			}
			if mode != DenyRevoke && len(s.process(j)) != 0 {
				t.Fatal("revived grant")
			}
		}
	}
}
