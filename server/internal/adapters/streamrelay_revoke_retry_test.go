package adapters

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Hex4C59/live-mesh/server/internal/room"
)

func newRetryAdapter(srvURL, token string) StreamRelay {
	ad := newRTCAdapter(srvURL, token)
	ad.RevokeRetryInterval = 10 * time.Millisecond
	return ad
}

func waitFor(t *testing.T, timeout time.Duration, cond func() bool) bool {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return true
		}
		time.Sleep(5 * time.Millisecond)
	}
	return cond()
}

func expectNoEvent(t *testing.T, events <-chan room.MediaEvent, wait time.Duration) {
	t.Helper()
	select {
	case ev := <-events:
		t.Fatalf("unexpected media event: result=%v", ev.Result)
	case <-time.After(wait):
	}
}

func TestStreamRelayRevokeMicTriesBothTicketsAndRetriesAC133AC136AC137(t *testing.T) {
	const token = "ctl-secret"
	stub := newControlStub(token)
	srv := stub.server(t)
	ad := newRetryAdapter(srv.URL, token)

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

	// Fail the first ticket: the listen ticket must still be attempted and revoked.
	stub.setRevokeFail(pubToken, true)
	jobs <- room.MediaJob{Action: room.RevokeMic, LiveID: "L1", OperationID: "RM1", ApplicationID: "A1"}
	ev := <-events
	if ev.Result != room.RevokeDenied || ev.Job.OperationID != "RM1" {
		t.Fatalf("expected RevokeDenied while publish ticket fails: result=%v", ev.Result)
	}
	if stub.revokeCallCount(lisToken) == 0 || !stub.revoked(lisToken) {
		t.Fatal("listen ticket must be attempted and revoked even when publish revoke fails")
	}
	if stub.revokeCallCount(pubToken) == 0 || stub.revoked(pubToken) {
		t.Fatal("failed publish ticket must be pending, not revoked")
	}
	stub.setRevokeFail(pubToken, false)
	if !waitFor(t, time.Second, func() bool { return stub.revoked(pubToken) }) {
		t.Fatal("failed publish ticket was not retried to success")
	}
	expectNoEvent(t, events, 60*time.Millisecond)

	// Fail the second ticket: the publish ticket must still be attempted and revoked.
	jobs <- room.MediaJob{Action: room.RequestMic, LiveID: "L1", OperationID: "M2",
		ApplicationID: "A2", Reference: "streamrelay:L1"}
	mic2 := <-events
	if mic2.Result != room.Granted {
		t.Fatalf("expected second mic grant: result=%v", mic2.Result)
	}
	pub2, lis2 := parseRTCAccess(t, mic2)
	stub.setRevokeFail(lis2, true)
	jobs <- room.MediaJob{Action: room.RevokeMic, LiveID: "L1", OperationID: "RM2", ApplicationID: "A2"}
	if ev := <-events; ev.Result != room.RevokeDenied || ev.Job.OperationID != "RM2" {
		t.Fatalf("expected RevokeDenied while listen ticket fails: result=%v", ev.Result)
	}
	if !stub.revoked(pub2) {
		t.Fatal("publish ticket must be revoked even when listen revoke fails")
	}
	if stub.revoked(lis2) {
		t.Fatal("failing listen ticket must not be reported revoked")
	}
	stub.setRevokeFail(lis2, false)
	if !waitFor(t, time.Second, func() bool { return stub.revoked(lis2) }) {
		t.Fatal("failed listen ticket was not retried to success")
	}
	expectNoEvent(t, events, 60*time.Millisecond)
}

func TestStreamRelayRevokeLiveTriesAllTicketsAndRetriesAC136AC137(t *testing.T) {
	const token = "ctl-secret"
	stub := newControlStub(token)
	srv := stub.server(t)
	stub.states["__defaultVhost__/live/L1"] = streamStateRecord{publishing: true, ready: true}
	stub.states["__defaultVhost__/live/L2"] = streamStateRecord{publishing: true, ready: true}
	ad := newRetryAdapter(srv.URL, token)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	jobs := make(chan room.MediaJob, 16)
	events := make(chan room.MediaEvent, 32)
	go ad.Run(ctx, jobs, events)

	jobs <- room.MediaJob{Action: room.Publish, LiveID: "L1", OperationID: "P1", PublishID: "P1"}
	grant := <-events
	if grant.Result != room.Granted {
		t.Fatalf("expected publish grant: result=%v", grant.Result)
	}
	pubToken := tokenFromAccess(t, grant.Access)
	if ev := <-events; ev.Result != room.Ready {
		t.Fatalf("expected publish ready: result=%v", ev.Result)
	}
	jobs <- room.MediaJob{Action: room.RequestWatch, LiveID: "L1", OperationID: "W1", WatchID: "W1",
		Generation: 1, Reference: grant.Reference}
	w1Token := tokenFromAccess(t, (<-events).Access)
	jobs <- room.MediaJob{Action: room.RequestWatch, LiveID: "L1", OperationID: "W2", WatchID: "W2",
		Generation: 1, Reference: grant.Reference}
	w2Token := tokenFromAccess(t, (<-events).Access)
	jobs <- room.MediaJob{Action: room.RequestMic, LiveID: "L1", OperationID: "M1",
		ApplicationID: "A1", Reference: grant.Reference}
	mic := <-events
	if mic.Result != room.Granted {
		t.Fatalf("expected mic grant: result=%v", mic.Result)
	}
	rtcPub, rtcLis := parseRTCAccess(t, mic)

	// Fail a watch ticket in the middle of the batch: everything else must still be revoked.
	stub.setRevokeFail(w1Token, true)
	jobs <- room.MediaJob{Action: room.RevokeLive, LiveID: "L1", OperationID: "S1", PublishID: "P1"}
	if ev := <-events; ev.Result != room.RevokeDenied || ev.Job.OperationID != "S1" {
		t.Fatalf("expected RevokeDenied when a watch ticket fails: result=%v", ev.Result)
	}
	for _, tok := range []string{pubToken, w2Token, rtcPub, rtcLis} {
		if !stub.revoked(tok) {
			t.Fatal("ticket must be revoked even when another revoke fails")
		}
	}
	if stub.revoked(w1Token) {
		t.Fatal("failing watch ticket must not be reported revoked")
	}
	stub.setRevokeFail(w1Token, false)
	if !waitFor(t, time.Second, func() bool { return stub.revoked(w1Token) }) {
		t.Fatal("failed watch ticket was not retried to success")
	}
	expectNoEvent(t, events, 60*time.Millisecond)

	// Fail the last RTC ticket of another live: all other tickets are still attempted.
	jobs <- room.MediaJob{Action: room.Publish, LiveID: "L2", OperationID: "P2", PublishID: "P2"}
	grant2 := <-events
	if grant2.Result != room.Granted {
		t.Fatalf("expected second publish grant: result=%v", grant2.Result)
	}
	pub2 := tokenFromAccess(t, grant2.Access)
	if ev := <-events; ev.Result != room.Ready {
		t.Fatalf("expected second publish ready: result=%v", ev.Result)
	}
	jobs <- room.MediaJob{Action: room.RequestMic, LiveID: "L2", OperationID: "M2",
		ApplicationID: "A2", Reference: grant2.Reference}
	mic2 := <-events
	if mic2.Result != room.Granted {
		t.Fatalf("expected second mic grant: result=%v", mic2.Result)
	}
	rtcPub2, rtcLis2 := parseRTCAccess(t, mic2)
	stub.setRevokeFail(rtcLis2, true)
	jobs <- room.MediaJob{Action: room.RevokeLive, LiveID: "L2", OperationID: "S2", PublishID: "P2"}
	if ev := <-events; ev.Result != room.RevokeDenied || ev.Job.OperationID != "S2" {
		t.Fatalf("expected RevokeDenied when an RTC ticket fails: result=%v", ev.Result)
	}
	for _, tok := range []string{pub2, rtcPub2} {
		if !stub.revoked(tok) {
			t.Fatal("ticket must be revoked even when the RTC listen ticket fails")
		}
	}
	stub.setRevokeFail(rtcLis2, false)
	if !waitFor(t, time.Second, func() bool { return stub.revoked(rtcLis2) }) {
		t.Fatal("failed RTC listen ticket was not retried to success")
	}
	expectNoEvent(t, events, 60*time.Millisecond)
}

func TestStreamRelayRevokeRetryDoesNotAffectNewLiveAC138(t *testing.T) {
	const token = "ctl-secret"
	stub := newControlStub(token)
	srv := stub.server(t)
	ad := newRetryAdapter(srv.URL, token)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	jobs := make(chan room.MediaJob, 16)
	events := make(chan room.MediaEvent, 32)
	go ad.Run(ctx, jobs, events)

	jobs <- room.MediaJob{Action: room.RequestMic, LiveID: "L1", OperationID: "M1",
		ApplicationID: "A1", Reference: "streamrelay:L1"}
	mic1 := <-events
	if mic1.Result != room.Granted {
		t.Fatalf("expected L1 mic grant: result=%v", mic1.Result)
	}
	_, lis1 := parseRTCAccess(t, mic1)
	stub.setRevokeFail(lis1, true)
	jobs <- room.MediaJob{Action: room.RevokeMic, LiveID: "L1", OperationID: "RM1", ApplicationID: "A1"}
	if ev := <-events; ev.Result != room.RevokeDenied {
		t.Fatalf("expected L1 RevokeDenied: result=%v", ev.Result)
	}

	// L2 is granted and revoked normally while L1 still has a failing pending ticket.
	jobs <- room.MediaJob{Action: room.RequestMic, LiveID: "L2", OperationID: "M2",
		ApplicationID: "A2", Reference: "streamrelay:L2"}
	mic2 := <-events
	if mic2.Result != room.Granted {
		t.Fatalf("expected L2 mic grant: result=%v", mic2.Result)
	}
	pub2, lis2 := parseRTCAccess(t, mic2)
	jobs <- room.MediaJob{Action: room.RevokeMic, LiveID: "L2", OperationID: "RM2", ApplicationID: "A2"}
	if ev := <-events; ev.Result != room.Revoked {
		t.Fatalf("expected L2 RevokeMic to succeed: result=%v", ev.Result)
	}
	if !stub.revoked(pub2) || !stub.revoked(lis2) {
		t.Fatal("L2 tickets must be revoked")
	}
	if stub.revoked(lis1) {
		t.Fatal("L2 revoke must not touch the failing L1 ticket")
	}

	// A new L2 grant stays active while the old L1 ticket is retried to success.
	jobs <- room.MediaJob{Action: room.RequestMic, LiveID: "L2", OperationID: "M3",
		ApplicationID: "A3", Reference: "streamrelay:L2"}
	mic3 := <-events
	if mic3.Result != room.Granted {
		t.Fatalf("expected new L2 mic grant: result=%v", mic3.Result)
	}
	pub3, lis3 := parseRTCAccess(t, mic3)
	stub.setRevokeFail(lis1, false)
	if !waitFor(t, time.Second, func() bool { return stub.revoked(lis1) }) {
		t.Fatal("old L1 ticket was not retried to success")
	}
	if !stub.hasGrant(pub3, "__defaultVhost__/rtc/L2_A3", "rtc_publish") ||
		!stub.hasGrant(lis3, "__defaultVhost__/rtc/L2_A3", "rtc_listen") {
		t.Fatal("retrying an old live ticket must not revoke new live tickets")
	}
	expectNoEvent(t, events, 60*time.Millisecond)

	// A pending L1 ticket is not included in a RevokeLive for L2.
	jobs <- room.MediaJob{Action: room.RequestMic, LiveID: "L1", OperationID: "M4",
		ApplicationID: "A4", Reference: "streamrelay:L1"}
	mic4 := <-events
	if mic4.Result != room.Granted {
		t.Fatalf("expected L1 mic grant: result=%v", mic4.Result)
	}
	_, lis4 := parseRTCAccess(t, mic4)
	stub.setRevokeFail(lis4, true)
	jobs <- room.MediaJob{Action: room.RevokeMic, LiveID: "L1", OperationID: "RM4", ApplicationID: "A4"}
	if ev := <-events; ev.Result != room.RevokeDenied {
		t.Fatalf("expected L1 RevokeDenied: result=%v", ev.Result)
	}
	jobs <- room.MediaJob{Action: room.RevokeLive, LiveID: "L2", OperationID: "S2", PublishID: "P2"}
	if ev := <-events; ev.Result != room.Revoked {
		t.Fatalf("expected L2 RevokeLive to succeed: result=%v", ev.Result)
	}
	if stub.revoked(lis4) {
		t.Fatal("L2 RevokeLive must not revoke pending L1 tickets")
	}
	if !stub.revoked(pub3) || !stub.revoked(lis3) {
		t.Fatal("L2 RevokeLive must revoke L2 tickets")
	}
	stub.setRevokeFail(lis4, false)
	if !waitFor(t, time.Second, func() bool { return stub.revoked(lis4) }) {
		t.Fatal("pending L1 ticket was not retried after L2 revoke")
	}
	expectNoEvent(t, events, 60*time.Millisecond)
}

func TestStreamRelayRepeatRevokeWhilePendingAC139(t *testing.T) {
	const token = "ctl-secret"
	stub := newControlStub(token)
	srv := stub.server(t)
	stub.states["__defaultVhost__/live/L2"] = streamStateRecord{publishing: true, ready: true}
	ad := newRTCAdapter(srv.URL, token)
	ad.RevokeRetryInterval = time.Hour // only explicit repeated revokes retry during this test

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	jobs := make(chan room.MediaJob, 16)
	events := make(chan room.MediaEvent, 32)
	go ad.Run(ctx, jobs, events)

	jobs <- room.MediaJob{Action: room.RequestMic, LiveID: "L1", OperationID: "M1",
		ApplicationID: "A1", Reference: "streamrelay:L1"}
	mic := <-events
	if mic.Result != room.Granted {
		t.Fatalf("expected mic grant: result=%v", mic.Result)
	}
	pub, lis := parseRTCAccess(t, mic)
	stub.setRevokeFail(lis, true)
	jobs <- room.MediaJob{Action: room.RevokeMic, LiveID: "L1", OperationID: "RM1", ApplicationID: "A1"}
	if ev := <-events; ev.Result != room.RevokeDenied {
		t.Fatalf("expected first RevokeDenied: result=%v", ev.Result)
	}
	// Repeating while unconfirmed retries the remaining ticket and still reports denied.
	jobs <- room.MediaJob{Action: room.RevokeMic, LiveID: "L1", OperationID: "RM2", ApplicationID: "A1"}
	if ev := <-events; ev.Result != room.RevokeDenied || ev.Job.OperationID != "RM2" {
		t.Fatalf("repeat while pending must stay RevokeDenied: result=%v", ev.Result)
	}
	if !stub.revoked(pub) || stub.revoked(lis) {
		t.Fatal("repeat revoke must keep confirmed ticket revoked and pending ticket unconfirmed")
	}
	stub.setRevokeFail(lis, false)
	jobs <- room.MediaJob{Action: room.RevokeMic, LiveID: "L1", OperationID: "RM3", ApplicationID: "A1"}
	if ev := <-events; ev.Result != room.Revoked || ev.Job.OperationID != "RM3" {
		t.Fatalf("repeat after recovery must confirm: result=%v", ev.Result)
	}
	if !stub.revoked(lis) {
		t.Fatal("remaining ticket must be revoked by the repeated request")
	}
	jobs <- room.MediaJob{Action: room.RevokeMic, LiveID: "L1", OperationID: "RM4", ApplicationID: "A1"}
	if ev := <-events; ev.Result != room.Revoked {
		t.Fatalf("confirmed repeat must be idempotent: result=%v", ev.Result)
	}

	// Same behavior for RevokeLive.
	jobs <- room.MediaJob{Action: room.Publish, LiveID: "L2", OperationID: "P2", PublishID: "P2"}
	grant := <-events
	if grant.Result != room.Granted {
		t.Fatalf("expected publish grant: result=%v", grant.Result)
	}
	if ev := <-events; ev.Result != room.Ready {
		t.Fatalf("expected publish ready: result=%v", ev.Result)
	}
	jobs <- room.MediaJob{Action: room.RequestWatch, LiveID: "L2", OperationID: "W1", WatchID: "W1",
		Generation: 1, Reference: grant.Reference}
	w1Token := tokenFromAccess(t, (<-events).Access)
	stub.setRevokeFail(w1Token, true)
	jobs <- room.MediaJob{Action: room.RevokeLive, LiveID: "L2", OperationID: "S1", PublishID: "P2"}
	if ev := <-events; ev.Result != room.RevokeDenied {
		t.Fatalf("expected RevokeDenied: result=%v", ev.Result)
	}
	jobs <- room.MediaJob{Action: room.RevokeLive, LiveID: "L2", OperationID: "S2", PublishID: "P2"}
	if ev := <-events; ev.Result != room.RevokeDenied {
		t.Fatalf("repeat RevokeLive while pending must stay RevokeDenied: result=%v", ev.Result)
	}
	stub.setRevokeFail(w1Token, false)
	jobs <- room.MediaJob{Action: room.RevokeLive, LiveID: "L2", OperationID: "S3", PublishID: "P2"}
	if ev := <-events; ev.Result != room.Revoked {
		t.Fatalf("repeat RevokeLive after recovery must confirm: result=%v", ev.Result)
	}
	if !stub.revoked(w1Token) {
		t.Fatal("remaining watch ticket must be revoked by the repeated RevokeLive")
	}
	expectNoEvent(t, events, 60*time.Millisecond)
}

func TestStreamRelayRevokeRetryStopsAtTicketExpiryAC140(t *testing.T) {
	var offset atomic.Int64
	stub := newControlStub("ctl-secret")
	srv := stub.server(t)
	ad := newAuthorizedAdapter(srv.URL, "ctl-secret")
	ad.RevokeRetryInterval = 5 * time.Millisecond
	ad.now = func() time.Time { return time.Now().Add(time.Duration(offset.Load())) }

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	jobs := make(chan room.MediaJob, 8)
	events := make(chan room.MediaEvent, 16)
	go ad.Run(ctx, jobs, events)

	jobs <- room.MediaJob{Action: room.RequestWatch, LiveID: "L1", OperationID: "W1",
		WatchID: "W1", Generation: 1, Reference: "streamrelay:L1"}
	w1 := <-events
	if w1.Result != room.Granted {
		t.Fatalf("expected watch grant: result=%v", w1.Result)
	}
	token := tokenFromAccess(t, w1.Access)
	stub.setRevokeFail(token, true)
	jobs <- room.MediaJob{Action: room.RevokeWatch, LiveID: "L1", OperationID: "RW1", WatchID: "W1"}
	revokeEvent := <-events
	if revokeEvent.Result != room.RevokeDenied {
		t.Fatalf("expected RevokeDenied: result=%v", revokeEvent.Result)
	}
	if strings.Contains(revokeEvent.Reference+revokeEvent.Access+revokeEvent.SubscribeAccess, token) {
		t.Fatal("revoke event must not contain the ticket")
	}
	if !waitFor(t, time.Second, func() bool { return stub.revokeCallCount(token) > 1 }) {
		t.Fatal("failed ticket was not retried")
	}

	// Move past the watch ticket TTL: retries must stop and the record is dropped.
	offset.Store(int64(11 * time.Minute))
	time.Sleep(40 * time.Millisecond)
	calls := stub.revokeCallCount(token)
	time.Sleep(60 * time.Millisecond)
	if got := stub.revokeCallCount(token); got != calls {
		t.Fatalf("retries continued after ticket expiry: %d -> %d", calls, got)
	}
	stub.setRevokeFail(token, false)
	time.Sleep(40 * time.Millisecond)
	if stub.revoked(token) {
		t.Fatal("expired ticket must not be retried to success")
	}
	expectNoEvent(t, events, 30*time.Millisecond)
}

func TestStreamRelayPendingRevokesBoundedAC140(t *testing.T) {
	stub := newControlStub("ctl-secret")
	srv := stub.server(t)
	ad := newAuthorizedAdapter(srv.URL, "ctl-secret")
	ad.RevokeRetryInterval = 5 * time.Millisecond
	ad.maxPendingRevokes = 2

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	jobs := make(chan room.MediaJob, 8)
	events := make(chan room.MediaEvent, 16)
	go ad.Run(ctx, jobs, events)

	var tokens []string
	for i, id := range []string{"W1", "W2", "W3"} {
		jobs <- room.MediaJob{Action: room.RequestWatch, LiveID: "L1", OperationID: id,
			WatchID: id, Generation: uint64(i + 1), Reference: "streamrelay:L1"}
		ev := <-events
		if ev.Result != room.Granted {
			t.Fatalf("expected watch grant %s: result=%v", id, ev.Result)
		}
		tokens = append(tokens, tokenFromAccess(t, ev.Access))
	}
	for _, token := range tokens {
		stub.setRevokeFail(token, true)
	}
	for _, id := range []string{"W1", "W2", "W3"} {
		jobs <- room.MediaJob{Action: room.RevokeWatch, LiveID: "L1", OperationID: "R" + id, WatchID: id}
		if ev := <-events; ev.Result != room.RevokeDenied {
			t.Fatalf("expected RevokeDenied for %s: result=%v", id, ev.Result)
		}
	}
	for _, token := range tokens {
		stub.setRevokeFail(token, false)
	}
	if !waitFor(t, time.Second, func() bool {
		revoked := 0
		for _, token := range tokens {
			if stub.revoked(token) {
				revoked++
			}
		}
		return revoked >= 2
	}) {
		t.Fatal("pending retries did not confirm the bounded set")
	}
	time.Sleep(60 * time.Millisecond)
	revoked := 0
	for _, token := range tokens {
		if stub.revoked(token) {
			revoked++
		}
	}
	if revoked != 2 {
		t.Fatalf("expected exactly 2 retried tickets (cap 2), got %d", revoked)
	}
	expectNoEvent(t, events, 30*time.Millisecond)
}

func TestStreamRelayRevokeRetryDoesNotBlockNewJobsAC140(t *testing.T) {
	stub := newControlStub("ctl-secret")
	srv := stub.server(t)
	ad := newAuthorizedAdapter(srv.URL, "ctl-secret")
	ad.RevokeRetryInterval = 5 * time.Millisecond

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	jobs := make(chan room.MediaJob, 8)
	events := make(chan room.MediaEvent, 16)
	go ad.Run(ctx, jobs, events)

	stub.setRevokeFailByPurpose("watch", true)
	jobs <- room.MediaJob{Action: room.RequestWatch, LiveID: "L1", OperationID: "W1",
		WatchID: "W1", Generation: 1, Reference: "streamrelay:L1"}
	w1 := <-events
	if w1.Result != room.Granted {
		t.Fatalf("expected watch grant: result=%v", w1.Result)
	}
	token1 := tokenFromAccess(t, w1.Access)
	jobs <- room.MediaJob{Action: room.RevokeWatch, LiveID: "L1", OperationID: "RW1", WatchID: "W1"}
	if ev := <-events; ev.Result != room.RevokeDenied {
		t.Fatalf("expected RevokeDenied: result=%v", ev.Result)
	}
	// While failing retries run, a new watch request must still be served promptly.
	jobs <- room.MediaJob{Action: room.RequestWatch, LiveID: "L1", OperationID: "W2",
		WatchID: "W2", Generation: 2, Reference: "streamrelay:L1"}
	select {
	case ev := <-events:
		if ev.Result != room.Granted {
			t.Fatalf("expected new watch grant: result=%v", ev.Result)
		}
		token2 := tokenFromAccess(t, ev.Access)
		stub.setRevokeFailByPurpose("watch", false)
		if !waitFor(t, time.Second, func() bool { return stub.revoked(token1) }) {
			t.Fatal("failed ticket was not retried")
		}
		if stub.revoked(token2) {
			t.Fatal("retry must not revoke the new watch ticket")
		}
	case <-time.After(time.Second):
		t.Fatal("new job was blocked by pending revoke retries")
	}
	expectNoEvent(t, events, 60*time.Millisecond)
}

func TestStreamRelayInternalRevokesAreRetriedAC137(t *testing.T) {
	stub := newControlStub("ctl-secret")
	srv := stub.server(t)
	ad := newRetryAdapter(srv.URL, "ctl-secret")
	ad.ReadyTimeout = 30 * time.Millisecond

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	jobs := make(chan room.MediaJob, 8)
	events := make(chan room.MediaEvent, 16)
	go ad.Run(ctx, jobs, events)

	// RenewWatch old-ticket revoke failure is recorded and retried.
	jobs <- room.MediaJob{Action: room.RequestWatch, LiveID: "L1", OperationID: "W1",
		WatchID: "W1", Generation: 1, Reference: "streamrelay:L1"}
	w1 := <-events
	if w1.Result != room.Granted {
		t.Fatalf("expected watch grant: result=%v", w1.Result)
	}
	oldToken := tokenFromAccess(t, w1.Access)
	stub.setRevokeFail(oldToken, true)
	jobs <- room.MediaJob{Action: room.RenewWatch, LiveID: "L1", OperationID: "W1R",
		WatchID: "W1", Generation: 2, Reference: "streamrelay:L1"}
	if ev := <-events; ev.Result != room.Granted {
		t.Fatalf("expected renewed watch grant: result=%v", ev.Result)
	}
	if !waitFor(t, time.Second, func() bool { return stub.revokeCallCount(oldToken) > 0 }) {
		t.Fatal("renew did not attempt the old ticket revoke")
	}
	if stub.revoked(oldToken) {
		t.Fatal("failing old ticket must stay pending, not revoked")
	}
	stub.setRevokeFail(oldToken, false)
	if !waitFor(t, time.Second, func() bool { return stub.revoked(oldToken) }) {
		t.Fatal("renew old ticket was not retried to success")
	}

	// RequestMic cleanup revoke failure is recorded and retried.
	stub.setRevokeFailByPurpose("rtc_publish", true)
	stub.setGrantFail("rtc_listen", true)
	jobs <- room.MediaJob{Action: room.RequestMic, LiveID: "L2", OperationID: "M2",
		ApplicationID: "A2", Reference: "streamrelay:L2"}
	if ev := <-events; ev.Result != room.MicDenied {
		t.Fatalf("expected MicDenied: result=%v", ev.Result)
	}
	orphans := stub.grantsByPurpose("rtc_publish")
	if len(orphans) != 1 {
		t.Fatalf("expected one orphan publish ticket, got %d", len(orphans))
	}
	orphan := orphans[0]
	if stub.revoked(orphan) || stub.revokeCallCount(orphan) == 0 {
		t.Fatal("cleanup revoke must be attempted and kept pending on failure")
	}
	stub.setRevokeFailByPurpose("rtc_publish", false)
	stub.setGrantFail("rtc_listen", false)
	if !waitFor(t, time.Second, func() bool { return stub.revoked(orphan) }) {
		t.Fatal("orphan publish ticket was not retried to success")
	}

	// pollReady timeout revoke failure is recorded and retried.
	stub.setRevokeFailByPurpose("publish", true)
	jobs <- room.MediaJob{Action: room.Publish, LiveID: "L3", OperationID: "P3", PublishID: "P3"}
	grant := <-events
	if grant.Result != room.Granted {
		t.Fatalf("expected publish grant: result=%v", grant.Result)
	}
	pubToken := tokenFromAccess(t, grant.Access)
	select {
	case ev := <-events:
		if ev.Result != room.PublishDenied || ev.Job.OperationID != "P3" {
			t.Fatalf("expected PublishDenied on timeout: result=%v", ev.Result)
		}
	case <-time.After(time.Second):
		t.Fatal("missing PublishDenied on timeout")
	}
	if stub.revoked(pubToken) || stub.revokeCallCount(pubToken) == 0 {
		t.Fatal("poll timeout revoke must be attempted and kept pending on failure")
	}
	stub.setRevokeFailByPurpose("publish", false)
	if !waitFor(t, time.Second, func() bool { return stub.revoked(pubToken) }) {
		t.Fatal("poll timeout publish ticket was not retried to success")
	}
	expectNoEvent(t, events, 60*time.Millisecond)
}
