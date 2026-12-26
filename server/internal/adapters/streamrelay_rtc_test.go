package adapters

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"github.com/Hex4C59/live-mesh/server/internal/room"
)

func parseRTCAccess(t *testing.T, grant room.MediaEvent) (string, string) {
	t.Helper()
	parse := func(raw, field string) *url.URL {
		t.Helper()
		var obj map[string]string
		if json.Unmarshal([]byte(raw), &obj) != nil || len(obj) != 1 || obj[field] == "" {
			t.Fatalf("expected only %s in private RTC grant", field)
		}
		u, err := url.Parse(obj[field])
		if err != nil || u.Scheme != "rtc" || u.Host != "127.0.0.1:1990" || u.Path == "" || u.Query().Get("token") == "" {
			t.Fatalf("invalid RTC %s", field)
		}
		return u
	}
	pub := parse(grant.Access, "publish_url")
	lis := parse(grant.SubscribeAccess, "listen_url")
	pubToken, lisToken := pub.Query().Get("token"), lis.Query().Get("token")
	if pub.Path != lis.Path || pubToken == lisToken || strings.Contains(grant.Access, lisToken) || strings.Contains(grant.SubscribeAccess, pubToken) {
		t.Fatal("expected separate tickets for the same RTC stream")
	}
	return pubToken, lisToken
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
		t.Fatalf("expected RTC mic grant, got result=%v", grant.Result)
	}
	if grant.Job.OperationID != "M1" || grant.Reference != "streamrelay:L1" {
		t.Fatalf("grant must preserve operation and publish reference: result=%v", grant.Result)
	}
	pubToken, lisToken := parseRTCAccess(t, grant)
	key := "__defaultVhost__/rtc/L1_A1"
	if !stub.hasGrant(pubToken, key, "rtc_publish") {
		t.Fatal("publish ticket was not registered with rtc_publish purpose")
	}
	if !stub.hasGrant(lisToken, key, "rtc_listen") {
		t.Fatal("listen ticket was not registered with rtc_listen purpose")
	}
	if strings.Contains(grant.Reference, pubToken) || strings.Contains(grant.Reference, lisToken) {
		t.Fatal("reference must not contain tickets")
	}

	jobs <- room.MediaJob{Action: room.RevokeMic, LiveID: "L1", OperationID: "RM1",
		ApplicationID: "A1"}
	revoked := <-events
	if revoked.Result != room.Revoked || revoked.Job.OperationID != "RM1" {
		t.Fatalf("unexpected revoke mic result: result=%v", revoked.Result)
	}
	if !stub.revoked(pubToken) || !stub.revoked(lisToken) {
		t.Fatal("revoke mic did not revoke both RTC tickets")
	}

	// A second revoke is an idempotent success.
	jobs <- room.MediaJob{Action: room.RevokeMic, LiveID: "L1", OperationID: "RM1b",
		ApplicationID: "A1"}
	if ev := <-events; ev.Result != room.Revoked || ev.Job.OperationID != "RM1b" {
		t.Fatalf("repeat revoke mic should succeed: result=%v", ev.Result)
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
		t.Fatalf("expected mic grant: result=%v", mic.Result)
	}
	pubToken, lisToken := parseRTCAccess(t, mic)

	jobs <- room.MediaJob{Action: room.RevokeLive, LiveID: "L1", OperationID: "S1", PublishID: "P1"}
	if ev := <-events; ev.Result != room.Revoked || ev.Job.OperationID != "S1" {
		t.Fatalf("unexpected revoke live result: result=%v", ev.Result)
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
	if ev := <-events; ev.Result != room.MicDenied || ev.Reference != "streamrelay:L1" || ev.Access != "" || ev.SubscribeAccess != "" {
		t.Fatalf("expected MicDenied when listen ticket registration fails: result=%v", ev.Result)
	}
	stub.mu.Lock()
	defer stub.mu.Unlock()
	for _, g := range stub.grants {
		if g.purpose == "rtc_publish" && !g.revoked {
			t.Fatal("orphan publish ticket was not cleaned up")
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
		t.Fatalf("expected mic grant: result=%v", mic.Result)
	}
	pubToken, lisToken := parseRTCAccess(t, mic)
	stub.mu.Lock()
	stub.revokeFails[lisToken] = true
	stub.mu.Unlock()

	jobs <- room.MediaJob{Action: room.RevokeMic, LiveID: "L1", OperationID: "RM1",
		ApplicationID: "A1"}
	if ev := <-events; ev.Result != room.RevokeDenied {
		t.Fatalf("expected RevokeDenied on upstream failure: result=%v", ev.Result)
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
		t.Fatalf("expected MicDenied without RTCURL: result=%v", ev.Result)
	}
}
