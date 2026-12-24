package adapters

import (
	"context"
	"strings"

	"github.com/Hex4C59/live-mesh/server/internal/room"
)

// StreamRelay maps LiveMesh single-stream room.Media jobs onto an external
// StreamRelay Origin (RTMP ingest + HTTP-FLV playback).
//
// Capability boundary: StreamRelay v1 does not expose native publish/watch
// authentication tokens or active revoke callbacks. Use this adapter strictly
// for isolated single-stream interop testing.
type StreamRelay struct {
	PublishBaseURL string
	PlayBaseURL    string
}

func (s StreamRelay) SupportsRTC() bool { return false }

func (s StreamRelay) Valid() bool {
	return strings.HasPrefix(s.PublishBaseURL, "rtmp://") &&
		strings.HasPrefix(s.PlayBaseURL, "http://")
}

func (s StreamRelay) streamKey(liveID string) string {
	return strings.Trim(liveID, "/")
}

func (s StreamRelay) publishURL(liveID string) string {
	return strings.TrimRight(s.PublishBaseURL, "/") + "/" + s.streamKey(liveID)
}

func (s StreamRelay) playURL(liveID string) string {
	return strings.TrimRight(s.PlayBaseURL, "/") + "/" + s.streamKey(liveID) + ".flv"
}

// Run serves room.Media jobs for isolated StreamRelay single-stream interop.
func (s StreamRelay) Run(ctx context.Context, jobs <-chan room.MediaJob, events chan<- room.MediaEvent) {
	if !s.Valid() {
		return
	}
	for {
		select {
		case <-ctx.Done():
			return
		case j, ok := <-jobs:
			if !ok {
				return
			}
			var out []room.MediaEvent
			switch j.Action {
			case room.Publish:
				ref := "streamrelay:" + s.streamKey(j.LiveID)
				out = []room.MediaEvent{
					{Job: j, Result: room.Granted, Reference: ref, Access: s.publishURL(j.LiveID)},
					{Job: j, Result: room.Ready, Reference: ref},
				}
			case room.RequestWatch, room.RenewWatch:
				ref := "streamrelay:" + s.streamKey(j.LiveID)
				out = []room.MediaEvent{
					{Job: j, Result: room.Granted, Reference: ref, Access: s.playURL(j.LiveID)},
				}
			case room.RevokeLive, room.RevokeWatch, room.RevokeMic:
				out = []room.MediaEvent{
					{Job: j, Result: room.RevokeDenied},
				}
			case room.RequestMic:
				out = []room.MediaEvent{
					{Job: j, Result: room.MicDenied, Reference: j.Reference},
				}
			default:
				continue
			}
			for _, ev := range out {
				select {
				case events <- ev:
				case <-ctx.Done():
					return
				}
			}
		}
	}
}
