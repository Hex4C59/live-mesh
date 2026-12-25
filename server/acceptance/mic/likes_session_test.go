//go:build sessiontest

package mic

import (
	"context"
	"fmt"
	. "github.com/Hex4C59/live-mesh/server/internal/processtest"
	"strings"
	"testing"
	"time"
)

func TestLikeWindowsAC01AC02AC05AC15AC16AC23AC25(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	url, a, b, stop := StartMic(t, ctx, "normal", "path", true)
	defer stop()
	c := StartConsole(t, ctx, url, ThirdToken)
	c.Send(t, "like 5")
	c.Expect(t, "COMMANDS", "like")
	c.Send(t, "like")
	c.Expect(t, "REJECTED NOT_IN_ROOM")
	a.Send(t, "like")
	a.Expect(t, "REJECTED VIEWER_REQUIRED")
	joinViewer := func(id, total string) {
		c.Send(t, "join 1001")
		row := c.Expect(t, "JOINED", "self=C", "LIKES live=L1 total="+total)
		if strings.Contains(row, "delta=") {
			t.Fatal("historical delta")
		}
		ExpectGrant(t, c, id, "L1", "1")
		for _, p := range []*Console{a, b} {
			p.Expect(t, "SNAPSHOT", "count=3")
		}
	}
	joinViewer("W2", "0")
	all := []*Console{a, b, c}
	like := func(sender *Console, n, total int) {
		t.Helper()
		sender.Send(t, "like")
		sender.Expect(t, fmt.Sprintf("LIKE_ACCEPTED like-%d", n))
		for _, p := range all {
			want := fmt.Sprintf("LIKES live=L1 batch=%d delta=1 total=%d", total, total)
			if got := p.Expect(t, want); got != want {
				t.Fatal("unexpected public detail", got)
			}
		}
	}
	like(b, 1, 1)
	ApplyMic(t, a, b, "Q1", "B")
	ApproveMic(t, a, b, "Q1")
	for _, p := range []*Console{a, b} {
		p.Expect(t, "MOCK_MIC Q1 L1 ACTIVE")
		p.Expect(t, "MOCK_SEAT L1 guest=B")
	}
	c.Expect(t, "MOCK_SEAT L1 guest=B")
	like(b, 2, 2)
	b.Send(t, "mic-leave L1 Q1")
	for _, p := range []*Console{a, b} {
		p.Expect(t, "MOCK_SEAT L1 guest=empty")
		p.Expect(t, "MOCK_MIC Q1 L1 ENDED", "LEFT")
	}
	c.Expect(t, "MOCK_SEAT L1 guest=empty")
	like(b, 3, 3)
	like(c, 1, 4)
	like(c, 2, 5)
	c.Send(t, "leave 1001")
	c.Expect(t, "LEFT")
	for _, p := range []*Console{a, b} {
		p.Expect(t, "SNAPSHOT", "count=2")
	}
	joinViewer("W3", "5")
	StopFirst(t, a, b, "revision=3")
	c.Expect(t, "LIVE id=L1 phase=ENDED")
	b.Send(t, "like")
	b.Expect(t, "REJECTED LIVE_NOT_ACTIVE")
	a.Send(t, "start")
	a.Expect(t, "OP start L2 P2")
	for _, p := range all {
		p.Expect(t, "LIVE id=L2 phase=PREPARING")
	}
	a.Expect(t, "ACCESS_GRANTED")
	for _, p := range all {
		p.Expect(t, "LIVE id=L2 phase=LIVE", "LIKES live=L2 total=0")
	}
	for _, p := range []*Console{b, c} {
		p.Expect(t, "WATCH ", "L2 REQUESTING")
		p.Expect(t, "WATCH ", "L2 GRANTED")
	}
	c.Send(t, "like")
	c.Expect(t, "LIKE_ACCEPTED like-3")
	for _, p := range all {
		p.Expect(t, "LIKES live=L2 batch=1 delta=1 total=1")
	}
	c.Quit(t)
	for _, p := range []*Console{a, b} {
		p.Expect(t, "SNAPSHOT", "count=2")
	}
	b.Quit(t)
	a.Expect(t, "SNAPSHOT", "count=1")
	a.Quit(t)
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
