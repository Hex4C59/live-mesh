//go:build sessiontest

package main

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestChatWindowsAC01AC02AC06AC11AC18AC23AC25(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	url, a, b, stop := startMic(t, ctx, "normal", "path", true)
	defer stop()
	c := startConsole(t, ctx, url, thirdToken)
	c.send(t, "chat hello")
	c.expect(t, "REJECTED NOT_IN_ROOM")
	c.send(t, "join 1001")
	c.expect(t, "JOINED", "self=C")
	expectGrant(t, c, "W2", "L1", "1")
	for _, p := range []*console{a, b} {
		p.expect(t, "SNAPSHOT", "count=3")
	}
	for _, text := range []string{"", "　", "a\tb", strings.Repeat("好", 101), string([]byte{0x80})} {
		b.send(t, "chat "+text)
		b.expect(t, "REJECTED INVALID_CHAT_TEXT")
	}
	b.send(t, "chat 大家好！")
	b.expect(t, "CHAT_ACCEPTED chat-1")
	for _, p := range []*console{a, b, c} {
		p.expect(t, "CHAT live=L1 batch=1 user=B", `text="大家好！"`)
	}
	c.send(t, "leave 1001")
	c.expect(t, "LEFT")
	for _, p := range []*console{a, b} {
		p.expect(t, "SNAPSHOT", "count=2")
	}
	applyMic(t, a, b, "Q1", "B")
	approveMic(t, a, b, "Q1")
	for _, p := range []*console{a, b} {
		p.expect(t, "MOCK_MIC Q1 L1 ACTIVE")
		p.expect(t, "MOCK_SEAT L1 guest=B")
	}
	b.send(t, `chat  你好  "主播" 👋 `)
	b.expect(t, "CHAT_ACCEPTED chat-2")
	for _, p := range []*console{a, b} {
		p.expect(t, "CHAT live=L1 batch=2 user=B", `text=" 你好  \"主播\" 👋 "`)
	}
	b.send(t, "mic-leave L1 Q1")
	for _, p := range []*console{a, b} {
		p.expect(t, "MOCK_SEAT L1 guest=empty")
		p.expect(t, "MOCK_MIC Q1 L1 ENDED", "LEFT")
	}
	c.send(t, "join 1001")
	c.expect(t, "JOINED")
	expectGrant(t, c, "W3", "L1", "1")
	for _, p := range []*console{a, b} {
		p.expect(t, "SNAPSHOT", "count=3")
	}
	a.send(t, "chat "+strings.Repeat("好", 100))
	a.expect(t, "CHAT_ACCEPTED chat-1")
	for _, p := range []*console{a, b, c} {
		p.expect(t, "CHAT live=L1 batch=3 user=A", strings.Repeat("好", 100))
	}
	stopFirst(t, a, b, "revision=3")
	c.expect(t, "LIVE id=L1 phase=ENDED")
	b.send(t, "chat old")
	b.expect(t, "REJECTED LIVE_NOT_ACTIVE")
	a.send(t, "start")
	a.expect(t, "OP start L2 P2")
	for _, p := range []*console{a, b, c} {
		p.expect(t, "LIVE id=L2 phase=PREPARING")
	}
	a.expect(t, "MOCK_ACCESS_GRANTED")
	for _, p := range []*console{a, b, c} {
		p.expect(t, "LIVE id=L2 phase=LIVE")
	}
	for _, p := range []*console{b, c} {
		p.expect(t, "WATCH ", "L2 REQUESTING")
		p.expect(t, "WATCH ", "L2 GRANTED")
	}
	c.send(t, "chat 新场")
	c.expect(t, "CHAT_ACCEPTED chat-1")
	for _, p := range []*console{a, b, c} {
		p.expect(t, "CHAT live=L2 batch=1 user=C", "新场")
	}
	c.quit(t)
	for _, p := range []*console{a, b} {
		p.expect(t, "SNAPSHOT", "count=2")
	}
	b.quit(t)
	a.expect(t, "SNAPSHOT", "count=1")
	a.quit(t)
	trace := stop()
	if strings.Contains(trace, "大家好") || strings.Contains(trace, "新场") || strings.Count(trace, `"result":"CHAT_ACCEPTED"`) != 4 || strings.Count(trace, `"msg":"chat_batch"`) != 11 {
		t.Fatal("unexpected chat trace")
	}
}
