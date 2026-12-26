package adapters

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Hex4C59/live-mesh/server/internal/room"
)

const (
	streamRelayPublishTicketTTL = 15 * time.Minute
	streamRelayWatchTicketTTL   = 10 * time.Minute
	streamRelayRTCTicketTTL     = 15 * time.Minute

	streamRelayRevokeRetryInterval  = time.Second
	streamRelayRevokeRetryBatch     = 16
	streamRelayRevokeAttemptTimeout = 2 * time.Second

	streamRelayDefaultMaxPendingRevokes = 1024
)

// StreamRelay maps LiveMesh single-stream room.Media jobs onto an external
// StreamRelay Origin (RTMP ingest + HTTP-FLV playback).
//
// With ControlURL and ControlToken configured, it performs real authorization
// through the loopback control interface: opaque tickets, readiness polling,
// and active revocation. Without them it keeps the isolated interop behavior.
type StreamRelay struct {
	PublishBaseURL      string
	PlayBaseURL         string
	ControlURL          string
	ControlToken        string
	RTCURL              string
	Client              *http.Client
	PollInterval        time.Duration
	ReadyTimeout        time.Duration
	RevokeRetryInterval time.Duration

	// Test overrides; zero values use time.Now and streamRelayDefaultMaxPendingRevokes.
	now               func() time.Time
	maxPendingRevokes int
}

func (s StreamRelay) currentTime() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

func (s StreamRelay) maxPending() int {
	if s.maxPendingRevokes > 0 {
		return s.maxPendingRevokes
	}
	return streamRelayDefaultMaxPendingRevokes
}

type streamRelayState struct {
	publish        map[string]string // live_id -> publish token
	publishRef     map[string]string // live_id -> media reference
	publishExpires map[string]time.Time
	publishStop    map[string]context.CancelFunc
	watchByID      map[string]watchGrant
	watchByLive    map[string]map[string]bool // live_id -> watch tokens
	rtcByID        map[string]rtcGrant
	pendingRevokes map[string]pendingRevoke // token -> failed revoke awaiting retry
	retryCh        chan revokeTicket
	retryResults   chan retryResult
}

type retryResult struct {
	ticket revokeTicket
	err    error
	now    time.Time
}

type rtcGrant struct {
	live             string
	streamKey        string
	publishToken     string
	listenToken      string
	publishExpiresAt time.Time
	listenExpiresAt  time.Time
}

type watchGrant struct {
	live      string
	token     string
	expiresAt time.Time
}

type revokeTicket struct {
	token     string
	live      string
	appID     string
	watchID   string
	expiresAt time.Time
	attempts  int
}

type pendingRevoke struct {
	token     string
	live      string
	appID     string
	watchID   string
	expiresAt time.Time
	nextAt    time.Time
	attempts  int
}

func srvClient() *http.Client {
	return &http.Client{Timeout: 2 * time.Second}
}

func (s StreamRelay) SupportsRTC() bool {
	return s.authorized() && s.validRTC()
}

func (s StreamRelay) validRTC() bool {
	if s.RTCURL == "" {
		return false
	}
	parsed, err := url.Parse(s.RTCURL)
	return err == nil && parsed.Scheme == "rtc" && parsed.Host != ""
}

func (s StreamRelay) rtcStreamKey(liveID, applicationID string) string {
	return "__defaultVhost__/rtc/" + strings.Trim(liveID, "/") + "_" + strings.Trim(applicationID, "/")
}

func (s StreamRelay) rtcURL(streamKey, token string) string {
	return strings.TrimRight(s.RTCURL, "/") + "/" + streamKey + "?token=" + url.QueryEscape(token)
}

func (s StreamRelay) Valid() bool {
	return strings.HasPrefix(s.PublishBaseURL, "rtmp://") &&
		strings.HasPrefix(s.PlayBaseURL, "http://")
}

func (s StreamRelay) authorized() bool {
	return s.ControlURL != "" && s.ControlToken != ""
}

func (s StreamRelay) streamKey(liveID string) string {
	return "__defaultVhost__/live/" + strings.Trim(liveID, "/")
}

func (s StreamRelay) publishURL(liveID, token string) string {
	base := strings.TrimRight(s.PublishBaseURL, "/") + "/" + s.streamKeyPart(liveID)
	if !s.authorized() || token == "" {
		return base
	}
	return base + "?token=" + url.QueryEscape(token)
}

func (s StreamRelay) playURL(liveID, token string) string {
	base := strings.TrimRight(s.PlayBaseURL, "/") + "/" + s.streamKeyPart(liveID) + ".flv"
	if !s.authorized() || token == "" {
		return base
	}
	return base + "?token=" + url.QueryEscape(token)
}

func (s StreamRelay) streamKeyPart(liveID string) string {
	return strings.Trim(liveID, "/")
}

func newOpaqueTicket() (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

func (s StreamRelay) controlClient() *http.Client {
	if s.Client != nil {
		return s.Client
	}
	return srvClient()
}

func (s StreamRelay) controlURL(path string) string {
	return strings.TrimRight(s.ControlURL, "/") + path
}

func (s StreamRelay) control(ctx context.Context, method, path string, form url.Values) ([]byte, error) {
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequestWithContext(ctx, method, s.controlURL(path), body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-Control-Token", s.ControlToken)
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	resp, err := s.controlClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8*1024))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("control_status_%d", resp.StatusCode)
	}
	var parsed struct {
		OK bool `json:"ok"`
	}
	if err := json.Unmarshal(data, &parsed); err != nil || !parsed.OK {
		return nil, fmt.Errorf("control_response_invalid")
	}
	return data, nil
}

func (s StreamRelay) registerGrant(ctx context.Context, token, streamKey, purpose string, ttl time.Duration) error {
	form := url.Values{
		"token":         {token},
		"stream_key":    {streamKey},
		"purpose":       {purpose},
		"expires_at_ms": {strconv.FormatInt(time.Now().Add(ttl).UnixMilli(), 10)},
	}
	_, err := s.control(ctx, http.MethodPost, "/control/v1/grants", form)
	return err
}

func (s StreamRelay) revokeGrant(ctx context.Context, token string) error {
	if token == "" {
		return nil
	}
	_, err := s.control(ctx, http.MethodPost, "/control/v1/grants/revoke", url.Values{"token": {token}})
	return err
}

func (s StreamRelay) revokeRetryInterval() time.Duration {
	if s.RevokeRetryInterval > 0 {
		return s.RevokeRetryInterval
	}
	return streamRelayRevokeRetryInterval
}

// pendingTickets returns copies of the pending revoke records matching the filter.
func (st *streamRelayState) pendingTickets(match func(pendingRevoke) bool) []revokeTicket {
	var out []revokeTicket
	for _, p := range st.pendingRevokes {
		if match(p) {
			out = append(out, revokeTicket{token: p.token, live: p.live, appID: p.appID,
				watchID: p.watchID, expiresAt: p.expiresAt, attempts: p.attempts})
		}
	}
	return out
}

// markRevokePending records a failed ticket revoke for retry until the ticket expires.
// Caller runs inside Run's goroutine.
func (s StreamRelay) markRevokePending(st *streamRelayState, ticket revokeTicket, now time.Time) {
	if ticket.token == "" {
		return
	}
	expiresAt := ticket.expiresAt
	if existing, ok := st.pendingRevokes[ticket.token]; ok && !existing.expiresAt.IsZero() {
		expiresAt = existing.expiresAt
	}
	if expiresAt.IsZero() || !expiresAt.After(now) {
		delete(st.pendingRevokes, ticket.token)
		return
	}
	if _, ok := st.pendingRevokes[ticket.token]; !ok &&
		len(st.pendingRevokes) >= s.maxPending() {
		evict := ""
		var evictAt time.Time
		for tok, p := range st.pendingRevokes {
			if evict == "" || p.expiresAt.Before(evictAt) {
				evict, evictAt = tok, p.expiresAt
			}
		}
		if evict != "" {
			delete(st.pendingRevokes, evict)
		}
	}
	st.pendingRevokes[ticket.token] = pendingRevoke{
		token: ticket.token, live: ticket.live, appID: ticket.appID, watchID: ticket.watchID,
		expiresAt: expiresAt, nextAt: now.Add(s.revokeRetryInterval()), attempts: ticket.attempts + 1,
	}
}

// revokeBatch attempts every ticket in the batch; failed tickets are recorded for
// retry. It reports whether every ticket was confirmed revoked.
func (s StreamRelay) revokeBatch(ctx context.Context, st *streamRelayState, tickets []revokeTicket,
	now time.Time) bool {
	allConfirmed := true
	seen := make(map[string]bool, len(tickets))
	for _, ticket := range tickets {
		if ticket.token == "" || seen[ticket.token] {
			continue
		}
		seen[ticket.token] = true
		attemptCtx, cancel := context.WithTimeout(ctx, streamRelayRevokeAttemptTimeout)
		err := s.revokeGrant(attemptCtx, ticket.token)
		cancel()
		if err == nil {
			delete(st.pendingRevokes, ticket.token)
			continue
		}
		allConfirmed = false
		s.markRevokePending(st, ticket, now)
	}
	return allConfirmed
}

// retryPendingRevokes schedules due pending tickets for a background attempt
// batch, bounded per tick. Caller runs inside Run's goroutine; results come back
// through st.retryResults so pending state is only mutated inside Run.
func (s StreamRelay) retryPendingRevokes(ctx context.Context, st *streamRelayState, now time.Time) {
	if len(st.pendingRevokes) == 0 {
		return
	}
	var due []revokeTicket
	for token, p := range st.pendingRevokes {
		if !p.expiresAt.After(now) {
			delete(st.pendingRevokes, token)
			continue
		}
		if p.nextAt.After(now) {
			continue
		}
		due = append(due, revokeTicket{token: p.token, live: p.live, appID: p.appID,
			watchID: p.watchID, expiresAt: p.expiresAt, attempts: p.attempts})
		if len(due) >= streamRelayRevokeRetryBatch {
			break
		}
	}
	if len(due) == 0 {
		return
	}
	for _, ticket := range due {
		// Postpone the next attempt so an in-flight ticket is not scheduled twice.
		if p, ok := st.pendingRevokes[ticket.token]; ok {
			p.nextAt = now.Add(s.revokeRetryInterval())
			st.pendingRevokes[ticket.token] = p
		}
	}
	go s.runRetryAttempts(ctx, due, st.retryResults)
}

func (s StreamRelay) runRetryAttempts(ctx context.Context, tickets []revokeTicket,
	results chan<- retryResult) {
	for _, ticket := range tickets {
		if ctx.Err() != nil {
			return
		}
		attemptCtx, cancel := context.WithTimeout(ctx, streamRelayRevokeAttemptTimeout)
		err := s.revokeGrant(attemptCtx, ticket.token)
		cancel()
		select {
		case results <- retryResult{ticket: ticket, err: err, now: s.currentTime()}:
		case <-ctx.Done():
			return
		}
	}
}

// revokePollTicket revokes a publish ticket from the readiness poller and hands a
// failure to Run for retry. No MediaEvent is produced.
func (s StreamRelay) revokePollTicket(ctx context.Context, ticket revokeTicket,
	retryCh chan<- revokeTicket) {
	attemptCtx, cancel := context.WithTimeout(context.Background(), streamRelayRevokeAttemptTimeout)
	err := s.revokeGrant(attemptCtx, ticket.token)
	cancel()
	if err == nil || retryCh == nil {
		return
	}
	select {
	case retryCh <- ticket:
	case <-ctx.Done():
	}
}

type streamStateResponse struct {
	Publishing  bool   `json:"publishing"`
	Generation  uint64 `json:"generation"`
	Ready       bool   `json:"ready"`
	Subscribers int    `json:"subscribers"`
}

func (s StreamRelay) queryStream(ctx context.Context, streamKey string) (streamStateResponse, error) {
	path := "/control/v1/streams?stream_key=" + url.QueryEscape(streamKey)
	data, err := s.control(ctx, http.MethodGet, path, nil)
	if err != nil {
		return streamStateResponse{}, err
	}
	var out streamStateResponse
	if err := json.Unmarshal(data, &out); err != nil {
		return streamStateResponse{}, err
	}
	return out, nil
}

func (s StreamRelay) emit(ctx context.Context, events chan<- room.MediaEvent, ev room.MediaEvent) bool {
	select {
	case <-ctx.Done():
		return false
	case events <- ev:
		return true
	}
}

func (s StreamRelay) pollReady(ctx context.Context, j room.MediaJob, streamKey, reference, token string,
	expiresAt time.Time, retryCh chan<- revokeTicket, events chan<- room.MediaEvent) {
	interval := s.PollInterval
	if interval <= 0 {
		interval = 500 * time.Millisecond
	}
	timeout := s.ReadyTimeout
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	deadline := time.NewTimer(timeout)
	ticker := time.NewTicker(interval)
	defer deadline.Stop()
	defer ticker.Stop()

	pollTicket := revokeTicket{token: token, live: j.LiveID, expiresAt: expiresAt}
	sawPublish := false
	for {
		select {
		case <-ctx.Done():
			return
		case <-deadline.C:
			s.revokePollTicket(ctx, pollTicket, retryCh)
			s.emit(ctx, events, room.MediaEvent{Job: j, Result: room.PublishDenied, Reference: reference})
			return
		case <-ticker.C:
			st, err := s.queryStream(ctx, streamKey)
			if err != nil {
				if ctx.Err() != nil {
					return
				}
				s.revokePollTicket(ctx, pollTicket, retryCh)
				s.emit(ctx, events, room.MediaEvent{Job: j, Result: room.PublishDenied, Reference: reference})
				return
			}
			if st.Publishing {
				sawPublish = true
			}
			if sawPublish && !st.Publishing {
				s.emit(ctx, events, room.MediaEvent{Job: j, Result: room.PublishDenied, Reference: reference})
				return
			}
			if st.Ready && st.Publishing {
				s.emit(ctx, events, room.MediaEvent{Job: j, Result: room.Ready, Reference: reference})
				return
			}
		}
	}
}

func (s StreamRelay) process(ctx context.Context, j room.MediaJob, st *streamRelayState,
	events chan<- room.MediaEvent) bool {
	key := s.streamKey(j.LiveID)

	if !s.authorized() {
		return s.processIsolated(j, events)
	}

	switch j.Action {
	case room.Publish:
		token, err := newOpaqueTicket()
		if err != nil {
			return s.emit(ctx, events, room.MediaEvent{Job: j, Result: room.PublishDenied})
		}
		if err := s.registerGrant(ctx, token, key, "publish", streamRelayPublishTicketTTL); err != nil {
			return s.emit(ctx, events, room.MediaEvent{Job: j, Result: room.PublishDenied})
		}
		ref := "streamrelay:" + s.streamKeyPart(j.LiveID)
		expiresAt := s.currentTime().Add(streamRelayPublishTicketTTL)
		st.publish[j.LiveID] = token
		st.publishRef[j.LiveID] = ref
		st.publishExpires[j.LiveID] = expiresAt
		pollCtx, cancelPoll := context.WithCancel(ctx)
		if prev := st.publishStop[j.LiveID]; prev != nil {
			prev()
		}
		st.publishStop[j.LiveID] = cancelPoll
		if !s.emit(ctx, events, room.MediaEvent{Job: j, Result: room.Granted, Reference: ref,
			Access: s.publishURL(j.LiveID, token)}) {
			cancelPoll()
			return false
		}
		go s.pollReady(pollCtx, j, key, ref, token, expiresAt, st.retryCh, events)
		return true
	case room.RequestWatch, room.RenewWatch:
		token, err := newOpaqueTicket()
		if err != nil {
			return s.emit(ctx, events, room.MediaEvent{Job: j, Result: room.WatchDenied, Reference: j.Reference})
		}
		if err := s.registerGrant(ctx, token, key, "watch", streamRelayWatchTicketTTL); err != nil {
			return s.emit(ctx, events, room.MediaEvent{Job: j, Result: room.WatchDenied, Reference: j.Reference})
		}
		now := s.currentTime()
		old := st.watchByID[j.WatchID]
		st.watchByID[j.WatchID] = watchGrant{live: j.LiveID, token: token,
			expiresAt: now.Add(streamRelayWatchTicketTTL)}
		if st.watchByLive[j.LiveID] == nil {
			st.watchByLive[j.LiveID] = make(map[string]bool)
		}
		st.watchByLive[j.LiveID][token] = true
		if old.token != "" {
			delete(st.watchByLive[j.LiveID], old.token)
		}
		if !s.emit(ctx, events, room.MediaEvent{Job: j, Result: room.Granted, Reference: j.Reference,
			Access: s.playURL(j.LiveID, token)}) {
			return false
		}
		if old.token != "" && j.Action == room.RenewWatch {
			oldTicket := revokeTicket{token: old.token, live: old.live, watchID: j.WatchID,
				expiresAt: old.expiresAt}
			_ = s.revokeBatch(ctx, st, []revokeTicket{oldTicket}, now)
		}
		return true
	case room.RevokeLive, room.RevokeWatch:
		now := s.currentTime()
		var tickets []revokeTicket
		if j.Action == room.RevokeLive {
			if cancel := st.publishStop[j.LiveID]; cancel != nil {
				cancel()
				delete(st.publishStop, j.LiveID)
			}
			if token := st.publish[j.LiveID]; token != "" {
				tickets = append(tickets, revokeTicket{token: token, live: j.LiveID,
					expiresAt: st.publishExpires[j.LiveID]})
			}
			delete(st.publish, j.LiveID)
			delete(st.publishRef, j.LiveID)
			delete(st.publishExpires, j.LiveID)
			for id, w := range st.watchByID {
				if w.live == j.LiveID {
					tickets = append(tickets, revokeTicket{token: w.token, live: w.live, watchID: id,
						expiresAt: w.expiresAt})
					delete(st.watchByID, id)
				}
			}
			delete(st.watchByLive, j.LiveID)
			for id, g := range st.rtcByID {
				if g.live == j.LiveID {
					tickets = append(tickets,
						revokeTicket{token: g.publishToken, live: g.live, appID: id, expiresAt: g.publishExpiresAt},
						revokeTicket{token: g.listenToken, live: g.live, appID: id, expiresAt: g.listenExpiresAt})
					delete(st.rtcByID, id)
				}
			}
			tickets = append(tickets, st.pendingTickets(func(p pendingRevoke) bool {
				return p.live == j.LiveID
			})...)
		} else {
			if w, ok := st.watchByID[j.WatchID]; ok {
				tickets = append(tickets, revokeTicket{token: w.token, live: w.live, watchID: j.WatchID,
					expiresAt: w.expiresAt})
				delete(st.watchByID, j.WatchID)
				if set := st.watchByLive[w.live]; set != nil {
					delete(set, w.token)
					if len(set) == 0 {
						delete(st.watchByLive, w.live)
					}
				}
			}
			tickets = append(tickets, st.pendingTickets(func(p pendingRevoke) bool {
				return p.watchID == j.WatchID
			})...)
		}
		if len(tickets) == 0 {
			return s.emit(ctx, events, room.MediaEvent{Job: j, Result: room.Revoked})
		}
		if s.revokeBatch(ctx, st, tickets, now) {
			return s.emit(ctx, events, room.MediaEvent{Job: j, Result: room.Revoked})
		}
		return s.emit(ctx, events, room.MediaEvent{Job: j, Result: room.RevokeDenied})
	case room.RequestMic:
		return s.processRequestMic(ctx, j, st, events)
	case room.RevokeMic:
		return s.processRevokeMic(ctx, j, st, events)
	default:
		return true
	}
}

func (s StreamRelay) processIsolated(j room.MediaJob, events chan<- room.MediaEvent) bool {
	switch j.Action {
	case room.Publish:
		ref := "streamrelay:" + s.streamKeyPart(j.LiveID)
		out := []room.MediaEvent{
			{Job: j, Result: room.Granted, Reference: ref, Access: s.publishURL(j.LiveID, "")},
			{Job: j, Result: room.Ready, Reference: ref},
		}
		for _, ev := range out {
			if !s.emit(context.Background(), events, ev) {
				return false
			}
		}
		return true
	case room.RequestWatch, room.RenewWatch:
		return s.emit(context.Background(), events, room.MediaEvent{
			Job: j, Result: room.Granted, Reference: j.Reference, Access: s.playURL(j.LiveID, ""),
		})
	case room.RevokeLive, room.RevokeWatch, room.RevokeMic:
		return s.emit(context.Background(), events, room.MediaEvent{Job: j, Result: room.RevokeDenied})
	case room.RequestMic:
		return s.emit(context.Background(), events, room.MediaEvent{
			Job: j, Result: room.MicDenied, Reference: j.Reference,
		})
	default:
		return true
	}
}

func (s StreamRelay) processRequestMic(ctx context.Context, j room.MediaJob, st *streamRelayState,
	events chan<- room.MediaEvent) bool {
	deny := func() bool {
		return s.emit(ctx, events, room.MediaEvent{Job: j, Result: room.MicDenied, Reference: j.Reference})
	}
	if !s.SupportsRTC() || j.Reference == "" || j.ApplicationID == "" {
		return deny()
	}
	publishToken, err := newOpaqueTicket()
	if err != nil {
		return deny()
	}
	listenToken, err := newOpaqueTicket()
	if err != nil {
		return deny()
	}
	streamKey := s.rtcStreamKey(j.LiveID, j.ApplicationID)
	expiresAt := s.currentTime().Add(streamRelayRTCTicketTTL)
	if err := s.registerGrant(ctx, publishToken, streamKey, "rtc_publish", streamRelayRTCTicketTTL); err != nil {
		return deny()
	}
	publishTicket := revokeTicket{token: publishToken, live: j.LiveID, appID: j.ApplicationID,
		expiresAt: expiresAt}
	if err := s.registerGrant(ctx, listenToken, streamKey, "rtc_listen", streamRelayRTCTicketTTL); err != nil {
		_ = s.revokeBatch(context.Background(), st, []revokeTicket{publishTicket}, s.currentTime())
		return deny()
	}
	access, pubErr := json.Marshal(struct {
		PublishURL string `json:"publish_url"`
	}{s.rtcURL(streamKey, publishToken)})
	subscribeAccess, listenErr := json.Marshal(struct {
		ListenURL string `json:"listen_url"`
	}{s.rtcURL(streamKey, listenToken)})
	if pubErr != nil || listenErr != nil {
		listenTicket := revokeTicket{token: listenToken, live: j.LiveID, appID: j.ApplicationID,
			expiresAt: expiresAt}
		_ = s.revokeBatch(context.Background(), st, []revokeTicket{publishTicket, listenTicket}, s.currentTime())
		return deny()
	}
	st.rtcByID[j.ApplicationID] = rtcGrant{live: j.LiveID, streamKey: streamKey,
		publishToken: publishToken, listenToken: listenToken,
		publishExpiresAt: expiresAt, listenExpiresAt: expiresAt}
	return s.emit(ctx, events, room.MediaEvent{Job: j, Result: room.Granted,
		Reference: j.Reference, Access: string(access), SubscribeAccess: string(subscribeAccess)})
}

func (s StreamRelay) processRevokeMic(ctx context.Context, j room.MediaJob, st *streamRelayState,
	events chan<- room.MediaEvent) bool {
	if !s.SupportsRTC() {
		return s.emit(ctx, events, room.MediaEvent{Job: j, Result: room.RevokeDenied})
	}
	now := s.currentTime()
	live := j.LiveID
	var tickets []revokeTicket
	if grant, ok := st.rtcByID[j.ApplicationID]; ok {
		live = grant.live
		tickets = append(tickets,
			revokeTicket{token: grant.publishToken, live: grant.live, appID: j.ApplicationID,
				expiresAt: grant.publishExpiresAt},
			revokeTicket{token: grant.listenToken, live: grant.live, appID: j.ApplicationID,
				expiresAt: grant.listenExpiresAt})
		delete(st.rtcByID, j.ApplicationID)
	}
	tickets = append(tickets, st.pendingTickets(func(p pendingRevoke) bool {
		return p.appID == j.ApplicationID && p.live == live
	})...)
	if len(tickets) == 0 {
		return s.emit(ctx, events, room.MediaEvent{Job: j, Result: room.Revoked})
	}
	if s.revokeBatch(ctx, st, tickets, now) {
		return s.emit(ctx, events, room.MediaEvent{Job: j, Result: room.Revoked})
	}
	return s.emit(ctx, events, room.MediaEvent{Job: j, Result: room.RevokeDenied})
}

// Run serves room.Media jobs for StreamRelay single-stream interop.
func (s StreamRelay) Run(ctx context.Context, jobs <-chan room.MediaJob, events chan<- room.MediaEvent) {
	if !s.Valid() {
		return
	}
	st := &streamRelayState{
		publish:        make(map[string]string),
		publishRef:     make(map[string]string),
		publishExpires: make(map[string]time.Time),
		publishStop:    make(map[string]context.CancelFunc),
		watchByID:      make(map[string]watchGrant),
		watchByLive:    make(map[string]map[string]bool),
		rtcByID:        make(map[string]rtcGrant),
		pendingRevokes: make(map[string]pendingRevoke),
		retryCh:        make(chan revokeTicket, 256),
		retryResults:   make(chan retryResult, 256),
	}
	ticker := time.NewTicker(s.revokeRetryInterval())
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case j, ok := <-jobs:
			if !ok {
				return
			}
			if !s.process(ctx, j, st, events) {
				return
			}
		case ticket := <-st.retryCh:
			s.markRevokePending(st, ticket, s.currentTime())
		case res := <-st.retryResults:
			if res.err == nil {
				delete(st.pendingRevokes, res.ticket.token)
			} else if _, ok := st.pendingRevokes[res.ticket.token]; ok {
				s.markRevokePending(st, res.ticket, res.now)
			}
		case <-ticker.C:
			s.retryPendingRevokes(ctx, st, s.currentTime())
		}
	}
}
