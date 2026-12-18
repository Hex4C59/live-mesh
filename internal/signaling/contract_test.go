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
		},
		"Connect":   {{"credential", 1, protoreflect.StringKind, ""}},
		"Connected": {{"heartbeat_interval_ms", 1, protoreflect.Uint32Kind, ""}},
		"Ping":      {}, "Pong": {},
		"Error":    {{"code", 1, protoreflect.StringKind, ""}},
		"JoinRoom": {{"nickname", 1, protoreflect.StringKind, ""}},
		"Joined":   {{"room_title", 1, protoreflect.StringKind, ""}},
	} {
		desc := file.Messages().ByName(message)
		if desc == nil || desc.Fields().Len() != len(fields) {
			t.Fatalf("missing message or unexpected field count: %s", message)
		}
		for _, want := range fields {
			got := desc.Fields().ByName(want.name)
			if got == nil || got.Number() != want.number || got.Kind() != want.kind || got.Cardinality() != protoreflect.Optional {
				t.Errorf("%s.%s: want singular %s at %d, got %v", message, want.name, want.kind, want.number, got)
				continue
			}
			group := got.ContainingOneof()
			if want.payload == "" {
				if group != nil {
					t.Errorf("%s.%s unexpectedly in oneof %s", message, want.name, group.Name())
				}
			} else if group == nil || group.Name() != "payload" || got.Message().FullName() != want.payload {
				t.Errorf("%s.%s: want %s in oneof payload", message, want.name, want.payload)
			}
		}
	}
}
