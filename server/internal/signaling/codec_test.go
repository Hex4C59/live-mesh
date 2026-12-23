package signaling

import (
	"testing"

	clientv1 "github.com/Hex4C59/live-mesh/generated/go/client/v1"
	"google.golang.org/protobuf/proto"
)

func marshal(t *testing.T, env *clientv1.Envelope) []byte {
	t.Helper()
	data, err := proto.Marshal(env)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func joinRequest() *clientv1.Envelope {
	return &clientv1.Envelope{
		Version: 1, RequestId: "join-0007", RoomId: 9007199254740993,
		Payload: &clientv1.Envelope_JoinRoom{JoinRoom: &clientv1.JoinRoom{Nickname: "小林"}},
	}
}

func TestLikeAC06(t *testing.T) {
	m := &clientv1.Like{LiveId: "L1", JoinedRevision: 1, EventId: make([]byte, 16)}
	e := &clientv1.Envelope{Version: 1, RequestId: "like-1", RoomId: 1001, SessionId: "b", Payload: &clientv1.Envelope_Like{Like: m}}
	m.ProtoReflect().SetUnknown([]byte{0x20, 99})
	got, err := DecodeRequest(marshal(t, e))
	if err != nil || !proto.Equal(e, got) {
		t.Fatalf("valid like: %v", err)
	}
	for _, edit := range []func(*clientv1.Like){
		func(l *clientv1.Like) { l.LiveId = "" }, func(l *clientv1.Like) { l.JoinedRevision = 0 },
		func(l *clientv1.Like) { l.EventId = make([]byte, 15) }, func(l *clientv1.Like) { l.EventId = make([]byte, 17) },
	} {
		bad := proto.Clone(e).(*clientv1.Envelope)
		edit(bad.GetLike())
		if _, err := DecodeRequest(marshal(t, bad)); err != ErrInvalidEnvelope {
			t.Errorf("invalid like: %v", err)
		}
	}
}

func TestSendChatAC05(t *testing.T) {
	m := &clientv1.SendChat{LiveId: "L1", JoinedRevision: 4, EventId: make([]byte, 16), Text: "大家好！"}
	e := &clientv1.Envelope{Version: 1, RequestId: "chat-1", RoomId: 1001, SessionId: "b", Payload: &clientv1.Envelope_SendChat{SendChat: m}}
	e.ProtoReflect().SetUnknown([]byte{0xa0, 6, 1})
	check := func(want error) {
		t.Helper()
		r, err := DecodeRequest(marshal(t, e))
		if err != want || err == nil && !proto.Equal(e, r) {
			t.Errorf("got %v want %v", err, want)
		}
	}
	check(nil)
	for _, edit := range []func(){func() { m.LiveId = "" }, func() { m.JoinedRevision = 0 }, func() { m.EventId = make([]byte, 15) }, func() { m.EventId = make([]byte, 17) }} {
		saved := proto.Clone(m).(*clientv1.SendChat)
		edit()
		check(ErrInvalidEnvelope)
		m = saved
		e.Payload = &clientv1.Envelope_SendChat{SendChat: m}
	}
	wire := marshal(t, e)
	wire[len(wire)-4] = 255
	if _, err := DecodeRequest(wire); err != ErrMalformedMessage {
		t.Fatalf("invalid UTF8: %v", err)
	}
	e.Payload = &clientv1.Envelope_InteractionBatch{InteractionBatch: &clientv1.InteractionBatch{}}
	check(ErrUnexpectedPayload)
	e.Payload = &clientv1.Envelope_InteractionAck{InteractionAck: &clientv1.InteractionAck{}}
	check(ErrUnexpectedPayload)
}

func TestDecodeJoinRoom(t *testing.T) {
	want := joinRequest()
	got, err := DecodeJoinRoom(marshal(t, want))
	if err != nil || !proto.Equal(got, want) {
		t.Fatalf("got %v, %v; want %v", got, err, want)
	}
}

func expectRejected(t *testing.T, data []byte, want string) {
	t.Helper()
	got, err := DecodeJoinRoom(data)
	if got != nil || err == nil || err.Error() != want {
		t.Errorf("Go: got %v, %v; want no message and %s", got, err, want)
	} else {
		t.Logf("Go: %s", want)
	}
}

func TestDecodeUnsupportedVersion(t *testing.T) {
	req := joinRequest()
	req.Version = 2
	expectRejected(t, marshal(t, req), "UNSUPPORTED_VERSION")
	req.Version = 0
	expectRejected(t, marshal(t, req), "UNSUPPORTED_VERSION")
	expectRejected(t, append(marshal(t, req), 0x08, 0), "UNSUPPORTED_VERSION")
}

func TestDecodeTruncatedThenValid(t *testing.T) {
	want := joinRequest()
	good := marshal(t, want)
	expectRejected(t, append(good, 0x52, 2, 0x0a), "MALFORMED_MESSAGE")
	got, err := DecodeJoinRoom(good)
	if err != nil || !proto.Equal(got, want) {
		t.Fatalf("after truncation: got %v, %v", got, err)
	}
}

func TestDecodeInvalidIDs(t *testing.T) {
	req := joinRequest()
	req.RequestId = ""
	expectRejected(t, marshal(t, req), "INVALID_ENVELOPE")
	req.Version = 2
	expectRejected(t, marshal(t, req), "UNSUPPORTED_VERSION")
	req = joinRequest()
	req.RoomId = 0
	expectRejected(t, marshal(t, req), "INVALID_ENVELOPE")
}

func TestDecodeUnexpectedPayload(t *testing.T) {
	req := joinRequest()
	req.Payload = nil
	expectRejected(t, marshal(t, req), "UNEXPECTED_PAYLOAD")
	expectRejected(t, append(marshal(t, req), 0x62, 0), "UNEXPECTED_PAYLOAD")
	req.Payload = &clientv1.Envelope_Joined{Joined: &clientv1.Joined{}}
	expectRejected(t, marshal(t, req), "UNEXPECTED_PAYLOAD")
	req.RoomId = 0
	expectRejected(t, marshal(t, req), "INVALID_ENVELOPE")
}

func TestDecodeEmptyNickname(t *testing.T) {
	req := joinRequest()
	req.GetJoinRoom().Nickname = ""
	got, err := DecodeJoinRoom(marshal(t, req))
	if err != nil || !proto.Equal(got, req) {
		t.Fatalf("got %v, %v; want %v", got, err, req)
	}
}

func TestSessionRequestAC01(t *testing.T) {
	req := &clientv1.Envelope{Version: 1, RequestId: "login", Payload: &clientv1.Envelope_Connect{Connect: &clientv1.Connect{Credential: "local"}}}
	got, err := DecodeRequest(marshal(t, req))
	if err != nil || !proto.Equal(got, req) {
		t.Fatalf("roomless Connect rejected: %v", err)
	}
}

func TestMicDirectionAC26(t *testing.T) {
	const validCmd = "0123456789abcdef0123456789abcdef"
	e := joinRequest()
	check := func(want error) {
		t.Helper()
		_, err := DecodeRequest(marshal(t, e))
		if err != want {
			t.Errorf("got %v want %v", err, want)
		}
	}
	e.CommandId = validCmd
	e.Payload = &clientv1.Envelope_ApplyMic{ApplyMic: &clientv1.ApplyMic{LiveId: "L1"}}
	check(nil)
	d := &clientv1.DecideMic{LiveId: "L1", ApplicationId: "Q1"}
	e.Payload = &clientv1.Envelope_DecideMic{DecideMic: d}
	check(ErrInvalidEnvelope)
	d.Decision = clientv1.MicDecision_MIC_APPROVE
	check(nil)
	e.Payload = &clientv1.Envelope_LeaveMic{LeaveMic: &clientv1.LeaveMic{LiveId: "L1", ApplicationId: "Q1"}}
	check(nil)
	e.CommandId = ""
	e.Payload = &clientv1.Envelope_MicQuery{MicQuery: &clientv1.GetMicStatus{ApplicationId: "Q1"}}
	check(nil)
	e.GetMicQuery().ApplicationId = ""
	check(ErrInvalidEnvelope)
	e.Payload = &clientv1.Envelope_MicUpdated{MicUpdated: &clientv1.MicUpdated{Access: "fake"}}
	check(ErrUnexpectedPayload)
}

func TestCommandIDAndResultBoundaryAC49(t *testing.T) {
	const validCmd = "0123456789abcdef0123456789abcdef"
	check := func(e *clientv1.Envelope, want error) {
		t.Helper()
		_, err := DecodeRequest(marshal(t, e))
		if err != want {
			t.Errorf("got %v want %v", err, want)
		}
	}
	// Missing or invalid command_id on StartLive / StopLive must fail.
	start := &clientv1.Envelope{Version: 1, RequestId: "live-1", SessionId: "s1", RoomId: 1001, Payload: &clientv1.Envelope_StartLive{StartLive: &clientv1.StartLive{}}}
	check(start, ErrInvalidEnvelope)
	start.CommandId = "0123456789ABCDEF0123456789abcdef" // uppercase rejected
	check(start, ErrInvalidEnvelope)
	start.CommandId = "short"
	check(start, ErrInvalidEnvelope)
	start.CommandId = validCmd
	check(start, nil)

	// Ping carrying command_id must fail.
	ping := &clientv1.Envelope{Version: 1, RequestId: "ping-1", SessionId: "s1", CommandId: validCmd, Payload: &clientv1.Envelope_Ping{Ping: &clientv1.Ping{}}}
	check(ping, ErrInvalidEnvelope)

	// GetCommandResult valid & invalid cases.
	q := &clientv1.Envelope{Version: 1, RequestId: "res-1", SessionId: "s1", RoomId: 1001, Payload: &clientv1.Envelope_GetCommandResult{GetCommandResult: &clientv1.GetCommandResult{CommandId: validCmd}}}
	check(q, nil)
	q.CommandId = validCmd // top-level command_id forbidden on query
	check(q, ErrInvalidEnvelope)
	q.CommandId = ""
	q.GetGetCommandResult().CommandId = "not-hex"
	check(q, ErrInvalidEnvelope)

	// Wrong direction: client sending CommandResult must be rejected.
	wrongDir := &clientv1.Envelope{Version: 1, RequestId: "res-2", SessionId: "s1", RoomId: 1001, Payload: &clientv1.Envelope_CommandResult_{CommandResult_: &clientv1.CommandResult{CommandId: validCmd}}}
	check(wrongDir, ErrUnexpectedPayload)
}

func TestGetRoomDirectionAC04(t *testing.T) {
	req := joinRequest()
	req.Payload = &clientv1.Envelope_GetRoom{GetRoom: &clientv1.GetRoom{}}
	data := append(marshal(t, req), 0xa0, 0x06, 0x07)
	if r, err := DecodeRequest(data); err != nil || r.GetGetRoom() == nil {
		t.Fatal(err)
	}
	req.Payload = &clientv1.Envelope_RoomProfile{RoomProfile: &clientv1.RoomProfile{}}
	if _, err := DecodeRequest(marshal(t, req)); err != ErrUnexpectedPayload {
		t.Fatal(err)
	}
}
