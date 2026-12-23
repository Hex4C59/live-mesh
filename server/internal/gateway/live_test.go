package gateway

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"

	pb "github.com/Hex4C59/live-mesh/generated/go/client/v1"
	"github.com/Hex4C59/live-mesh/server/internal/adapters"
	"github.com/coder/websocket"
	"google.golang.org/protobuf/proto"
)

func testCmdID(tag string) string {
	sum := sha256.Sum256([]byte(tag))
	return hex.EncodeToString(sum[:16])
}

func start(sid string) *pb.Envelope {
	return &pb.Envelope{Version: 1, RequestId: "live-1", CommandId: testCmdID("live-1"), SessionId: sid, RoomId: 1001, Payload: &pb.Envelope_StartLive{StartLive: &pb.StartLive{}}}
}

func TestLiveSessionAC02(t *testing.T) {
	_, url := serve(t)
	reject(t, dial(t, url), start(""), "UNAUTHENTICATED")
	for _, id := range []string{"", "another"} {
		c := dial(t, url)
		exchange(t, c, login("alpha"))
		reject(t, c, start(id), "INVALID_SESSION")
	}
	a := dial(t, url)
	id := exchange(t, a, login("alpha")).SessionId
	req := start(id)
	req.RoomId = 1002
	if roomRequest(t, a, req).GetError().GetCode() != "ROOM_NOT_FOUND" {
		t.Fatal("unknown room accepted")
	}
	checkPong(t, a, id)
	req.RoomId = 0
	buf, _ := proto.Marshal(req)
	if err := a.Write(t.Context(), websocket.MessageBinary, buf); err != nil {
		t.Fatal(err)
	}
	requireClosed(t, a)
}

func TestLiveHostAC01(t *testing.T) {
	_, url := serve(t)
	a, b := dial(t, url), dial(t, url)
	as := exchange(t, a, login("alpha")).SessionId
	bs := exchange(t, b, login("bravo")).SessionId
	roomRequest(t, b, join(bs, "主播"))
	for _, tc := range []struct {
		c         *websocket.Conn
		sid, want string
	}{{a, as, "NOT_IN_ROOM"}, {b, bs, "HOST_REQUIRED"}} {
		req := start(tc.sid)
		for i := range 3 {
			switch i {
			case 1:
				req.CommandId = testCmdID("stop-host")
				req.Payload = &pb.Envelope_StopLive{StopLive: &pb.StopLive{LiveId: "L1"}}
			case 2:
				req.CommandId = ""
				req.Payload = &pb.Envelope_GetOperation{GetOperation: &pb.GetOperation{OperationId: "P1"}}
			}
			if got := roomRequest(t, tc.c, req).GetError().GetCode(); got != tc.want {
				t.Fatal(got)
			}
		}
		checkPong(t, tc.c, tc.sid)
	}
}
func TestLiveFirstAC03AC19(t *testing.T) {
	_, url := serve(t)
	a, b := dial(t, url), dial(t, url)
	as := exchange(t, a, login("alpha")).SessionId
	bs := exchange(t, b, login("bravo")).SessionId
	roomRequest(t, a, join(as, ""))
	r := roomRequest(t, a, start(as)).GetOperationStatus()
	if r.GetLiveId() == "" || r.OperationId == "" || r.Kind != pb.OperationKind_START || r.Status != pb.OperationState_PROCESSING {
		t.Fatal("no start receipt")
	}
	event := roomRead(t, a)
	snap := event.GetLiveSnapshot()
	if event.SessionId != as || event.RoomId != 1001 || snap.GetLiveId() != r.LiveId || snap.Phase != pb.LivePhase_PREPARING || snap.Revision != 1 {
		t.Fatal("bad snapshot")
	}
	entered := roomRequest(t, b, join(bs, "")).GetJoined()
	if !proto.Equal(entered.GetLive(), snap) || entered.Roster.Revision != 2 {
		t.Fatal("late join out of sync")
	}
}

func TestLivePrivateAC06AC07AC23(t *testing.T) {
	var buf bytes.Buffer
	s, err := New(testProfile(), unexpectedQuery, Credentials{"A": "test-token-a", "B": "test-token-b"}, slog.New(slog.NewJSONHandler(&buf, nil)), adapters.Mock{Mode: adapters.Normal, Address: "path"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(s)
	url := "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws"
	defer ts.Close()
	a, b := dial(t, url), dial(t, url)
	defer func() { a.CloseNow(); b.CloseNow(); s.workers.Wait(); s.lobby.Close() }()
	as := exchange(t, a, login("test-token-a")).SessionId
	bs := exchange(t, b, login("test-token-b")).SessionId
	roomRequest(t, a, join(as, "private-name"))
	roomRequest(t, b, join(bs, ""))
	snapshot(t, a, as)
	op := roomRequest(t, a, start(as)).GetOperationStatus()
	if op.GetKind() != pb.OperationKind_START {
		t.Fatal("missing operation")
	}
	roomRead(t, a)
	secret := roomRead(t, a)
	access := secret.GetPublishAccess().GetAccess()
	if access == "" || secret.SessionId != as || secret.RoomId != 1001 || secret.GetPublishAccess().OperationId != op.OperationId {
		t.Fatal("private grant missing")
	}
	roomRead(t, a)
	for i, phase := range []pb.LivePhase{pb.LivePhase_PREPARING, pb.LivePhase_LIVE} {
		want := &pb.Envelope{
			Version: 1, SessionId: bs, RoomId: 1001, EventSeq: uint64(3 + i),
			RequestId: []string{"live-event-1", "live-event-2"}[i],
			Payload: &pb.Envelope_LiveSnapshot{LiveSnapshot: &pb.LiveSnapshot{
				LiveId: op.LiveId, Phase: phase, Revision: uint64(i + 1),
			}},
		}
		if !proto.Equal(want, roomRead(t, b)) {
			t.Fatal("unexpected private data on viewer connection")
		}
	}
	var playback string
	for i, state := range []pb.WatchState{pb.WatchState_WATCH_REQUESTING, pb.WatchState_WATCH_GRANTED} {
		frame := roomRead(t, b)
		change := frame.GetWatchChanged()
		status := change.GetStatus()
		if frame.RoomId != 1001 || frame.SessionId != bs || change.GetJoinedRevision() != 2 || status.GetWatchId() != "W1" || status.GetLiveId() != op.LiveId || status.GetState() != state || status.GetRevision() != uint64(i+1) || status.GetGeneration() != 1 || frame.GetPublishAccess() != nil || strings.Contains(frame.String(), access) {
			t.Fatal("wrong private recipient or payload")
		}
		playback = change.GetAccess()
		if (i == 1) != (playback != "") {
			t.Fatal("access outside grant")
		}
	}
	checkPong(t, a, as)
	for _, id := range []string{"W1", "W99"} {
		if roomRequest(t, a, watchRequest(as, id)).GetError().GetCode() != "WATCH_NOT_FOUND" {
			t.Fatal("exposed private record")
		}
	}
	if roomRequest(t, b, watchRequest(bs, "W1")).GetWatchStatus().GetState() != pb.WatchState_WATCH_GRANTED {
		t.Fatal("cannot inspect grant")
	}
	roomRequest(t, b, leave(bs))
	snapshot(t, a, as)
	if roomRequest(t, b, watchRequest(bs, "W1")).GetError().GetCode() != "NOT_IN_ROOM" {
		t.Fatal("outside room")
	}
	roomRequest(t, b, join(bs, ""))
	snapshot(t, a, as)
	for range 2 {
		if roomRead(t, b).GetWatchChanged().GetStatus().GetWatchId() != "W2" {
			t.Fatal("missing W2")
		}
	}
	if roomRequest(t, b, watchRequest(bs, "W1")).GetWatchStatus().GetState() != pb.WatchState_WATCH_EXPIRED {
		t.Fatal("missing expired record")
	}
	cmd := start(bs)
	cmd.CommandId = ""
	cmd.Payload = &pb.Envelope_GetOperation{GetOperation: &pb.GetOperation{OperationId: op.OperationId}}
	if roomRequest(t, b, cmd).GetError().GetCode() != "HOST_REQUIRED" {
		t.Fatal("leaked operation")
	}
	checkPong(t, b, bs)
	req := ping(as)
	req.RequestId = "ref-" + access
	exchange(t, a, req)
	// Request IDs are not a trusted logging channel. Do not reflect private values.
	req = ping(as)
	req.Payload = &pb.Envelope_LiveSnapshot{LiveSnapshot: &pb.LiveSnapshot{LiveId: op.LiveId, Phase: pb.LivePhase_LIVE, Revision: 100}}
	data, _ := proto.Marshal(req)
	if err := a.Write(t.Context(), websocket.MessageBinary, data); err != nil {
		t.Fatal(err)
	}
	requireClosed(t, a)
	snapshot(t, b, bs)
	checkPong(t, b, bs)
	b.CloseNow()
	s.workers.Wait()
	logs := buf.String()
	for _, sensitive := range []string{as, bs, playback, access, "test-token-a", "test-token-b", "private-name"} {
		if strings.Contains(logs, sensitive) {
			t.Fatal("sensitive value in diagnostics")
		}
	}
	if !strings.Contains(logs, "UNEXPECTED_PAYLOAD") || !strings.Contains(logs, `"operation_id":"P1"`) {
		t.Fatal("missing correlation")
	}
}

func watchRequest(session, id string) *pb.Envelope {
	return &pb.Envelope{Version: 1, RoomId: 1001, SessionId: session, RequestId: "watch-1",
		Payload: &pb.Envelope_WatchQuery{WatchQuery: &pb.GetWatchStatus{WatchId: id}}}
}
func TestWatchQueryAC16AC17(t *testing.T) {
	_, url := serve(t)
	reject(t, dial(t, url), watchRequest("", "W1"), "UNAUTHENTICATED")
	b := dial(t, url)
	exchange(t, b, login("bravo"))
	reject(t, b, watchRequest("wrong", "W1"), "INVALID_SESSION")
}

func TestMicGatewayAC02AC03(t *testing.T) {
	_, url := serve(t)
	c := dial(t, url)
	sid := exchange(t, c, login("bravo")).SessionId
	req := start(sid)
	req.CommandId = testCmdID("apply-mic-gw")
	req.Payload = &pb.Envelope_ApplyMic{ApplyMic: &pb.ApplyMic{LiveId: "L1"}}
	if roomRequest(t, c, req).GetError().GetCode() != "NOT_IN_ROOM" {
		t.Fatal("room membership not checked")
	}
	roomRequest(t, c, join(sid, ""))
	if roomRequest(t, c, req).GetError().GetCode() != "LIVE_NOT_ACTIVE" {
		t.Fatal("ended live")
	}
	checkPong(t, c, sid)
}
