package gateway

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	pb "github.com/Hex4C59/live-mesh/generated/go/client/v1"
	"github.com/Hex4C59/live-mesh/server/internal/adapters"
	"github.com/Hex4C59/live-mesh/server/internal/room"
	"github.com/coder/websocket"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
)

func resumeFrame(first *pb.Envelope) *pb.Envelope {
	token := first.GetConnected().GetResumeCredential()
	if first.GetResumed() != nil {
		token = first.GetResumed().ResumeCredential
	}
	return &pb.Envelope{Version: 1, RequestId: "private-label", Payload: &pb.Envelope_Resume{Resume: &pb.Resume{PreviousSessionId: first.SessionId, ResumeCredential: token}}}
}

func TestRecoveryTakeoverAC17AC19AC20AC21(t *testing.T) {
	s, url := serve(t)
	b := dial(t, url)
	first := exchange(t, b, login("bravo"))
	req := resumeFrame(first)
	if len(req.GetResume().ResumeCredential) != 32 {
		t.Fatal("no credential")
	}
	bad := resumeFrame(first)
	bad.GetResume().ResumeCredential = []byte("alpha")
	if exchange(t, dial(t, url), bad).GetError().GetCode() != "REAUTH_REQUIRED" {
		t.Fatal("wrong credential")
	}
	if exchange(t, b, req).GetError().GetCode() != "ALREADY_CONNECTED" {
		t.Fatal("same socket")
	}
	a := dial(t, url)
	aid := exchange(t, a, login("alpha")).SessionId
	roomRequest(t, a, join(aid, "A"))
	roomRequest(t, b, join(first.SessionId, "B"))
	roomRead(t, a)
	one, two := dial(t, url), dial(t, url)
	start := make(chan struct{})
	results := make(chan *pb.Envelope, 2)
	for _, c := range []*websocket.Conn{one, two} {
		go func() {
			<-start
			var got *pb.Envelope
			defer func() { results <- got }()
			got = exchange(t, c, req)
		}()
	}
	close(start)
	x, y := <-results, <-results
	if x.GetResumed() == nil {
		x, y = y, x
	}
	if x.GetResumed() == nil || x.SessionId == first.SessionId || len(x.GetResumed().ResumeCredential) != 32 || bytes.Equal(x.GetResumed().ResumeCredential, req.GetResume().ResumeCredential) || y.GetError().GetCode() != "REAUTH_REQUIRED" {
		t.Fatal("expected one new session")
	}
	if len(roomRead(t, a).GetRoomSnapshot().GetRoster().GetMembers()) != 1 {
		t.Fatal("member retained")
	}
	if exchange(t, dial(t, url), login("bravo")).GetError().GetCode() != "SESSION_IN_USE" {
		t.Fatal("ordinary takeover")
	}
	checkActive(t, s, 2)
}

func openVirtual(ctx context.Context, s *Server) *virtualSocket {
	v := &virtualSocket{input: make(chan *pb.Envelope), output: make(chan *pb.Envelope, 16), done: make(chan string, 1)}
	go func() { v.done <- s.run(ctx, v, func() {}) }()
	return v
}

func TestRecoveryDeadlineAC18AC19AC40(t *testing.T) {
	for _, delta := range []time.Duration{60*time.Second - time.Millisecond, 60 * time.Second, 61 * time.Second} {
		synctest.Test(t, func(t *testing.T) {
			var log bytes.Buffer
			s, _ := testGateway("alpha", "bravo", slog.New(slog.NewTextHandler(&log, nil)))
			defer s.lobby.Close()
			ctx, cancel := context.WithCancel(t.Context())
			defer func() { cancel(); synctest.Wait() }()
			v := openVirtual(ctx, s)
			first := v.exchange(login("bravo"))
			if len(first.GetConnected().GetResumeCredential()) == 0 {
				t.Fatal("no credential")
			}
			for range 13 {
				time.Sleep(5 * time.Second)
				v.exchange(ping(first.SessionId))
			}
			if <-v.done != "HEARTBEAT_TIMEOUT" {
				t.Fatal("timeout")
			}
			time.Sleep(delta)
			n := openVirtual(ctx, s)
			req := resumeFrame(first)
			r := n.exchange(req)
			if delta < time.Minute {
				if r.GetResumed() == nil || r.SessionId == first.SessionId {
					t.Fatal("early expiry")
				}
				if n.exchange(ping(r.SessionId)).GetPong() == nil {
					t.Fatal("inactive")
				}
			} else if r.GetError().GetCode() != "REAUTH_REQUIRED" {
				t.Fatal("late expiry")
			}
			if openVirtual(ctx, s).exchange(req).GetError().GetCode() != "REAUTH_REQUIRED" {
				t.Fatal("reused credential")
			}
			cancel()
			synctest.Wait()
			if strings.Contains(log.String(), "private-label") || strings.Contains(log.String(), first.SessionId) {
				t.Fatal("recovery leak")
			}
		})
	}
}

func TestRecoveryPreparingBaselineAC35(t *testing.T) {
	p := new(subscription)
	for i, phase := range []pb.LivePhase{pb.LivePhase_PREPARING, pb.LivePhase_LIVE} {
		seq := uint64(i + 1)
		live := &pb.LiveSnapshot{LiveId: "L1", Revision: seq, Phase: phase}
		m := &pb.Envelope{RoomId: 1001, EventSeq: seq, Payload: &pb.Envelope_LiveSnapshot{LiveSnapshot: live}}
		if i == 0 {
			m.Payload = &pb.Envelope_Joined{Joined: &pb.Joined{Roster: &pb.Roster{Revision: 1}, Live: live}}
		}
		p.begin(seq)
		p.finish(m, true)
		for _, at := range []uint64{1, seq} {
			intent, ok := p.restore(&pb.ResumeCursor{RoomId: 1001, JoinedRevision: 1, LiveId: "L1", EventSeq: at})
			if !ok || (intent.cursor != nil) != (at == 2) {
				t.Fatal("preparing is not a live replay baseline", at)
			}
		}
	}
}

func TestRecoveryBlockedWriterAC20AC22(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, _ := testGateway("alpha", "bravo", slog.New(slog.NewTextHandler(io.Discard, nil)))
		ctx, cancel := context.WithCancel(t.Context())
		defer func() { cancel(); synctest.Wait(); s.clearCredentials(); s.lobby.Close() }()
		old := openVirtual(ctx, s)
		first := old.exchange(login("bravo"))
		old.exchange(join(first.SessionId, "B"))
		synctest.Wait()
		old.block = true
		a := virtualLogin(ctx, s, "alpha", false)
		a.exchange(join(a.sid, "A"))
		synctest.Wait()
		before := time.Now()
		n := openVirtual(ctx, s)
		second := n.exchange(resumeFrame(first))
		if second.GetResumed() == nil || <-old.done != "SUPERSEDED" || time.Since(before) != 0 {
			t.Fatal("blocked writer delayed takeover")
		}
		m := join(second.SessionId, "B")
		m.GetJoinRoom().Recover = true
		if n.exchange(m).GetJoined().GetRecovery().GetMode() != pb.Recovery_SNAPSHOT {
			t.Fatal("unreliable baseline")
		}
		if n.exchange(m).GetError().GetCode() != "INVALID_RESUME_CURSOR" {
			t.Fatal("context reused")
		}
		if n.exchange(ping(second.SessionId)).GetPong() == nil {
			t.Fatal("stale cleanup")
		}
	})
}

func TestRecoverRoomAC22AC30AC31AC33AC34AC35AC36AC37(t *testing.T) {
	for _, tc := range []struct {
		delay, afterLogin   time.Duration
		mode                pb.Recovery_Mode
		noCursor, holdWrite bool
	}{
		{mode: pb.Recovery_REPLAY},
		{mode: pb.Recovery_REPLAY, holdWrite: true},
		{delay: 9999 * time.Millisecond, mode: pb.Recovery_REPLAY},
		{delay: 10 * time.Second, mode: pb.Recovery_REPLAY},
		{delay: 9 * time.Second, afterLogin: 2 * time.Second, mode: pb.Recovery_REPLAY},
		{delay: 29999 * time.Millisecond, mode: pb.Recovery_REPLAY},
		{delay: 30 * time.Second, mode: pb.Recovery_SNAPSHOT},
		{delay: 35 * time.Second, mode: pb.Recovery_SNAPSHOT},
		{mode: pb.Recovery_SNAPSHOT, noCursor: true},
		{mode: pb.Recovery_SNAPSHOT, noCursor: true, holdWrite: true},
	} {
		synctest.Test(t, func(t *testing.T) {
			s, _ := New(testProfile(), unexpectedQuery, Credentials{"A": "alpha", "B": "bravo", "C": "charlie"}, slog.New(slog.NewTextHandler(io.Discard, nil)), adapters.Mock{Mode: adapters.Normal, Address: "path"}, nil)
			ctx, cancel := context.WithCancel(t.Context())
			defer func() { cancel(); synctest.Wait(); s.clearCredentials(); s.lobby.Close() }()
			a := virtualLogin(ctx, s, "alpha", false)
			if a.exchange(join(a.sid, "host")).EventSeq != 1 {
				t.Fatal("no sequence on first join")
			}
			a.exchange(start(a.sid))
			for _, seq := range []uint64{2, 0, 3} {
				if e := <-a.output; e.EventSeq != seq {
					t.Fatal("live/private sequence", e.EventSeq)
				}
			}
			b := openVirtual(ctx, s)
			first := b.exchange(login("bravo"))
			j := b.exchange(join(first.SessionId, "小林"))
			if j.EventSeq != 4 || (<-a.output).EventSeq != 4 {
				t.Fatal("join mismatch")
			}
			<-b.output
			w := (<-b.output).GetWatchChanged()
			if w.GetAccess() == "" {
				t.Fatal("watch expected")
			}
			if b.exchange(join(first.SessionId, "ignored")).EventSeq != 4 {
				t.Fatal("duplicate join numbered twice")
			}
			ack := &pb.Envelope{Version: 1, RoomId: 1001, SessionId: first.SessionId, RequestId: "ack", Payload: &pb.Envelope_AckEvents{AckEvents: &pb.AckEvents{EventSeq: 4, JoinedRevision: 2}}}
			b.input <- ack
			if b.exchange(ping(first.SessionId)).GetPong() == nil {
				t.Fatal("ack is one way")
			}
			req := resumeFrame(first)
			cur := &pb.ResumeCursor{RoomId: 1001, JoinedRevision: 2, EventSeq: 5, LiveId: "L1"}
			req.GetResume().Cursor = cur
			if openVirtual(ctx, s).exchange(req).GetError().GetCode() != "INVALID_RESUME_CURSOR" {
				t.Fatal("future cursor accepted")
			}
			if b.exchange(ping(first.SessionId)).GetPong() == nil {
				t.Fatal("failed recovery evicted member")
			}
			cur.EventSeq = 4
			if tc.noCursor {
				req.GetResume().Cursor = nil
			}
			if tc.delay > 0 {
				synctest.Wait()
				b.failPong = true
				b.input <- ping(first.SessionId)
				if <-b.done != "WRITE_FAILED" {
					t.Fatal("expected loss")
				}
				for left := tc.delay; left > 0; {
					d := min(left, 5*time.Second)
					time.Sleep(d)
					left -= d
					if left > 0 {
						if left == tc.delay-d {
							if (<-a.output).EventSeq != 5 {
								t.Fatal("leave")
							}
						}
						a.exchange(ping(a.sid))
					}
				}
			}
			next := openVirtual(ctx, s)
			id := next.exchange(req).SessionId
			if id == "" {
				t.Fatal("not resumed")
			}
			time.Sleep(tc.afterLogin)
			rejoin := join(id, "小林")
			rejoin.GetJoinRoom().Recover = true
			var got *pb.Envelope
			if tc.holdWrite {
				// Pause the recovery write while healthy peers join, leave and end L1.
				synctest.Wait()
				next.output = make(chan *pb.Envelope)
				next.input <- rejoin
				synctest.Wait()
				if (<-a.output).EventSeq != 5 || (<-a.output).EventSeq != 6 {
					t.Fatal("takeover out of order")
				}
				c := openVirtual(ctx, s)
				cid := c.exchange(login("charlie")).SessionId
				if c.exchange(join(cid, "C")).EventSeq != 7 || (<-a.output).EventSeq != 7 {
					t.Fatal("blocked recovery stalled healthy peer")
				}
				c.input <- leave(cid)
				if (<-a.output).EventSeq != 8 || a.exchange(stopLive(a.sid)).GetOperationStatus() == nil || (<-a.output).EventSeq != 9 {
					t.Fatal("healthy controls blocked")
				}
				got = <-next.output
			} else {
				got = next.exchange(rejoin)
			}
			j2 := got.GetJoined()
			if got.EventSeq != 6 || j2.GetRecovery().GetMode() != tc.mode || j2.GetRoster().GetRevision() != 4 || j2.GetLikeTotal() != 0 || j2.LikeTotal == nil {
				t.Fatalf("invalid recovery at %v seq %v mode %v", tc.delay, got.EventSeq, j2.GetRecovery().GetMode())
			}
			events := j2.Recovery.GetBatch().GetEvents()
			if tc.mode == pb.Recovery_REPLAY {
				if len(events) != 2 || events[0].EventSeq != 5 || events[1].EventSeq != 6 || !proto.Equal(events[1].GetRoom().Roster, j2.Roster) {
					t.Fatal("incomplete replay")
				}
			} else if len(events) > 0 {
				t.Fatal("unexpected replay")
			}
			if tc.holdWrite {
				for _, seq := range []uint64{7, 8, 9} {
					m := <-next.output
					for m.EventSeq == 0 {
						if m.GetWatchChanged().GetAccess() != "" {
							t.Fatal("old access survived stop")
						}
						m = <-next.output
					}
					if m.EventSeq != seq || (seq == 9 && m.GetLiveSnapshot().GetPhase() != pb.LivePhase_ENDED) {
						t.Fatal("lost or repeated control after recovery", seq, m.EventSeq)
					}
				}
				return
			}
			var changed *pb.WatchChanged
			for changed.GetAccess() == "" {
				changed = (<-next.output).GetWatchChanged()
			}
			if (changed.Status.WatchId == w.Status.WatchId) != (tc.delay+tc.afterLogin < 10*time.Second) || changed.Access == w.Access {
				t.Fatal("wrong watch window", tc.delay)
			}
			c := virtualLogin(ctx, s, "charlie", false)
			if c.exchange(join(c.sid, "C")).EventSeq != 7 || (<-next.output).EventSeq != 7 {
				t.Fatal("lost next event")
			}
		})
	}
}

func TestRecoverySizeAC34(t *testing.T) {
	for _, size := range []int{65536, 65537} {
		m := &pb.Envelope{Version: 1, SessionId: "s", RoomId: 1001, RequestId: "join", EventSeq: 43, Payload: &pb.Envelope_Joined{Joined: &pb.Joined{Recovery: &pb.Recovery{Mode: pb.Recovery_REPLAY, Batch: &pb.EventBatch{Events: []*pb.ControlEvent{{EventSeq: 43, Change: &pb.ControlEvent_Room{Room: &pb.RoomSnapshot{}}}}}}}}}
		batch := m.GetJoined().Recovery.Batch
		padding := size - proto.Size(m) - 11
		for range 4 {
			b := protowire.AppendBytes(protowire.AppendTag(nil, 100, protowire.BytesType), make([]byte, padding))
			batch.ProtoReflect().SetUnknown(b)
			padding += size - proto.Size(m)
		}
		if proto.Size(m) != size || !fitJoin(m) || (m.GetJoined().Recovery.Mode == pb.Recovery_REPLAY) != (size == 65536) || proto.Size(m) > 65536 {
			t.Fatal("incorrect wire bound", size)
		}
	}
}

func TestRecoveryLostReplyAC18AC19AC21AC41(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, _ := testGateway("alpha", "bravo", slog.New(slog.NewTextHandler(io.Discard, nil)))
		ctx, cancel := context.WithCancel(t.Context())
		defer func() { cancel(); synctest.Wait(); s.clearCredentials(); s.lobby.Close() }()
		v := openVirtual(ctx, s)
		first := v.exchange(login("bravo"))
		req := resumeFrame(first)
		data, _ := proto.Marshal(req)
		sock := scriptedSocket{read: func(context.Context) (websocket.MessageType, []byte, error) {
			return websocket.MessageBinary, data, nil
		}, send: func(e *pb.Envelope) error {
			if e.GetResumed() == nil {
				t.Error("not resumed")
			}
			return errors.New("lost")
		}}
		if s.run(ctx, sock, func() {}) != "WRITE_FAILED" || openVirtual(ctx, s).exchange(req).GetError().GetCode() != "REAUTH_REQUIRED" {
			t.Fatal("reused lost credential")
		}
		m := openVirtual(ctx, s)
		fresh := m.exchange(login("bravo"))
		if fresh.SessionId == "" {
			t.Fatal("cannot login")
		}
		time.Sleep(15 * time.Second)
		<-m.done
		second := openVirtual(ctx, s)
		if second.exchange(login("bravo")).SessionId == "" || openVirtual(ctx, s).exchange(resumeFrame(fresh)).GetError().GetCode() != "REAUTH_REQUIRED" {
			t.Fatal("ordinary login did not revoke old credential")
		}
		cancel()
		synctest.Wait()
		s.clearCredentials()
		if len(s.issued) != 0 || len(s.active) != 0 {
			t.Fatal("registry leak")
		}
	})
}

func TestRecoverySubscriptionAC22AC31(t *testing.T) {
	p := &subscription{room: 1001, joined: 2, base: 39, sent: 42, live: "L1", liveFrom: 39}
	for _, seq := range []uint64{40, 40, 39, 43} {
		if p.confirm(1001, &pb.AckEvents{JoinedRevision: 2, EventSeq: seq}) != (seq != 43) || p.ack != 40 {
			t.Fatal("cumulative ack", seq)
		}
	}
	for _, c := range []*pb.ResumeCursor{{RoomId: 2, JoinedRevision: 2, EventSeq: 40}, {RoomId: 1001, JoinedRevision: 3, EventSeq: 40}, {RoomId: 1001, JoinedRevision: 2, EventSeq: 43}} {
		if _, ok := p.restore(c); ok {
			t.Fatal("forged cursor")
		}
	}
	for _, seq := range []uint64{39, 42} {
		intent, ok := p.restore(&pb.ResumeCursor{RoomId: 1001, JoinedRevision: 2, LiveId: "L1", EventSeq: seq})
		if !ok || (intent.cursor != nil) != (seq == 42) {
			t.Fatal("lost ack / stale cursor")
		}
	}
}

func TestRecoveryPendingReadAndRestartAC20AC22AC41(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		logger := slog.New(slog.NewTextHandler(io.Discard, nil))
		s, _ := testGateway("alpha", "bravo", logger)
		entered, stopped := make(chan struct{}), make(chan struct{})
		s.query = func(ctx context.Context, _ uint64) (room.Profile, string) {
			close(entered)
			<-ctx.Done()
			close(stopped)
			return testProfile(), ""
		}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		old := openVirtual(ctx, s)
		first := old.exchange(login("bravo"))
		old.exchange(join(first.SessionId, "B"))
		old.input <- query(first.SessionId, 1001)
		<-entered
		replacement := openVirtual(ctx, s)
		active := replacement.exchange(resumeFrame(first))
		<-stopped
		if <-old.done != "SUPERSEDED" || active.GetResumed() == nil || len(old.output) != 0 {
			t.Fatal("stale read")
		}
		replacement.exchange(join(active.SessionId, "B"))
		waiting := openVirtual(ctx, s)
		synctest.Wait()
		cancel()
		synctest.Wait()
		if <-waiting.done != "STOPPING" || <-replacement.done != "STOPPING" {
			t.Fatal("workers not stopped")
		}
		s.clearCredentials()
		if s.lobby.Close() != 0 || len(s.active) != 0 || len(s.issued) != 0 {
			t.Fatal("restart leak")
		}
		fresh, _ := testGateway("alpha", "bravo", logger)
		next, stop := context.WithCancel(t.Context())
		defer func() { stop(); synctest.Wait(); fresh.clearCredentials(); fresh.lobby.Close() }()
		if openVirtual(next, fresh).exchange(resumeFrame(active)).GetError().GetCode() != "REAUTH_REQUIRED" {
			t.Fatal("accepted across restart")
		}
		b := virtualLogin(next, fresh, "bravo", false)
		j := b.exchange(join(b.sid, "B"))
		if j.EventSeq != 1 || len(j.GetJoined().GetRoster().GetMembers()) != 1 || j.GetJoined().GetLive() != nil {
			t.Fatal("retained old state")
		}
	})
}
