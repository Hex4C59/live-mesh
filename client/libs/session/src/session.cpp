#include "livemesh/session/session.hpp"
#include "livemesh/signaling/codec.hpp"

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
View MakeView(const client::v1::Roster& roster, std::uint64_t room, std::string title, std::string self) {
    View view{room, roster.revision(), std::move(title), std::move(self), {}};
    bool includes_self = false;
    for (const auto& m : roster.members()) {
        includes_self |= m.user_id() == view.self;
        view.members.push_back({m.user_id(), m.nickname(), m.role() == client::v1::HOST});
    }
    if (!includes_self) throw std::runtime_error("INVALID_ENVELOPE");
    return view;
}
}  // namespace

Session::Session(Time start) : expires_(start + interval), next_ping_(expires_) {}

std::string Session::Connect(std::string credential) {
    auto request = Request("connect-1");
    request.mutable_connect()->set_credential(std::move(credential));
    return request.SerializeAsString();
}

void Session::CheckDeadline(Time now) const {
    if (operation_ && operation_->expires < expires_ && now >= operation_->expires)
        throw std::runtime_error("ROOM_REQUEST_TIMEOUT");
    if (now >= expires_) throw std::runtime_error(id_.empty() ? "AUTH_TIMEOUT" : "HEARTBEAT_TIMEOUT");
}

std::string Session::Issue(const Command& cmd, Time now) {
    CheckDeadline(now);
    if (!Connected() || Busy() || cmd.action == Action::Quit) return {};
    auto msg = Request("room-" + std::to_string(++room_sequence_));
    msg.set_room_id(cmd.room);
    msg.set_session_id(id_);
    if (cmd.action == Action::Join)
        msg.mutable_join_room()->set_nickname(cmd.nickname);
    else
        msg.mutable_leave_room();
    operation_ = Operation{cmd.action, msg.request_id(), cmd.room, now + 5s};
    return msg.SerializeAsString();
}

Event Session::Receive(const std::string& bytes, Time now) {
    CheckDeadline(now);
    const auto result = signaling::DecodeSession(bytes);
    if (const auto* error = std::get_if<signaling::DecodeError>(&result))
        throw std::runtime_error(ErrorName(*error));

    const auto& msg = std::get<Envelope>(result);
    const auto& request = msg.request_id();
    if (msg.has_room_snapshot()) {
        if (!Connected() || msg.session_id() != id_) throw std::runtime_error("CORRELATION_MISMATCH");
        if (!view_.room) return {Kind::Ignored};
        if (msg.room_id() != view_.room) throw std::runtime_error("CORRELATION_MISMATCH");
        const auto& roster = msg.room_snapshot().roster();
        if (roster.revision() <= view_.revision) return {Kind::Ignored};
        view_ = MakeView(roster, view_.room, view_.title, view_.self);
        // A push does not complete any outstanding operation.
        return {Kind::Snapshot, "room-event-" + std::to_string(view_.revision), view_};
    }
    if (msg.has_joined() || msg.has_left()) {
        if (!operation_ || request != operation_->request || id_ != msg.session_id() ||
            msg.room_id() != operation_->room || msg.has_joined() != (operation_->action == Action::Join))
            throw std::runtime_error("CORRELATION_MISMATCH");
        if (msg.has_left()) {
            if (view_.room && view_.room != msg.room_id()) throw std::runtime_error("CORRELATION_MISMATCH");
            const auto room = operation_->room;
            operation_.reset();
            view_ = {};
            return {Kind::Left, request, View{room, msg.left().revision(), {}, {}, {}}};
        }
        const auto& j = msg.joined();
        if (view_.room && (view_.room != msg.room_id() || view_.self != j.self_user_id()))
            throw std::runtime_error("CORRELATION_MISMATCH");
        if (!view_.room || j.roster().revision() > view_.revision)
            view_ = MakeView(j.roster(), msg.room_id(), j.room_title(), j.self_user_id());
        operation_.reset();
        return {Kind::Joined, request, view_};
    }
    if (msg.has_error() && operation_ && request == operation_->request) {
        const auto& code = msg.error().code();
        if (code == "INVALID_SESSION" || code == "UNAUTHENTICATED")
            throw std::runtime_error(code + " " + request);
        if (code != "ROOM_BUSY" && code != "ROOM_NOT_FOUND" && code != "INVALID_NICKNAME")
            throw std::runtime_error("INVALID_ENVELOPE");
        operation_.reset();
        return {Kind::Rejected, request, {}, code};
    }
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
        return {Kind::Connected, request};
    }
    if (!msg.has_pong()) throw std::runtime_error("UNEXPECTED_PAYLOAD");
    if (msg.session_id() != id_) throw std::runtime_error("CORRELATION_MISMATCH");
    pending_.erase(pending);
    expires_ = now + timeout;
    return {Kind::Pong, request};
}

Time Session::Next() const {
    const auto next = std::min(next_ping_, expires_);
    return operation_ ? std::min(next, operation_->expires) : next;
}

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
