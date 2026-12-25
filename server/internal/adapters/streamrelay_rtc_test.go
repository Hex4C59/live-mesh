package adapters

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"github.com/Hex4C59/live-mesh/server/internal/room"
)

type rtcAccess struct {
	PublishURL string `json:"publish_url"`
	ListenURL  string `json:"listen_url"`
}

func parseRTCAccess(t *testing.T, access string) (rtcAccess, string, string) {
	t.Helper()
	var parsed rtcAccess
	if err := json.Unmarshal([]byte(access), &parsed); err != nil {
		t.Fatalf("invalid rtc access json %q: %v", access, err)
	}
	pub, err := url.Parse(parsed.PublishURL)
	if err != nil {
		t.Fatalf("invalid publish_url %q: %v", parsed.PublishURL, err)
	}
	lis, err := url.Parse(parsed.ListenURL)
	if err != nil {
		t.Fatalf("invalid listen_url %q: %v", parsed.ListenURL, err)
	}
	if pub.Scheme != "rtc" || lis.Scheme != "rtc" || pub.Host != lis.Host {
		t.Fatalf("unexpected rtc urls: %+v", parsed)
	}
	return parsed, pub.Query().Get("token"), lis.Query().Get("token")
}

func newRTCAdapter(srvURL, token string) StreamRelay {
	ad := newAuthorizedAdapter(srvURL, token)
	ad.RTCURL = "rtc://127.0.0.1:1990"
	return ad
}

func TestStreamRelayRTCSupportsFlagAC131(t *testing.T) {
	if (StreamRelay{}).SupportsRTC() {
		t.Fatal("empty adapter must not support RTC")
	}
	withoutControl := StreamRelay{RTCURL: "rtc://127.0.0.1:1990"}
	if withoutControl.SupportsRTC() {
		t.Fatal("RTC requires control credentials")
	}
	withoutRTC := newAuthorizedAdapter("http://127.0.0.1:1", "ctl-secret")
	if withoutRTC.SupportsRTC() {
		t.Fatal("adapter without RTCURL must keep RTC disabled")
	}
	invalid := newAuthorizedAdapter("http://127.0.0.1:1", "ctl-secret")
	invalid.RTCURL = "http://127.0.0.1:1990"
	if invalid.SupportsRTC() {
		t.Fatal("non-rtc scheme must not enable RTC")
	}
	if !newRTCAdapter("http://127.0.0.1:1", "ctl-secret").SupportsRTC() {
		t.Fatal("control credentials and rtc url should enable RTC")
	}
}

func TestStreamRelayRTCMicGrantAndRevokeAC132AC133(t *testing.T) {
	const token = "ctl-secret"
	stub := newControlStub(token)
	srv := stub.server(t)
	ad := newRTCAdapter(srv.URL, token)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	jobs := make(chan room.MediaJob, 8)
	events := make(chan room.MediaEvent, 16)
	go ad.Run(ctx, jobs, events)

	jobs <- room.MediaJob{Action: room.RequestMic, LiveID: "L1", OperationID: "M1",
		ApplicationID: "A1", Reference: "streamrelay:L1"}
	grant := <-events
	if grant.Result != room.Granted {
		t.Fatalf("expected RTC mic grant, got %+v", grant)
	}
	if grant.Job.OperationID != "M1" || grant.Reference != "streamrelay:L1" {
		t.Fatalf("grant must preserve operation and publish reference: %+v", grant)
	}
	parsed, pubToken, lisToken := parseRTCAccess(t, grant.Access)
	if pubToken == "" || lisToken == "" || pubToken == lisToken {
		t.Fatalf("expected distinct publish and listen tickets: %+v", parsed)
	}
	key := "__defaultVhost__/rtc/L1_A1"
	if !stub.hasGrant(pubToken, key, "rtc_publish") {
		t.Fatal("publish ticket was not registered with rtc_publish purpose")
	}
	if !stub.hasGrant(lisToken, key, "rtc_listen") {
		t.Fatal("listen ticket was not registered with rtc_listen purpose")
	}
	if !strings.HasPrefix(parsed.PublishURL, "rtc://127.0.0.1:1990/") ||
		!strings.HasPrefix(parsed.ListenURL, "rtc://127.0.0.1:1990/") {
		t.Fatalf("unexpected rtc url base: %+v", parsed)
	}
	if strings.Contains(grant.Reference, pubToken) || strings.Contains(grant.Reference, lisToken) {
		t.Fatal("reference must not contain tickets")
	}

	jobs <- room.MediaJob{Action: room.RevokeMic, LiveID: "L1", OperationID: "RM1",
		ApplicationID: "A1"}
	revoked := <-events
	if revoked.Result != room.Revoked || revoked.Job.OperationID != "RM1" {
		t.Fatalf("unexpected revoke mic result: %+v", revoked)
	}
	if !stub.revoked(pubToken) || !stub.revoked(lisToken) {
		t.Fatal("revoke mic did not revoke both RTC tickets")
	}

	// A second revoke is an idempotent success.
	jobs <- room.MediaJob{Action: room.RevokeMic, LiveID: "L1", OperationID: "RM1b",
		ApplicationID: "A1"}
	if ev := <-events; ev.Result != room.Revoked || ev.Job.OperationID != "RM1b" {
		t.Fatalf("repeat revoke mic should succeed: %+v", ev)
	}
}

func TestStreamRelayRTCLiveRevokeAC133(t *testing.T) {
	const token = "ctl-secret"
	stub := newControlStub(token)
	srv := stub.server(t)
	ad := newRTCAdapter(srv.URL, token)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	jobs := make(chan room.MediaJob, 8)
	events := make(chan room.MediaEvent, 16)
	go ad.Run(ctx, jobs, events)

	jobs <- room.MediaJob{Action: room.RequestMic, LiveID: "L1", OperationID: "M1",
		ApplicationID: "A1", Reference: "streamrelay:L1"}
	mic := <-events
	if mic.Result != room.Granted {
		t.Fatalf("expected mic grant: %+v", mic)
	}
	_, pubToken, lisToken := parseRTCAccess(t, mic.Access)

	jobs <- room.MediaJob{Action: room.RevokeLive, LiveID: "L1", OperationID: "S1", PublishID: "P1"}
	if ev := <-events; ev.Result != room.Revoked || ev.Job.OperationID != "S1" {
		t.Fatalf("unexpected revoke live result: %+v", ev)
	}
	if !stub.revoked(pubToken) || !stub.revoked(lisToken) {
		t.Fatal("revoke live did not revoke active RTC tickets")
	}
}

func TestStreamRelayRTCRegistrationFailureAC134(t *testing.T) {
	const token = "ctl-secret"
	stub := newControlStub(token)
	stub.grantFails["rtc_listen"] = true
	srv := stub.server(t)
	ad := newRTCAdapter(srv.URL, token)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	jobs := make(chan room.MediaJob, 4)
	events := make(chan room.MediaEvent, 8)
	go ad.Run(ctx, jobs, events)

	jobs <- room.MediaJob{Action: room.RequestMic, LiveID: "L1", OperationID: "M1",
		ApplicationID: "A1", Reference: "streamrelay:L1"}
	if ev := <-events; ev.Result != room.MicDenied || ev.Reference != "streamrelay:L1" {
		t.Fatalf("expected MicDenied when listen ticket registration fails: %+v", ev)
	}
	stub.mu.Lock()
	defer stub.mu.Unlock()
	for tok, g := range stub.grants {
		if g.purpose == "rtc_publish" && !g.revoked {
			t.Fatalf("orphan publish ticket %q was not cleaned up", tok)
		}
	}
}

func TestStreamRelayRTCMicRevokeFailureAC133(t *testing.T) {
	const token = "ctl-secret"
	stub := newControlStub(token)
	srv := stub.server(t)
	ad := newRTCAdapter(srv.URL, token)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	jobs := make(chan room.MediaJob, 4)
	events := make(chan room.MediaEvent, 8)
	go ad.Run(ctx, jobs, events)

	jobs <- room.MediaJob{Action: room.RequestMic, LiveID: "L1", OperationID: "M1",
		ApplicationID: "A1", Reference: "streamrelay:L1"}
	mic := <-events
	if mic.Result != room.Granted {
		t.Fatalf("expected mic grant: %+v", mic)
	}
	_, pubToken, lisToken := parseRTCAccess(t, mic.Access)
	stub.mu.Lock()
	stub.revokeFails[lisToken] = true
	stub.mu.Unlock()

	jobs <- room.MediaJob{Action: room.RevokeMic, LiveID: "L1", OperationID: "RM1",
		ApplicationID: "A1"}
	if ev := <-events; ev.Result != room.RevokeDenied {
		t.Fatalf("expected RevokeDenied on upstream failure: %+v", ev)
	}
	if !stub.revoked(pubToken) {
		t.Fatal("publish ticket should be revoked even when listen revoke fails")
	}
}

func TestStreamRelayRTCDisabledKeepsMicDenied(t *testing.T) {
	const token = "ctl-secret"
	stub := newControlStub(token)
	srv := stub.server(t)
	ad := newAuthorizedAdapter(srv.URL, token)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	jobs := make(chan room.MediaJob, 4)
	events := make(chan room.MediaEvent, 8)
	go ad.Run(ctx, jobs, events)

	jobs <- room.MediaJob{Action: room.RequestMic, LiveID: "L1", OperationID: "M1",
		ApplicationID: "A1", Reference: "streamrelay:L1"}
	if ev := <-events; ev.Result != room.MicDenied {
		t.Fatalf("expected MicDenied without RTCURL: %+v", ev)
	}
}
