//go:build rtc_it

package media

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	. "github.com/Hex4C59/live-mesh/server/internal/processtest"
)

// Both media endpoints are the product Windows executable. No test peer obtains
// either private grant, and evidence consists only of decoded/rendered counters.
func TestStreamRelayWindowsRTCVideoAudioAC158(t *testing.T) {
	relay, ctx, wsURL, stop := startRTCBackend(t)
	runWindowsRTCVideoAudio(t, relay, ctx, wsURL, nil, nil)
	relay.checkLogs(t, stop())
}

// Both consoles are drained continuously, including during long measurements or
// when waiting on only one of the processes. No raw line is logged before
// verifying it is free of credentials. Keep a bounded transcript per process;
// overflow fails the test but does not stop draining the pipe.
const rtcConsoleLineLimit = 4096

type rtcConsoleCapture struct {
	mu      sync.Mutex
	lines   []string
	changed chan struct{}
	closed  bool
	leaked  bool
	full    bool
}

func captureRTCConsole(relay *rtcRelay, console *Console) *rtcConsoleCapture {
	c := &rtcConsoleCapture{changed: make(chan struct{})}
	go func() {
		for line := range console.Lines {
			c.mu.Lock()
			if rtcOutputContainsSecret(relay, line) {
				c.leaked = true
			} else if len(c.lines) < rtcConsoleLineLimit {
				c.lines = append(c.lines, line)
			} else {
				c.full = true
			}
			close(c.changed)
			c.changed = make(chan struct{})
			c.mu.Unlock()
		}
		c.mu.Lock()
		c.closed = true
		close(c.changed)
		c.mu.Unlock()
	}()
	return c
}

func rtcOutputContainsSecret(relay *rtcRelay, line string) bool {
	return ContainsAccess(line) || strings.Contains(line, relay.token) || strings.Contains(line, "subscribe_access") ||
		strings.Contains(line, TestToken) || strings.Contains(line, SecondToken) || strings.Contains(line, ThirdToken)
}

func runWindowsRTCVideoAudio(t *testing.T, relay *rtcRelay, ctx context.Context, wsURL string,
	guestOptions []string, onApproved func(host, guest *rtcConsoleCapture)) {
	t.Helper()
	host := StartConsole(t, ctx, wsURL, TestToken, "--auto-access", "--auto-rtc", "--headless")
	hostCapture := captureRTCConsole(relay, host)
	video := "synthetic"
	if onApproved != nil {
		// AC-167 needs repeatable moving detail to exercise the codec's rate control.
		video = "synthetic:motion"
	}
	guest := StartConsole(t, ctx, wsURL, SecondToken, append([]string{"--auto-access", "--auto-rtc", "--headless", "--video", video, "--audio", "synthetic"}, guestOptions...)...)
	guestCapture := captureRTCConsole(relay, guest)
	captures := map[*Console]*rtcConsoleCapture{host: hostCapture, guest: guestCapture}
	cursors := make(map[*Console]int)
	keepPlaying := false
	wait := func(p *Console, deadline time.Time, label string, match func(string) bool) string {
		t.Helper()
		capture := captures[p]
		timer := time.NewTimer(time.Until(deadline))
		defer timer.Stop()
		for {
			capture.mu.Lock()
			lines, changed, closed, leaked, full := capture.lines[cursors[p]:], capture.changed, capture.closed, capture.leaked, capture.full
			capture.mu.Unlock()
			if leaked {
				t.Fatal("credential in Windows client output")
			}
			if full {
				t.Fatal("too many Windows client console lines")
			}
			for _, line := range lines {
				cursors[p]++
				if keepPlaying && p == guest && (strings.HasPrefix(line, "MEDIA_PLAY_STOP ") || strings.HasPrefix(line, "PLAY_CLOSED")) {
					t.Fatalf("HTTP-FLV playback stopped before the live ended while waiting for %s", label)
				}
				if match(line) {
					if time.Now().After(deadline) {
						t.Fatalf("received %s after its deadline", label)
					}
					return line
				}
				if strings.HasPrefix(line, "RTC_STOP ") || strings.HasPrefix(line, "RTC_REJECTED ") {
					t.Fatalf("unexpected RTC termination while waiting for %s: %s", label, line)
				}
				if strings.HasPrefix(line, "REJECTED ") || strings.HasPrefix(line, "RECONNECTING ") {
					t.Fatalf("control session failed while waiting for %s", label)
				}
			}
			if closed {
				t.Fatalf("client exited waiting for %s", label)
			}
			select {
			case <-changed:
			case <-timer.C:
				t.Fatalf("timed out waiting for %s", label)
			}
		}
	}
	prefix := func(p *Console, deadline time.Time, want string) string {
		t.Helper()
		return wait(p, deadline, want, func(line string) bool { return strings.HasPrefix(line, want) })
	}
	next := func(p *Console, want string) string {
		t.Helper()
		return prefix(p, time.Now().Add(12*time.Second), want)
	}
	number := func(line, field string) int64 {
		t.Helper()
		for _, part := range strings.Fields(line) {
			if value, found := strings.CutPrefix(part, field+"="); found {
				n, err := strconv.ParseInt(value, 10, 64)
				if err == nil {
					return n
				}
			}
		}
		t.Fatalf("missing numeric field %s", field)
		return 0
	}
	play := func(previous int64) int64 {
		t.Helper()
		line := wait(guest, time.Now().Add(8*time.Second), "growing HTTP-FLV playback", func(line string) bool {
			return strings.HasPrefix(line, "PLAY_STATS ") && number(line, "connected") == 1 && number(line, "vren") > previous
		})
		return number(line, "vren")
	}

	host.Send(t, "join 1001")
	next(host, "JOINED")
	host.Send(t, "start")
	next(host, "LIVE id=L1 phase=LIVE")
	guest.Send(t, "join 1001")
	next(guest, "JOINED")
	before := play(0)
	keepPlaying = true

	type sample struct{ video, pcm int64 }
	listenStats := func(gen int, deadline time.Time, prior sample) sample {
		t.Helper()
		line := wait(host, deadline, fmt.Sprintf("host RTC media generation %d", gen), func(line string) bool {
			return strings.HasPrefix(line, fmt.Sprintf("RTC_STATS role=listen gen=%d ", gen)) &&
				number(line, "vren") > prior.video && number(line, "pcm_non_silent") > prior.pcm
		})
		for _, name := range []string{"auth_to_udp_ms", "auth_to_frame_ms", "auth_to_pcm_ms", "auth_to_non_silent_pcm_ms"} {
			if n := number(line, name); n < 0 || n > 8000 {
				t.Fatalf("generation %d %s out of bounds: %d", gen, name, n)
			}
		}
		t.Log(line)
		return sample{number(line, "vren"), number(line, "pcm_non_silent")}
	}
	approve := func(app string, gen int) {
		t.Helper()
		guest.Send(t, "mic-apply L1")
		next(guest, "MOCK_MIC "+app+" L1 WAITING")
		next(host, "MOCK_MIC "+app+" L1 WAITING")
		deadline := time.Now().Add(8 * time.Second)
		host.Send(t, "mic-approve L1 "+app)
		prefix(host, deadline, fmt.Sprintf("RTC_READY role=listen gen=%d ", gen))
		prefix(guest, deadline, fmt.Sprintf("RTC_READY role=publish gen=%d ", gen))
		first := listenStats(gen, deadline, sample{})
		listenStats(gen, time.Now().Add(8*time.Second), first)
		publisher := wait(guest, time.Now().Add(8*time.Second), "guest video and audio sent", func(line string) bool {
			return strings.HasPrefix(line, fmt.Sprintf("RTC_STATS role=publish gen=%d ", gen)) &&
				number(line, "vsent") > 0 && number(line, "asent") > 0
		})
		t.Log(publisher)
	}
	stopped := func(gen int) {
		t.Helper()
		for _, c := range []struct {
			p    *Console
			role string
		}{{host, "listen"}, {guest, "publish"}} {
			line := next(c.p, fmt.Sprintf("RTC_STOP role=%s gen=%d ", c.role, gen))
			if !strings.Contains(line, " reason=CANCELLED ") || number(line, "vpool") != 0 || number(line, "apool") != 0 {
				t.Fatalf("generation %d %s did not cancel and release both pools", gen, c.role)
			}
			t.Log(line)
		}
	}

	approve("Q1", 1)
	if onApproved != nil {
		onApproved(captures[host], captures[guest])
	}
	guest.Send(t, "mic-leave L1 Q1")
	stopped(1)
	first := play(before)
	second := play(first)
	t.Logf("HTTP-FLV render count after mic leave: %d -> %d", first, second)
	guest.Send(t, "watch-status W1")
	next(guest, "WATCH W1 L1 GRANTED")
	approve("Q2", 2)
	keepPlaying = false
	host.Send(t, "stop L1")
	stopped(2)

	for _, p := range []*Console{guest, host} {
		p.Send(t, "quit")
		next(p, "CLOSED")
		// Drain and finish scanning the pipe before Cmd.Wait closes it.
		capture := captures[p]
		deadline := time.After(5 * time.Second)
		for {
			capture.mu.Lock()
			closed, changed, leaked, full := capture.closed, capture.changed, capture.leaked, capture.full
			capture.mu.Unlock()
			if leaked {
				t.Fatal("credential in Windows client output")
			}
			if full {
				t.Fatal("too many Windows client console lines")
			}
			if closed {
				break
			}
			select {
			case <-changed:
			case <-deadline:
				t.Fatal("Windows client did not close stdout after quit")
			}
		}
		if err := p.Cmd.Wait(); err != nil {
			t.Fatal(err)
		}
	}
	relay.checkLogs(t, host.Stderr.String(), guest.Stderr.String())
	if rtcOutputContainsSecret(relay, host.Stderr.String()) || rtcOutputContainsSecret(relay, guest.Stderr.String()) {
		t.Fatal("credential in Windows client stderr")
	}
}
