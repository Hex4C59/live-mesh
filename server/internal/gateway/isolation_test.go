package gateway

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	pb "github.com/Hex4C59/live-mesh/generated/go/client/v1"
	"github.com/Hex4C59/live-mesh/server/internal/adapters"
	"github.com/coder/websocket"
	"google.golang.org/protobuf/proto"
)

// A virtual socket blocks only snapshot writes. The test clock cannot advance
// while either connection can still make progress.
type virtualSocket struct {
	input    chan *pb.Envelope
	output   chan *pb.Envelope
	block    bool
	failPong bool
	done     chan string
	sid      string
}

func (v *virtualSocket) Read(ctx context.Context) (websocket.MessageType, []byte, error) {
	select {
	case <-ctx.Done():
		return 0, nil, ctx.Err()
	case e := <-v.input:
		data, err := proto.Marshal(e)
		return websocket.MessageBinary, data, err
	}
}
func (v *virtualSocket) Write(ctx context.Context, k websocket.MessageType, data []byte) error {
	e := &pb.Envelope{}
	if err := proto.Unmarshal(data, e); err != nil {
		return err
	}
	if v.failPong && e.GetPong() != nil {
		return context.DeadlineExceeded
	}
	if v.block && (e.GetRoomSnapshot() != nil || e.GetLiveSnapshot() != nil) {
		<-ctx.Done()
		return ctx.Err()
	}
	v.output <- e
	return nil
}
func (v *virtualSocket) exchange(e *pb.Envelope) *pb.Envelope {
	v.input <- e
	return <-v.output
}
func virtualLogin(ctx context.Context, s *Server, key string, block bool) *virtualSocket {
	v := &virtualSocket{input: make(chan *pb.Envelope), output: make(chan *pb.Envelope, 4), block: block, done: make(chan string, 1)}
	go func() { v.done <- s.run(ctx, v) }()
	v.sid = v.exchange(login(key)).SessionId
	return v
}

func TestRoomIsolationAC12AC16(t *testing.T) {
	for _, mode := range []string{"expiry", "blocked", "full", "stop"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var log bytes.Buffer
				s, _ := testGateway("alpha", "bravo", slog.New(slog.NewTextHandler(&log, nil)))
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				a := virtualLogin(ctx, s, "alpha", false)
				b := virtualLogin(ctx, s, "bravo", mode != "expiry")
				b.exchange(join(b.sid, "viewer"))
				b.exchange(ping(b.sid))
				start := time.Now()
				a.exchange(join(a.sid, "host"))
				synctest.Wait()
				want, duration := "WRITE_FAILED", 2*time.Second
				switch mode {
				case "expiry":
					want, duration = "HEARTBEAT_TIMEOUT", 15*time.Second
					<-b.output
					for range 2 {
						time.Sleep(5 * time.Second)
						a.exchange(ping(a.sid))
					}
					time.Sleep(4 * time.Second)
					if b.exchange(join(b.sid, "again")).GetJoined().GetRoster().GetRevision() != 2 {
						t.Fatal("lost viewer before timeout")
					}
				case "full":
					want, duration = "SLOW_CONSUMER", 0
					for range 8 {
						a.exchange(leave(a.sid))
						a.exchange(join(a.sid, "host"))
					}
					synctest.Wait()
					checkActive(t, s, 2)
					a.exchange(leave(a.sid))
				case "stop":
					cancel()
					if <-a.done != "STOPPING" || <-b.done != "STOPPING" || s.lobby.Close() != 0 || time.Since(start) >= 5*time.Second {
						t.Fatal("shutdown did not drain")
					}
					checkActive(t, s, 0)
					if s.connections != 0 {
						t.Fatal("connection leak")
					}
					return
				}
				if got := <-b.done; got != want || time.Since(start) != duration {
					t.Fatalf("%s after %v", got, time.Since(start))
				}
				checkActive(t, s, 1)
				var r *pb.Roster
				if mode == "full" {
					r = a.exchange(join(a.sid, "host")).GetJoined().GetRoster()
				} else {
					r = (<-a.output).GetRoomSnapshot().GetRoster()
				}
				if len(r.GetMembers()) != 1 || r.Members[0].UserId != "A" || a.exchange(ping(a.sid)).GetPong() == nil {
					t.Fatal("healthy connection affected")
				}
				cancel()
				<-a.done
				if s.lobby.Close() != 0 {
					t.Fatal("membership leak")
				}
				trace := log.String()
				if !strings.Contains(trace, "result="+want) || strings.Contains(trace, b.sid) || strings.Contains(trace, a.sid) || strings.Contains(trace, "viewer") {
					t.Fatal("unsafe or missing diagnostics")
				}
			})
		})
	}
}

func stopLive(sid string) *pb.Envelope {
	req := start(sid)
	req.RequestId = "live-2"
	req.Payload = &pb.Envelope_StopLive{StopLive: &pb.StopLive{LiveId: "L1"}}
	return req
}

func TestLiveIdleAC17AC24(t *testing.T) {
	for _, mode := range []string{adapters.Normal, adapters.HoldReady} {
		t.Run(string(mode), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s, err := New("alpha", "bravo", slog.New(slog.DiscardHandler), adapters.Mock{Mode: mode, Address: "path"})
				if err != nil {
					t.Fatal(err)
				}
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				a := virtualLogin(ctx, s, "alpha", false)
				since := time.Now()
				a.exchange(join(a.sid, "host"))
				time.Sleep(14 * time.Second)
				if a.exchange(start(a.sid)).GetOperationStatus().GetOperationId() != "P1" ||
					(<-a.output).GetLiveSnapshot().GetPhase() != pb.LivePhase_PREPARING ||
					(<-a.output).GetPublishAccess() == nil {
					t.Fatal("no ordered start")
				}
				phase := pb.LivePhase_PREPARING
				if mode == adapters.Normal {
					phase = pb.LivePhase_LIVE
					if (<-a.output).GetLiveSnapshot().GetPhase() != phase {
						t.Fatal("not live")
					}
				}
				if reason := <-a.done; reason != "HEARTBEAT_TIMEOUT" || time.Since(since) != 15*time.Second {
					t.Fatalf("business traffic extended heartbeat: %s after %v", reason, time.Since(since))
				}
				checkActive(t, s, 0)
				next := virtualLogin(ctx, s, "alpha", false)
				if next.sid == a.sid || next.exchange(stopLive(next.sid)).GetError().GetCode() != "NOT_IN_ROOM" {
					t.Fatal("login restored membership")
				}
				back := next.exchange(join(next.sid, "host")).GetJoined()
				if back.GetRoster().GetRevision() != 3 || back.GetLive().GetLiveId() != "L1" || back.GetLive().GetPhase() != phase {
					t.Fatal("lost original live in empty room")
				}
				if next.exchange(stopLive(next.sid)).GetOperationStatus().GetOperationId() != "S1" ||
					(<-next.output).GetLiveSnapshot().GetPhase() != pb.LivePhase_ENDED {
					t.Fatal("cannot stop")
				}
				cancel()
				<-next.done
				if s.lobby.Close() != 0 {
					t.Fatal("members leaked")
				}
			})
		})
	}
}

func TestLiveSlowViewerAC22(t *testing.T) {
	for _, mode := range []string{"write-deadline", "stop-while-blocked"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s, err := testGateway("alpha", "bravo", slog.New(slog.DiscardHandler))
				if err != nil {
					t.Fatal(err)
				}
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				a := virtualLogin(ctx, s, "alpha", false)
				a.exchange(join(a.sid, "host"))
				b := virtualLogin(ctx, s, "bravo", true)
				b.exchange(join(b.sid, "viewer"))
				<-a.output
				since := time.Now()
				a.exchange(start(a.sid))
				if (<-a.output).GetLiveSnapshot().GetPhase() != pb.LivePhase_PREPARING || (<-a.output).GetPublishAccess() == nil {
					t.Fatal("blocked start")
				}
				synctest.Wait()
				if a.exchange(ping(a.sid)).GetPong() == nil || a.exchange(stopLive(a.sid)).GetOperationStatus().GetOperationId() != "S1" ||
					(<-a.output).GetLiveSnapshot().GetPhase() != pb.LivePhase_ENDED || time.Since(since) != 0 {
					t.Fatal("slow viewer blocked healthy host")
				}
				if mode == "write-deadline" {
					if <-b.done != "WRITE_FAILED" || time.Since(since) != writeWait {
						t.Fatal("slow consumer not isolated")
					}
					if len((<-a.output).GetRoomSnapshot().GetRoster().GetMembers()) != 1 || a.exchange(ping(a.sid)).GetPong() == nil {
						t.Fatal("host affected by eviction")
					}
					cancel()
				} else {
					cancel()
					if <-b.done != "STOPPING" {
						t.Fatal("viewer still blocked")
					}
				}
				if <-a.done != "STOPPING" || s.lobby.Close() != 0 || time.Since(since) >= 5*time.Second {
					t.Fatal("shutdown did not drain")
				}
				checkActive(t, s, 0)
				if s.connections != 0 {
					t.Fatal("connection leak")
				}
			})
		})
	}
}

func TestWatchQueuedAC02AC19AC23(t *testing.T) {
	for _, stop := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			s, err := New("alpha", "bravo", slog.New(slog.DiscardHandler), adapters.Mock{Mode: adapters.Normal, Address: "path"})
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			a := virtualLogin(ctx, s, "alpha", false)
			a.exchange(join(a.sid, "A"))
			b := virtualLogin(ctx, s, "bravo", false)
			defer func() { cancel(); <-a.done; <-b.done; s.lobby.Close() }()
			b.exchange(join(b.sid, "B"))
			<-a.output
			// Fill the socket so all four messages stay behind the first write.
			for len(b.output) < cap(b.output) {
				b.output <- &pb.Envelope{}
			}
			a.exchange(start(a.sid))
			synctest.Wait()
			for len(a.output) > 0 {
				<-a.output
			}
			if stop {
				a.input <- stopLive(a.sid)
			} else {
				b.input <- leave(b.sid)
			}
			synctest.Wait()
			for range cap(b.output) {
				<-b.output
			}
			synctest.Wait()
			var sawRequest, ended bool
			for len(b.output) > 0 {
				msg := <-b.output
				if msg.GetWatchChanged().GetAccess() != "" {
					t.Fatal("queued access survived invalidation")
				}
				if msg.GetWatchChanged().GetStatus().GetState() == pb.WatchState_WATCH_REQUESTING {
					sawRequest = true
				}
				if msg.GetLeft() != nil || msg.GetLiveSnapshot().GetPhase() == pb.LivePhase_ENDED {
					ended = true
				}
				synctest.Wait()
			}
			if !sawRequest || !ended {
				t.Fatal("missing ordered messages")
			}

		})
	}
}

// A timeout ends the session after 15 seconds. Only then does the 10-second
// recovery window open. A login by itself must not consume or extend it.
func TestWatchHeartbeatWindowAC09AC10AC11(t *testing.T) {
	for _, tc := range []struct {
		name         string
		delay        time.Duration
		writeFailure bool
	}{
		{"timely", 9999 * time.Millisecond, false}, {"deadline", 10 * time.Second, false}, {"write-failed", 9999 * time.Millisecond, true},
	} {
		delay := tc.delay
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s, err := New("alpha", "bravo", slog.New(slog.DiscardHandler), adapters.Mock{Mode: adapters.Normal, Address: "path"})
				if err != nil {
					t.Fatal(err)
				}
				ctx, cancel := context.WithCancel(t.Context())
				a := virtualLogin(ctx, s, "alpha", false)
				a.exchange(join(a.sid, "A"))
				a.exchange(start(a.sid))
				for range 3 {
					<-a.output
				}
				startTime := time.Now()
				b := virtualLogin(ctx, s, "bravo", false)
				b.exchange(join(b.sid, "B"))
				<-a.output
				<-b.output
				if (<-b.output).GetWatchChanged().GetStatus().GetState() != pb.WatchState_WATCH_GRANTED {
					t.Fatal("not granted")
				}
				if tc.writeFailure {
					b.failPong = true
					b.input <- ping(b.sid)
					if reason := <-b.done; reason != "WRITE_FAILED" {
						t.Fatal("missed write failure")
					}
				} else {
					time.Sleep(13 * time.Second)
					a.exchange(ping(a.sid))
					if reason := <-b.done; reason != "HEARTBEAT_TIMEOUT" || time.Since(startTime) != 15*time.Second {
						t.Fatal("incorrect loss time")
					}
				}
				if len((<-a.output).GetRoomSnapshot().GetRoster().GetMembers()) != 1 {
					t.Fatal("membership survived disconnect")
				}
				next := virtualLogin(ctx, s, "bravo", false)
				if next.sid == b.sid || next.exchange(watchRequest(next.sid, "W1")).GetError().GetCode() != "NOT_IN_ROOM" {
					t.Fatal("recovered on login")
				}
				time.Sleep(delay)
				next.exchange(join(next.sid, "B"))
				<-next.output
				change := (<-next.output).GetWatchChanged()
				id, generation := "W1", uint64(2)
				if delay >= 10*time.Second {
					id, generation = "W2", 1
				}
				if change.GetAccess() == "" || change.Status.WatchId != id || change.Status.Generation != generation {
					t.Fatal("incorrect renewal boundary")
				}
				cancel()
				<-a.done
				<-next.done
				s.lobby.Close()
			})
		})
	}
}
