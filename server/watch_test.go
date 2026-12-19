//go:build sessiontest

package main

import (
	"context"
	"strings"
	"testing"
	"time"
)

func expectGrant(t *testing.T, b *console, id, live, generation string) {
	t.Helper()
	action := "REQUESTING"
	if generation != "1" {
		action = "RENEWING"
	}
	prefix := "WATCH " + id + " " + live + " "
	b.expect(t, prefix+action, "generation="+generation)
	b.expect(t, prefix+"GRANTED", "generation="+generation)
}

func startWatching(t *testing.T, ctx context.Context, format, mode string) (string, *console, *console, func() string) {
	t.Helper()
	url, stop := startServer(t, ctx, "-mock-address", format, "-mock-media", mode)
	a := startConsole(t, ctx, url, testToken)
	a.send(t, "join 1001")
	a.expect(t, "JOINED room-1", "self=A")
	a.send(t, "start")
	a.expect(t, "OP start L1 P1 PROCESSING")
	a.expect(t, "LIVE id=L1 phase=PREPARING")
	a.expect(t, "MOCK_ACCESS_GRANTED")
	a.expect(t, "LIVE id=L1 phase=LIVE")
	b := startConsole(t, ctx, url, secondToken)
	b.send(t, "join 1001")
	b.expect(t, "JOINED room-1", "self=B", "id=L1 phase=LIVE")
	a.expect(t, "SNAPSHOT", "count=2")
	return url, a, b, stop
}

func TestWatchReentryAC03AC08AC10AC11AC13AC20(t *testing.T) {
	for _, format := range []string{"path", "query"} {
		for _, mode := range []string{"leave", "quit", "recover", "expired", "stopped"} {
			t.Run(format+"/"+mode, func(t *testing.T) {
				t.Parallel()
				ctx, cancel := context.WithTimeout(t.Context(), 35*time.Second)
				defer cancel()
				url, a, b, stop := startWatching(t, ctx, format, "normal")
				defer stop()
				expectGrant(t, b, "W1", "L1", "1")
				switch mode {
				case "leave":
					b.send(t, "leave 1001")
					b.expect(t, "LEFT room-2")
				case "quit":
					b.quit(t)
				default:
					if err := b.cmd.Process.Kill(); err != nil {
						t.Fatal(err)
					}
					b.cmd.Wait()
				}
				a.expect(t, "SNAPSHOT", "count=1")
				if mode == "stopped" {
					a.send(t, "stop L1")
					a.expect(t, "OP stop L1 S1 ")
					a.expect(t, "LIVE id=L1 phase=ENDED")
				}
				if mode != "leave" {
					b = startConsole(t, ctx, url, secondToken)
				}
				if mode == "expired" {
					b.expect(t, "PONG ping-1")
					b.expect(t, "PONG ping-2")
				}
				b.send(t, "join 1001")
				b.expect(t, "JOINED ", "count=2")
				a.expect(t, "SNAPSHOT", "count=2")
				state := "EXPIRED"
				switch mode {
				case "recover":
					expectGrant(t, b, "W1", "L1", "2")
					state = "GRANTED"
				case "stopped":
				default:
					expectGrant(t, b, "W2", "L1", "1")
				}
				b.send(t, "watch-status W1")
				result := "SUCCEEDED"
				if mode == "recover" {
					result = "NONE"
				}
				b.expect(t, "WATCH W1 L1 "+state, "revoke="+result)
				b.quit(t)
				a.expect(t, "SNAPSHOT", "count=1")
				a.quit(t)
			})
		}
	}
}

func containsAccess(line string) bool {
	return strings.Contains(line, "mock://") || strings.Contains(line, "mock-access-") || strings.Contains(line, "ticket=")
}

func TestWatchFaultsAC06AC14AC18AC20AC23(t *testing.T) {
	for _, format := range []string{"path", "query"} {
		for _, mode := range []string{"deny-watch", "deny-revoke", "hold-revoke"} {
			t.Run(format+"/"+mode, func(t *testing.T) {
				t.Parallel()
				ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
				defer cancel()
				_, a, b, stop := startWatching(t, ctx, format, mode)
				defer stop()
				for _, n := range []string{"1", "2"} {
					if n == "2" {
						a.send(t, "start")
						a.expect(t, "OP start L2 P2")
						for _, p := range []*console{a, b} {
							p.expect(t, "LIVE id=L2 phase=PREPARING")
						}
						a.expect(t, "MOCK_ACCESS_GRANTED")
						for _, p := range []*console{a, b} {
							p.expect(t, "LIVE id=L2 phase=LIVE")
						}
					}
					if mode == "deny-watch" {
						b.expect(t, "WATCH W"+n+" L"+n+" REQUESTING")
						b.expect(t, "WATCH W"+n+" L"+n+" FAILED", "WATCH_DENIED")
					} else {
						expectGrant(t, b, "W"+n, "L"+n, "1")
					}
					if n == "1" {
						a.send(t, "watch-status W1")
						a.expect(t, "REJECTED WATCH_NOT_FOUND")
						stopFirst(t, a, b, "revision=3")
					}
				}
				if mode == "hold-revoke" {
					b.expect(t, "PONG ping-1")
					b.expect(t, "PONG ping-2")
				}
				b.send(t, "watch-status W1")
				switch mode {
				case "deny-watch":
					b.expect(t, "WATCH W1 L1 FAILED", "WATCH_DENIED", "revoke=NONE")
				case "hold-revoke":
					b.expect(t, "WATCH W1 L1 EXPIRED", "revoke=PENDING")
				case "deny-revoke":
					b.expect(t, "WATCH W1 L1 EXPIRED", "revoke=FAILED", "REVOKE_DENIED")
				}
				b.send(t, "watch-status W2")
				if mode == "deny-watch" {
					b.expect(t, "WATCH W2 L2 FAILED", "WATCH_DENIED")
				} else {
					b.expect(t, "WATCH W2 L2 GRANTED", "revoke=NONE")
				}
				b.quit(t)
				a.expect(t, "SNAPSHOT", "count=1")
				a.quit(t)
			})
		}
	}
}
