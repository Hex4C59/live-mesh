//go:build sessiontest

package main

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestLikeWindowsAC01AC02AC05AC15AC16AC23AC25(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	url, a, b, stop := startMic(t, ctx, "normal", "path", true)
	defer stop()
	c := startConsole(t, ctx, url, thirdToken)
	c.send(t, "like 5")
	c.expect(t, "COMMANDS", "like")
	c.send(t, "like")
	c.expect(t, "REJECTED NOT_IN_ROOM")
	a.send(t, "like")
	a.expect(t, "REJECTED VIEWER_REQUIRED")
	joinViewer := func(id, total string) {
		c.send(t, "join 1001")
		row := c.expect(t, "JOINED", "self=C", "LIKES live=L1 total="+total)
		if strings.Contains(row, "delta=") {
			t.Fatal("historical delta")
		}
		expectGrant(t, c, id, "L1", "1")
		for _, p := range []*console{a, b} {
			p.expect(t, "SNAPSHOT", "count=3")
		}
	}
	joinViewer("W2", "0")
	all := []*console{a, b, c}
	like := func(sender *console, n, total int) {
		t.Helper()
		sender.send(t, "like")
		sender.expect(t, fmt.Sprintf("LIKE_ACCEPTED like-%d", n))
		for _, p := range all {
			want := fmt.Sprintf("LIKES live=L1 batch=%d delta=1 total=%d", total, total)
			if got := p.expect(t, want); got != want {
				t.Fatal("unexpected public detail", got)
			}
		}
	}
	like(b, 1, 1)
	applyMic(t, a, b, "Q1", "B")
	approveMic(t, a, b, "Q1")
	for _, p := range []*console{a, b} {
		p.expect(t, "MOCK_MIC Q1 L1 ACTIVE")
		p.expect(t, "MOCK_SEAT L1 guest=B")
	}
	c.expect(t, "MOCK_SEAT L1 guest=B")
	like(b, 2, 2)
	b.send(t, "mic-leave L1 Q1")
	for _, p := range []*console{a, b} {
		p.expect(t, "MOCK_SEAT L1 guest=empty")
		p.expect(t, "MOCK_MIC Q1 L1 ENDED", "LEFT")
	}
	c.expect(t, "MOCK_SEAT L1 guest=empty")
	like(b, 3, 3)
	like(c, 1, 4)
	like(c, 2, 5)
	c.send(t, "leave 1001")
	c.expect(t, "LEFT")
	for _, p := range []*console{a, b} {
		p.expect(t, "SNAPSHOT", "count=2")
	}
	joinViewer("W3", "5")
	stopFirst(t, a, b, "revision=3")
	c.expect(t, "LIVE id=L1 phase=ENDED")
	b.send(t, "like")
	b.expect(t, "REJECTED LIVE_NOT_ACTIVE")
	a.send(t, "start")
	a.expect(t, "OP start L2 P2")
	for _, p := range all {
		p.expect(t, "LIVE id=L2 phase=PREPARING")
	}
	a.expect(t, "MOCK_ACCESS_GRANTED")
	for _, p := range all {
		p.expect(t, "LIVE id=L2 phase=LIVE", "LIKES live=L2 total=0")
	}
	for _, p := range []*console{b, c} {
		p.expect(t, "WATCH ", "L2 REQUESTING")
		p.expect(t, "WATCH ", "L2 GRANTED")
	}
	c.send(t, "like")
	c.expect(t, "LIKE_ACCEPTED like-3")
	for _, p := range all {
		p.expect(t, "LIKES live=L2 batch=1 delta=1 total=1")
	}
	c.quit(t)
	for _, p := range []*console{a, b} {
		p.expect(t, "SNAPSHOT", "count=2")
	}
	b.quit(t)
	a.expect(t, "SNAPSHOT", "count=1")
	a.quit(t)
	trace := stop()
	for _, part := range []string{`"user":"B","contribution":3`, `"user":"C","contribution":2`, `"live_id":"L1","total":5`} {
		if !strings.Contains(trace, part) {
			t.Error("missing", part)
		}
	}
	if strings.Count(trace, `"result":"LIKE_ACCEPTED"`) != 6 || strings.Count(trace, `"msg":"like_batch"`) != 18 {
		t.Error("unexpected like trace")
	}
}
