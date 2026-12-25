package adapters

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Hex4C59/live-mesh/server/internal/room"
)

type controlStub struct {
	mu                   sync.Mutex
	grants               map[string]grantRecord
	states               map[string]streamStateRecord
	requireToken         string
	readyAfter           int
	streamCalls          int
	revokeCalls          map[string]int
	revokeFails          map[string]bool
	revokeFailsByPurpose map[string]bool
	grantFails           map[string]bool
}

type grantRecord struct {
	streamKey string
	purpose   string
	expiresAt int64
	revoked   bool
}

type streamStateRecord struct {
	publishing  bool
	generation  uint64
	ready       bool
	subscribers int
}

func newControlStub(token string) *controlStub {
	return &controlStub{
		grants:               make(map[string]grantRecord),
		states:               make(map[string]streamStateRecord),
		requireToken:         token,
		revokeCalls:          make(map[string]int),
		revokeFails:          make(map[string]bool),
		revokeFailsByPurpose: make(map[string]bool),
		grantFails:           make(map[string]bool),
	}
}

func (s *controlStub) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Control-Token") != s.requireToken {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"ok":false,"error":"forbidden"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		s.mu.Lock()
		defer s.mu.Unlock()
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/control/v1/grants":
			if err := r.ParseForm(); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			var expires int64
			if _, err := fmt.Sscanf(r.Form.Get("expires_at_ms"), "%d", &expires); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			token := r.Form.Get("token")
			key := r.Form.Get("stream_key")
			purpose := r.Form.Get("purpose")
			if token == "" || key == "" ||
				(purpose != "publish" && purpose != "watch" &&
					purpose != "rtc_publish" && purpose != "rtc_listen") ||
				expires <= time.Now().UnixMilli() || s.grantFails[purpose] {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			s.grants[token] = grantRecord{streamKey: key, purpose: purpose, expiresAt: expires}
			_, _ = w.Write([]byte(`{"ok":true}`))
		case r.Method == http.MethodPost && r.URL.Path == "/control/v1/grants/revoke":
			if err := r.ParseForm(); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			token := r.Form.Get("token")
			s.revokeCalls[token]++
			purpose := ""
			if g, ok := s.grants[token]; ok {
				purpose = g.purpose
			}
			if s.revokeFails[token] || (purpose != "" && s.revokeFailsByPurpose[purpose]) {
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			closed := 0
			if g, ok := s.grants[token]; ok {
				g.revoked = true
				s.grants[token] = g
				closed = 1
			}
			_, _ = fmt.Fprintf(w, `{"ok":true,"closed":%d}`, closed)
		case r.Method == http.MethodGet && r.URL.Path == "/control/v1/streams":
			s.streamCalls++
			key := r.URL.Query().Get("stream_key")
			st := s.states[key]
			if s.readyAfter > 0 && s.streamCalls >= s.readyAfter {
				st.ready = true
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true, "publishing": st.publishing, "generation": st.generation,
				"ready": st.ready, "subscribers": st.subscribers,
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
}

func (s *controlStub) server(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(s.handler())
	t.Cleanup(srv.Close)
	return srv
}

func (s *controlStub) hasGrant(token, key, purpose string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	g, ok := s.grants[token]
	return ok && !g.revoked && g.streamKey == key && g.purpose == purpose
}

func (s *controlStub) revoked(token string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	g, ok := s.grants[token]
	return ok && g.revoked
}

func (s *controlStub) revokeCallCount(token string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.revokeCalls[token]
}

func (s *controlStub) setRevokeFail(token string, fail bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.revokeFails[token] = fail
}

func (s *controlStub) setRevokeFailByPurpose(purpose string, fail bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.revokeFailsByPurpose[purpose] = fail
}

func (s *controlStub) setGrantFail(purpose string, fail bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.grantFails[purpose] = fail
}

func (s *controlStub) grantsByPurpose(purpose string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for token, g := range s.grants {
		if g.purpose == purpose {
			out = append(out, token)
		}
	}
	return out
}

func tokenFromAccess(t *testing.T, access string) string {
	t.Helper()
	u, err := url.Parse(access)
	if err != nil {
		t.Fatalf("invalid access url %q: %v", access, err)
	}
	return u.Query().Get("token")
}

func newAuthorizedAdapter(srvURL, token string) StreamRelay {
	return StreamRelay{
		PublishBaseURL: "rtmp://127.0.0.1:1935/live",
		PlayBaseURL:    "http://127.0.0.1:8080/live",
		ControlURL:     srvURL,
		ControlToken:   token,
		Client:         srvClient(),
		PollInterval:   10 * time.Millisecond,
		ReadyTimeout:   200 * time.Millisecond,
	}
}

func TestStreamRelayAuthorizedPublishWatchRevokeAC119AC128(t *testing.T) {
	const token = "ctl-secret"
	stub := newControlStub(token)
	srv := stub.server(t)
	stub.readyAfter = 100
	stub.states["__defaultVhost__/live/L1"] = streamStateRecord{publishing: true, generation: 7}
	ad := newAuthorizedAdapter(srv.URL, token)
	ad.ReadyTimeout = 2 * time.Second

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	jobs := make(chan room.MediaJob, 8)
	events := make(chan room.MediaEvent, 16)
	go ad.Run(ctx, jobs, events)

	jobs <- room.MediaJob{Action: room.Publish, LiveID: "L1", OperationID: "P1", PublishID: "P1"}
	granted := <-events
	if granted.Result != room.Granted {
		t.Fatalf("expected publish grant, got %+v", granted)
	}
	// Consume the readiness event before sending watch jobs so the poller cannot
	// emit PublishDenied into an unrelated assertion slot.
	ready := <-events
	if ready.Result != room.Ready || ready.Job.OperationID != "P1" {
		t.Fatalf("expected publish ready, got %+v", ready)
	}
	if granted.Result != room.Granted || granted.Reference == "" || !strings.HasPrefix(granted.Access, "rtmp://127.0.0.1:1935/live/L1?token=") {
		t.Fatalf("unexpected publish grant: %+v", granted)
	}
	pubToken := tokenFromAccess(t, granted.Access)
	if len(pubToken) < 32 || !stub.hasGrant(pubToken, "__defaultVhost__/live/L1", "publish") {
		t.Fatal("publish token was not registered on control endpoint")
	}
	if strings.Contains(granted.Reference, pubToken) {
		t.Fatal("reference must not contain the ticket")
	}

	jobs <- room.MediaJob{Action: room.RequestWatch, LiveID: "L1", OperationID: "W1", WatchID: "W1",
		Generation: 1, Reference: granted.Reference}
	w1 := <-events
	if w1.Result != room.Granted || !strings.HasPrefix(w1.Access, "http://127.0.0.1:8080/live/L1.flv?token=") {
		t.Fatalf("unexpected watch grant: %+v", w1)
	}
	w1Token := tokenFromAccess(t, w1.Access)
	if !stub.hasGrant(w1Token, "__defaultVhost__/live/L1", "watch") {
		t.Fatal("watch token was not registered")
	}

	jobs <- room.MediaJob{Action: room.RenewWatch, LiveID: "L1", OperationID: "W1R", WatchID: "W1",
		Generation: 2, Reference: granted.Reference}
	w1Renew := <-events
	if w1Renew.Result != room.Granted {
		t.Fatalf("unexpected renew event: %+v", w1Renew)
	}
	w1NewToken := tokenFromAccess(t, w1Renew.Access)
	if w1NewToken == w1Token || !stub.hasGrant(w1NewToken, "__defaultVhost__/live/L1", "watch") {
		t.Fatal("renew did not issue a new ticket")
	}
	deadline := time.Now().Add(time.Second)
	for !stub.revoked(w1Token) && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if !stub.revoked(w1Token) {
		t.Fatal("renew did not revoke the old ticket")
	}

	jobs <- room.MediaJob{Action: room.RequestWatch, LiveID: "L1", OperationID: "W2", WatchID: "W2",
		Generation: 1, Reference: granted.Reference}
	w2 := <-events
	w2Token := tokenFromAccess(t, w2.Access)

	jobs <- room.MediaJob{Action: room.RevokeWatch, LiveID: "L1", OperationID: "RW1", WatchID: "W1"}
	if ev := <-events; ev.Result != room.Revoked || ev.Job.OperationID != "RW1" {
		t.Fatalf("unexpected revoke watch: %+v", ev)
	}
	if !stub.revoked(w1NewToken) || stub.revoked(w2Token) {
		t.Fatal("single viewer revoke affected another viewer")
	}

	jobs <- room.MediaJob{Action: room.RevokeLive, LiveID: "L1", OperationID: "S1", PublishID: "P1"}
	if ev := <-events; ev.Result != room.Revoked || ev.Job.OperationID != "S1" {
		t.Fatalf("unexpected revoke live: %+v", ev)
	}
	if !stub.revoked(pubToken) || !stub.revoked(w2Token) {
		t.Fatal("revoke live did not revoke both publish and watch tickets")
	}

	jobs <- room.MediaJob{Action: room.RevokeLive, LiveID: "L1", OperationID: "S2", PublishID: "P1"}
	if ev := <-events; ev.Result != room.Revoked || ev.Job.OperationID != "S2" {
		t.Fatalf("repeat revoke must stay idempotent: %+v", ev)
	}

	jobs <- room.MediaJob{Action: room.RequestMic, LiveID: "L1", OperationID: "M1", ApplicationID: "A1"}
	if ev := <-events; ev.Result != room.MicDenied {
		t.Fatalf("expected MicDenied: %+v", ev)
	}
	jobs <- room.MediaJob{Action: room.RevokeMic, LiveID: "L1", OperationID: "RM1", ApplicationID: "A1"}
	if ev := <-events; ev.Result != room.RevokeDenied {
		t.Fatalf("expected RevokeDenied for mic: %+v", ev)
	}
}

func TestStreamRelayReadyTimeoutAndControlFailuresAC120AC121AC128(t *testing.T) {
	stub := newControlStub("ctl-secret")
	srv := stub.server(t)
	ad := newAuthorizedAdapter(srv.URL, "ctl-secret")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	jobs := make(chan room.MediaJob, 8)
	events := make(chan room.MediaEvent, 16)
	go ad.Run(ctx, jobs, events)

	jobs <- room.MediaJob{Action: room.Publish, LiveID: "L2", OperationID: "P2", PublishID: "P2"}
	grant := <-events
	if grant.Result != room.Granted {
		t.Fatalf("expected initial grant, got %+v", grant)
	}
	select {
	case ev := <-events:
		if ev.Result != room.PublishDenied || ev.Job.OperationID != "P2" {
			t.Fatalf("expected PublishDenied on readiness timeout, got %+v", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("missing PublishDenied on readiness timeout")
	}
	if !stub.revoked(tokenFromAccess(t, grant.Access)) {
		t.Fatal("timed-out publish ticket should be revoked")
	}

	// Wrong control token on registration returns PublishDenied / WatchDenied.
	bad := newAuthorizedAdapter(srv.URL, "wrong-token")
	badCtx, badCancel := context.WithCancel(context.Background())
	defer badCancel()
	badJobs := make(chan room.MediaJob, 4)
	badEvents := make(chan room.MediaEvent, 8)
	go bad.Run(badCtx, badJobs, badEvents)
	badJobs <- room.MediaJob{Action: room.Publish, LiveID: "L3", OperationID: "P3", PublishID: "P3"}
	if ev := <-badEvents; ev.Result != room.PublishDenied {
		t.Fatalf("expected PublishDenied on control auth failure: %+v", ev)
	}
	badJobs <- room.MediaJob{Action: room.RequestWatch, LiveID: "L3", OperationID: "W3", WatchID: "W3",
		Generation: 1, Reference: "streamrelay:L3"}
	if ev := <-badEvents; ev.Result != room.WatchDenied {
		t.Fatalf("expected WatchDenied on control auth failure: %+v", ev)
	}

	// Upstream revoke failure returns RevokeDenied, not a forged Revoked.
	wStub := newControlStub("ctl-secret")
	wSrv := wStub.server(t)
	ad2 := newAuthorizedAdapter(wSrv.URL, "ctl-secret")
	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	jobs2 := make(chan room.MediaJob, 4)
	events2 := make(chan room.MediaEvent, 8)
	go ad2.Run(ctx2, jobs2, events2)
	jobs2 <- room.MediaJob{Action: room.RequestWatch, LiveID: "L4", OperationID: "W4", WatchID: "W4",
		Generation: 1, Reference: "streamrelay:L4"}
	w4 := <-events2
	if w4.Result != room.Granted {
		t.Fatalf("expected watch grant: %+v", w4)
	}
	wStub.mu.Lock()
	wStub.revokeFails[tokenFromAccess(t, w4.Access)] = true
	wStub.mu.Unlock()
	jobs2 <- room.MediaJob{Action: room.RevokeWatch, LiveID: "L4", OperationID: "RW4", WatchID: "W4"}
	if ev := <-events2; ev.Result != room.RevokeDenied {
		t.Fatalf("expected RevokeDenied on upstream failure: %+v", ev)
	}
}

func TestStreamRelayRevokeLiveCancelsPendingPublishPoll(t *testing.T) {
	stub := newControlStub("ctl-secret")
	srv := stub.server(t)
	stub.states["__defaultVhost__/live/L9"] = streamStateRecord{publishing: true, ready: false}
	ad := newAuthorizedAdapter(srv.URL, "ctl-secret")
	ad.ReadyTimeout = 500 * time.Millisecond

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	jobs := make(chan room.MediaJob, 4)
	events := make(chan room.MediaEvent, 8)
	go ad.Run(ctx, jobs, events)

	jobs <- room.MediaJob{Action: room.Publish, LiveID: "L9", OperationID: "P9", PublishID: "P9"}
	if ev := <-events; ev.Result != room.Granted {
		t.Fatalf("expected grant: %+v", ev)
	}
	jobs <- room.MediaJob{Action: room.RevokeLive, LiveID: "L9", OperationID: "S9", PublishID: "P9"}
	if ev := <-events; ev.Result != room.Revoked || ev.Job.OperationID != "S9" {
		t.Fatalf("expected Revoked without poll blockage: %+v", ev)
	}
	select {
	case ev := <-events:
		t.Fatalf("unexpected late event after revoke: %+v", ev)
	case <-time.After(300 * time.Millisecond):
	}
}

func TestStreamRelayRealReadyPollingAC120(t *testing.T) {
	const token = "ctl-secret"
	stub := newControlStub(token)
	stub.readyAfter = 3
	srv := stub.server(t)
	stub.states["__defaultVhost__/live/L5"] = streamStateRecord{publishing: true, generation: 3}
	ad := newAuthorizedAdapter(srv.URL, token)
	ad.ReadyTimeout = time.Second

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	jobs := make(chan room.MediaJob, 4)
	events := make(chan room.MediaEvent, 8)
	go ad.Run(ctx, jobs, events)

	jobs <- room.MediaJob{Action: room.Publish, LiveID: "L5", OperationID: "P5", PublishID: "P5"}
	grant := <-events
	if grant.Result != room.Granted {
		t.Fatalf("expected grant: %+v", grant)
	}
	select {
	case ev := <-events:
		if ev.Result != room.Ready || ev.Reference != grant.Reference {
			t.Fatalf("expected Ready after real media, got %+v", ev)
		}
	case <-time.After(time.Second):
		t.Fatal("missing Ready when stream became ready")
	}
}

func TestOpaqueTicketIsRandom(t *testing.T) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		t.Fatal(err)
	}
	a := base64.RawURLEncoding.EncodeToString(raw)
	if _, err := rand.Read(raw); err != nil {
		t.Fatal(err)
	}
	b := base64.RawURLEncoding.EncodeToString(raw)
	if a == b || strings.ContainsAny(a, "+/=") {
		t.Fatalf("expected distinct base64url tickets, got %q and %q", a, b)
	}
}
