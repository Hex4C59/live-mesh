//go:build interop

package signaling

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	clientv1 "github.com/Hex4C59/live-mesh/generated/go/client/v1"
	"google.golang.org/protobuf/encoding/protowire"
)

type ids struct {
	request string
	room    uint64
}

var first = ids{"join-0007", 9007199254740993}

func helper(t *testing.T, dir string, args ...string) string {
	t.Helper()
	path := os.Getenv("LIVEMESH_INTEROP_HELPER")
	if !filepath.IsAbs(path) {
		t.Fatal("set LIVEMESH_INTEROP_HELPER to the absolute path of signaling_interop.exe")
	}
	cmd := exec.CommandContext(t.Context(), path, args...)
	cmd.Dir = dir
	var diagnostics bytes.Buffer
	cmd.Stderr = &diagnostics
	output, err := cmd.Output()
	if diagnostics.Len() > 0 {
		t.Logf("C++ stderr: %s", diagnostics.String())
	}
	if err != nil {
		t.Fatalf("C++ %v: %v: %s", args, err, output)
	}
	return strings.TrimSpace(string(output))
}

func cppRequest(t *testing.T, id ids) []byte {
	t.Helper()
	dir := t.TempDir()
	helper(t, dir, "write", id.request, strconv.FormatUint(id.room, 10))
	data, err := os.ReadFile(filepath.Join(dir, "request.bin"))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func readRequest(t *testing.T, data []byte, want ids) *clientv1.Envelope {
	t.Helper()
	got, err := DecodeJoinRoom(data)
	if err != nil || got.GetVersion() != 1 || got.GetRequestId() != want.request ||
		got.GetRoomId() != want.room || got.GetJoinRoom().GetNickname() != "小林" {
		t.Fatalf("C++ -> Go: got %v, %v; want v1 JoinRoom %v 小林", got, err, want)
	}
	t.Logf("C++ -> Go: v1 JoinRoom %s %d 小林", got.RequestId, got.RoomId)
	return got
}

func TestInteropAC01(t *testing.T) {
	readRequest(t, cppRequest(t, first), first)
}

func response(req *clientv1.Envelope) *clientv1.Envelope {
	return &clientv1.Envelope{
		Version:   1,
		RequestId: req.RequestId,
		RoomId:    req.RoomId,
		Payload:   &clientv1.Envelope_Joined{Joined: &clientv1.Joined{RoomTitle: "晚间直播"}},
	}
}

func checkResponse(t *testing.T, id ids, data []byte, want string) {
	t.Helper()
	checkResponses(t, id, want, data)
}

func checkResponses(t *testing.T, id ids, want string, samples ...[]byte) {
	t.Helper()
	dir := t.TempDir()
	args := []string{"read", id.request, strconv.FormatUint(id.room, 10)}
	for i, data := range samples {
		name := strconv.Itoa(i) + ".bin"
		if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
			t.Fatal(err)
		}
		args = append(args, name)
	}
	got := strings.Join(strings.Fields(helper(t, dir, args...)), " ")
	if got != want {
		t.Fatalf("Go -> C++: got %q, want %q", got, want)
	}
	t.Logf("Go -> C++: %s %d: %s", id.request, id.room, got)
}

func TestInteropAC02(t *testing.T) {
	request := readRequest(t, cppRequest(t, first), first)
	checkResponse(t, first, marshal(t, response(request)), "OK")
}

func TestInteropAC03(t *testing.T) {
	second := ids{"join-0008", 8888}
	a := readRequest(t, cppRequest(t, first), first)
	b := readRequest(t, cppRequest(t, second), second)
	checkResponse(t, first, marshal(t, response(a)), "OK")
	checkResponse(t, second, marshal(t, response(b)), "OK")
	t.Run("request_id", func(t *testing.T) {
		bad := response(a)
		bad.RequestId = b.RequestId
		checkResponse(t, first, marshal(t, bad), "CORRELATION_MISMATCH")
	})
	t.Run("room_id", func(t *testing.T) {
		bad := response(a)
		bad.RoomId = b.RoomId
		checkResponse(t, first, marshal(t, bad), "CORRELATION_MISMATCH")
	})
}

func TestInteropAC04(t *testing.T) {
	extra := protowire.AppendVarint(protowire.AppendTag(nil, 100, protowire.VarintType), 7)
	req := readRequest(t, append(cppRequest(t, first), extra...), first)
	checkResponse(t, first, append(marshal(t, response(req)), extra...), "OK")
}

// Replace one wire field without re-encoding the rest of the original sample.
// Explicit zero and missing must be tested separately even with proto3 defaults.
func replaceField(t *testing.T, data []byte, field protowire.Number, replacement []byte) []byte {
	t.Helper()
	start, end := fieldBounds(t, data, field)
	out := append([]byte{}, data[:start]...)
	out = append(out, replacement...)
	return append(out, data[end:]...)
}

func fieldBounds(t *testing.T, data []byte, field protowire.Number) (int, int) {
	t.Helper()
	for offset := 0; offset < len(data); {
		num, _, n := protowire.ConsumeField(data[offset:])
		if n < 0 {
			t.Fatal(protowire.ParseError(n))
		}
		if num == field {
			return offset, offset + n
		}
		offset += n
	}
	t.Fatalf("no field %d in sample", field)
	return 0, 0
}

func rejectBoth(t *testing.T, field protowire.Number, replacement []byte, want string) {
	t.Helper()
	raw := cppRequest(t, first)
	reply := marshal(t, response(readRequest(t, raw, first)))
	expectRejected(t, replaceField(t, raw, field, replacement), want)
	checkResponse(t, first, replaceField(t, reply, field, replacement), want)
}

func TestInteropAC05(t *testing.T) {
	for name, version := range map[string][]byte{
		"two":           {0x08, 2},
		"explicit_zero": {0x08, 0},
		"missing":       nil,
	} {
		t.Run(name, func(t *testing.T) { rejectBoth(t, 1, version, "UNSUPPORTED_VERSION") })
	}
}

// Put the populated length-delimited payload last, regardless of serialization order.
func truncated(t *testing.T, data []byte, field protowire.Number) []byte {
	t.Helper()
	start, end := fieldBounds(t, data, field)
	_, typ, n := protowire.ConsumeTag(data[start:end])
	if typ != protowire.BytesType || n < 0 {
		t.Fatal("expected a length-delimited payload")
	}
	if value, size := protowire.ConsumeBytes(data[start+n : end]); size < 0 || len(value) == 0 {
		t.Fatal("expected a populated payload")
	}
	rest := append([]byte{}, data[:start]...)
	rest = append(rest, data[end:]...)
	return append(rest, data[start:end-1]...)
}

func TestInteropAC06(t *testing.T) {
	raw := cppRequest(t, first)
	expectRejected(t, truncated(t, raw, 10), "MALFORMED_MESSAGE")
	good := marshal(t, response(readRequest(t, raw, first)))
	checkResponses(t, first, "MALFORMED_MESSAGE OK", truncated(t, good, 11), good)
}

func TestInteropAC07(t *testing.T) {
	for _, tc := range []struct {
		name  string
		field protowire.Number
		value []byte
	}{
		{"empty_request_id", 2, []byte{0x12, 0}},
		{"no_request_id", 2, nil},
		{"zero_room_id", 4, []byte{0x20, 0}},
		{"no_room_id", 4, nil},
	} {
		t.Run(tc.name, func(t *testing.T) { rejectBoth(t, tc.field, tc.value, "INVALID_ENVELOPE") })
	}
}

func TestInteropAC08(t *testing.T) {
	raw := cppRequest(t, first)
	reply := marshal(t, response(readRequest(t, raw, first)))
	// Unknown length-delimited field 12 containing a nested string.
	unknown := protowire.AppendBytes(protowire.AppendTag(nil, 12, protowire.BytesType), []byte{0x0a, 1, 'x'})
	for name, replacement := range map[string][]byte{"missing": nil, "unknown": unknown} {
		t.Run(name, func(t *testing.T) {
			expectRejected(t, replaceField(t, raw, 10, replacement), "UNEXPECTED_PAYLOAD")
			checkResponse(t, first, replaceField(t, reply, 11, replacement), "UNEXPECTED_PAYLOAD")
		})
	}
	t.Run("wrong_direction", func(t *testing.T) {
		expectRejected(t, reply, "UNEXPECTED_PAYLOAD")
		checkResponse(t, first, raw, "UNEXPECTED_PAYLOAD")
	})
}
