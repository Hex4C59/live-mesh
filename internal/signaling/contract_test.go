package signaling

import (
	"testing"

	clientv1 "github.com/Hex4C59/live-mesh/gen/go/client/v1"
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
	if got := file.Options().(*descriptorpb.FileOptions).GetGoPackage(); got != "github.com/Hex4C59/live-mesh/gen/go/client/v1;clientv1" {
		t.Errorf("unexpected go_package %q", got)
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
			{"leave_room", 30, protoreflect.MessageKind, "livemesh.client.v1.LeaveRoom"},
			{"left", 31, protoreflect.MessageKind, "livemesh.client.v1.Left"},
			{"room_snapshot", 32, protoreflect.MessageKind, "livemesh.client.v1.RoomSnapshot"},
		},
		"Connect":   {{"credential", 1, protoreflect.StringKind, ""}},
		"Connected": {{"heartbeat_interval_ms", 1, protoreflect.Uint32Kind, ""}},
		"Ping":      {}, "Pong": {},
		"Error":        {{"code", 1, protoreflect.StringKind, ""}},
		"JoinRoom":     {{"nickname", 1, protoreflect.StringKind, ""}},
		"Joined":       {{"room_title", 1, protoreflect.StringKind, ""}, {"self_user_id", 2, protoreflect.StringKind, ""}, {"roster", 3, protoreflect.MessageKind, "livemesh.client.v1.Roster"}},
		"LeaveRoom":    {},
		"Left":         {{"revision", 1, protoreflect.Uint64Kind, ""}},
		"RoomSnapshot": {{"roster", 1, protoreflect.MessageKind, "livemesh.client.v1.Roster"}},
		"Roster":       {{"revision", 1, protoreflect.Uint64Kind, ""}, {"members", 2, protoreflect.MessageKind, "livemesh.client.v1.Member"}},
		"Member":       {{"user_id", 1, protoreflect.StringKind, ""}, {"nickname", 2, protoreflect.StringKind, ""}, {"role", 3, protoreflect.EnumKind, "livemesh.client.v1.Role"}},
	} {
		desc := file.Messages().ByName(message)
		if desc == nil || desc.Fields().Len() != len(fields) {
			t.Fatalf("missing message or unexpected field count: %s", message)
		}
		for _, want := range fields {
			got := desc.Fields().ByName(want.name)
			cardinality := protoreflect.Optional
			if message == "Roster" && want.name == "members" {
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
				if group != nil {
					t.Errorf("%s.%s unexpectedly in oneof %s", message, want.name, group.Name())
				}
			} else if group == nil || group.Name() != "payload" || got.Message().FullName() != want.payload {
				t.Errorf("%s.%s: want %s in oneof payload", message, want.name, want.payload)
			}
		}
	}
}
