//go:build sessiontest

package mic

import (
	"context"
	. "github.com/Hex4C59/live-mesh/server/internal/processtest"
	"strings"
	"testing"
	"time"
)

func TestChatWindowsAC01AC02AC06AC11AC18AC23AC25(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	url, a, b, stop := StartMic(t, ctx, "normal", "path", true)
	defer stop()
	c := StartConsole(t, ctx, url, ThirdToken)
	c.Send(t, "chat hello")
	c.Expect(t, "REJECTED NOT_IN_ROOM")
	c.Send(t, "join 1001")
	c.Expect(t, "JOINED", "self=C")
	ExpectGrant(t, c, "W2", "L1", "1")
	for _, p := range []*Console{a, b} {
		p.Expect(t, "SNAPSHOT", "count=3")
	}
	for _, text := range []string{"", "　", "a\tb", strings.Repeat("好", 101), string([]byte{0x80})} {
		b.Send(t, "chat "+text)
		b.Expect(t, "REJECTED INVALID_CHAT_TEXT")
	}
	b.Send(t, "chat 大家好！")
	b.Expect(t, "CHAT_ACCEPTED chat-1")
	for _, p := range []*Console{a, b, c} {
		p.Expect(t, "CHAT live=L1 batch=1 user=B", `text="大家好！"`)
	}
	c.Send(t, "leave 1001")
	c.Expect(t, "LEFT")
	for _, p := range []*Console{a, b} {
		p.Expect(t, "SNAPSHOT", "count=2")
	}
	ApplyMic(t, a, b, "Q1", "B")
	ApproveMic(t, a, b, "Q1")
	for _, p := range []*Console{a, b} {
		p.Expect(t, "MOCK_MIC Q1 L1 ACTIVE")
		p.Expect(t, "MOCK_SEAT L1 guest=B")
	}
	b.Send(t, `chat  你好  "主播" 👋 `)
	b.Expect(t, "CHAT_ACCEPTED chat-2")
	for _, p := range []*Console{a, b} {
		p.Expect(t, "CHAT live=L1 batch=2 user=B", `text=" 你好  \"主播\" 👋 "`)
	}
	b.Send(t, "mic-leave L1 Q1")
	for _, p := range []*Console{a, b} {
		p.Expect(t, "MOCK_SEAT L1 guest=empty")
		p.Expect(t, "MOCK_MIC Q1 L1 ENDED", "LEFT")
	}
	c.Send(t, "join 1001")
	c.Expect(t, "JOINED")
	ExpectGrant(t, c, "W3", "L1", "1")
	for _, p := range []*Console{a, b} {
		p.Expect(t, "SNAPSHOT", "count=3")
	}
	a.Send(t, "chat "+strings.Repeat("好", 100))
	a.Expect(t, "CHAT_ACCEPTED chat-1")
	for _, p := range []*Console{a, b, c} {
		p.Expect(t, "CHAT live=L1 batch=3 user=A", strings.Repeat("好", 100))
	}
	StopFirst(t, a, b, "revision=3")
	c.Expect(t, "LIVE id=L1 phase=ENDED")
	b.Send(t, "chat old")
	b.Expect(t, "REJECTED LIVE_NOT_ACTIVE")
	a.Send(t, "start")
	a.Expect(t, "OP start L2 P2")
	for _, p := range []*Console{a, b, c} {
		p.Expect(t, "LIVE id=L2 phase=PREPARING")
	}
	a.Expect(t, "ACCESS_GRANTED")
	for _, p := range []*Console{a, b, c} {
		p.Expect(t, "LIVE id=L2 phase=LIVE")
	}
	for _, p := range []*Console{b, c} {
		p.Expect(t, "WATCH ", "L2 REQUESTING")
		p.Expect(t, "WATCH ", "L2 GRANTED")
	}
	c.Send(t, "chat 新场")
	c.Expect(t, "CHAT_ACCEPTED chat-1")
	for _, p := range []*Console{a, b, c} {
		p.Expect(t, "CHAT live=L2 batch=1 user=C", "新场")
	}
	c.Quit(t)
	for _, p := range []*Console{a, b} {
		p.Expect(t, "SNAPSHOT", "count=2")
	}
	b.Quit(t)
	a.Expect(t, "SNAPSHOT", "count=1")
	a.Quit(t)
	trace := stop()
	if strings.Contains(trace, "大家好") || strings.Contains(trace, "新场") || strings.Count(trace, `"result":"CHAT_ACCEPTED"`) != 4 || strings.Count(trace, `"msg":"chat_batch"`) != 11 {
		t.Fatal("unexpected chat trace")
	}
}
