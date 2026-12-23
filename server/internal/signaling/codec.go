package signaling

import (
	"errors"

	clientv1 "github.com/Hex4C59/live-mesh/generated/go/client/v1"
	"google.golang.org/protobuf/proto"
)

var (
	ErrMalformedMessage   = errors.New("MALFORMED_MESSAGE")
	ErrUnsupportedVersion = errors.New("UNSUPPORTED_VERSION")
	ErrInvalidEnvelope    = errors.New("INVALID_ENVELOPE")
	ErrUnexpectedPayload  = errors.New("UNEXPECTED_PAYLOAD")
)

func parse(data []byte) (*clientv1.Envelope, error) {
	var request clientv1.Envelope
	if err := proto.Unmarshal(data, &request); err != nil {
		return nil, ErrMalformedMessage
	}
	if request.Version != 1 {
		return nil, ErrUnsupportedVersion
	}
	if request.RequestId == "" {
		return nil, ErrInvalidEnvelope
	}
	return &request, nil
}

// ValidCommandID checks whether id is a 32-character lowercase hexadecimal string.
func ValidCommandID(id string) bool {
	if len(id) != 32 {
		return false
	}
	for i := 0; i < 32; i++ {
		c := id[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func requiresCommandID(p any) bool {
	switch p.(type) {
	case *clientv1.Envelope_StartLive,
		*clientv1.Envelope_StopLive,
		*clientv1.Envelope_ApplyMic,
		*clientv1.Envelope_DecideMic,
		*clientv1.Envelope_LeaveMic:
		return true
	default:
		return false
	}
}

// DecodeRequest validates the wire format. Authentication belongs to the gateway.
func DecodeRequest(data []byte) (*clientv1.Envelope, error) {
	request, err := parse(data)
	if err != nil {
		return nil, err
	}
	if request.EventSeq != 0 {
		return nil, ErrInvalidEnvelope
	}
	if requiresCommandID(request.Payload) {
		if !ValidCommandID(request.CommandId) {
			return nil, ErrInvalidEnvelope
		}
	} else if request.CommandId != "" {
		return nil, ErrInvalidEnvelope
	}
	switch request.Payload.(type) {
	case *clientv1.Envelope_Resume:
		r := request.GetResume()
		if request.SessionId != "" || request.RoomId != 0 || r.PreviousSessionId == "" || len(r.ResumeCredential) == 0 {
			return nil, ErrInvalidEnvelope
		}
	case *clientv1.Envelope_AckEvents:
		a := request.GetAckEvents()
		if request.SessionId == "" || request.RoomId == 0 || a.EventSeq == 0 || a.JoinedRevision == 0 {
			return nil, ErrInvalidEnvelope
		}
	case *clientv1.Envelope_Connect:
		if request.SessionId != "" || request.RoomId != 0 {
			return nil, ErrInvalidEnvelope
		}
	case *clientv1.Envelope_Ping, *clientv1.Envelope_GetHotRooms:
		if request.RoomId != 0 {
			return nil, ErrInvalidEnvelope
		}
	case *clientv1.Envelope_GetRoomRank:
		m := request.GetGetRoomRank()
		if request.RoomId == 0 || m.LiveId == "" || m.JoinedRevision == 0 {
			return nil, ErrInvalidEnvelope
		}
	case *clientv1.Envelope_Like:
		m := request.GetLike()
		if m.LiveId == "" || m.JoinedRevision == 0 || len(m.EventId) != 16 {
			return nil, ErrInvalidEnvelope
		}
	case *clientv1.Envelope_SendChat:
		m := request.GetSendChat()
		if m.LiveId == "" || m.JoinedRevision == 0 || len(m.EventId) != 16 {
			return nil, ErrInvalidEnvelope
		}
	case *clientv1.Envelope_ApplyMic:
		if request.GetApplyMic().LiveId == "" {
			return nil, ErrInvalidEnvelope
		}
	case *clientv1.Envelope_DecideMic:
		d := request.GetDecideMic()
		if d.LiveId == "" || d.ApplicationId == "" || (d.Decision != clientv1.MicDecision_MIC_APPROVE && d.Decision != clientv1.MicDecision_MIC_REJECT) {
			return nil, ErrInvalidEnvelope
		}
	case *clientv1.Envelope_LeaveMic:
		if d := request.GetLeaveMic(); d.LiveId == "" || d.ApplicationId == "" {
			return nil, ErrInvalidEnvelope
		}
	case *clientv1.Envelope_MicQuery:
		if request.GetMicQuery().ApplicationId == "" {
			return nil, ErrInvalidEnvelope
		}
	case *clientv1.Envelope_GetCommandResult:
		if !ValidCommandID(request.GetGetCommandResult().CommandId) {
			return nil, ErrInvalidEnvelope
		}
	case *clientv1.Envelope_GetRoom, *clientv1.Envelope_JoinRoom, *clientv1.Envelope_LeaveRoom,
		*clientv1.Envelope_StartLive, *clientv1.Envelope_StopLive, *clientv1.Envelope_GetOperation, *clientv1.Envelope_WatchQuery:
		// The gateway checks the session binding before the online room ID.
	default:
		return nil, ErrUnexpectedPayload
	}
	return request, nil
}

// DecodeJoinRoom checks room IDs before payload direction for offline signaling.
func DecodeJoinRoom(data []byte) (*clientv1.Envelope, error) {
	request, err := parse(data)
	if err != nil {
		return nil, err
	}
	if request.RoomId == 0 {
		return nil, ErrInvalidEnvelope
	}
	if request.GetJoinRoom() == nil {
		return nil, ErrUnexpectedPayload
	}
	return request, nil
}
