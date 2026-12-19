package room

import (
	"sync"
	"testing"
	"testing/synctest"
	"time"

	pb "github.com/Hex4C59/live-mesh/generated/go/client/v1"
)

func prepare(t *testing.T, a *Actor, host *Peer) MediaJob {
	t.Helper()
	act(a, host, Join, "host", "")
	act(a, host, Start, "start", "")
	pub := takeJob(t, a)
	a.events <- MediaEvent{Job: pub, Result: Granted, Reference: "stream", Access: "publish"}
	return pub
}

func readyEvent(pub MediaJob) MediaEvent {
	return MediaEvent{Job: pub, Result: Ready, Reference: "stream"}
}

func TestWatchTriggersAC03AC04(t *testing.T) {
	for _, late := range []bool{false, true} {
		a := controlledActor()
		host := &Peer{User: "A"}
		var order []string
		viewer := &Peer{User: "B", Notify: func(u Update) {
			if u.Live.GetPhase() == pb.LivePhase_LIVE {
				order = append(order, "live")
			} else if u.Live == nil {
				order = append(order, "private")
			}
		}}
		pub := prepare(t, a, host)
		join := func() {
			a.Apply(viewer, Command{Action: Join, RoomID: PresetID}, func(r Result) {
				if r.Live.GetPhase() == pb.LivePhase_LIVE {
					order = append(order, "live")
				}
			})
		}
		if !late {
			join()
		}
		a.Apply(viewer, Command{Action: Join, RoomID: 1002}, nil)
		if len(a.jobs) != 0 {
			t.Fatal("early application")
		}
		a.events <- readyEvent(pub)
		if late {
			join()
		}
		op := act(a, host, Query, "q", "P1")
		if op.Operation.GetStatus() != pb.OperationState_SUCCEEDED || len(order) != 2 || order[0] != "live" || order[1] != "private" {
			t.Fatalf("late=%v order=%v", late, order)
		}
		job := takeJob(t, a)
		if job.Action != RequestWatch || job.WatchID != "W1" || job.Reference != "stream" || len(a.jobs) != 0 {
			t.Fatal("wrong watch")
		}
		a.Close()
	}
}

func grantWatch(j MediaJob) MediaEvent {
	return MediaEvent{Job: j, Result: Granted, Reference: j.Reference, Access: "viewer-secret"}
}

func TestWatchConcurrentAC05AC15(t *testing.T) {
	a := controlledActor()
	defer a.Close()
	h := &Peer{User: "A"}
	pub := prepare(t, a, h)
	var grants int
	b := &Peer{User: "B", Notify: func(u Update) {
		if u.Watch.GetAccess() == "viewer-secret" {
			grants++
		}
	}}
	var wg sync.WaitGroup
	start := make(chan struct{})
	wg.Go(func() { <-start; act(a, b, Join, "join", "") })
	wg.Go(func() { <-start; a.events <- readyEvent(pub) })
	close(start)
	wg.Wait()
	act(a, b, Join, "again", "")
	a.events <- readyEvent(pub)
	j := takeJob(t, a)
	wrong := grantWatch(j)
	wrong.Job.Generation++
	a.events <- wrong
	wrong = grantWatch(j)
	wrong.Reference = "other"
	a.events <- wrong
	act(a, h, Start, "again", "")
	if grants != 0 {
		t.Fatal("accepted mismatched grant")
	}
	a.events <- grantWatch(j)
	a.events <- grantWatch(j)
	act(a, h, Leave, "left", "")
	act(a, h, Join, "back", "")
	if grants != 1 || len(a.jobs) != 0 {
		t.Fatalf("got %d grants and %d extra jobs", grants, len(a.jobs))
	}
}

func viewing(t *testing.T, a *Actor, notify func(Update)) (*Peer, *Peer, MediaJob) {
	h := &Peer{User: "A"}
	b := &Peer{User: "B", Notify: notify}
	pub := prepare(t, a, h)
	a.events <- readyEvent(pub)
	act(a, b, Join, "j", "")
	return h, b, takeJob(t, a)
}

func TestWatchFailureAC06AC07(t *testing.T) {
	for _, mode := range []string{"denied", "timeout", "left", "lost"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				a := controlledActor()
				defer a.Close()
				var last *pb.WatchChanged
				_, b, j := viewing(t, a, func(u Update) {
					if u.Watch != nil {
						last = u.Watch
					}
				})
				switch mode {
				case "denied":
					a.events <- MediaEvent{Job: j, Result: WatchDenied, Reference: j.Reference}
				case "timeout":
					time.Sleep(5 * time.Second)
				case "left":
					act(a, b, Leave, "leave", "")
				case "lost":
					a.Detach(b, Departure{LostAt: time.Now()})
					b = &Peer{User: "B"}
				}
				a.events <- grantWatch(j)
				synctest.Wait()
				if last.GetAccess() != "" {
					t.Fatal("delivered late access")
				}
				if mode != "denied" {
					rev := takeJob(t, a)
					if rev.Action != RevokeWatch || rev.WatchID != j.WatchID {
						t.Fatal("wrong cancellation")
					}
				}
				if mode == "timeout" || mode == "denied" {
					if last.Status.State != pb.WatchState_WATCH_FAILED || last.Status.Reason != map[string]string{"timeout": "WATCH_TIMEOUT", "denied": "WATCH_DENIED"}[mode] {
						t.Fatal("wrong reason")
					}
					act(a, b, Join, "duplicate", "")
					if len(a.jobs) > 0 {
						t.Fatal("retried duplicate")
					}
					act(a, b, Leave, "leave", "")
				}
				act(a, b, Join, "back", "")
				if takeJob(t, a).WatchID != "W2" || len(a.jobs) != 0 {
					t.Fatal("missing fresh application")
				}
			})
		})
	}
}

func TestWatchExitAC08AC09(t *testing.T) {
	for _, mode := range []string{"leave", "quit", "abnormal"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				a := controlledActor()
				defer a.Close()
				_, b, j := viewing(t, a, nil)
				a.events <- grantWatch(j)
				if mode == "leave" {
					act(a, b, Leave, "left", "")
					act(a, b, Leave, "again", "")
				} else {
					var exit Departure
					if mode == "abnormal" {
						exit.LostAt = time.Now()
					}
					a.Detach(b, exit)
					a.Detach(b, exit)
				}
				if mode == "abnormal" {
					if len(a.jobs) != 0 {
						t.Fatal("no grace period")
					}
					time.Sleep(10 * time.Second)
					synctest.Wait()
				}
				rev := takeJob(t, a)
				if rev.Action != RevokeWatch || rev.WatchID != "W1" || len(a.jobs) > 0 {
					t.Fatal("missing single revoke")
				}
			})
		})
	}
}

func TestWatchExpireAC09AC11(t *testing.T) {
	for _, wait := range []time.Duration{10 * time.Second, 11 * time.Second} {
		synctest.Test(t, func(t *testing.T) {
			a := controlledActor()
			defer a.Close()
			_, b, j := viewing(t, a, nil)
			a.events <- grantWatch(j)
			start := time.Now()
			time.Sleep(time.Second)
			a.Detach(b, Departure{LostAt: start})
			time.Sleep(8 * time.Second)
			a.Detach(b, Departure{LostAt: time.Now()})
			if len(a.jobs) != 0 {
				t.Fatal("early revoke")
			}
			time.Sleep(wait - time.Since(start))
			if wait > 10*time.Second {
				synctest.Wait()
				if len(a.jobs) != 1 {
					t.Fatal("idle expiry missed")
				}
			}
			act(a, &Peer{User: "B"}, Join, "new", "")
			old, next := takeJob(t, a), takeJob(t, a)
			if old.Action != RevokeWatch || old.WatchID != "W1" || next.Action != RequestWatch || next.WatchID != "W2" || len(a.jobs) != 0 {
				t.Fatal("deadline order")
			}
		})
	}
}

func TestWatchRenewAC10AC12(t *testing.T) {
	for _, mode := range []string{"success", "denied", "timeout", "lost"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				a := controlledActor()
				defer a.Close()
				_, b, j := viewing(t, a, nil)
				a.events <- grantWatch(j)
				a.Detach(b, Departure{LostAt: time.Now()})
				time.Sleep(9999 * time.Millisecond)
				var changes []*pb.WatchChanged
				fresh := &Peer{User: "B", Notify: func(u Update) { changes = append(changes, u.Watch) }}
				act(a, fresh, Join, "back", "")
				next := takeJob(t, a)
				if next.WatchID != "W1" || next.Generation != 2 || next.Action != RenewWatch || len(changes) != 1 || changes[0].GetStatus().GetState() != pb.WatchState_WATCH_RENEWING {
					t.Fatal("expected renewal of W1")
				}
				time.Sleep(2 * time.Millisecond)
				a.Detach(b, Departure{LostAt: time.Now()})
				a.events <- grantWatch(j)
				switch mode {
				case "success":
					e := grantWatch(next)
					e.Access = "new"
					a.events <- e
				case "denied":
					a.events <- MediaEvent{Job: next, Reference: next.Reference, Result: WatchDenied}
				case "timeout":
					time.Sleep(5 * time.Second)
				case "lost":
					a.Detach(fresh, Departure{LostAt: time.Now()})
				}
				synctest.Wait()
				if mode == "success" {
					if len(changes) != 2 || changes[1].GetAccess() != "new" || len(a.jobs) != 0 {
						t.Fatal("old timer or result interfered")
					}
					return
				}
				a.events <- grantWatch(next)
				synctest.Wait()
				if mode != "lost" && (len(changes) != 2 || changes[1].Status.State != pb.WatchState_WATCH_FAILED) {
					t.Fatal("renewal did not fail")
				}
				rev := takeJob(t, a)
				if rev.Action != RevokeWatch || rev.Generation != 2 || len(a.jobs) > 0 {
					t.Fatal("missing renewal cleanup")
				}
			})
		})
	}
}

func TestWatchStopAC13AC14(t *testing.T) {
	for _, phase := range []string{"request", "grant", "window", "renew"} {
		t.Run(phase, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				a := controlledActor()
				defer a.Close()
				h, b, j := viewing(t, a, nil)
				if phase != "request" {
					a.events <- grantWatch(j)
				}
				if phase == "window" || phase == "renew" {
					a.Detach(b, Departure{LostAt: time.Now()})
					b = &Peer{User: "B"}
					if phase == "renew" {
						act(a, b, Join, "renew", "")
						j = takeJob(t, a)
					}
				}
				act(a, h, Stop, "stop", "L1")
				act(a, h, Stop, "stop-again", "L1")
				stop := takeJob(t, a)
				a.events <- grantWatch(j)
				act(a, b, Join, "after", "")
				act(a, b, Leave, "leave", "")
				if stop.Action != RevokeLive || len(a.jobs) != 0 {
					t.Fatal("watch cleanup duplicated stop")
				}
				act(a, h, Start, "second", "")
				pub := takeJob(t, a)
				a.events <- MediaEvent{Job: pub, Result: Granted, Reference: "stream", Access: "publish"}
				a.events <- readyEvent(pub)
				act(a, b, Join, "j2", "")
				next := takeJob(t, a)
				if next.WatchID != "W2" || next.LiveID != "L2" {
					t.Fatal("reused old watch")
				}
				a.events <- grantWatch(next)
				a.events <- grantWatch(j)
				a.events <- MediaEvent{Job: stop, Result: Revoked}
				time.Sleep(11 * time.Second)
				if r := act(a, b, Join, "read", ""); r.Live.GetLiveId() != "L2" || r.Live.Revision != 5 || len(a.jobs) != 0 {
					t.Fatal("old watch changed L2")
				}
			})
		})
	}
}

func TestWatchReserveAC21AC22(t *testing.T) {
	for _, capacity := range []int{2, 3} {
		a := newActor(testProfile())
		a.jobs = make(chan MediaJob, capacity)
		go func() { a.run(); close(a.stopped) }()
		h := &Peer{User: "A"}
		pub := prepare(t, a, h)
		a.events <- readyEvent(pub)
		var result *pb.WatchStatus
		b := &Peer{User: "B", Notify: func(u Update) {
			if u.Watch != nil {
				result = u.Watch.Status
			}
		}}
		act(a, b, Join, "b", "")
		if capacity == 2 && (result.GetReason() != "WATCH_BUSY" || len(a.jobs) != 0) {
			a.Close()
			t.Fatal("watch consumed reserved slots")
		}
		if capacity == 3 {
			if result.GetState() != pb.WatchState_WATCH_REQUESTING {
				t.Fatal("valid request refused")
			}
		}
		act(a, b, Leave, "leave", "")
		act(a, h, Stop, "stop", "L1")
		if capacity == 3 && (takeJob(t, a).Action != RequestWatch || takeJob(t, a).Action != RevokeWatch) {
			t.Fatal("lost personal cleanup")
		}
		if takeJob(t, a).Action != RevokeLive || len(a.jobs) != 0 {
			t.Fatal("lost stop")
		}
		a.Close()
	}
}

func TestWatchRevokeAC16AC18(t *testing.T) {
	for _, scope := range []string{"whole", "personal"} {
		for _, result := range []MediaResult{Revoked, RevokeDenied} {
			t.Run(scope, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					a := controlledActor()
					defer a.Close()
					h, b, j := viewing(t, a, nil)
					a.events <- grantWatch(j)
					if scope == "whole" {
						act(a, h, Stop, "stop", "L1")
					} else {
						act(a, b, Leave, "leave", "")
						act(a, b, Join, "back", "")
					}
					revoke := takeJob(t, a)
					check := func(status pb.OperationState) {
						t.Helper()
						got := act(a, b, QueryWatch, "read", "W1").Watch
						if got.GetState() != pb.WatchState_WATCH_EXPIRED || got.Revoke != status ||
							(got.RevokeReason == "REVOKE_DENIED") != (status == pb.OperationState_FAILED) {
							t.Fatalf("wrong revoke at %v: %v", status, got)
						}
						if scope == "whole" && act(a, h, Query, "s", "S1").Operation.Status != status {
							t.Fatal("S1 disagrees")
						}
					}
					check(pb.OperationState_PROCESSING)
					time.Sleep(5 * time.Second)
					check(pb.OperationState_PENDING)
					bad := revoke
					bad.Revision++
					a.events <- MediaEvent{Job: bad, Result: Revoked}
					check(pb.OperationState_PENDING)
					a.events <- MediaEvent{Job: revoke, Result: result}
					a.events <- MediaEvent{Job: revoke, Result: Revoked}
					if result == RevokeDenied {
						check(pb.OperationState_FAILED)
					} else {
						check(pb.OperationState_SUCCEEDED)
					}
				})
			})
		}
	}
}
