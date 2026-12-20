package interaction

import (
	"strings"
	"unicode"
	"unicode/utf8"

	pb "github.com/Hex4C59/live-mesh/generated/go/client/v1"
)

func validText(s string) bool {
	if len(s) > 300 || !utf8.ValidString(s) || strings.TrimSpace(s) == "" {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) || r == 0x2028 || r == 0x2029 {
			return false
		}
	}
	return true
}

func (h *Hub) SendChat(user string, endpoint *Endpoint, room uint64, m *pb.SendChat) string {
	return h.admit(user, endpoint, room, action{live: m.LiveId, joined: m.JoinedRevision, id: m.EventId, text: m.Text, size: len(m.Text)})
}
