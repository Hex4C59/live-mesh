//go:build rtc_it

package media

import (
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	. "github.com/Hex4C59/live-mesh/server/internal/processtest"
)

// Both media endpoints are the product Windows executable. No test peer obtains
// either private grant, and evidence consists only of decoded/rendered counters.
func TestStreamRelayWindowsRTCVideoAudioAC158(t *testing.T) {
	relay, ctx, wsURL, stop := startRTCBackend(t)
	host := StartConsole(t, ctx, wsURL, TestToken, "--auto-access", "--auto-rtc", "--headless")
	guest := StartConsole(t, ctx, wsURL, SecondToken, "--auto-access", "--auto-rtc", "--headless", "--video", "synthetic", "--audio", "synthetic")

	keepPlaying := false
	wait := func(p *Console, deadline time.Time, label string, match func(string) bool) string {
		t.Helper()
		timer := time.NewTimer(time.Until(deadline))
		defer timer.Stop()
		for {
			select {
			case line, ok := <-p.Lines:
				if !ok {
					t.Fatalf("client exited waiting for %s", label)
				}
				relay.checkLogs(t, line)
				if ContainsAccess(line) || strings.Contains(line, TestToken) || strings.Contains(line, SecondToken) {
					t.Fatal("credential in Windows client output")
				}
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
		if err := p.Cmd.Wait(); err != nil {
			t.Fatal(err)
		}
	}
	relay.checkLogs(t, host.Stderr.String(), guest.Stderr.String(), stop())
}
