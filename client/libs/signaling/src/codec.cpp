#include "livemesh/signaling/codec.hpp"

#include <utility>

namespace livemesh::signaling {
using livemesh::client::v1::Envelope;

std::string EncodeJoinRoom(std::string request_id, std::uint64_t room_id, std::string nickname) {
    Envelope request;
    request.set_version(1);
    request.set_request_id(std::move(request_id));
    request.set_room_id(room_id);
    request.mutable_join_room()->set_nickname(std::move(nickname));
    return request.SerializeAsString();
}

namespace {
DecodeResult Parse(const std::string& data) {
    Envelope response;
    if (!response.ParseFromString(data)) return DecodeError::MalformedMessage;
    if (response.version() != 1) return DecodeError::UnsupportedVersion;
    if (response.request_id().empty()) return DecodeError::InvalidEnvelope;
    return response;
}
}  // namespace

DecodeResult DecodeSession(const std::string& data) {
    auto result = Parse(data);
    const auto* response = std::get_if<Envelope>(&result);
    if (!response) return result;
    if (!response->has_connected() && !response->has_pong() && !response->has_error())
        return DecodeError::UnexpectedPayload;
    if (response->room_id() != 0) return DecodeError::InvalidEnvelope;
    if (response->has_error()) {
        if (!response->session_id().empty() || response->error().code().empty())
            return DecodeError::InvalidEnvelope;
    } else if (response->session_id().empty() ||
               (response->has_connected() && response->connected().heartbeat_interval_ms() != 5000)) {
        return DecodeError::InvalidEnvelope;
    }
    return result;
}

DecodeResult DecodeJoined(const std::string& data) {
    auto result = Parse(data);
    const auto* response = std::get_if<Envelope>(&result);
    if (!response) return result;
    if (response->room_id() == 0) return DecodeError::InvalidEnvelope;
    if (!response->has_joined()) return DecodeError::UnexpectedPayload;
    return result;
}
}  // namespace livemesh::signaling
