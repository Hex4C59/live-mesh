//go:build rtc_it

package media

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Hex4C59/live-mesh/server/internal/adapters"
	"github.com/Hex4C59/live-mesh/server/internal/room"
)

// Exercise the adapter against the real RTC control plane with one transient outage.
func TestStreamRelayRTCMicRevokeRetryJointAC141(t *testing.T) {
	relay := startRTCRelay(t)
	target, err := url.Parse(relay.control)
	if err != nil {
		t.Fatal(err)
	}
	proxy := httputil.NewSingleHostReverseProxy(target)
	var failRevokes atomic.Bool
	var attempts atomic.Int32
	ctrl := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/control/v1/grants/revoke" {
			attempts.Add(1)
			if failRevokes.Load() {
				http.Error(w, "injected", http.StatusBadGateway)
				return
			}
		}
		proxy.ServeHTTP(w, r)
	}))
	defer ctrl.Close()
	ad := adapters.StreamRelay{
		PublishBaseURL: relay.rtmp, PlayBaseURL: relay.http, RTCURL: relay.rtc,
		ControlURL: ctrl.URL, ControlToken: relay.token, RevokeRetryInterval: 200 * time.Millisecond,
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	jobs := make(chan room.MediaJob, 8)
	events := make(chan room.MediaEvent, 16)
	go ad.Run(ctx, jobs, events)
	exchange := func(action room.MediaAction, live, op, app string, want room.MediaResult) room.MediaEvent {
		t.Helper()
		job := room.MediaJob{Action: action, LiveID: live, OperationID: op, ApplicationID: app, Reference: "streamrelay:" + live}
		jobs <- job
		select {
		case ev := <-events:
			if ev.Job != job || ev.Result != want {
				t.Fatalf("unexpected result for %s: %v", op, ev.Result)
			}
			return ev
		case <-time.After(8 * time.Second):
			t.Fatalf("no adapter result for %s", op)
			return room.MediaEvent{}
		}
	}
	request := func(live, op, app string) rtcGrants {
		t.Helper()
		grant := exchange(room.RequestMic, live, op, app, room.Granted)
		return relay.grants(t, grant.Access, grant.SubscribeAccess)
	}
	first := request("L1", "M1", "A1")
	if relay.peer("send", first.publish, "--count", "1") != "SENT 1" {
		t.Fatal("publish ticket not accepted before revoke")
	}
	failRevokes.Store(true)
	exchange(room.RevokeMic, "L1", "RM1", "A1", room.RevokeDenied)
	if relay.peer("send", first.publish, "--count", "1") != "SENT 1" {
		t.Fatal("ticket should stay valid while revoke is unconfirmed")
	}
	second := request("L2", "M2", "A2")
	failRevokes.Store(false)
	deadline := time.Now().Add(6 * time.Second)
	for !strings.Contains(relay.peer("send", first.publish, "--count", "1"), "HELLO_DENIED") {
		if time.Now().After(deadline) {
			t.Fatal("old publishing ticket still valid after control recovery")
		}
		time.Sleep(150 * time.Millisecond)
	}
	relay.requireRevoked(t, first)
	if attempts.Load() < 4 {
		t.Fatal("expected both initial revoke attempts and both retries")
	}
	if relay.peer("send", second.publish, "--count", "1") != "SENT 1" ||
		relay.peer("recv", second.listen, "--count", "0") != "RECEIVED 0" {
		t.Fatal("old retries affected the new live's tickets")
	}
	exchange(room.RevokeMic, "L2", "RM2", "A2", room.Revoked)
	relay.requireRevoked(t, second)
	t.Log("RevokeDenied -> retried -> both old tickets HELLO_DENIED; new live grants unaffected")
}
