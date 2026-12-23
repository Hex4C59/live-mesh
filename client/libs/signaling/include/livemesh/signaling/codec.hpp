#pragma once

#include "client/v1/signaling.pb.h"

#include <cstdint>
#include <string>
#include <variant>

namespace livemesh::signaling {
enum class DecodeError { MalformedMessage, UnsupportedVersion, InvalidEnvelope, UnexpectedPayload };
using DecodeResult = std::variant<livemesh::client::v1::Envelope, DecodeError>;

std::string EncodeJoinRoom(std::string request_id, std::uint64_t room_id, std::string nickname);
bool ValidChatText(const std::string& text);
bool ValidCommandId(const std::string& id);
DecodeResult DecodeJoined(const std::string& data);
DecodeResult DecodeSession(const std::string& data);
}  // namespace livemesh::signaling
