package room

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

const PresetID uint64 = 1001

// Profile is fixed for one server run. Version is independent of the roster.
type Profile struct {
	ID      uint64
	Title   string
	Owner   string
	Version int64
}

func ValidTitle(title string) bool {
	if len(title) > 128 || !utf8.ValidString(title) || strings.TrimSpace(title) == "" {
		return false
	}
	for _, r := range title {
		if unicode.IsControl(r) || r == 0x2028 || r == 0x2029 {
			return false
		}
	}
	return true
}

func (p Profile) Valid() bool {
	return p.ID == PresetID && p.Owner == "A" && p.Version > 0 && ValidTitle(p.Title)
}
