package gateway

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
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

func TestListenAC15(t *testing.T) {
	for _, bad := range []string{"0.0.0.0:0", "localhost:0", "[::]:0", ":80", "192.0.2.1:1"} {
		if l, err := Listen(bad); err == nil {
			l.Close()
			t.Fatalf("accepted %s", bad)
		}
	}
	l, err := Listen("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if other, err := Listen(l.Addr().String()); err == nil {
		other.Close()
		t.Error("duplicate bind")
	}
}

func unexpectedQuery(context.Context, uint64) (room.Profile, string) {
	panic("unexpected profile query")
}

func testProfile() room.Profile {
	return room.Profile{ID: 1001, Owner: "A", Title: "晚间直播", Version: 1}
}

func testGateway(a, b string, log *slog.Logger) (*Server, error) {
	return New(testProfile(), unexpectedQuery, Credentials{"A": a, "B": b}, log, adapters.Mock{Mode: adapters.HoldReady, Address: "path"}, nil)
}
func serve(t *testing.T) (*Server, string) {
	t.Helper()
	g, err := testGateway("alpha", "bravo", slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(g)
	t.Cleanup(func() { g.workers.Wait(); g.lobby.Close() })
	t.Cleanup(ts.Close)
	return g, "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws"
}

func dial(t *testing.T, url string) *websocket.Conn {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.CloseNow() })
	return c
}

func login(token string) *pb.Envelope {
	return &pb.Envelope{Version: 1, RequestId: "login", Payload: &pb.Envelope_Connect{Connect: &pb.Connect{Credential: token}}}
}
func exchange(t *testing.T, c *websocket.Conn, env *pb.Envelope) *pb.Envelope {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	data, err := proto.Marshal(env)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Write(ctx, websocket.MessageBinary, data); err != nil {
		t.Fatal(err)
	}
	kind, data, err := c.Read(ctx)
	if err != nil || kind != websocket.MessageBinary {
		t.Fatalf("expected binary reply: %v", err)
	}
	var got pb.Envelope
	if err := proto.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if got.Version != 1 || got.RequestId != env.RequestId || got.RoomId != 0 {
		t.Fatalf("invalid association: %v", &got)
	}
	return &got
}

func TestHotUpgradeAC01(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, _ := testGateway("alpha", "bravo", slog.New(slog.DiscardHandler))
		defer s.lobby.Close()
		// Let each attempt reach Accept and fail there. Its slot must be freed.
		check := func(path, origin string, want int) {
			t.Helper()
			r := httptest.NewRequest(http.MethodGet, path, nil)
			if origin != "" {
				r.Header.Set("Origin", origin)
			}
			w := httptest.NewRecorder()
			s.ServeHTTP(w, r)
			if w.Code != want || (want == 429 && w.Header().Get("Retry-After") != "1") {
				t.Fatalf("status %d retry %q, want %d", w.Code, w.Header().Get("Retry-After"), want)
			}
		}
		for range 20 {
			check("/ws", "", 426)
		}
		check("/bad", "", 404)
		check("/ws", "http://localhost", 403)
		time.Sleep(999 * time.Millisecond)
		check("/ws", "", 429)
		time.Sleep(time.Millisecond)
		check("/ws", "", 426)
	})
}

func TestHotSlotReleaseAC02(t *testing.T) {
	s, url := serve(t)
	for _, reason := range []string{"close", "auth_timeout"} {
		c := dial(t, url)
		if reason == "close" {
			c.CloseNow()
		} else {
			requireClosedAfterAuthTimeout(t, c)
		}
		s.workers.Wait()
		if s.pendingAuth != 0 {
			t.Fatalf("after %s: %d pending", reason, s.pendingAuth)
		}
	}
	checkPongAfter := dial(t, url)
	checkPong(t, checkPongAfter, exchange(t, checkPongAfter, login("alpha")).SessionId)
}

func requireClosedAfterAuthTimeout(t *testing.T, c *websocket.Conn) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 7*time.Second)
	defer cancel()
	_, _, err := c.Read(ctx)
	if err == nil || ctx.Err() != nil {
		t.Fatalf("expected server authentication timeout: %v", err)
	}
}

func TestHotPendingAC02(t *testing.T) {
	_, url := serve(t)
	var pending []*websocket.Conn
	for range 8 {
		pending = append(pending, dial(t, url))
	}
	blocked := func() {
		t.Helper()
		c, r, err := websocket.Dial(t.Context(), url, nil)
		if err == nil {
			c.CloseNow()
			t.Fatal("ninth pending connection accepted")
		}
		if r == nil || r.StatusCode != 429 || r.Header.Get("Retry-After") != "1" {
			t.Fatalf("expected 429 with retry hint, got %v", err)
		}
	}
	blocked()
	id := exchange(t, pending[0], login("alpha")).SessionId
	newcomer := dial(t, url)
	blocked()
	reject(t, newcomer, login("alpha"), "SESSION_IN_USE")
	next := dial(t, url)
	reject(t, next, login("invalid"), "AUTH_FAILED")
	dial(t, url)
	blocked()
	checkPong(t, pending[0], id)
}

func TestConnectAC01(t *testing.T) {
	_, url := serve(t)
	c := dial(t, url)
	got := exchange(t, c, login("alpha"))
	if len(got.GetConnected().GetResumeCredential()) != 32 || got.GetConnected().GetHeartbeatIntervalMs() != 5000 || got.SessionId == "" {
		t.Fatal("session not registered")
	}
}

func TestNativeOnly(t *testing.T) {
	_, url := serve(t)
	c, res, err := websocket.Dial(t.Context(), url, &websocket.DialOptions{HTTPHeader: http.Header{"Origin": {"http://localhost"}}})
	if err == nil {
		c.CloseNow()
		t.Fatal("accepted browser")
	}
	if res == nil || res.StatusCode != 403 {
		t.Fatalf("expected forbidden: %v", err)
	}
}

func ping(id string) *pb.Envelope {
	return &pb.Envelope{Version: 1, RequestId: "ping1", SessionId: id, Payload: &pb.Envelope_Ping{Ping: &pb.Ping{}}}
}
func requireClosed(t *testing.T, c *websocket.Conn) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if _, _, err := c.Read(ctx); err == nil || ctx.Err() != nil {
		t.Fatal("expected connection to close")
	}
}
func reject(t *testing.T, c *websocket.Conn, req *pb.Envelope, code string) {
	t.Helper()
	got := exchange(t, c, req)
	if got.GetError().GetCode() != code || got.SessionId != "" {
		t.Fatalf("expected %s, got %v", code, got)
	}
	requireClosed(t, c)
}
func TestRejectedAC02AC03(t *testing.T) {
	_, url := serve(t)
	for _, key := range []string{"", "bogus"} {
		reject(t, dial(t, url), login(key), "AUTH_FAILED")
	}
	reject(t, dial(t, url), ping(""), "UNAUTHENTICATED")
	reject(t, dial(t, url), &pb.Envelope{Version: 1, RequestId: "join", RoomId: 1, Payload: &pb.Envelope_JoinRoom{JoinRoom: &pb.JoinRoom{Nickname: "alpha"}}}, "UNAUTHENTICATED")
	for _, keys := range [][2]string{{"a", ""}, {"", "b"}, {"a", "a"}} {
		if _, err := testGateway(keys[0], keys[1], slog.Default()); err == nil {
			t.Error("unsafe configuration")
		}
	}
}
func TestExclusiveAC05(t *testing.T) {
	s, url := serve(t)
	a, b := dial(t, url), dial(t, url)
	first := exchange(t, a, login("alpha")).SessionId
	second := exchange(t, b, login("bravo")).SessionId
	if first == "" || second == "" || first == second {
		t.Fatal("missing distinct sessions")
	}
	reject(t, dial(t, url), login("alpha"), "SESSION_IN_USE")
	checkPong(t, a, first)
	checkPong(t, b, second)
	checkActive(t, s, 2)
}
func TestRepeatedConnectAC07(t *testing.T) {
	_, url := serve(t)
	c := dial(t, url)
	sid := exchange(t, c, login("alpha")).SessionId
	for _, token := range []string{"alpha", "bravo"} {
		if got := exchange(t, c, login(token)); got.GetError().GetCode() != "ALREADY_CONNECTED" {
			t.Fatal(got)
		}
	}
	if got := exchange(t, dial(t, url), login("bravo")); got.SessionId == "" {
		t.Fatal("identity changed")
	}
	checkPong(t, c, sid)
}

func TestConcurrentLoginAC06(t *testing.T) {
	s, url := serve(t)
	a, b := dial(t, url), dial(t, url)
	ready := make(chan struct{})
	type result struct {
		c     *websocket.Conn
		reply *pb.Envelope
		err   error
	}
	results := make(chan result, 2)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	for _, c := range []*websocket.Conn{a, b} {
		go func() {
			<-ready
			data, err := proto.Marshal(login("alpha"))
			var env pb.Envelope
			if err == nil {
				err = c.Write(ctx, websocket.MessageBinary, data)
			}
			if err == nil {
				_, data, err = c.Read(ctx)
			}
			if err == nil {
				err = proto.Unmarshal(data, &env)
			}
			results <- result{c, &env, err}
		}()
	}
	close(ready)
	won, lost := 0, 0
	for range 2 {
		r := <-results
		if r.err != nil {
			t.Fatal(r.err)
		}
		if r.reply.GetConnected() != nil && r.reply.SessionId != "" {
			checkPong(t, r.c, r.reply.SessionId)
			won++
		} else if r.reply.GetError().GetCode() == "SESSION_IN_USE" {
			lost++
			requireClosed(t, r.c)
		}
	}
	if won != 1 || lost != 1 {
		t.Fatalf("success %d rejected %d", won, lost)
	}
	checkActive(t, s, 1)
}
func TestHeartbeatAC08AC09(t *testing.T) {
	_, url := serve(t)
	b := dial(t, url)
	sid := exchange(t, b, login("bravo")).SessionId
	for _, bad := range []string{"", sid} {
		a := dial(t, url)
		exchange(t, a, login("alpha"))
		reject(t, a, ping(bad), "INVALID_SESSION")
		pong := exchange(t, b, ping(sid))
		if pong.GetPong() == nil || pong.SessionId != sid {
			t.Fatal("heartbeat lost")
		}
	}
}
func TestReconnectAC12(t *testing.T) {
	for _, abrupt := range []bool{false, true} {
		s, url := serve(t)
		c := dial(t, url)
		id := exchange(t, c, login("alpha")).SessionId
		s.mu.Lock()
		old := s.active["A"]
		s.mu.Unlock()
		if abrupt {
			c.CloseNow()
		} else {
			c.Close(websocket.StatusNormalClosure, "")
		}
		deadline := time.Now().Add(2 * time.Second)
		for {
			if time.Now().After(deadline) {
				t.Fatal("session remained after close")
			}
			d := dial(t, url)
			rep := exchange(t, d, login("alpha"))
			if rep.GetError().GetCode() == "SESSION_IN_USE" {
				requireClosed(t, d)
				continue
			}
			if rep.SessionId == "" || rep.SessionId == id {
				t.Fatal("old session not replaced")
			}
			s.release(old, "CLOSED", time.Now())
			checkPong(t, d, rep.SessionId)
			checkActive(t, s, 1)
			break
		}
	}
}

func checkPong(t *testing.T, c *websocket.Conn, sid string) {
	t.Helper()
	reply := exchange(t, c, ping(sid))
	if sid == "" || reply.GetPong() == nil || reply.SessionId != sid {
		t.Fatal("lost existing session")
	}
}

func checkActive(t *testing.T, s *Server, want int) {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.active) != want {
		t.Errorf("got %d active sessions, want %d", len(s.active), want)
	}
}

func TestStopAC15(t *testing.T) {
	var log bytes.Buffer
	s, _ := testGateway("alpha", "bravo", slog.New(slog.NewTextHandler(&log, nil)))
	l, err := Listen("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	url := "ws://" + l.Addr().String() + "/ws"
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- s.Serve(ctx, l) }()
	a, b := dial(t, url), dial(t, url)
	sid := exchange(t, a, login("alpha")).SessionId
	checkPong(t, a, sid)
	roomRequest(t, a, join(sid, "host"))
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("shutdown timed out")
	}
	s.mu.Lock()
	stopped := s.stopping && s.connections == 0 && len(s.active) == 0
	s.mu.Unlock()
	if !stopped {
		t.Fatal("returned without draining connections")
	}
	requireClosed(t, a)
	requireClosed(t, b)
	if c, _, err := websocket.Dial(t.Context(), url, nil); err == nil {
		c.CloseNow()
		t.Fatal("accepted after shutdown")
	}
	for _, key := range []string{"queue=control", "peak_bytes=", "max_wait_ms=", "remaining=0", "queue=receipt", "queue=chat", "queue=like", "merged=0", "pending_auth=0"} {
		if !strings.Contains(log.String(), key) {
			t.Errorf("missing metrics %s", key)
		}
	}
	if !strings.Contains(log.String(), "result=STOPPED connections=0 sessions=0 members=0") {
		t.Fatal("missing final counters")
	}
}

func TestLimitsAC13AC14(t *testing.T) {
	for name, want := range map[string]string{
		"text": "UNSUPPORTED_DATA", "bad": "MALFORMED_MESSAGE", "large": "MESSAGE_TOO_LARGE", "limit": "CONNECTED",
		"version": "UNSUPPORTED_VERSION", "request": "INVALID_ENVELOPE", "room": "INVALID_ENVELOPE", "session": "INVALID_ENVELOPE",
		"direction": "UNEXPECTED_PAYLOAD", "missing": "UNEXPECTED_PAYLOAD",
	} {
		t.Run(name, func(t *testing.T) {
			var logs bytes.Buffer
			s, _ := testGateway("alpha", "bravo", slog.New(slog.NewTextHandler(&logs, nil)))
			ts := httptest.NewServer(s)
			defer s.lobby.Close()
			defer ts.Close()
			url := "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws"
			b := dial(t, url)
			sid := exchange(t, b, login("bravo")).SessionId
			a := dial(t, url)
			req := login("alpha")
			switch name {
			case "version":
				req.Version = 2
				req.RequestId = ""
			case "request":
				req.RequestId = ""
			case "room":
				req.RoomId = 7
			case "session":
				req.SessionId = "early"
			case "direction":
				req.Payload = &pb.Envelope_Pong{Pong: &pb.Pong{}}
			case "missing":
				req.Payload = nil
			}
			data, err := proto.Marshal(req)
			if err != nil {
				t.Fatal(err)
			}
			kind := websocket.MessageBinary
			switch name {
			case "text":
				kind = websocket.MessageText
				data = []byte("hi")
			case "bad":
				data = []byte{0xff}
			case "limit", "large":
				size := 65536
				if name == "large" {
					size++
				}
				data = protowire.AppendBytes(protowire.AppendTag(data, 100, protowire.BytesType), make([]byte, size-len(data)-5))
				if len(data) != size {
					t.Fatal("fixture size")
				}
			}
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			w, err := a.Writer(ctx, kind)
			if err != nil {
				t.Fatal(err)
			}
			for _, chunk := range [][]byte{data[:1], data[1:]} {
				if _, err := w.Write(chunk); err != nil {
					t.Fatal(err)
				}
			}
			if err := w.Close(); err != nil && name != "large" {
				t.Fatal(err)
			}
			if name == "limit" {
				var reply pb.Envelope
				_, data, err := a.Read(ctx)
				if err != nil || proto.Unmarshal(data, &reply) != nil || reply.GetConnected() == nil {
					t.Fatalf("limit not accepted: %v", err)
				}
				checkPong(t, a, reply.SessionId)
				a.CloseNow()
			} else {
				requireClosed(t, a)
			}
			checkPong(t, b, sid)
			b.CloseNow()
			s.workers.Wait()
			checkActive(t, s, 0)
			var hits, logins int
			for line := range strings.Lines(logs.String()) {
				if strings.Contains(line, "connection=2 ") && strings.Contains(line, "result="+want+" ") {
					hits++
				}
				if strings.Contains(line, "result=CONNECTED ") {
					logins++
				}
			}
			expectedLogins := 1
			if name == "limit" {
				expectedLogins++
			}
			if hits != 1 || logins != expectedLogins {
				t.Fatalf("want %s on second connection, got %s", want, logs.String())
			}
		})
	}
}

func TestMicIdentitiesAC25(t *testing.T) {
	_, old := serve(t)
	reject(t, dial(t, old), login("charlie"), "AUTH_FAILED")
	s, err := New(testProfile(), unexpectedQuery, Credentials{"A": "alpha", "B": "bravo", "C": "charlie"}, slog.New(slog.DiscardHandler), adapters.Mock{Mode: adapters.Normal, Address: "path"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(s)
	t.Cleanup(func() { ts.Close(); s.workers.Wait(); s.lobby.Close() })
	url := "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws"
	for i, token := range []string{"alpha", "bravo", "charlie"} {
		c := dial(t, url)
		id := exchange(t, c, login(token)).SessionId
		j := roomRequest(t, c, join(id, "主播")).GetJoined()
		if j.GetSelfUserId() != string(rune('A'+i)) || len(j.Roster.Members) != i+1 {
			t.Fatal("wrong roster")
		}
		for k, m := range j.Roster.Members {
			if (m.Role == pb.Role_HOST) != (k == 0) {
				t.Error("unexpected role")
			}
		}
		if i == 2 {
			reject(t, dial(t, url), login(token), "SESSION_IN_USE")
			checkPong(t, c, id)
		}
	}
}
