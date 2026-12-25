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
)

// StreamRelay maps LiveMesh single-stream room.Media jobs onto an external
// StreamRelay Origin (RTMP ingest + HTTP-FLV playback).
//
// With ControlURL and ControlToken configured, it performs real authorization
// through the loopback control interface: opaque tickets, readiness polling,
// and active revocation. Without them it keeps the isolated interop behavior.
type StreamRelay struct {
	PublishBaseURL string
	PlayBaseURL    string
	ControlURL     string
	ControlToken   string
	RTCURL         string
	Client         *http.Client
	PollInterval   time.Duration
	ReadyTimeout   time.Duration
}

type streamRelayState struct {
	publish     map[string]string // live_id -> publish token
	publishRef  map[string]string // live_id -> media reference
	publishStop map[string]context.CancelFunc
	watchByID   map[string]watchGrant
	watchByLive map[string]map[string]bool // live_id -> watch tokens
	rtcByID     map[string]rtcGrant
}

type rtcGrant struct {
	live         string
	streamKey    string
	publishToken string
	listenToken  string
}

type watchGrant struct {
	live  string
	token string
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
	events chan<- room.MediaEvent) {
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

	sawPublish := false
	for {
		select {
		case <-ctx.Done():
			return
		case <-deadline.C:
			_ = s.revokeGrant(context.Background(), token)
			s.emit(ctx, events, room.MediaEvent{Job: j, Result: room.PublishDenied, Reference: reference})
			return
		case <-ticker.C:
			st, err := s.queryStream(ctx, streamKey)
			if err != nil {
				if ctx.Err() != nil {
					return
				}
				_ = s.revokeGrant(context.Background(), token)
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
		st.publish[j.LiveID] = token
		st.publishRef[j.LiveID] = ref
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
		go s.pollReady(pollCtx, j, key, ref, token, events)
		return true
	case room.RequestWatch, room.RenewWatch:
		token, err := newOpaqueTicket()
		if err != nil {
			return s.emit(ctx, events, room.MediaEvent{Job: j, Result: room.WatchDenied, Reference: j.Reference})
		}
		if err := s.registerGrant(ctx, token, key, "watch", streamRelayWatchTicketTTL); err != nil {
			return s.emit(ctx, events, room.MediaEvent{Job: j, Result: room.WatchDenied, Reference: j.Reference})
		}
		old := st.watchByID[j.WatchID]
		st.watchByID[j.WatchID] = watchGrant{live: j.LiveID, token: token}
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
			_ = s.revokeGrant(ctx, old.token)
		}
		return true
	case room.RevokeLive, room.RevokeWatch:
		var tokens []string
		if j.Action == room.RevokeLive {
			if cancel := st.publishStop[j.LiveID]; cancel != nil {
				cancel()
				delete(st.publishStop, j.LiveID)
			}
			if token := st.publish[j.LiveID]; token != "" {
				tokens = append(tokens, token)
			}
			delete(st.publish, j.LiveID)
			delete(st.publishRef, j.LiveID)
			for token := range st.watchByLive[j.LiveID] {
				tokens = append(tokens, token)
			}
			for id, w := range st.watchByID {
				if w.live == j.LiveID {
					delete(st.watchByID, id)
				}
			}
			delete(st.watchByLive, j.LiveID)
			for id, g := range st.rtcByID {
				if g.live == j.LiveID {
					tokens = append(tokens, g.publishToken, g.listenToken)
					delete(st.rtcByID, id)
				}
			}
		} else if w, ok := st.watchByID[j.WatchID]; ok {
			tokens = append(tokens, w.token)
			delete(st.watchByID, j.WatchID)
			if set := st.watchByLive[w.live]; set != nil {
				delete(set, w.token)
				if len(set) == 0 {
					delete(st.watchByLive, w.live)
				}
			}
		}
		for _, token := range tokens {
			if err := s.revokeGrant(ctx, token); err != nil {
				return s.emit(ctx, events, room.MediaEvent{Job: j, Result: room.RevokeDenied})
			}
		}
		return s.emit(ctx, events, room.MediaEvent{Job: j, Result: room.Revoked})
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
	if err := s.registerGrant(ctx, publishToken, streamKey, "rtc_publish", streamRelayRTCTicketTTL); err != nil {
		return deny()
	}
	if err := s.registerGrant(ctx, listenToken, streamKey, "rtc_listen", streamRelayRTCTicketTTL); err != nil {
		_ = s.revokeGrant(context.Background(), publishToken)
		return deny()
	}
	access, err := json.Marshal(struct {
		PublishURL string `json:"publish_url"`
		ListenURL  string `json:"listen_url"`
	}{
		PublishURL: s.rtcURL(streamKey, publishToken),
		ListenURL:  s.rtcURL(streamKey, listenToken),
	})
	if err != nil {
		_ = s.revokeGrant(context.Background(), publishToken)
		_ = s.revokeGrant(context.Background(), listenToken)
		return deny()
	}
	st.rtcByID[j.ApplicationID] = rtcGrant{live: j.LiveID, streamKey: streamKey,
		publishToken: publishToken, listenToken: listenToken}
	return s.emit(ctx, events, room.MediaEvent{Job: j, Result: room.Granted,
		Reference: j.Reference, Access: string(access)})
}

func (s StreamRelay) processRevokeMic(ctx context.Context, j room.MediaJob, st *streamRelayState,
	events chan<- room.MediaEvent) bool {
	if !s.SupportsRTC() {
		return s.emit(ctx, events, room.MediaEvent{Job: j, Result: room.RevokeDenied})
	}
	grant, ok := st.rtcByID[j.ApplicationID]
	if !ok {
		return s.emit(ctx, events, room.MediaEvent{Job: j, Result: room.Revoked})
	}
	delete(st.rtcByID, j.ApplicationID)
	for _, token := range []string{grant.publishToken, grant.listenToken} {
		if err := s.revokeGrant(ctx, token); err != nil {
			return s.emit(ctx, events, room.MediaEvent{Job: j, Result: room.RevokeDenied})
		}
	}
	return s.emit(ctx, events, room.MediaEvent{Job: j, Result: room.Revoked})
}

// Run serves room.Media jobs for StreamRelay single-stream interop.
func (s StreamRelay) Run(ctx context.Context, jobs <-chan room.MediaJob, events chan<- room.MediaEvent) {
	if !s.Valid() {
		return
	}
	st := &streamRelayState{
		publish:     make(map[string]string),
		publishRef:  make(map[string]string),
		publishStop: make(map[string]context.CancelFunc),
		watchByID:   make(map[string]watchGrant),
		watchByLive: make(map[string]map[string]bool),
		rtcByID:     make(map[string]rtcGrant),
	}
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
		}
	}
}
