package signaling

import (
	"testing"

	clientv1 "github.com/Hex4C59/live-mesh/generated/go/client/v1"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/descriptorpb"
)

func TestSignalingContract(t *testing.T) {
	file := (&clientv1.Envelope{}).ProtoReflect().Descriptor().ParentFile()
	if file.Path() != "client/v1/signaling.proto" {
		t.Fatalf("unexpected v1 descriptor path %q", file.Path())
	}
	if file.Syntax() != protoreflect.Proto3 || file.Package() != "livemesh.client.v1" {
		t.Fatalf("unexpected schema: %s %s", file.Syntax(), file.Package())
	}
	if got := file.Options().(*descriptorpb.FileOptions).GetGoPackage(); got != "github.com/Hex4C59/live-mesh/generated/go/client/v1;clientv1" {
		t.Errorf("unexpected go_package %q", got)
	}

	kinds := file.Enums().ByName("InteractionKind")
	if kinds == nil || kinds.Values().Len() != 3 {
		t.Fatal("missing interaction kinds")
	}
	for n, name := range []protoreflect.Name{"INTERACTION_UNSPECIFIED", "INTERACTION_CHAT", "INTERACTION_LIKE"} {
		if v := kinds.Values().ByNumber(protoreflect.EnumNumber(n)); v == nil || v.Name() != name {
			t.Fatal("unexpected interaction kind", n)
		}
	}
	type field struct {
		name    protoreflect.Name
		number  protoreflect.FieldNumber
		kind    protoreflect.Kind
		payload protoreflect.FullName
	}
	for message, fields := range map[protoreflect.Name][]field{
		"Envelope": {
			{"version", 1, protoreflect.Uint32Kind, ""},
			{"request_id", 2, protoreflect.StringKind, ""},
			{"session_id", 3, protoreflect.StringKind, ""},
			{"room_id", 4, protoreflect.Uint64Kind, ""},
			{"join_room", 10, protoreflect.MessageKind, "livemesh.client.v1.JoinRoom"},
			{"joined", 11, protoreflect.MessageKind, "livemesh.client.v1.Joined"},
			{"connect", 20, protoreflect.MessageKind, "livemesh.client.v1.Connect"},
			{"connected", 21, protoreflect.MessageKind, "livemesh.client.v1.Connected"},
			{"ping", 22, protoreflect.MessageKind, "livemesh.client.v1.Ping"},
			{"pong", 23, protoreflect.MessageKind, "livemesh.client.v1.Pong"},
			{"error", 24, protoreflect.MessageKind, "livemesh.client.v1.Error"},
			{"resume", 25, protoreflect.MessageKind, "livemesh.client.v1.Resume"},
			{"resumed", 26, protoreflect.MessageKind, "livemesh.client.v1.Resumed"},
			{"ack_events", 27, protoreflect.MessageKind, "livemesh.client.v1.AckEvents"},
			{"event_seq", 5, protoreflect.Uint64Kind, ""},
			{"command_id", 6, protoreflect.StringKind, ""},
			{"leave_room", 30, protoreflect.MessageKind, "livemesh.client.v1.LeaveRoom"},
			{"left", 31, protoreflect.MessageKind, "livemesh.client.v1.Left"},
			{"room_snapshot", 32, protoreflect.MessageKind, "livemesh.client.v1.RoomSnapshot"},
			{"get_room", 33, protoreflect.MessageKind, "livemesh.client.v1.GetRoom"},
			{"room_profile", 34, protoreflect.MessageKind, "livemesh.client.v1.RoomProfile"},
			{"start_live", 40, protoreflect.MessageKind, "livemesh.client.v1.StartLive"},
			{"stop_live", 41, protoreflect.MessageKind, "livemesh.client.v1.StopLive"},
			{"get_operation", 42, protoreflect.MessageKind, "livemesh.client.v1.GetOperation"},
			{"operation_status", 43, protoreflect.MessageKind, "livemesh.client.v1.OperationStatus"},
			{"live_snapshot", 44, protoreflect.MessageKind, "livemesh.client.v1.LiveSnapshot"},
			{"publish_access", 45, protoreflect.MessageKind, "livemesh.client.v1.PublishAccess"},
			{"get_command_result", 46, protoreflect.MessageKind, "livemesh.client.v1.GetCommandResult"},
			{"command_result", 47, protoreflect.MessageKind, "livemesh.client.v1.CommandResult"},
			{"watch_query", 50, protoreflect.MessageKind, "livemesh.client.v1.GetWatchStatus"},
			{"watch_status", 51, protoreflect.MessageKind, "livemesh.client.v1.WatchStatus"},
			{"watch_changed", 52, protoreflect.MessageKind, "livemesh.client.v1.WatchChanged"},
			{"apply_mic", 60, protoreflect.MessageKind, "livemesh.client.v1.ApplyMic"},
			{"decide_mic", 61, protoreflect.MessageKind, "livemesh.client.v1.DecideMic"},
			{"leave_mic", 62, protoreflect.MessageKind, "livemesh.client.v1.LeaveMic"},
			{"mic_query", 63, protoreflect.MessageKind, "livemesh.client.v1.GetMicStatus"},
			{"mic_status", 64, protoreflect.MessageKind, "livemesh.client.v1.MicStatus"},
			{"mic_requested", 65, protoreflect.MessageKind, "livemesh.client.v1.MicRequested"},
			{"mic_updated", 66, protoreflect.MessageKind, "livemesh.client.v1.MicUpdated"},
			{"mic_changed", 67, protoreflect.MessageKind, "livemesh.client.v1.MicChanged"},
			{"send_chat", 70, protoreflect.MessageKind, "livemesh.client.v1.SendChat"},
			{"interaction_ack", 71, protoreflect.MessageKind, "livemesh.client.v1.InteractionAck"},
			{"interaction_batch", 72, protoreflect.MessageKind, "livemesh.client.v1.InteractionBatch"},
			{"like", 73, protoreflect.MessageKind, "livemesh.client.v1.Like"},
			{"get_room_rank", 80, protoreflect.MessageKind, "livemesh.client.v1.GetRoomRank"},
			{"rank_snapshot", 81, protoreflect.MessageKind, "livemesh.client.v1.RankSnapshot"},
			{"get_hot_rooms", 82, protoreflect.MessageKind, "livemesh.client.v1.GetHotRooms"},
			{"heat_snapshot", 83, protoreflect.MessageKind, "livemesh.client.v1.HeatSnapshot"},
			{"degradation_changed", 84, protoreflect.MessageKind, "livemesh.client.v1.DegradationChanged"},
		},
		"DegradationChanged": {{"live_id", 1, protoreflect.StringKind, ""}, {"joined_revision", 2, protoreflect.Uint64Kind, ""}, {"revision", 3, protoreflect.Uint64Kind, ""}, {"level", 4, protoreflect.Uint32Kind, ""}},
		"GetHotRooms":        {{"limit", 1, protoreflect.Uint32Kind, ""}},
		"HeatEntry":          {{"position", 1, protoreflect.Uint32Kind, ""}, {"room_id", 2, protoreflect.Uint64Kind, ""}, {"live_id", 3, protoreflect.StringKind, ""}, {"score", 4, protoreflect.Uint64Kind, ""}},
		"HeatSnapshot":       {{"limit", 1, protoreflect.Uint32Kind, ""}, {"window_start_ms", 2, protoreflect.Int64Kind, ""}, {"window_end_ms", 3, protoreflect.Int64Kind, ""}, {"as_of_ms", 4, protoreflect.Int64Kind, ""}, {"entries", 5, protoreflect.MessageKind, "livemesh.client.v1.HeatEntry"}},
		"GetRoomRank":        {{"live_id", 1, protoreflect.StringKind, ""}, {"joined_revision", 2, protoreflect.Uint64Kind, ""}, {"limit", 3, protoreflect.Uint32Kind, ""}},
		"RankEntry":          {{"user_id", 1, protoreflect.StringKind, ""}, {"score", 2, protoreflect.Uint64Kind, ""}, {"position", 3, protoreflect.Uint64Kind, ""}},
		"RankSnapshot":       {{"live_id", 1, protoreflect.StringKind, ""}, {"joined_revision", 2, protoreflect.Uint64Kind, ""}, {"limit", 3, protoreflect.Uint32Kind, ""}, {"entries", 4, protoreflect.MessageKind, "livemesh.client.v1.RankEntry"}, {"self", 5, protoreflect.MessageKind, "livemesh.client.v1.RankEntry"}, {"as_of_ms", 6, protoreflect.Int64Kind, ""}, {"lag_ms", 7, protoreflect.Uint64Kind, ""}, {"version", 8, protoreflect.Uint64Kind, ""}},
		"Like":               {{"live_id", 1, protoreflect.StringKind, ""}, {"joined_revision", 2, protoreflect.Uint64Kind, ""}, {"event_id", 3, protoreflect.BytesKind, ""}},
		"LikeDelta":          {{"delta", 1, protoreflect.Uint32Kind, ""}, {"total", 2, protoreflect.Uint64Kind, ""}},
		"SendChat":           {{"live_id", 1, protoreflect.StringKind, ""}, {"joined_revision", 2, protoreflect.Uint64Kind, ""}, {"event_id", 3, protoreflect.BytesKind, ""}, {"text", 4, protoreflect.StringKind, ""}},
		"InteractionAck":     {{"live_id", 1, protoreflect.StringKind, ""}, {"joined_revision", 2, protoreflect.Uint64Kind, ""}, {"event_id", 3, protoreflect.BytesKind, ""}, {"duplicate", 4, protoreflect.BoolKind, ""}, {"kind", 5, protoreflect.EnumKind, "livemesh.client.v1.InteractionKind"}},
		"InteractionBatch":   {{"live_id", 1, protoreflect.StringKind, ""}, {"joined_revision", 2, protoreflect.Uint64Kind, ""}, {"batch_id", 3, protoreflect.Uint64Kind, ""}, {"chats", 4, protoreflect.MessageKind, "livemesh.client.v1.ChatMessage"}, {"likes", 5, protoreflect.MessageKind, "livemesh.client.v1.LikeDelta"}},
		"ChatMessage":        {{"user_id", 1, protoreflect.StringKind, ""}, {"text", 2, protoreflect.StringKind, ""}},
		"ApplyMic":           {{"live_id", 1, protoreflect.StringKind, ""}},
		"DecideMic":          {{"live_id", 1, protoreflect.StringKind, ""}, {"application_id", 2, protoreflect.StringKind, ""}, {"decision", 3, protoreflect.EnumKind, "livemesh.client.v1.MicDecision"}},
		"LeaveMic":           {{"live_id", 1, protoreflect.StringKind, ""}, {"application_id", 2, protoreflect.StringKind, ""}},
		"GetMicStatus":       {{"application_id", 1, protoreflect.StringKind, ""}},
		"MicStatus":          {{"application_id", 1, protoreflect.StringKind, ""}, {"live_id", 2, protoreflect.StringKind, ""}, {"user_id", 3, protoreflect.StringKind, ""}, {"revision", 4, protoreflect.Uint64Kind, ""}, {"state", 5, protoreflect.EnumKind, "livemesh.client.v1.MicState"}, {"reason", 6, protoreflect.StringKind, ""}, {"revoke", 7, protoreflect.EnumKind, "livemesh.client.v1.OperationState"}, {"revoke_reason", 8, protoreflect.StringKind, ""}},
		"MicRequested":       {{"joined_revision", 1, protoreflect.Uint64Kind, ""}, {"status", 2, protoreflect.MessageKind, "livemesh.client.v1.MicStatus"}},
		"MicUpdated":         {{"joined_revision", 1, protoreflect.Uint64Kind, ""}, {"status", 2, protoreflect.MessageKind, "livemesh.client.v1.MicStatus"}, {"access", 3, protoreflect.StringKind, ""}, {"subscribe_access", 4, protoreflect.StringKind, ""}},
		"MicChanged":         {{"live_id", 1, protoreflect.StringKind, ""}, {"revision", 2, protoreflect.Uint64Kind, ""}, {"seat", 3, protoreflect.Uint32Kind, ""}, {"user_id", 4, protoreflect.StringKind, ""}},
		"GetWatchStatus":     {{"watch_id", 1, protoreflect.StringKind, ""}},
		"WatchStatus": {
			{"watch_id", 1, protoreflect.StringKind, ""}, {"live_id", 2, protoreflect.StringKind, ""},
			{"generation", 3, protoreflect.Uint64Kind, ""}, {"revision", 4, protoreflect.Uint64Kind, ""},
			{"state", 5, protoreflect.EnumKind, "livemesh.client.v1.WatchState"}, {"reason", 6, protoreflect.StringKind, ""},
			{"revoke", 7, protoreflect.EnumKind, "livemesh.client.v1.OperationState"}, {"revoke_reason", 8, protoreflect.StringKind, ""},
		},
		"WatchChanged": {{"joined_revision", 1, protoreflect.Uint64Kind, ""}, {"status", 2, protoreflect.MessageKind, "livemesh.client.v1.WatchStatus"}, {"access", 3, protoreflect.StringKind, ""}},
		"Connect":      {{"credential", 1, protoreflect.StringKind, ""}},
		"Connected":    {{"heartbeat_interval_ms", 1, protoreflect.Uint32Kind, ""}, {"resume_credential", 2, protoreflect.BytesKind, ""}},
		"Resumed":      {{"heartbeat_interval_ms", 1, protoreflect.Uint32Kind, ""}, {"resume_credential", 2, protoreflect.BytesKind, ""}},
		"Resume":       {{"previous_session_id", 1, protoreflect.StringKind, ""}, {"resume_credential", 2, protoreflect.BytesKind, ""}, {"cursor", 3, protoreflect.MessageKind, "livemesh.client.v1.ResumeCursor"}},
		"ResumeCursor": {{"room_id", 1, protoreflect.Uint64Kind, ""}, {"joined_revision", 2, protoreflect.Uint64Kind, ""}, {"live_id", 3, protoreflect.StringKind, ""}, {"event_seq", 4, protoreflect.Uint64Kind, ""}},
		"AckEvents":    {{"joined_revision", 1, protoreflect.Uint64Kind, ""}, {"event_seq", 2, protoreflect.Uint64Kind, ""}},
		"Ping":         {}, "Pong": {},
		"Error":           {{"code", 1, protoreflect.StringKind, ""}, {"retry_after_ms", 2, protoreflect.Uint32Kind, ""}},
		"JoinRoom":        {{"nickname", 1, protoreflect.StringKind, ""}, {"recover", 2, protoreflect.BoolKind, ""}},
		"Joined":          {{"room_title", 1, protoreflect.StringKind, ""}, {"self_user_id", 2, protoreflect.StringKind, ""}, {"roster", 3, protoreflect.MessageKind, "livemesh.client.v1.Roster"}, {"live", 4, protoreflect.MessageKind, "livemesh.client.v1.LiveSnapshot"}, {"mic", 5, protoreflect.MessageKind, "livemesh.client.v1.MicChanged"}, {"like_total", 6, protoreflect.Uint64Kind, ""}, {"recovery", 7, protoreflect.MessageKind, "livemesh.client.v1.Recovery"}, {"protection", 8, protoreflect.MessageKind, "livemesh.client.v1.DegradationChanged"}},
		"LeaveRoom":       {},
		"StartLive":       {},
		"StopLive":        {{"live_id", 1, protoreflect.StringKind, ""}},
		"GetOperation":    {{"operation_id", 1, protoreflect.StringKind, ""}},
		"OperationStatus": {{"live_id", 1, protoreflect.StringKind, ""}, {"operation_id", 2, protoreflect.StringKind, ""}, {"kind", 3, protoreflect.EnumKind, "livemesh.client.v1.OperationKind"}, {"status", 4, protoreflect.EnumKind, "livemesh.client.v1.OperationState"}, {"reason", 5, protoreflect.StringKind, ""}},
		"LiveSnapshot":    {{"live_id", 1, protoreflect.StringKind, ""}, {"phase", 2, protoreflect.EnumKind, "livemesh.client.v1.LivePhase"}, {"revision", 3, protoreflect.Uint64Kind, ""}},
		"PublishAccess":   {{"live_id", 1, protoreflect.StringKind, ""}, {"operation_id", 2, protoreflect.StringKind, ""}, {"access", 3, protoreflect.StringKind, ""}},
		"Left":            {{"revision", 1, protoreflect.Uint64Kind, ""}},
		"GetRoom":         {},
		"RoomProfile":     {{"room_title", 1, protoreflect.StringKind, ""}, {"owner_id", 2, protoreflect.StringKind, ""}, {"profile_version", 3, protoreflect.Int64Kind, ""}},
		"RoomSnapshot":    {{"roster", 1, protoreflect.MessageKind, "livemesh.client.v1.Roster"}},
		"Roster":          {{"revision", 1, protoreflect.Uint64Kind, ""}, {"members", 2, protoreflect.MessageKind, "livemesh.client.v1.Member"}},
		"Member":          {{"user_id", 1, protoreflect.StringKind, ""}, {"nickname", 2, protoreflect.StringKind, ""}, {"role", 3, protoreflect.EnumKind, "livemesh.client.v1.Role"}},
	} {
		desc := file.Messages().ByName(message)
		if desc == nil || desc.Fields().Len() != len(fields) {
			t.Fatalf("missing message or unexpected field count: %s", message)
		}
		for _, want := range fields {
			got := desc.Fields().ByName(want.name)
			cardinality := protoreflect.Optional
			if message == "Roster" && want.name == "members" || message == "InteractionBatch" && want.name == "chats" || (message == "RankSnapshot" || message == "HeatSnapshot") && want.name == "entries" {
				cardinality = protoreflect.Repeated
			}
			if got == nil || got.Number() != want.number || got.Kind() != want.kind || got.Cardinality() != cardinality {
				t.Errorf("%s.%s: want %s %s at %d, got %v", message, want.name, cardinality, want.kind, want.number, got)
				continue
			}
			group := got.ContainingOneof()
			if want.payload == "" || message != "Envelope" {
				if (want.kind == protoreflect.MessageKind && got.Message().FullName() != want.payload) || (want.kind == protoreflect.EnumKind && got.Enum().FullName() != want.payload) {
					t.Errorf("unexpected nested type: %v", got)
				}
				if message == "Joined" && want.name == "like_total" || message == "Error" && want.name == "retry_after_ms" || message == "DegradationChanged" && want.name == "level" {
					if !got.HasOptionalKeyword() || group == nil || !group.IsSynthetic() {
						t.Errorf("zero and absent %s must differ", want.name)
					}
				} else if group != nil {
					t.Errorf("%s.%s unexpectedly in oneof %s", message, want.name, group.Name())
				}
			} else if group == nil || group.Name() != "payload" || got.Message().FullName() != want.payload {
				t.Errorf("%s.%s: want %s in oneof payload", message, want.name, want.payload)
			}
		}
	}
}
func TestRecoveryDirectionAC40(t *testing.T) {
	r := &clientv1.Resume{PreviousSessionId: "one", ResumeCredential: []byte("token")}
	m := &clientv1.Envelope{Version: 1, RequestId: "r", Payload: &clientv1.Envelope_Resume{Resume: r}}
	check := func(want error) {
		t.Helper()
		data, _ := proto.Marshal(m)
		if _, err := DecodeRequest(data); err != want {
			t.Fatalf("got %v want %v", err, want)
		}
	}
	check(nil)
	m.RoomId = 1
	check(ErrInvalidEnvelope)
	m.RoomId = 0
	m.SessionId = "x"
	check(ErrInvalidEnvelope)
	m.SessionId = ""
	r.ResumeCredential = nil
	check(ErrInvalidEnvelope)
	m.Payload = &clientv1.Envelope_Resumed{Resumed: &clientv1.Resumed{}}
	check(ErrUnexpectedPayload)
	m.Payload = &clientv1.Envelope_AckEvents{AckEvents: &clientv1.AckEvents{JoinedRevision: 1, EventSeq: 1}}
	check(ErrInvalidEnvelope)
	m.RoomId = 1
	m.SessionId = "s"
	check(nil)
	m.EventSeq = 3
	check(ErrInvalidEnvelope)
}
