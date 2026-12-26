//go:build rtc_it

package media

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strings"
	"testing"
	"time"

	. "github.com/Hex4C59/live-mesh/server/internal/processtest"
)

// Every subtest uses a new StreamRelay, Go backend (isolated schema), and pair
// of product clients. AC-158's direct route remains a separate regression.
func TestStreamRelayWindowsRTCWeakNetworkAC167(t *testing.T) {
	t.Log("AC-167: headless loopback; synthetic:motion 640x360/30 fps, video 1500 kbps/GOP 2 s, AAC 96 kbps stereo; seed 43")
	logAC167Revisions(t)
	run := func(name string, measure func(*weakRTCRun)) {
		t.Run(name, func(t *testing.T) {
			var tool *rtcImpairment
			relay, ctx, wsURL, stop := startRTCBackendOn(t, 110*time.Second, func(relay *rtcRelay) string {
				tool = startRTCImpairment(t, relay)
				return tool.address
			})
			runWindowsRTCVideoAudio(t, relay, ctx, wsURL, []string{"--bitrate-kbps", "1500", "--gop-sec", "2"}, func(host, guest *rtcConsoleCapture) {
				w := &weakRTCRun{t: t, tool: tool, listen: weakRTCStream{capture: host, role: "listen"}, publish: weakRTCStream{capture: guest, role: "publish"}}
				// Fail fast on old telemetry, then establish both client streams.
				w.readThrough(time.Now().UnixMilli())
				measure(w)
			})
			tool.command(t, "quit")
			relay.checkLogs(t, stop())
		})
	}
	run("baseline", func(w *weakRTCRun) {
		stage, clock := w.tool.mode(w.t, "none")
		w.stable(8 * time.Second)
		anchor := w.readThrough(w.listen.last().at + 5000).listen
		end := w.readThrough(anchor.at + 30000)
		m := w.measure("baseline", anchor.at, end.listen.at, anchor.at, end.publish.at)
		s := w.tool.stats(w.t, stage)
		w.logInjection(s, clock)
		if s.Up.Forwarded == 0 || s.Down.Forwarded == 0 || s.Up.Received != s.Up.Forwarded || s.Down.Received != s.Down.Forwarded {
			w.t.Fatal("baseline tool did not pass all counted packets in both directions")
		}
		if m.avCount == 0 || !m.dualProgress || m.p95 > 80 {
			w.t.Fatalf("baseline: want P95 <=80 ms, samples and both tracks advancing throughout; got P95=%d ms, samples=%d, progress=%t", m.p95, m.avCount, m.dualProgress)
		}
	})
	for _, tier := range []struct {
		mode, direction string
		values          []int
	}{{"loss", "down", []int{1, 5, 10}}, {"jitter", "down", []int{20, 50, 100}}} {
		for _, value := range tier.values {
			run(fmt.Sprintf("%s-%s-%d", tier.mode, tier.direction, value), func(w *weakRTCRun) {
				w.stable(8 * time.Second)
				stage, clock := w.tool.mode(w.t, "%s %s %d", tier.mode, tier.direction, value)
				w.measureStage(tier.mode, stage, clock, 8*time.Second)
				clean, cleanClock, injected := w.clear(stage)
				w.logInjection(injected, clock)
				c := injected.counts(tier.direction)
				if (tier.mode == "loss" && c.Lost == 0) || (tier.mode == "jitter" && c.Delayed == 0) {
					w.t.Fatal("configured impairment did not affect any packets")
				}
				w.observeRecovery(clean, cleanClock, false)
			})
		}
	}
	for _, direction := range []string{"up", "down"} {
		run("single-video-drop-"+direction, func(w *weakRTCRun) {
			before := w.stable(8 * time.Second)
			stage, clock := w.tool.mode(w.t, "drop-video %s 1", direction)
			end := w.readThrough(stage.Start + clock.upper + 3000)
			clean, cleanClock, injected := w.clear(stage)
			w.measure("single-video-drop", before.listen.at, end.listen.at, before.publish.at, end.publish.at)
			w.logInjection(injected, clock)
			if injected.counts(direction).DroppedVideo != 1 || end.listen.n["nack"] <= before.listen.n["nack"] ||
				end.publish.n["rtx"] <= before.publish.n["rtx"] {
				w.t.Fatal("a single directed video drop must elicit a receive NACK and original-packet retransmission by publisher")
			}
			w.observeRecovery(clean, cleanClock, false)
		})
	}
	run("video-burst-pli", func(w *weakRTCRun) {
		before := w.stable(8 * time.Second)
		const packets = 60
		stage, clock := w.tool.mode(w.t, "drop-video down %d", packets)
		end := w.readThrough(stage.Start + clock.upper + 6000)
		clean, cleanClock, injected := w.clear(stage)
		w.measure("video-burst-pli", before.listen.at, end.listen.at, before.publish.at, end.publish.at)
		w.logInjection(injected, clock)
		if injected.Down.DroppedVideo != packets || end.listen.n["pli"] <= before.listen.n["pli"] ||
			end.publish.n["forced_idr"] <= before.publish.n["forced_idr"] {
			w.t.Fatal("video burst must trigger PLI and an actual publisher IDR")
		}
		w.observeRecovery(clean, cleanClock, false)
	})
	run("rate-and-release", (*weakRTCRun).rate)
	run("one-second-outage", func(w *weakRTCRun) {
		before := w.stable(8 * time.Second)
		stage, clock := w.tool.mode(w.t, "outage")
		if stage.Resume != stage.Start+1000 {
			w.t.Fatal("impairment tool did not schedule a one-second automatic release")
		}
		end := w.readThrough(stage.Resume + clock.upper + 4500)
		w.measure("outage and resume", before.listen.at, end.listen.at, before.publish.at, end.publish.at)
		s := w.tool.stats(w.t, stage)
		w.logInjection(s, clock)
		if s.Up.DroppedOutage == 0 || s.Down.DroppedOutage == 0 || s.Elapsed < 1000 {
			w.t.Fatal("one-second outage did not drop traffic in both directions")
		}
		w.observeRecovery(stage, clock, true)
	})
}

// Record source revisions without paths, refs or raw git output. Revisions
// describe the working trees, not binary provenance; the runner does the build.
func logAC167Revisions(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	for _, repo := range []struct {
		name string
		cmd  *exec.Cmd
	}{
		{"LiveMesh", exec.CommandContext(ctx, "git", "rev-parse", "HEAD")},
		{"StreamRelay", exec.CommandContext(ctx, "wsl", "--cd", os.Getenv("LIVEMESH_SR_WSL_DIR"), "-e", "git", "rev-parse", "HEAD")},
	} {
		repo.cmd.Env = ChildEnv()
		repo.cmd.WaitDelay = time.Second
		out, err := repo.cmd.Output()
		revision := strings.TrimSpace(string(out))
		if err != nil || len(revision) != 40 || strings.Trim(revision, "0123456789abcdef") != "" {
			revision = "unavailable"
		}
		t.Logf("%s source HEAD=%s (may include uncommitted changes)", repo.name, revision)
	}
}

type weakRTCStream struct {
	capture *rtcConsoleCapture
	role    string
	cursor  int
	reports []weakRTCStats
}

func (s *weakRTCStream) last() weakRTCStats {
	if len(s.reports) == 0 {
		return weakRTCStats{}
	}
	return s.reports[len(s.reports)-1]
}

func (s *weakRTCStream) collect(t *testing.T) {
	t.Helper()
	c := s.capture
	c.mu.Lock()
	lines, closed, leaked, full := c.lines[s.cursor:], c.closed, c.leaked, c.full
	s.cursor = len(c.lines)
	c.mu.Unlock()
	if leaked {
		t.Fatal("credential in Windows client output")
	}
	if full {
		t.Fatal("too many Windows client console lines")
	}
	if closed {
		t.Fatalf("%s client exited while sampling", s.role)
	}
	for _, line := range lines {
		switch {
		case strings.HasPrefix(line, "RTC_STATS "):
			r, err := parseWeakRTCStats(line)
			if err != nil {
				t.Fatalf("%s: %v", s.role, err)
			}
			if r.role != s.role || r.gen != 1 {
				t.Fatalf("unexpected %s RTC worker generation or role", s.role)
			}
			if err := checkWeakRTCStatsOrder(s.last(), r); err != nil {
				t.Fatalf("%s: %v", s.role, err)
			}
			s.reports = append(s.reports, r)
		case strings.HasPrefix(line, "REJECTED "), strings.HasPrefix(line, "RECONNECTING "),
			strings.HasPrefix(line, "RTC_STOP "), strings.HasPrefix(line, "RTC_REJECTED "),
			strings.HasPrefix(line, "MEDIA_PLAY_STOP "), strings.HasPrefix(line, "PLAY_CLOSED"):
			t.Fatalf("%s client stopped media or lost signaling during weak-network sampling", s.role)
		}
	}
}

func (s *weakRTCStream) atOrAfter(at int64) weakRTCStats {
	i := sort.Search(len(s.reports), func(i int) bool { return s.reports[i].at >= at })
	if i == len(s.reports) {
		return weakRTCStats{}
	}
	return s.reports[i]
}

type weakRTCPair struct{ listen, publish weakRTCStats }

type weakRTCRun struct {
	t               *testing.T
	tool            *rtcImpairment
	listen, publish weakRTCStream
}

func (w *weakRTCRun) readThrough(at int64) weakRTCPair {
	w.t.Helper()
	deadline := time.Now().Add(time.Duration(max(0, at-time.Now().UnixMilli()))*time.Millisecond + 4*time.Second)
	tick := time.NewTicker(25 * time.Millisecond)
	defer tick.Stop()
	for {
		w.listen.collect(w.t)
		w.publish.collect(w.t)
		if w.listen.last().at >= at && w.publish.last().at >= at {
			return weakRTCPair{w.listen.atOrAfter(at), w.publish.atOrAfter(at)}
		}
		if time.Now().After(deadline) {
			w.t.Fatal("timed out waiting for millisecond RTC_STATS from both clients")
		}
		<-tick.C
	}
}

func (w *weakRTCRun) stable(timeout time.Duration) weakRTCPair {
	w.t.Helper()
	deadline := time.Now().Add(timeout).UnixMilli()
	pair := w.readThrough(time.Now().UnixMilli())
	for pair.listen.at <= deadline {
		if start := pair.listen.n["continuous_ms"]; start > 0 && pair.listen.at-start >= 500 && len(pair.listen.av) != 0 &&
			pair.listen.n["sr"] > 0 && pair.publish.n["rr"] > 0 {
			return pair
		}
		pair = w.readThrough(pair.listen.at + 1)
	}
	w.t.Fatal("clean stage did not reach simultaneous real audio/video playback and RTCP reporting")
	return weakRTCPair{}
}

func (w *weakRTCRun) clear(stage rtcImpairmentStage) (rtcImpairmentStage, rtcClockOffset, rtcImpairmentStage) {
	w.t.Helper()
	reply, clock := w.tool.command(w.t, "mode none")
	if !reply.Previous.samePhase(stage) {
		w.t.Fatal("cleared an unexpected impairment phase")
	}
	return reply.Current, clock, *reply.Previous
}

func (w *weakRTCRun) logInjection(s rtcImpairmentStage, clock rtcClockOffset) {
	w.t.Helper()
	w.t.Logf("tool mode=%s direction=%s value=%g elapsed_ms=%d wsl_start_ms=%d wsl_end_ms=%d win_minus_wsl_ms=%d bounds=[%d,%d] up=%+v down=%+v",
		s.Mode, s.Direction, s.Value, s.Elapsed, s.Start, s.End, (clock.lower+clock.upper)/2, clock.lower, clock.upper, s.Up, s.Down)
}

func (w *weakRTCRun) observeRecovery(stage rtcImpairmentStage, clock rtcClockOffset, requireOutage bool) {
	w.t.Helper()
	resume := stage.Start
	if requireOutage {
		resume = stage.Resume
	}
	earliest, latest := resume+clock.lower, resume+clock.upper
	w.readThrough(latest + 4500) // includes the 500 ms proof and next 1 s report
	var before weakRTCStats
	for _, report := range w.listen.reports {
		if report.at < earliest {
			before = report
		}
	}
	if before.at == 0 {
		w.t.Fatal("no listener sample before the recovery event")
	}
	for _, report := range w.listen.reports {
		if !requireOutage && report.at >= latest+500 && report.n["continuous_ms"] > 0 && report.n["continuous_ms"] < earliest &&
			report.n["vren"] > before.n["vren"] && report.n["played"] > before.n["played"] {
			w.t.Logf("recovery after %s: continuous real audio/video preserved across switch", stage.Mode)
			return
		}
		if recovery, ok := weakRTCRecovery(report, before, earliest, latest); ok {
			w.t.Logf("recovery after %s: continuous_ms=%d report_ms=%d start_upper_bound_ms=%d", stage.Mode, report.n["continuous_ms"], report.at, recovery)
			if requireOutage && recovery > 2000 {
				w.t.Fatalf("outage recovery exceeded 2000 ms: conservative upper bound %d ms", recovery)
			}
			return
		}
	}
	w.t.Logf("recovery after %s: no newly started >=500 ms joint interval within observation", stage.Mode)
	if requireOutage {
		w.t.Fatal("outage did not yield a new continuous interval of real audio/video")
	}
}

type weakRTCMeasurement struct {
	p95, avCount           int64
	dualProgress           bool
	target, applied, video int64
}

// Measure complete report windows, excluding the report at the phase anchor:
// its histogram and window peaks can include packets from the previous phase.
func (w *weakRTCRun) measureStage(label string, s rtcImpairmentStage, clock rtcClockOffset, duration time.Duration) weakRTCMeasurement {
	w.t.Helper()
	anchor := w.readThrough(s.Start + clock.upper)
	end := w.readThrough(max(anchor.listen.at, anchor.publish.at) + duration.Milliseconds())
	return w.measure(label, anchor.listen.at, end.listen.at, anchor.publish.at, end.publish.at)
}

func (w *weakRTCRun) measure(label string, lStart, lEnd, pStart, pEnd int64) weakRTCMeasurement {
	w.t.Helper()
	l0, p0 := w.listen.atOrAfter(lStart), w.publish.atOrAfter(pStart)
	l1, p1 := w.listen.atOrAfter(lEnd), w.publish.atOrAfter(pEnd)
	if l1.at <= l0.at || p1.at <= p0.at {
		w.t.Fatal("no complete RTC_STATS window for measurement")
	}
	m := weakRTCMeasurement{dualProgress: true}
	hist := make(map[int64]int64)
	prev := l0
	var queuePeak, vgap, agap, buffer int64
	for _, r := range w.listen.reports {
		if r.at <= l0.at || r.at > l1.at {
			continue
		}
		m.dualProgress = m.dualProgress && r.n["vren"] > prev.n["vren"] && r.n["played"] > prev.n["played"]
		prev = r
		for ms, count := range r.av {
			hist[ms] += count
		}
		queuePeak = max(queuePeak, r.n["queue_peak_ms"])
		buffer = max(buffer, r.n["buffer_ms"])
		vgap = max(vgap, r.n["max_vgap_ms"])
		agap = max(agap, r.n["max_agap_ms"])
	}
	median := func(key string) int64 {
		var values []int64
		for _, r := range w.publish.reports {
			if r.at > p0.at && r.at <= p1.at {
				values = append(values, r.n[key])
			}
		}
		sort.Slice(values, func(i, j int) bool { return values[i] < values[j] })
		return values[(len(values)-1)/2]
	}
	m.target, m.applied, m.video = median("target_kbps"), median("applied_kbps"), median("video_kbps")
	m.p95, m.avCount = weakRTCNearestRank(hist, 95)
	p95 := "no samples"
	if m.avCount > 0 {
		p95 = fmt.Sprintf("%d", m.p95)
	}
	fps := float64(l1.n["vren"]-l0.n["vren"]) * 1000 / float64(l1.at-l0.at)
	w.t.Logf("%s: listen_elapsed_ms=%d publish_elapsed_ms=%d effective_fps=%.2f pcm_blocks_played=%d max_vgap_ms=%d max_agap_ms=%d av_p95_ms=%s av_samples=%d queue_peak_ms=%d buffer_peak_ms=%d target/applied/video/rtx_median_kbps=%d/%d/%d/%d",
		label, l1.at-l0.at, p1.at-p0.at, fps, l1.n["played"]-l0.n["played"], vgap, agap, p95, m.avCount, queuePeak, buffer, m.target, m.applied, m.video, median("rtx_kbps"))
	deltas := func(a, b weakRTCStats, keys string) string {
		var items []string
		for _, key := range strings.Fields(keys) {
			items = append(items, fmt.Sprintf("%s=%d", key, b.n[key]-a.n[key]))
		}
		return strings.Join(items, " ")
	}
	w.t.Logf("%s: listener deltas %s; publisher deltas %s", label,
		deltas(l0, l1, "sr rr nack pli repair late conceal vgap agap drop"), deltas(p0, p1, "sr rr nack pli rtx forced_idr vsent asent"))
	return m
}

func (w *weakRTCRun) rate() {
	anchor := w.stable(8 * time.Second)
	end := w.readThrough(max(anchor.listen.at, anchor.publish.at) + 5000)
	base := w.measure("before rate cap", anchor.listen.at, end.listen.at, anchor.publish.at, end.publish.at)
	if base.video == 0 || base.target == 0 || base.applied == 0 {
		w.t.Fatal("no measured original video bitrate and applied encoder rate before rate cap")
	}
	// A synthetic encoder may not saturate 1500 kbps. Use the measured
	// original video rate to select a real constraint and budget AAC plus
	// its RTP/UDP overhead instead of capping against the nominal target.
	capKbps := 120 + base.video*45/100
	stage, clock := w.tool.mode(w.t, "rate up %d", capKbps)
	settled := w.readThrough(stage.Start + clock.upper + 8000)
	end = w.readThrough(max(settled.listen.at, settled.publish.at) + 5000)
	low := w.measure("rate capped", settled.listen.at, end.listen.at, settled.publish.at, end.publish.at)
	clean, cleanClock, injected := w.clear(stage)
	w.logInjection(injected, clock)
	if injected.Up.DroppedQueue == 0 || injected.Up.Delayed == 0 {
		w.t.Error("rate cap did not create queue delay and overflow")
	}
	w.observeRecovery(clean, cleanClock, false)
	// Growth is permitted only after five clean RR windows, then in 50 kbps steps.
	// Sample the settled end, not the transient window immediately after release.
	settled = w.readThrough(clean.Start + cleanClock.upper + 32000)
	end = w.readThrough(max(settled.listen.at, settled.publish.at) + 5000)
	high := w.measure("rate released", settled.listen.at, end.listen.at, settled.publish.at, end.publish.at)
	if low.target <= 0 || low.applied <= 0 || low.video <= 0 || low.target >= base.target ||
		low.applied >= base.applied || low.video >= base.video ||
		high.target <= low.target || high.applied <= low.applied || high.video <= low.video {
		w.t.Errorf("target, applied and original-video median kbps must decrease under cap and increase after release; baseline=%d/%d/%d capped=%d/%d/%d released=%d/%d/%d",
			base.target, base.applied, base.video, low.target, low.applied, low.video, high.target, high.applied, high.video)
	}
}
