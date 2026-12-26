//go:build rtc_it

package media

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	. "github.com/Hex4C59/live-mesh/server/internal/processtest"
)

type rtcImpairmentCounters struct {
	Received          int64 `json:"received"`
	Forwarded         int64 `json:"forwarded"`
	Lost              int64 `json:"dropped_loss"`
	DroppedVideo      int64 `json:"dropped_video"`
	DroppedOutage     int64 `json:"dropped_outage"`
	Delayed           int64 `json:"delayed"`
	DroppedQueue      int64 `json:"dropped_queue"`
	DroppedTransition int64 `json:"dropped_transition"`
	DroppedMapping    int64 `json:"dropped_mapping"`
	DroppedSocket     int64 `json:"dropped_socket"`
}

type rtcImpairmentStage struct {
	Mode      string                `json:"mode"`
	Direction string                `json:"direction"`
	Value     float64               `json:"value"`
	Start     int64                 `json:"start_ms"`
	End       int64                 `json:"end_ms"`
	Elapsed   int64                 `json:"elapsed_ms"`
	Resume    int64                 `json:"resume_ms"`
	Up        rtcImpairmentCounters `json:"up"`
	Down      rtcImpairmentCounters `json:"down"`
}

func (s rtcImpairmentStage) samePhase(other rtcImpairmentStage) bool {
	return s.Mode == other.Mode && s.Direction == other.Direction && s.Value == other.Value &&
		s.Start == other.Start && s.Resume == other.Resume
}

func (s rtcImpairmentStage) counts(direction string) rtcImpairmentCounters {
	if direction == "up" {
		return s.Up
	}
	return s.Down
}

type rtcImpairmentReply struct {
	Event    string              `json:"event"`
	Previous *rtcImpairmentStage `json:"previous"`
	Current  rtcImpairmentStage  `json:"current"`
}

type rtcClockOffset struct{ lower, upper int64 }

// WSL observed the event between sending the command and receiving the reply.
// Round out a millisecond at each end for Unix-ms truncation. The midpoint
// estimates the clock offset; the interval bounds cross-clock assertions.
func boundRTCClock(sent, received time.Time, event int64) rtcClockOffset {
	return rtcClockOffset{sent.UnixMilli() - event - 1, received.UnixMilli() - event + 1}
}

type rtcImpairmentLine struct {
	text string
	at   time.Time
}

type rtcImpairment struct {
	address string
	in      io.WriteCloser
	lines   chan rtcImpairmentLine
	relay   *rtcRelay
}

func startRTCImpairment(t *testing.T, relay *rtcRelay) *rtcImpairment {
	t.Helper()
	endpoint, err := url.Parse(relay.rtc)
	if err != nil || endpoint.Scheme != "rtc" || endpoint.Hostname() != "127.0.0.1" || endpoint.Port() == "" {
		t.Fatal("relay did not provide a loopback RTC port")
	}
	cmd := exec.Command("wsl", "--cd", relay.dir, "-e", "python3", "-I", "-B", "tools/rtc_impairment.py", "--port", endpoint.Port(), "--seed", "43")
	cmd.Env = ChildEnv()
	cmd.WaitDelay = 4 * time.Second
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal("cannot open impairment tool stdin")
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal("cannot open impairment tool stdout")
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal("cannot launch WSL impairment tool")
	}
	tool := &rtcImpairment{in: in, lines: make(chan rtcImpairmentLine, 1), relay: relay}
	stopReading := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		sc := bufio.NewScanner(out)
		for sc.Scan() {
			select {
			case tool.lines <- rtcImpairmentLine{sc.Text(), time.Now()}:
			case <-stopReading:
			}
		}
		close(tool.lines)
		done <- cmd.Wait()
	}()
	t.Cleanup(func() {
		close(stopReading)
		in.Close() // EOF also stops the tool on failed test paths.
		select {
		case err := <-done:
			if err != nil {
				t.Error("WSL impairment tool exited unsuccessfully; verify the tool path and runtime")
			}
			if rtcOutputContainsSecret(relay, stderr.String()) {
				t.Error("credential in impairment tool stderr")
			}
		case <-time.After(6 * time.Second):
			_ = cmd.Process.Kill()
			t.Error("impairment tool did not exit on stdin close")
		}
	})
	ready := strings.Fields(tool.read(t, 12*time.Second).text)
	if len(ready) != 2 || ready[0] != "READY" {
		t.Fatal("impairment tool did not report READY <port>")
	}
	port, err := strconv.Atoi(ready[1])
	if err != nil || port < 1 || port > 65535 || ready[1] == endpoint.Port() {
		t.Fatal("impairment tool did not report a distinct loopback port")
	}
	tool.address = fmt.Sprintf("rtc://127.0.0.1:%d", port)
	return tool
}

func (tool *rtcImpairment) read(t *testing.T, timeout time.Duration) rtcImpairmentLine {
	t.Helper()
	select {
	case line, ok := <-tool.lines:
		if !ok {
			t.Fatal("unexpected end of impairment tool stdout")
		}
		if rtcOutputContainsSecret(tool.relay, line.text) {
			t.Fatal("credential in impairment tool stdout")
		}
		return line
	case <-time.After(timeout):
		t.Fatal("timeout awaiting stdin-driven impairment tool reply")
		return rtcImpairmentLine{}
	}
}

func (tool *rtcImpairment) command(t *testing.T, command string) (rtcImpairmentReply, rtcClockOffset) {
	t.Helper()
	sent := time.Now()
	if _, err := io.WriteString(tool.in, command+"\n"); err != nil {
		t.Fatal("cannot write impairment tool command")
	}
	line := tool.read(t, 3*time.Second)
	var reply rtcImpairmentReply
	verb := strings.Fields(command)[0]
	if json.Unmarshal([]byte(line.text), &reply) != nil || reply.Event != verb || !validRTCStage(reply.Current) {
		t.Fatalf("invalid impairment tool response to %s", command)
	}
	event := reply.Current.End
	if verb == "mode" {
		fields := strings.Fields(command)
		direction, value := "both", float64(0)
		if fields[1] == "outage" {
			value = 1000
		}
		if len(fields) == 4 {
			direction = fields[2]
			value, _ = strconv.ParseFloat(fields[3], 64)
		}
		if reply.Previous == nil || !validRTCStage(*reply.Previous) || reply.Previous.End != reply.Current.Start ||
			reply.Current.Mode != fields[1] || reply.Current.Direction != direction || reply.Current.Value != value {
			t.Fatalf("impairment tool did not confirm %s", command)
		}
		event = reply.Current.Start
	}
	return reply, boundRTCClock(sent, line.at, event)
}

// The tool reports elapsed using its monotonic clock, independently of the
// Unix timestamps used for Windows/WSL calibration and phase alignment.
func validRTCStage(s rtcImpairmentStage) bool {
	return s.Start > 0 && s.End >= s.Start && s.Elapsed >= 0
}

func TestWeakRTCClockBounds(t *testing.T) {
	sent, received := time.UnixMilli(1065), time.UnixMilli(1075)
	got := boundRTCClock(sent, received, 1000)
	if got.lower != 64 || got.upper != 76 || (got.lower+got.upper)/2 != 70 {
		t.Fatalf("offset bounds did not enclose the midpoint and Unix-ms quantization: %+v", got)
	}
	// Monotonic elapsed is independent of the wall clock's rounding.
	if !validRTCStage(rtcImpairmentStage{Start: 1000, End: 2001, Elapsed: 1000}) {
		t.Fatal("rejected a valid stage with independently measured elapsed time")
	}
}

func TestWeakRTCImpairmentCommand(t *testing.T) {
	reader, writer := io.Pipe()
	t.Cleanup(func() { reader.Close(); writer.Close() })
	tool := rtcImpairment{in: writer, lines: make(chan rtcImpairmentLine, 1), relay: &rtcRelay{token: "secret-only-in-env"}}
	written := make(chan string, 1)
	go func() {
		line, _ := bufio.NewReader(reader).ReadString('\n')
		written <- line
		tool.lines <- rtcImpairmentLine{text: `{"event":"mode","previous":{"mode":"jitter","direction":"down","value":20,"start_ms":1000,"end_ms":2001,"elapsed_ms":1000,"down":{"delayed":100,"dropped_transition":3}},"current":{"mode":"outage","direction":"both","value":1000,"start_ms":2001,"end_ms":2001,"elapsed_ms":0,"resume_ms":3001}}`, at: time.Now()}
	}()
	reply, _ := tool.command(t, "mode outage")
	if got := <-written; got != "mode outage\n" {
		t.Fatalf("invalid stdin framing: %q", got)
	}
	if reply.Previous.Down.Delayed != 100 || reply.Previous.Down.DroppedTransition != 3 || reply.Current.Resume != 3001 {
		t.Fatal("tool did not retain the old impact counters and timed outage release")
	}
}

func (tool *rtcImpairment) mode(t *testing.T, name string, args ...any) (rtcImpairmentStage, rtcClockOffset) {
	t.Helper()
	reply, offset := tool.command(t, "mode "+fmt.Sprintf(name, args...))
	return reply.Current, offset
}

func (tool *rtcImpairment) stats(t *testing.T, stage rtcImpairmentStage) rtcImpairmentStage {
	t.Helper()
	reply, _ := tool.command(t, "stats")
	s := reply.Current
	if !s.samePhase(stage) {
		t.Fatal("impairment tool changed stage unexpectedly")
	}
	return s
}
