//go:build sessiontest

package live

import (
	"context"
	. "github.com/Hex4C59/live-mesh/server/internal/processtest"
	"testing"
	"time"
)

func TestWatchReentryAC03AC08AC10AC11AC13AC20(t *testing.T) {
	for _, format := range []string{"path", "query"} {
		for _, mode := range []string{"leave", "quit", "recover", "expired", "stopped"} {
			t.Run(format+"/"+mode, func(t *testing.T) {
				t.Parallel()
				ctx, cancel := context.WithTimeout(t.Context(), 35*time.Second)
				defer cancel()
				url, a, b, stop := StartWatching(t, ctx, format, "normal")
				defer stop()
				ExpectGrant(t, b, "W1", "L1", "1")
				switch mode {
				case "leave":
					b.Send(t, "leave 1001")
					b.Expect(t, "LEFT room-2")
				case "quit":
					b.Quit(t)
				default:
					if err := b.Cmd.Process.Kill(); err != nil {
						t.Fatal(err)
					}
					b.Cmd.Wait()
				}
				a.Expect(t, "SNAPSHOT", "count=1")
				if mode == "stopped" {
					a.Send(t, "stop L1")
					a.Expect(t, "OP stop L1 S1 ")
					a.Expect(t, "LIVE id=L1 phase=ENDED")
				}
				if mode != "leave" {
					b = StartConsole(t, ctx, url, SecondToken)
				}
				if mode == "expired" {
					b.Expect(t, "PONG ping-1")
					b.Expect(t, "PONG ping-2")
				}
				b.Send(t, "join 1001")
				b.Expect(t, "JOINED ", "count=2")
				a.Expect(t, "SNAPSHOT", "count=2")
				state := "EXPIRED"
				switch mode {
				case "recover":
					ExpectGrant(t, b, "W1", "L1", "2")
					state = "GRANTED"
				case "stopped":
				default:
					ExpectGrant(t, b, "W2", "L1", "1")
				}
				b.Send(t, "watch-status W1")
				result := "SUCCEEDED"
				if mode == "recover" {
					result = "NONE"
				}
				b.Expect(t, "WATCH W1 L1 "+state, "revoke="+result)
				b.Quit(t)
				a.Expect(t, "SNAPSHOT", "count=1")
				a.Quit(t)
			})
		}
	}
}

func TestWatchFaultsAC06AC14AC18AC20AC23(t *testing.T) {
	for _, format := range []string{"path", "query"} {
		for _, mode := range []string{"deny-watch", "deny-revoke", "hold-revoke"} {
			t.Run(format+"/"+mode, func(t *testing.T) {
				t.Parallel()
				ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
				defer cancel()
				_, a, b, stop := StartWatching(t, ctx, format, mode)
				defer stop()
				for _, n := range []string{"1", "2"} {
					if n == "2" {
						a.Send(t, "start")
						a.Expect(t, "OP start L2 P2")
						for _, p := range []*Console{a, b} {
							p.Expect(t, "LIVE id=L2 phase=PREPARING")
						}
						a.Expect(t, "ACCESS_GRANTED")
						for _, p := range []*Console{a, b} {
							p.Expect(t, "LIVE id=L2 phase=LIVE")
						}
					}
					if mode == "deny-watch" {
						b.Expect(t, "WATCH W"+n+" L"+n+" REQUESTING")
						b.Expect(t, "WATCH W"+n+" L"+n+" FAILED", "WATCH_DENIED")
					} else {
						ExpectGrant(t, b, "W"+n, "L"+n, "1")
					}
					if n == "1" {
						a.Send(t, "watch-status W1")
						a.Expect(t, "REJECTED WATCH_NOT_FOUND")
						StopFirst(t, a, b, "revision=3")
					}
				}
				if mode == "hold-revoke" {
					b.Expect(t, "PONG ping-1")
					b.Expect(t, "PONG ping-2")
				}
				b.Send(t, "watch-status W1")
				switch mode {
				case "deny-watch":
					b.Expect(t, "WATCH W1 L1 FAILED", "WATCH_DENIED", "revoke=NONE")
				case "hold-revoke":
					b.Expect(t, "WATCH W1 L1 EXPIRED", "revoke=PENDING")
				case "deny-revoke":
					b.Expect(t, "WATCH W1 L1 EXPIRED", "revoke=FAILED", "REVOKE_DENIED")
				}
				b.Send(t, "watch-status W2")
				if mode == "deny-watch" {
					b.Expect(t, "WATCH W2 L2 FAILED", "WATCH_DENIED")
				} else {
					b.Expect(t, "WATCH W2 L2 GRANTED", "revoke=NONE")
				}
				b.Quit(t)
				a.Expect(t, "SNAPSHOT", "count=1")
				a.Quit(t)
			})
		}
	}
}
