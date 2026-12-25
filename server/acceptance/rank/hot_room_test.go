//go:build cachetest && sessiontest

package rank

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	. "github.com/Hex4C59/live-mesh/server/internal/processtest"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	pb "github.com/Hex4C59/live-mesh/generated/go/client/v1"
	"github.com/Hex4C59/live-mesh/server/internal/adapters"
	"github.com/Hex4C59/live-mesh/server/internal/gateway"
	"github.com/Hex4C59/live-mesh/server/internal/ranking"
	"github.com/Hex4C59/live-mesh/server/internal/room"
	"github.com/Hex4C59/live-mesh/server/internal/testdb"
	"github.com/coder/websocket"
	"google.golang.org/protobuf/proto"
)

const marker = "body-marker-do-not-log"

type experiment struct {
	server *gateway.Server
	ctx    context.Context
	url    string
	a, b   *Console
	stop   func() string
}

func liveExperiment(t *testing.T, decorate func(ranking.HeatStore) ranking.HeatStore) *experiment {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	t.Cleanup(cancel)
	_, ns := testdb.Redis(t)
	var logs bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&logs, nil))
	raw := os.Getenv("LIVEMESH_TEST_REDIS_URL")
	personal, heat := ranking.Open(raw, ns, log), ranking.OpenHeat(raw, ns, log)
	t.Cleanup(personal.Close)
	t.Cleanup(heat.Close)
	var store ranking.HeatStore = heat
	if decorate != nil {
		store = decorate(store)
	}
	profile := room.Profile{ID: 1001, Owner: "A", Title: "晚间直播", Version: 1}
	s, err := gateway.New(profile, func(context.Context, uint64) (room.Profile, string) { return profile, "" },
		gateway.Credentials{"A": TestToken, "B": SecondToken, "C": ThirdToken}, log,
		adapters.Mock{Mode: adapters.Normal, RTC: adapters.Normal, Address: "path"}, ranking.New(personal, store, log))
	if err != nil {
		t.Fatal(err)
	}
	l, err := gateway.Listen("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	serving, shutdown := context.WithCancel(ctx)
	go func() { done <- s.Serve(serving, l) }()
	stop := sync.OnceValue(func() string {
		start := time.Now()
		shutdown()
		select {
		case err := <-done:
			if err != nil || time.Since(start) >= 5*time.Second {
				t.Fatal("shutdown", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("shutdown timeout")
		}
		trace := logs.String()
		if !strings.Contains(trace, `"result":"STOPPED","connections":0,"sessions":0,"members":0,"pending_auth":0`) {
			t.Fatal("not drained")
		}
		for _, secret := range []string{raw, TestToken, SecondToken, ThirdToken, marker, "redis://", "postgres://", "session_id", "credential", "mock-secret"} {
			if strings.Contains(trace, secret) {
				t.Fatal("sensitive diagnostics")
			}
		}
		if ContainsAccess(trace) {
			t.Fatal("access in log")
		}
		for line := range strings.Lines(trace) {
			if strings.Contains(line, "_summary") || strings.Contains(line, "room_pressure") || strings.Contains(line, "slow_connection") {
				if strings.Contains(line, "remaining") && !strings.Contains(line, `"remaining":0,"remaining_bytes":0`) {
					t.Fatal("retained queue")
				}
				t.Log(strings.TrimSpace(line))
			}
		}
		t.Log("shutdown", time.Since(start))
		return trace
	})
	t.Cleanup(func() { stop() })
	url := "ws://" + l.Addr().String() + "/ws"
	a, b := StartConsole(t, ctx, url, TestToken), StartConsole(t, ctx, url, SecondToken)
	a.Send(t, "join 1001")
	a.Expect(t, "JOINED")
	b.Send(t, "join 1001")
	b.Expect(t, "JOINED")
	a.Expect(t, "SNAPSHOT", "count=2")
	StartProfileLive(t, a, b)
	return &experiment{s, serving, url, a, b, stop}
}

// Control durations include console pipes and confirmation at both ends.
// Heartbeats use the issuing process's steady clock, excluding the 5 s cadence.
func (x *experiment) controls(t *testing.T) {
	t.Helper()
	a, b := x.a, x.b
	both := []*Console{a, b}
	results := map[string][]time.Duration{}
	record := func(op string, d time.Duration) {
		if d < 0 || d >= 5*time.Second {
			t.Fatalf("%s duration %v", op, d)
		}
		results[op] = append(results[op], d)
	}
	for _, p := range both {
		line := p.Expect(t, "PONG ")
		var n, us int
		if _, err := fmt.Sscanf(line, "PONG ping-%d rtt_us=%d", &n, &us); err != nil {
			t.Fatal(err)
		}
		record("heartbeat", time.Duration(us)*time.Microsecond)
	}
	start := time.Now()
	ApplyMic(t, a, b, "Q1", "B")
	record("apply", time.Since(start))
	start = time.Now()
	ApproveMic(t, a, b, "Q1")
	for _, p := range both {
		p.Expect(t, "MOCK_MIC Q1 L1 ACTIVE")
		p.Expect(t, "MOCK_SEAT L1 guest=B", "revision=2")
	}
	record("approve", time.Since(start))
	start = time.Now()
	b.Send(t, "mic-leave L1 Q1")
	for _, p := range both {
		p.Expect(t, "MOCK_SEAT L1 guest=empty", "revision=3")
		p.Expect(t, "MOCK_MIC Q1 L1 ENDED", "LEFT")
	}
	record("leave", time.Since(start))
	start = time.Now()
	StopFirst(t, a, b, "revision=3")
	record("stop", time.Since(start))
	for _, name := range []string{"heartbeat", "apply", "approve", "leave", "stop"} {
		samples := results[name]
		slices.Sort(samples)
		n := len(samples)
		t.Logf("timing op=%s n=%d median=%v max=%v errors=0 samples=%v", name, n, (samples[(n-1)/2]+samples[n/2])/2, samples[n-1], samples)
	}
}

func nextFrame(t *testing.T, ctx context.Context, c *websocket.Conn) *pb.Envelope {
	t.Helper()
	kind, data, err := c.Read(ctx)
	var reply pb.Envelope
	if err != nil || kind != websocket.MessageBinary || proto.Unmarshal(data, &reply) != nil {
		t.Fatal("missing frame", err)
	}
	return &reply
}

type blockedWrite struct {
	*websocket.Conn
	entered, resume chan struct{}
	once            sync.Once
}

func (c *blockedWrite) Write(ctx context.Context, kind websocket.MessageType, data []byte) error {
	var msg pb.Envelope
	if err := proto.Unmarshal(data, &msg); err != nil {
		return err
	}
	if msg.GetInteractionBatch() != nil {
		c.once.Do(func() { close(c.entered) })
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-c.resume:
		}
	}
	return c.Conn.Write(ctx, kind, data)
}

// The ordinary case uses the unmodified handler. Only the controlled C
// connection substitutes a cancellable socket write after authentication.
func (x *experiment) third(t *testing.T, controlled bool) (*websocket.Conn, string, <-chan struct{}, func()) {
	t.Helper()
	url := x.url
	entered, resume := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(resume) })
	if controlled {
		done := make(chan struct{})
		peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			defer close(done)
			c, err := websocket.Accept(w, r, nil)
			if err != nil {
				t.Error(err)
				return
			}
			defer c.CloseNow()
			x.server.RunFixture(x.ctx, &blockedWrite{Conn: c, entered: entered, resume: resume})
		}))
		url = "ws" + strings.TrimPrefix(peer.URL, "http") + "/ws"
		t.Cleanup(func() {
			release()
			peer.Close()
			select {
			case <-done:
			case <-time.After(3 * time.Second):
				t.Error("C still connected")
			}
		})
	}
	c := TestDial(t, x.ctx, url)
	e := &pb.Envelope{Version: 1, RequestId: "login", Payload: &pb.Envelope_Connect{Connect: &pb.Connect{Credential: ThirdToken}}}
	if err := Send(x.ctx, c, e); err != nil {
		t.Fatal(err)
	}
	sid := nextFrame(t, x.ctx, c).SessionId
	e.RequestId, e.RoomId, e.SessionId = "join", 1001, sid
	e.Payload = &pb.Envelope_JoinRoom{JoinRoom: &pb.JoinRoom{}}
	if err := Send(x.ctx, c, e); err != nil {
		t.Fatal(err)
	}
	if nextFrame(t, x.ctx, c).GetJoined().GetRoster().GetRevision() != 3 {
		t.Fatal("C not joined")
	}
	// Finish C's automatic watch exchange before pausing the reader.
	if nextFrame(t, x.ctx, c).GetWatchChanged() == nil || nextFrame(t, x.ctx, c).GetWatchChanged().GetStatus().GetState() != pb.WatchState_WATCH_GRANTED {
		t.Fatal("C not authorized")
	}
	for _, p := range []*Console{x.a, x.b} {
		p.Expect(t, "SNAPSHOT", "count=3")
	}
	return c, sid, entered, release
}

func (x *experiment) hold(t *testing.T, target int, freeze bool) func() {
	t.Helper()
	h := x.server.InteractionFixture()
	release := h.HoldChatFixture()
	t.Cleanup(release)
	a, b := x.a, x.b
	a.Send(t, "chat "+marker)
	a.Expect(t, "CHAT_ACCEPTED")
	for _, p := range []*Console{a, b} {
		p.Expect(t, "CHAT live=L1 batch=1 ")
	}
	a.Send(t, "chat "+marker)
	a.Expect(t, "CHAT_ACCEPTED")
	started := time.Now()
	for level := 1; level <= target; level++ {
		for _, p := range []*Console{a, b} {
			line := p.Expect(t, fmt.Sprintf("DEGRADED level=%d ", level), "rank_interval_ms=1000 hot_interval_ms=1000")
			if strings.Contains(line, "like=paused") != (level >= 2) || strings.Contains(line, "chat=paused") != (level == 3) {
				t.Fatal("wrong level")
			}
		}
		t.Logf("entered level=%d after=%v", level, time.Since(started))
	}
	if freeze && !h.PauseSamplingFixture(uint32(target)) {
		t.Fatal("missed sample")
	}
	return release
}

func TestHotControlsAC09AC11AC16AC20AC21(t *testing.T) {
	for phase, name := range []string{"normal", "rank", "likes", "chat", "recovered"} {
		t.Run(name, func(t *testing.T) {
			x := liveExperiment(t, nil)
			a, b := x.a, x.b
			h := x.server.InteractionFixture()
			if phase != 0 {
				release := x.hold(t, min(phase, 3), phase < 4)
				if phase < 4 {
					checkRank(t, b, "rank", "L1", time.Time{}, "", "UNRANKED")
					checkHeat(t, b, "L1", 0, time.Time{})
					for _, command := range []string{"rank", "hot"} {
						b.Send(t, command)
						b.Expect(t, "REJECTED ROOM_BUSY action="+command+" retry_after_ms=")
					}
				}
				if phase >= 2 {
					b.Send(t, "like")
					b.Expect(t, "REJECTED LIKE_BUSY")
				}
				if phase >= 3 {
					b.Send(t, "chat "+marker)
					b.Expect(t, "REJECTED CHAT_BUSY")
				}
				if phase == 4 {
					started := time.Now()
					release()
					for _, p := range []*Console{a, b} {
						p.Expect(t, "CHAT live=L1 batch=2 ")
					}
					var low time.Time
					for low.IsZero() && time.Since(started) < time.Second {
						_, low = h.PressureFixture()
						if low.IsZero() {
							time.Sleep(5 * time.Millisecond)
						}
					}
					if low.Before(started) {
						t.Fatal("no low sample")
					}
					for _, label := range []string{"DEGRADED level=2", "DEGRADED level=1", "RESUMED level=0"} {
						for _, p := range []*Console{a, b} {
							p.Expect(t, label)
						}
					}
					if time.Since(low) < 3*time.Second {
						t.Fatal("early recovery")
					}
					t.Logf("recovered first_low=%v low_to_display=%v release_to_display=%v", low.Sub(started), time.Since(low), time.Since(started))
					// Give the two real-time queries one continuous scoring window.
					if left := time.Until(time.Now().Truncate(time.Minute).Add(time.Minute)); left < 2*time.Second {
						time.Sleep(left + 10*time.Millisecond)
					}
					at := rankLike(t, "L1", 1, b, a, b)
					checkRank(t, b, "rank", "L1", at, "1 B 1", "1 B 1")
					checkHeat(t, b, "L1", 1, at)
				} else {
					time.Sleep(time.Second)
					checkRank(t, b, "rank", "L1", time.Time{}, "", "UNRANKED")
					checkHeat(t, b, "L1", 0, time.Time{})
				}
			}
			if level, _ := h.PressureFixture(); level != uint32(phase%4) {
				t.Fatalf("unexpected level %d", level)
			}
			x.controls(t)
			trace := x.stop()
			if phase == 4 && !strings.Contains(trace, `"level_1":2,"level_2":2,"level_3":1,"recoveries":1`) {
				t.Fatal("recovery sequence")
			}
		})
	}
}

type pendingRead struct {
	ranking.HeatStore
	started, done chan struct{}
}

func (r *pendingRead) ReadHeat(ctx context.Context, _ *ranking.HeatWindow, _ []ranking.Identity, _ int) ([]ranking.HeatEntry, error) {
	close(r.started)
	<-ctx.Done()
	close(r.done)
	return nil, ctx.Err()
}

func TestHotShutdownAC21AC22(t *testing.T) {
	read := &pendingRead{started: make(chan struct{}), done: make(chan struct{})}
	x := liveExperiment(t, func(store ranking.HeatStore) ranking.HeatStore { read.HeatStore = store; return read })
	_, sid, entered, _ := x.third(t, true)
	x.hold(t, 1, false)
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("missing pending write")
	}
	TestDial(t, x.ctx, x.url)
	x.b.Send(t, "hot")
	select {
	case <-read.started:
	case <-time.After(time.Second):
		t.Fatal("no read")
	}
	if !x.server.PendingFixture() || x.server.InteractionFixture().PendingChatFixture() != 1 {
		t.Fatal("shutdown must overlap pending auth and C notice")
	}
	trace := x.stop()
	select {
	case <-read.done:
	default:
		t.Fatal("storage read still active")
	}
	// Detaching a member invalidates the handoff, so the worker may consume
	// the queued event before the actor clears the remaining admissions.
	accounted := 0
	for line := range strings.Lines(trace) {
		var row struct {
			Msg, Stream                         string
			Cleared, Batches, Merged, Remaining int
		}
		if err := json.Unmarshal([]byte(line), &row); err != nil {
			t.Fatal(err)
		}
		if row.Stream != "chat" {
			continue
		}
		if row.Remaining != 0 {
			t.Fatal("pending chat")
		}
		if row.Msg == "ingress_summary" {
			accounted += row.Cleared
		}
		if row.Msg == "source_summary" {
			accounted += row.Batches + row.Merged
		}
	}
	if accounted != 2 || strings.Contains(trace, sid) || strings.Contains(trace, "write_timeout") ||
		!strings.Contains(trace, `"stream":"chat","peak_count":1`) ||
		!strings.Contains(trace, `"connection":3,"queue":"status","peak_count":1`) ||
		strings.Count(trace, `"msg":"delivery_summary"`) != 4*5 {
		t.Fatal("missing pressure cleanup evidence or session leak")
	}
}

func TestHotSlowReaderAC05AC07AC20AC21(t *testing.T) {
	for _, mode := range []string{"unread", "resume", "timeout"} {
		t.Run(mode, func(t *testing.T) {
			x := liveExperiment(t, nil)
			c, sid, entered, release := x.third(t, mode != "unread")
			a, b := x.a, x.b
			for n, p := range []*Console{a, b, a, b} {
				p.Send(t, "chat "+marker)
				p.Expect(t, "CHAT_ACCEPTED")
				for _, listener := range []*Console{a, b} {
					listener.Expect(t, fmt.Sprintf("CHAT live=L1 batch=%d ", n+1))
				}
				if n == 0 && mode != "unread" {
					select {
					case <-entered:
					case <-time.After(time.Second):
						t.Fatal("gate")
					}
				}
			}
			for i := 1; i <= 3; i++ {
				rankLike(t, "L1", i, b, a, b)
			}
			if err := Send(x.ctx, c, &pb.Envelope{Version: 1, SessionId: sid, RequestId: "ping", Payload: &pb.Envelope_Ping{Ping: &pb.Ping{}}}); err != nil {
				t.Fatal(err)
			}
			if mode == "resume" {
				time.Sleep(25 * time.Millisecond)
				release()
				first, second := nextFrame(t, x.ctx, c), nextFrame(t, x.ctx, c)
				if first.GetInteractionBatch().GetBatchId() != 1 || second.GetPong() == nil {
					t.Fatalf("control priority %T %T", first.Payload, second.Payload)
				}
				chats, likes := 1, 0
				for range 4 {
					batch := nextFrame(t, x.ctx, c).GetInteractionBatch()
					if batch.GetLikes() != nil {
						likes++
						if batch.GetBatchId() != uint64(likes) {
							t.Fatal("likes order")
						}
					} else {
						chats++
						if batch.GetBatchId() != uint64(chats) {
							t.Fatal("chat order")
						}
					}
				}
				if chats != 3 || likes != 2 {
					t.Fatal("pending batches")
				}
				rankLike(t, "L1", 4, b, a, b)
				if nextFrame(t, x.ctx, c).GetInteractionBatch().GetLikes().GetTotal() != 4 {
					t.Fatal("total not corrected")
				}
			}
			if mode == "timeout" {
				for _, p := range []*Console{a, b} {
					p.Expect(t, "SNAPSHOT", "count=2")
				}
			}
			x.controls(t)
			if mode != "timeout" {
				c.CloseNow()
				for _, p := range []*Console{a, b} {
					p.Expect(t, "SNAPSHOT", "count=2")
				}
			}
			trace := x.stop()
			if strings.Contains(trace, sid) || !strings.Contains(trace, `"level_1":0`) {
				t.Fatal("session leak or escalation")
			}
			if strings.Count(trace, `"reason":"write_timeout"`) != map[string]int{"timeout": 1}[mode] {
				t.Fatal("unexpected timeouts")
			}
			for _, kind := range []string{"chat", "like"} {
				for n := 1; n <= 3; n++ {
					var summary struct {
						Peak  int `json:"peak_count"`
						Full  int `json:"drop_count"`
						Age   int `json:"drop_age"`
						Bytes int `json:"drop_bytes"`
					}
					found := false
					for line := range strings.Lines(trace) {
						if !strings.Contains(line, fmt.Sprintf(`"msg":"delivery_summary","connection":%d,"queue":"%s"`, n, kind)) {
							continue
						}
						if err := json.Unmarshal([]byte(line), &summary); err != nil {
							t.Fatal(err)
						}
						if summary.Bytes != 0 {
							t.Fatal("unexpected byte limit", kind, n)
						}
						found = true
					}
					if !found {
						t.Fatal("missing queue summary")
					}
					if n == 3 && mode != "unread" {
						if summary.Peak != 2 || summary.Full+summary.Age != 1 {
							t.Fatal("C did not reject new batch", kind, summary)
						}
					} else if summary.Full+summary.Age != 0 {
						t.Fatal("unexpected loss", n, kind)
					}
				}
			}
		})
	}
}
