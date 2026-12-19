package room

import (
	"strings"
	"testing"
)

func testProfile() Profile {
	return Profile{ID: PresetID, Owner: "A", Title: "晚间直播", Version: 1}
}

func TestTitleAC09(t *testing.T) {
	for _, bad := range []string{"", "　", "\xff", "a\x00", "a\t", "\u2028", "\u2029", strings.Repeat("播", 43)} {
		if ValidTitle(bad) {
			t.Errorf("accepted %q", bad)
		}
	}
	for _, ok := range []string{"  周末  ", strings.Repeat("播", 42) + "AB"} {
		if !ValidTitle(ok) {
			t.Errorf("rejected %q", ok)
		}
	}
}
