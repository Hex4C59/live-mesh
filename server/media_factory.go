package main

import (
	"fmt"

	"github.com/Hex4C59/live-mesh/server/internal/adapters"
	"github.com/Hex4C59/live-mesh/server/internal/room"
)

// selectMediaAdapter chooses between the default in-process Mock simulator and
// the isolated single-stream StreamRelay adapter. StreamRelay lacks native auth
// and active revoke APIs, so selecting it is an explicit opt-in for interop tests.
func selectMediaAdapter(provider, mode, address, rtc, publishBase, playBase string) (room.Media, error) {
	switch provider {
	case "", "mock":
		m := adapters.Mock{Mode: mode, Address: address, RTC: rtc}
		if rtc == "" || !m.Valid() {
			return nil, fmt.Errorf("invalid mock media mode or address format")
		}
		return m, nil
	case "streamrelay":
		sr := adapters.StreamRelay{PublishBaseURL: publishBase, PlayBaseURL: playBase}
		if !sr.Valid() {
			return nil, fmt.Errorf("invalid streamrelay publish/play base URL")
		}
		return sr, nil
	default:
		return nil, fmt.Errorf("unsupported media provider %q", provider)
	}
}
