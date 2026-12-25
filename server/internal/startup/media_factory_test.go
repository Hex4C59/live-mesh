package startup

import (
	"testing"

	"github.com/Hex4C59/live-mesh/server/internal/adapters"
)

func TestSelectMediaAdapterAC118(t *testing.T) {
	m, err := SelectMediaAdapter("mock", "normal", "path", "off", "", "", "", "", "")
	if err != nil {
		t.Fatalf("mock selection failed: %v", err)
	}
	if _, ok := m.(adapters.Mock); !ok {
		t.Fatalf("expected adapters.Mock, got %T", m)
	}

	sr, err := SelectMediaAdapter("streamrelay", "", "", "",
		"rtmp://127.0.0.1:1935/live", "http://127.0.0.1:8080/live",
		"http://127.0.0.1:1985", "ctl-secret", "rtc://127.0.0.1:1990")
	if err != nil {
		t.Fatalf("streamrelay selection failed: %v", err)
	}
	rel, ok := sr.(adapters.StreamRelay)
	if !ok || !rel.Valid() || rel.ControlURL != "http://127.0.0.1:1985" || rel.ControlToken != "ctl-secret" ||
		rel.RTCURL != "rtc://127.0.0.1:1990" || !rel.SupportsRTC() {
		t.Fatalf("expected authorized adapters.StreamRelay, got %T %+v", sr, sr)
	}

	if _, err := SelectMediaAdapter("streamrelay", "", "", "", "bad", "http://127.0.0.1:8080/live", "", "", ""); err == nil {
		t.Fatal("expected invalid streamrelay publish base to fail")
	}
	if _, err := SelectMediaAdapter("streamrelay", "", "", "",
		"rtmp://127.0.0.1:1935/live", "http://127.0.0.1:8080/live", "http://127.0.0.1:1985", "", ""); err == nil {
		t.Fatal("expected missing control token to fail")
	}
	if _, err := SelectMediaAdapter("unknown", "", "", "", "", "", "", "", ""); err == nil {
		t.Fatal("expected unknown media provider to fail")
	}
}
