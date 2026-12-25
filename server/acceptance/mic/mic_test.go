//go:build sessiontest

package mic

import (
	"context"
	. "github.com/Hex4C59/live-mesh/server/internal/processtest"
	"testing"
	"time"
)

func TestMicCommandAC03(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 18*time.Second)
	defer cancel()
	_, a, b, stop := StartWatching(t, ctx, "path", "normal")
	defer stop()
	ExpectGrant(t, b, "W1", "L1", "1")
	b.Send(t, "mic-apply L1")
	b.Expect(t, "REJECTED RTC_UNSUPPORTED")
	b.Send(t, "mic-approve L1")
	b.Expect(t, "COMMANDS", "mic-approve")
	b.Send(t, "watch-status W1")
	b.Expect(t, "WATCH W1 L1 GRANTED", "revoke=NONE")
	b.Quit(t)
	a.Expect(t, "SNAPSHOT", "count=1")
	a.Quit(t)
}

func TestMicThreeWindowsAC10AC16AC18AC23AC29(t *testing.T) {
	for _, format := range []string{"path", "query"} {
		t.Run(format, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
			defer cancel()
			url, a, b, stop := StartMic(t, ctx, "normal", format, true)
			defer stop()
			c := StartConsole(t, ctx, url, ThirdToken)
			c.Send(t, "join 1001")
			c.Expect(t, "JOINED", "self=C", "mock_seat=empty")
			ExpectGrant(t, c, "W2", "L1", "1")
			for _, p := range []*Console{a, b} {
				p.Expect(t, "SNAPSHOT", "count=3")
			}
			ApplyMic(t, a, b, "Q1", "B")
			ApplyMic(t, a, c, "Q2", "C")
			ApproveMic(t, a, b, "Q1")
			for _, p := range []*Console{a, b} {
				p.Expect(t, "MOCK_MIC Q1 L1 ACTIVE")
			}
			for _, p := range []*Console{a, b, c} {
				p.Expect(t, "MOCK_SEAT L1 guest=B", "revision=2")
			}
			a.Send(t, "mic-approve L1 Q2")
			for _, p := range []*Console{a, c} {
				p.Expect(t, "MOCK_MIC Q2 L1 ENDED", "MIC_FULL")
			}
			c.Send(t, "mic-status Q1")
			c.Expect(t, "REJECTED MIC_NOT_FOUND")
			c.Send(t, "watch-status W2")
			c.Expect(t, "WATCH W2 L1 GRANTED")
			if err := b.Cmd.Process.Kill(); err != nil {
				t.Fatal(err)
			}
			b.Cmd.Wait()
			for _, p := range []*Console{a, c} {
				p.Expect(t, "MOCK_SEAT L1 guest=empty", "revision=3")
			}
			a.Expect(t, "MOCK_MIC Q1 L1 ENDED", "DEPARTED")
			for _, p := range []*Console{a, c} {
				p.Expect(t, "SNAPSHOT", "count=2")
			}
			ApplyMic(t, a, c, "Q3", "C")
			ApproveMic(t, a, c, "Q3")
			for _, p := range []*Console{a, c} {
				p.Expect(t, "MOCK_MIC Q3 L1 ACTIVE")
				p.Expect(t, "MOCK_SEAT L1 guest=C", "revision=4")
			}
			b = StartConsole(t, ctx, url, SecondToken)
			b.Send(t, "join 1001")
			b.Expect(t, "JOINED", "mock_seat=C")
			ExpectGrant(t, b, "W1", "L1", "2")
			for _, p := range []*Console{a, c} {
				p.Expect(t, "SNAPSHOT", "count=3")
			}
			b.Send(t, "mic-apply L1")
			b.Expect(t, "REJECTED MIC_FULL")
			c.Send(t, "mic-leave L1 Q3")
			for _, p := range []*Console{a, b, c} {
				p.Expect(t, "MOCK_SEAT L1 guest=empty", "revision=5")
			}
			for _, p := range []*Console{a, c} {
				p.Expect(t, "MOCK_MIC Q3 L1 ENDED", "LEFT")
			}
			ApplyMic(t, a, b, "Q4", "B")
			a.Send(t, "mic-reject L1 Q4")
			for _, p := range []*Console{a, b} {
				p.Expect(t, "MOCK_MIC Q4 L1 ENDED", "REJECTED")
			}
			StopFirst(t, a, b, "revision=3")
			c.Expect(t, "LIVE id=L1 phase=ENDED")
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
			a.Send(t, "mic-status Q3")
			a.Expect(t, "MOCK_MIC Q3 L1 ENDED", "revoke=SUCCEEDED")
			c.Quit(t)
			a.Expect(t, "SNAPSHOT", "count=2")
			b.Expect(t, "SNAPSHOT", "count=2")
			b.Quit(t)
			a.Expect(t, "SNAPSHOT", "count=1")
			a.Quit(t)
		})
	}
}

func TestMicFaultsAC13AC14AC19AC30(t *testing.T) {
	for _, mode := range []string{"deny-grant", "hold-grant", "deny-revoke", "hold-revoke"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(t.Context(), 32*time.Second)
			defer cancel()
			_, a, b, stop := StartMic(t, ctx, mode, "path", false)
			defer stop()
			ApplyMic(t, a, b, "Q1", "B")
			ApproveMic(t, a, b, "Q1")
			switch mode {
			case "deny-grant", "hold-grant":
				want := "MIC_DENIED"
				if mode == "hold-grant" {
					want = "MIC_TIMEOUT"
				}
				for _, p := range []*Console{a, b} {
					p.Expect(t, "MOCK_MIC Q1 L1 ENDED", want)
				}
			default:
				for _, p := range []*Console{a, b} {
					p.Expect(t, "MOCK_MIC Q1 L1 ACTIVE")
					p.Expect(t, "MOCK_SEAT L1 guest=B")
				}
				a.Send(t, "mic-leave L1 Q1")
				for _, p := range []*Console{a, b} {
					p.Expect(t, "MOCK_SEAT L1 guest=empty")
					p.Expect(t, "MOCK_MIC Q1 L1 ENDED", "REMOVED")
				}
				want := "revoke=FAILED"
				if mode == "hold-revoke" {
					b.Expect(t, "PONG ping-1")
					b.Expect(t, "PONG ping-2")
					want = "revoke=PENDING"
				}
				b.Send(t, "mic-status Q1")
				b.Expect(t, "MOCK_MIC Q1 L1 ENDED", want)
			}
			b.Send(t, "watch-status W1")
			b.Expect(t, "WATCH W1 L1 GRANTED", "revoke=NONE")
			ApplyMic(t, a, b, "Q2", "B")
			b.Send(t, "mic-leave L1 Q2")
			for _, p := range []*Console{a, b} {
				p.Expect(t, "MOCK_MIC Q2 L1 ENDED", "WITHDRAWN")
			}
			b.Quit(t)
			a.Expect(t, "SNAPSHOT", "count=1")
			a.Quit(t)
		})
	}
}
