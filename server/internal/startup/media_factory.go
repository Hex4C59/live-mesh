package startup

import (
	"fmt"

	"github.com/Hex4C59/live-mesh/server/internal/adapters"
	"github.com/Hex4C59/live-mesh/server/internal/room"
)

// SelectMediaAdapter chooses between the default in-process Mock simulator and
// the StreamRelay adapter. StreamRelay requires the loopback control URL and
// control token to enable real authorization and revocation.
func SelectMediaAdapter(provider, mode, address, rtc, publishBase, playBase, controlURL, controlToken, rtcURL string) (room.Media, error) {
	switch provider {
	case "", "mock":
		m := adapters.Mock{Mode: mode, Address: address, RTC: rtc}
		if rtc == "" || !m.Valid() {
			return nil, fmt.Errorf("invalid mock media mode or address format")
		}
		return m, nil
	case "streamrelay":
		sr := adapters.StreamRelay{PublishBaseURL: publishBase, PlayBaseURL: playBase,
			ControlURL: controlURL, ControlToken: controlToken, RTCURL: rtcURL}
		if !sr.Valid() {
			return nil, fmt.Errorf("invalid streamrelay publish/play base URL")
		}
		if (controlURL == "") != (controlToken == "") {
			return nil, fmt.Errorf("--media-control-url and --media-control-token must be provided together")
		}
		return sr, nil
	default:
		return nil, fmt.Errorf("unsupported media provider %q", provider)
	}
}
