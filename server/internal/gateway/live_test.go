package gateway

import (
	"bytes"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"

	pb "github.com/Hex4C59/live-mesh/generated/go/client/v1"
	"github.com/Hex4C59/live-mesh/server/internal/adapters"
	"github.com/coder/websocket"
	"google.golang.org/protobuf/proto"
)

func start(sid string) *pb.Envelope {
	return &pb.Envelope{Version: 1, RequestId: "live-1", SessionId: sid, RoomId: 1001, Payload: &pb.Envelope_StartLive{StartLive: &pb.StartLive{}}}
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
				req.Payload = &pb.Envelope_StopLive{StopLive: &pb.StopLive{LiveId: "L1"}}
			case 2:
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
	s, err := New("test-token-a", "test-token-b", slog.New(slog.NewJSONHandler(&buf, nil)), adapters.Normal)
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
			Version: 1, SessionId: bs, RoomId: 1001,
			RequestId: []string{"live-event-1", "live-event-2"}[i],
			Payload: &pb.Envelope_LiveSnapshot{LiveSnapshot: &pb.LiveSnapshot{
				LiveId: op.LiveId, Phase: phase, Revision: uint64(i + 1),
			}},
		}
		if !proto.Equal(want, roomRead(t, b)) {
			t.Fatal("unexpected private data on viewer connection")
		}
	}
	cmd := start(bs)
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
	for _, sensitive := range []string{as, bs, access, "test-token-a", "test-token-b", "private-name"} {
		if strings.Contains(logs, sensitive) {
			t.Fatal("sensitive value in diagnostics")
		}
	}
	if !strings.Contains(logs, "UNEXPECTED_PAYLOAD") || !strings.Contains(logs, `"operation_id":"P1"`) {
		t.Fatal("missing correlation")
	}
}
