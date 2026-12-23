//go:build sessiontest

package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os/exec"
	"strings"
	"testing"
	"time"

	pb "github.com/Hex4C59/live-mesh/generated/go/client/v1"
	"github.com/coder/websocket"
	"google.golang.org/protobuf/proto"
)

type console struct {
	cmd    *exec.Cmd
	input  io.WriteCloser
	lines  chan string
	stderr bytes.Buffer
}

func startConsole(t *testing.T, ctx context.Context, url, token string) *console {
	t.Helper()
	cmd := exec.CommandContext(ctx, executable(t, "LIVEMESH_CLIENT"), "--endpoint", url)
	cmd.Env = append(childEnv(), "LIVEMESH_TOKEN="+token)
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	p := &console{cmd: cmd, input: in, lines: make(chan string, 32)}
	cmd.Stderr = &p.stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		in.Close()
		if cmd.ProcessState == nil {
			cmd.Process.Kill()
			cmd.Wait()
		}
		if strings.Contains(p.stderr.String(), token) || containsAccess(p.stderr.String()) {
			t.Error("credential leaked on stderr")
		}
	})
	go func() {
		defer close(p.lines)
		s := bufio.NewScanner(out)
		for s.Scan() {
			select {
			case p.lines <- s.Text():
			case <-ctx.Done():
				return
			}
		}
	}()
	p.expect(t, "CONNECTED connect-1")
	return p
}
func (p *console) send(t *testing.T, line string) {
	t.Helper()
	if _, err := io.WriteString(p.input, line+"\n"); err != nil {
		t.Fatal(err)
	}
}
func (p *console) expect(t *testing.T, prefix string, want ...string) string {
	t.Helper()
	deadline := time.After(8 * time.Second)
	for {
		select {
		case line, ok := <-p.lines:
			if !ok {
				t.Fatalf("exited waiting for %s", prefix)
			}
			if strings.Contains(line, testToken) || strings.Contains(line, secondToken) || strings.Contains(line, thirdToken) || strings.Contains(line, "mock-secret") || containsAccess(line) {
				t.Fatal("credential leaked")
			}
			if strings.HasPrefix(line, "PONG ") && !strings.HasPrefix(prefix, "PONG") {
				continue
			}
			if strings.HasPrefix(line, "COMMAND ") && !strings.HasPrefix(prefix, "COMMAND") {
				continue
			}
			if !strings.HasPrefix(line, prefix) {
				t.Fatalf("wanted %s, got %s", prefix, line)
			}
			for _, part := range want {
				if !strings.Contains(line, part) {
					t.Fatalf("missing %s in %s", part, line)
				}
			}
			t.Log(line)
			return line
		case <-deadline:
			t.Fatalf("timeout waiting for %s", prefix)
		}
	}
}
func (p *console) quit(t *testing.T) {
	t.Helper()
	p.send(t, "quit")
	p.expect(t, "CLOSED")
	if err := p.cmd.Wait(); err != nil {
		t.Fatal(err)
	}
}

func TestRoomConsoleAC01AC06AC07AC09AC10AC11AC17(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	url, stop := startServer(t, ctx)
	defer stop()
	a := startConsole(t, ctx, url, testToken)
	b := startConsole(t, ctx, url, secondToken)
	b.send(t, "join 1001 小林")
	b.expect(t, "JOINED room-1", "room=1001", "revision=1 count=1", "晚间直播", "self=B", "B VIEWER", "小林")
	a.send(t, "join 1001 阿明")
	both := []string{"revision=2 count=2", "A HOST", "B VIEWER", "阿明", "小林"}
	a.expect(t, "JOINED room-1", both...)
	b.expect(t, "SNAPSHOT ", both...)
	b.send(t, "join 1001 换名")
	b.expect(t, "JOINED room-2", both...)
	a.send(t, "leave 1002")
	a.expect(t, "REJECTED ROOM_NOT_FOUND room-2")
	a.send(t, "leave 1001")
	a.expect(t, "LEFT room-3", "revision=3")
	b.expect(t, "SNAPSHOT ", "revision=3 count=1", "B VIEWER")
	a.send(t, "leave 1001")
	a.expect(t, "LEFT room-4", "revision=3")
	b.send(t, "leave 1001")
	b.expect(t, "LEFT room-3", "revision=4")
	a.send(t, "join 1001")
	a.expect(t, "JOINED room-5", "revision=5 count=1", "A HOST")
	b.send(t, "join 1001 小林")
	b.expect(t, "JOINED room-4", "revision=6 count=2")
	a.expect(t, "SNAPSHOT ", "revision=6 count=2")
	if err := b.cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	b.cmd.Wait()
	a.expect(t, "SNAPSHOT ", "revision=7 count=1", "A HOST")
	again := startConsole(t, ctx, url, secondToken)
	again.send(t, "join 1001 小林")
	again.expect(t, "JOINED room-1", "revision=8 count=2")
	a.expect(t, "SNAPSHOT ", "revision=8 count=2")
	again.quit(t)
	a.expect(t, "SNAPSHOT ", "revision=9 count=1")
	a.quit(t)
	logs := stop()
	type record struct {
		Connection uint64
		Request    string `json:"request_id"`
		Result     string
		Room       uint64 `json:"room_id"`
		Revision   uint64
		Members    *int
		Sessions   int
	}
	var seen []record
	for _, line := range strings.Split(strings.TrimSpace(logs), "\n") {
		var event record
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			t.Fatal(err)
		}
		seen = append(seen, event)
	}
	for _, want := range []struct {
		conn          uint64
		id, code      string
		room, version uint64
		members       int
	}{
		{2, "room-1", "JOINED", 1001, 1, 1},
		{1, "room-1", "JOINED", 1001, 2, 2},
		{2, "room-2", "JOINED", 1001, 2, 2},
		{1, "room-2", "ROOM_NOT_FOUND", 1002, 0, -1},
		{1, "room-3", "LEFT", 1001, 3, 1},
		{1, "room-4", "LEFT", 1001, 3, 1},
		{2, "room-3", "LEFT", 1001, 4, 0},
		{2, "", "DISCONNECTED", 1001, 7, 1},
		{3, "room-1", "JOINED", 1001, 8, 2},
		{3, "", "CLOSED", 1001, 9, 1},
		{0, "", "STOPPED", 0, 0, 0},
	} {
		found := false
		for _, e := range seen {
			if e.Connection == want.conn && e.Request == want.id && e.Result == want.code && e.Room == want.room && e.Revision == want.version {
				found = want.members < 0 || (e.Members != nil && *e.Members == want.members)
				if e.Result == "LEFT" && e.Sessions != 2 {
					t.Error("leave dropped session")
				}
				break
			}
		}
		if !found {
			t.Errorf("missing log fields %+v", want)
		}
	}
	if strings.Contains(logs, "小林") || strings.Contains(logs, "阿明") || strings.Contains(logs, "换名") || strings.Contains(logs, "session_id") {
		t.Fatal("raw nickname logged")
	}
}

func TestRoomPeerAC14AC15AC18AC19(t *testing.T) {
	for _, mode := range []string{"mismatch", "pending", "interleaved"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(t.Context(), 14*time.Second)
			defer cancel()
			url, done := peerServer(t, ctx, func(ctx context.Context, c *websocket.Conn, hello *pb.Envelope) {
				if err := send(ctx, c, hello); err != nil {
					t.Error(err)
					return
				}
				var waiting *pb.Envelope
				joins := 0
				for {
					_, data, err := c.Read(ctx)
					if err != nil {
						return
					}
					var req pb.Envelope
					if proto.Unmarshal(data, &req) != nil || req.SessionId != hello.SessionId {
						t.Error("invalid request")
						return
					}
					res := &pb.Envelope{Version: 1, SessionId: hello.SessionId, RequestId: req.RequestId, RoomId: req.RoomId}
					switch {
					case req.GetAckEvents() != nil:
						if req.GetAckEvents().EventSeq != 2 {
							t.Error("wrong ack")
						}
						continue
					case req.GetPing() != nil:
						if waiting != nil {
							send(ctx, c, waiting)
							roster := waiting.GetJoined().Roster
							// A duplicate snapshot ahead of Pong must produce no extra output.
							send(ctx, c, &pb.Envelope{Version: 1, RequestId: "room-event-2", EventSeq: 2, RoomId: 1001, SessionId: hello.SessionId, Payload: &pb.Envelope_RoomSnapshot{RoomSnapshot: &pb.RoomSnapshot{Roster: roster}}})
							waiting = nil
						}
						res.Payload = &pb.Envelope_Pong{Pong: &pb.Pong{}}
					case req.GetJoinRoom() != nil:
						joins++
						if mode == "interleaved" && joins == 1 {
							res = &pb.Envelope{Version: 1, RequestId: req.RequestId, Payload: &pb.Envelope_Error{Error: &pb.Error{Code: "ROOM_BUSY"}}}
							break
						}
						if mode == "pending" && joins == 1 {
							continue
						}
						res.EventSeq = 2
						res.Payload = &pb.Envelope_Joined{Joined: &pb.Joined{SelfUserId: "A", RoomTitle: "晚间直播", Roster: &pb.Roster{Revision: 2, Members: []*pb.Member{{UserId: "A", Role: pb.Role_HOST, Nickname: "host"}}}}}
						switch mode {
						case "mismatch":
							res.RequestId = "wrong"
						case "interleaved":
							waiting = res
							continue
						default:
							t.Error("duplicate join transmitted")
							return
						}
					default:
						t.Error("unexpected command while pending")
						return
					}
					if err := send(ctx, c, res); err != nil {
						t.Error(err)
						return
					}
				}
			})
			p := startConsole(t, ctx, url, testToken)
			if mode != "mismatch" {
				time.Sleep(time.Second)
			} // Ping at 5 s falls within the pending request.
			p.send(t, "join 1001")
			want := "CORRELATION_MISMATCH"
			switch mode {
			case "pending":
				p.send(t, "leave 1001")
				p.expect(t, "REJECTED ROOM_REQUEST_PENDING")
				p.expect(t, "PONG ping-1")
				want = "ROOM_REQUEST_TIMEOUT"
			case "interleaved":
				p.expect(t, "REJECTED ROOM_BUSY room-1")
				p.send(t, "join 1001")
				p.expect(t, "JOINED room-2", "revision=2 count=1")
				p.expect(t, "PONG ping-1")
				p.quit(t)
			}
			if mode != "interleaved" {
				for range p.lines {
					t.Error("unexpected client success")
				}
				if p.cmd.Wait() == nil || strings.TrimSpace(p.stderr.String()) != "DISCONNECTED "+want {
					t.Errorf("expected %s", want)
				}
			}
			select {
			case <-done:
			case <-ctx.Done():
				t.Error("peer still running")
			}
		})
	}
}

// Keep A on the product client while B sends room traffic without Ping.
func TestRoomTimeoutAC12(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	url, stop := startServer(t, ctx)
	defer stop()
	a := startConsole(t, ctx, url, testToken)
	a.send(t, "join 1001")
	a.expect(t, "JOINED room-1", "count=1")
	b, _, err := websocket.Dial(ctx, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer b.CloseNow()
	exchange := func(e *pb.Envelope) *pb.Envelope {
		t.Helper()
		if err := send(ctx, b, e); err != nil {
			t.Fatal(err)
		}
		_, data, err := b.Read(ctx)
		var r pb.Envelope
		if err != nil || proto.Unmarshal(data, &r) != nil || r.RequestId != e.RequestId {
			t.Fatal("unexpected reply")
		}
		return &r
	}
	req := &pb.Envelope{Version: 1, RequestId: "login", Payload: &pb.Envelope_Connect{Connect: &pb.Connect{Credential: secondToken}}}
	sid := exchange(req).SessionId
	if sid == "" {
		t.Fatal("missing session")
	}
	req.SessionId = sid
	req.RequestId = "keepalive"
	req.Payload = &pb.Envelope_Ping{Ping: &pb.Ping{}}
	if exchange(req).GetPong() == nil {
		t.Fatal("no initial pong")
	}
	req.RequestId = "enter"
	req.RoomId = 1001
	req.Payload = &pb.Envelope_JoinRoom{JoinRoom: &pb.JoinRoom{}}
	if exchange(req).GetJoined().GetRoster().GetRevision() != 2 {
		t.Fatal("missing member")
	}
	a.expect(t, "SNAPSHOT room-event-2", "count=2")
	a.expect(t, "PONG ping-1")
	a.expect(t, "PONG ping-2")
	req.RequestId = "repeat"
	if exchange(req).GetJoined().GetRoster().GetRevision() != 2 {
		t.Fatal("duplicate changed state")
	}
	a.expect(t, "SNAPSHOT room-event-3", "count=1", "A HOST")
	a.send(t, "leave 1001")
	a.expect(t, "LEFT room-2", "revision=4")
	a.quit(t)
	logs := stop()
	if !strings.Contains(logs, `"result":"HEARTBEAT_TIMEOUT"`) || !strings.Contains(logs, `"room_id":1001,"revision":3,"members":1`) || strings.Contains(logs, sid) {
		t.Fatal("missing or unsafe timeout diagnostics")
	}
}
