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
	input  chan *pb.Envelope
	output chan *pb.Envelope
	block  bool
	done   chan string
	sid    string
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
	for _, mode := range []adapters.Mock{adapters.Normal, adapters.HoldReady} {
		t.Run(string(mode), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s, err := New("alpha", "bravo", slog.New(slog.DiscardHandler), mode)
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
