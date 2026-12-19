//go:build sessiontest

package main

import (
	"context"
	"testing"
	"time"
)

func TestMicCommandAC03(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 18*time.Second)
	defer cancel()
	_, a, b, stop := startWatching(t, ctx, "path", "normal")
	defer stop()
	expectGrant(t, b, "W1", "L1", "1")
	b.send(t, "mic-apply L1")
	b.expect(t, "REJECTED RTC_UNSUPPORTED")
	b.send(t, "mic-approve L1")
	b.expect(t, "COMMANDS", "mic-approve")
	b.send(t, "watch-status W1")
	b.expect(t, "WATCH W1 L1 GRANTED", "revoke=NONE")
	b.quit(t)
	a.expect(t, "SNAPSHOT", "count=1")
	a.quit(t)
}

func startMic(t *testing.T, ctx context.Context, mode, format string, third bool) (string, *console, *console, func() string) {
	t.Helper()
	url, stop := startTestServer(t, ctx, third, "-mock-rtc", mode, "-mock-address", format)
	a := startConsole(t, ctx, url, testToken)
	a.send(t, "join 1001")
	a.expect(t, "JOINED", "self=A")
	a.send(t, "start")
	a.expect(t, "OP start L1 P1 PROCESSING")
	a.expect(t, "LIVE id=L1 phase=PREPARING")
	a.expect(t, "MOCK_ACCESS_GRANTED")
	a.expect(t, "LIVE id=L1 phase=LIVE")
	b := startConsole(t, ctx, url, secondToken)
	b.send(t, "join 1001")
	b.expect(t, "JOINED", "self=B", "mock_seat=empty")
	a.expect(t, "SNAPSHOT", "count=2")
	expectGrant(t, b, "W1", "L1", "1")
	return url, a, b, stop
}
func applyMic(t *testing.T, a, v *console, id, user string) {
	t.Helper()
	v.send(t, "mic-apply L1")
	for _, p := range []*console{a, v} {
		p.expect(t, "MOCK_MIC "+id+" L1 WAITING", "user="+user)
	}
}
func approveMic(t *testing.T, a, v *console, id string) {
	t.Helper()
	a.send(t, "mic-approve L1 "+id)
	for _, p := range []*console{a, v} {
		p.expect(t, "MOCK_MIC "+id+" L1 RESERVED")
	}
}
func TestMicThreeWindowsAC10AC16AC18AC23AC29(t *testing.T) {
	for _, format := range []string{"path", "query"} {
		t.Run(format, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
			defer cancel()
			url, a, b, stop := startMic(t, ctx, "normal", format, true)
			defer stop()
			c := startConsole(t, ctx, url, thirdToken)
			c.send(t, "join 1001")
			c.expect(t, "JOINED", "self=C", "mock_seat=empty")
			expectGrant(t, c, "W2", "L1", "1")
			for _, p := range []*console{a, b} {
				p.expect(t, "SNAPSHOT", "count=3")
			}
			applyMic(t, a, b, "Q1", "B")
			applyMic(t, a, c, "Q2", "C")
			approveMic(t, a, b, "Q1")
			for _, p := range []*console{a, b} {
				p.expect(t, "MOCK_MIC Q1 L1 ACTIVE")
			}
			for _, p := range []*console{a, b, c} {
				p.expect(t, "MOCK_SEAT L1 guest=B", "revision=2")
			}
			a.send(t, "mic-approve L1 Q2")
			for _, p := range []*console{a, c} {
				p.expect(t, "MOCK_MIC Q2 L1 ENDED", "MIC_FULL")
			}
			c.send(t, "mic-status Q1")
			c.expect(t, "REJECTED MIC_NOT_FOUND")
			c.send(t, "watch-status W2")
			c.expect(t, "WATCH W2 L1 GRANTED")
			if err := b.cmd.Process.Kill(); err != nil {
				t.Fatal(err)
			}
			b.cmd.Wait()
			for _, p := range []*console{a, c} {
				p.expect(t, "MOCK_SEAT L1 guest=empty", "revision=3")
			}
			a.expect(t, "MOCK_MIC Q1 L1 ENDED", "DEPARTED")
			for _, p := range []*console{a, c} {
				p.expect(t, "SNAPSHOT", "count=2")
			}
			applyMic(t, a, c, "Q3", "C")
			approveMic(t, a, c, "Q3")
			for _, p := range []*console{a, c} {
				p.expect(t, "MOCK_MIC Q3 L1 ACTIVE")
				p.expect(t, "MOCK_SEAT L1 guest=C", "revision=4")
			}
			b = startConsole(t, ctx, url, secondToken)
			b.send(t, "join 1001")
			b.expect(t, "JOINED", "mock_seat=C")
			expectGrant(t, b, "W1", "L1", "2")
			for _, p := range []*console{a, c} {
				p.expect(t, "SNAPSHOT", "count=3")
			}
			b.send(t, "mic-apply L1")
			b.expect(t, "REJECTED MIC_FULL")
			c.send(t, "mic-leave L1 Q3")
			for _, p := range []*console{a, b, c} {
				p.expect(t, "MOCK_SEAT L1 guest=empty", "revision=5")
			}
			for _, p := range []*console{a, c} {
				p.expect(t, "MOCK_MIC Q3 L1 ENDED", "LEFT")
			}
			applyMic(t, a, b, "Q4", "B")
			a.send(t, "mic-reject L1 Q4")
			for _, p := range []*console{a, b} {
				p.expect(t, "MOCK_MIC Q4 L1 ENDED", "REJECTED")
			}
			stopFirst(t, a, b, "revision=3")
			c.expect(t, "LIVE id=L1 phase=ENDED")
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
			a.send(t, "mic-status Q3")
			a.expect(t, "MOCK_MIC Q3 L1 ENDED", "revoke=SUCCEEDED")
			c.quit(t)
			a.expect(t, "SNAPSHOT", "count=2")
			b.expect(t, "SNAPSHOT", "count=2")
			b.quit(t)
			a.expect(t, "SNAPSHOT", "count=1")
			a.quit(t)
		})
	}
}

func TestMicFaultsAC13AC14AC19AC30(t *testing.T) {
	for _, mode := range []string{"deny-grant", "hold-grant", "deny-revoke", "hold-revoke"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(t.Context(), 32*time.Second)
			defer cancel()
			_, a, b, stop := startMic(t, ctx, mode, "path", false)
			defer stop()
			applyMic(t, a, b, "Q1", "B")
			approveMic(t, a, b, "Q1")
			switch mode {
			case "deny-grant", "hold-grant":
				want := "MIC_DENIED"
				if mode == "hold-grant" {
					want = "MIC_TIMEOUT"
				}
				for _, p := range []*console{a, b} {
					p.expect(t, "MOCK_MIC Q1 L1 ENDED", want)
				}
			default:
				for _, p := range []*console{a, b} {
					p.expect(t, "MOCK_MIC Q1 L1 ACTIVE")
					p.expect(t, "MOCK_SEAT L1 guest=B")
				}
				a.send(t, "mic-leave L1 Q1")
				for _, p := range []*console{a, b} {
					p.expect(t, "MOCK_SEAT L1 guest=empty")
					p.expect(t, "MOCK_MIC Q1 L1 ENDED", "REMOVED")
				}
				want := "revoke=FAILED"
				if mode == "hold-revoke" {
					b.expect(t, "PONG ping-1")
					b.expect(t, "PONG ping-2")
					want = "revoke=PENDING"
				}
				b.send(t, "mic-status Q1")
				b.expect(t, "MOCK_MIC Q1 L1 ENDED", want)
			}
			b.send(t, "watch-status W1")
			b.expect(t, "WATCH W1 L1 GRANTED", "revoke=NONE")
			applyMic(t, a, b, "Q2", "B")
			b.send(t, "mic-leave L1 Q2")
			for _, p := range []*console{a, b} {
				p.expect(t, "MOCK_MIC Q2 L1 ENDED", "WITHDRAWN")
			}
			b.quit(t)
			a.expect(t, "SNAPSHOT", "count=1")
			a.quit(t)
		})
	}
}
