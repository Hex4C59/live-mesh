#include "livemesh/session/session.hpp"

#include <algorithm>
#include <stdexcept>
#include <utility>

namespace livemesh::session {
namespace {
using namespace std::chrono_literals;
using client::v1::Envelope;
constexpr auto interval = 5s;
constexpr auto timeout = 15s;

const char* ErrorName(signaling::DecodeError error) {
    using enum signaling::DecodeError;
    switch (error) {
        case UnsupportedVersion:
            return "UNSUPPORTED_VERSION";
        case InvalidEnvelope:
            return "INVALID_ENVELOPE";
        case UnexpectedPayload:
            return "UNEXPECTED_PAYLOAD";
        case MalformedMessage:
            return "MALFORMED_MESSAGE";
    }
    return "INVALID_ENVELOPE";
}

Envelope Request(const std::string& id) {
    Envelope value;
    value.set_version(1);
    value.set_request_id(id);
    return value;
}
}  // namespace

Session::Session(Time start) : expires_(start + interval), next_ping_(expires_) {}

std::string Session::Connect(std::string credential) {
    auto request = Request("connect-1");
    request.mutable_connect()->set_credential(std::move(credential));
    return request.SerializeAsString();
}

void Session::CheckDeadline(Time now) const {
    if (now >= expires_) throw std::runtime_error(id_.empty() ? "AUTH_TIMEOUT" : "HEARTBEAT_TIMEOUT");
}

std::string Session::Receive(const std::string& bytes, Time now) {
    CheckDeadline(now);
    const auto result = signaling::DecodeSession(bytes);
    if (const auto* error = std::get_if<signaling::DecodeError>(&result))
        throw std::runtime_error(ErrorName(*error));

    const auto& msg = std::get<Envelope>(result);
    const auto& request = msg.request_id();
    const auto pending = std::find_if(pending_.begin(), pending_.end(), [&](const auto& item) {
        return item.first == request && now < item.second;
    });
    if (id_.empty() ? request != "connect-1" : pending == pending_.end())
        throw std::runtime_error("CORRELATION_MISMATCH");
    if (msg.has_error()) {
        // Only report known codes. Never echo arbitrary server payloads.
        const auto& code = msg.error().code();
        for (const char* known :
             {"AUTH_FAILED", "SESSION_IN_USE", "INVALID_SESSION", "UNAUTHENTICATED", "ALREADY_CONNECTED"}) {
            if (code == known) throw std::runtime_error(code + " " + request);
        }
        throw std::runtime_error("INVALID_ENVELOPE");
    }
    if (id_.empty()) {
        if (!msg.has_connected()) throw std::runtime_error("UNEXPECTED_PAYLOAD");
        id_ = msg.session_id();
        expires_ = now + timeout;
        next_ping_ = now + interval;
        return "CONNECTED " + request;
    }
    if (!msg.has_pong()) throw std::runtime_error("UNEXPECTED_PAYLOAD");
    if (msg.session_id() != id_) throw std::runtime_error("CORRELATION_MISMATCH");
    pending_.erase(pending);
    expires_ = now + timeout;
    return "PONG " + request;
}

Time Session::Next() const { return std::min(next_ping_, expires_); }

std::string Session::Poll(Time now) {
    CheckDeadline(now);
    if (id_.empty() || now < next_ping_) return {};
    next_ping_ = now + interval;
    while (!pending_.empty() && pending_.front().second <= now) pending_.pop_front();
    auto ping = Request("ping-" + std::to_string(++sequence_));
    pending_.emplace_back(ping.request_id(), now + timeout);
    ping.set_session_id(id_);
    ping.mutable_ping();
    return ping.SerializeAsString();
}
}  // namespace livemesh::session
