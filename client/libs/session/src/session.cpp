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
bool IsLiveCommand(Action action) {
    return action == Action::Start || action == Action::Stop || action == Action::Query;
}
Broadcast FromSnapshot(const client::v1::LiveSnapshot& state) {
    return {state.live_id(), client::v1::LivePhase_Name(state.phase()), state.revision()};
}

Watch DescribeWatch(const client::v1::WatchStatus& s) {
    return {s.watch_id(),
            s.live_id(),
            client::v1::WatchState_Name(s.state()).substr(6),
            s.reason(),
            s.revoke() == client::v1::OPERATION_STATE_UNSPECIFIED
                ? "NONE"
                : client::v1::OperationState_Name(s.revoke()),
            s.revoke_reason(),
            s.generation(),
            s.revision()};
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
        throw std::runtime_error(operation_->action == Action::WatchQuery ? "WATCH_REQUEST_TIMEOUT"
                                 : IsLiveCommand(operation_->action)      ? "LIVE_REQUEST_TIMEOUT"
                                                                          : "ROOM_REQUEST_TIMEOUT");
    if (now >= expires_) throw std::runtime_error(id_.empty() ? "AUTH_TIMEOUT" : "HEARTBEAT_TIMEOUT");
}

std::string Session::Issue(const Command& cmd, Time now) {
    CheckDeadline(now);
    if (!Connected() || Busy() || cmd.action == Action::Quit) return {};
    const bool live = IsLiveCommand(cmd.action) || cmd.action == Action::WatchQuery;
    const auto room = live ? view_.room : cmd.room;
    if (!room) return {};
    auto msg = Request(live ? "live-" + std::to_string(++live_sequence_)
                            : "room-" + std::to_string(++room_sequence_));
    msg.set_room_id(room);
    msg.set_session_id(id_);
    switch (cmd.action) {
        case Action::Join:
            msg.mutable_join_room()->set_nickname(cmd.nickname);
            break;
        case Action::Leave:
            msg.mutable_leave_room();
            break;
        case Action::Start:
            msg.mutable_start_live();
            break;
        case Action::Stop:
            msg.mutable_stop_live()->set_live_id(cmd.target);
            break;
        case Action::WatchQuery:
            msg.mutable_watch_query()->set_watch_id(cmd.target);
            break;
        case Action::Query:
            msg.mutable_get_operation()->set_operation_id(cmd.target);
            break;
        case Action::Quit:
            return {};
    }
    operation_ = Operation{cmd.action, msg.request_id(), room, now + 5s, cmd.target};
    return msg.SerializeAsString();
}

Event Session::WatchUpdate(Watch next, std::uint64_t joined) {
    if (!view_.room || joined != joined_ || view_.live.phase != "LIVE" || view_.live.id != next.live)
        return {Kind::Ignored};
    const bool viewer = std::any_of(view_.members.begin(), view_.members.end(),
                                    [this](const Member& m) { return m.id == view_.self && !m.host; });
    if (!viewer) throw std::runtime_error("CORRELATION_MISMATCH");
    if (watch_) {
        if (watch_->id != next.id || watch_->generation != next.generation)
            throw std::runtime_error("CORRELATION_MISMATCH");
        if (next.revision <= watch_->revision) return {Kind::Ignored};
        if ((watch_->state != "REQUESTING" && watch_->state != "RENEWING") ||
            (next.state != "GRANTED" && next.state != "FAILED"))
            throw std::runtime_error("CORRELATION_MISMATCH");
    } else if (next.state != "REQUESTING" && next.state != "RENEWING" && next.reason != "WATCH_BUSY")
        throw std::runtime_error("CORRELATION_MISMATCH");
    watch_ = std::move(next);
    return {Kind::WatchUpdate, {}, {}, {}, {}, *watch_};
}

Event Session::Receive(const std::string& bytes, Time now) {
    CheckDeadline(now);
    const auto result = signaling::DecodeSession(bytes);
    if (const auto* error = std::get_if<signaling::DecodeError>(&result))
        throw std::runtime_error(ErrorName(*error));

    const auto& msg = std::get<Envelope>(result);
    const auto& request = msg.request_id();
    if (msg.has_watch_status()) {
        const auto& status = msg.watch_status();
        if (!operation_ || operation_->action != Action::WatchQuery || operation_->request != request ||
            msg.session_id() != id_ || operation_->room != msg.room_id() ||
            operation_->target != status.watch_id())
            throw std::runtime_error("CORRELATION_MISMATCH");
        operation_.reset();
        return {Kind::WatchUpdate, request, {}, {}, {}, DescribeWatch(status)};
    }
    if (msg.has_watch_changed()) {
        if (!Connected() || msg.session_id() != id_ || (view_.room && msg.room_id() != view_.room))
            throw std::runtime_error("CORRELATION_MISMATCH");
        const auto& c = msg.watch_changed();
        return WatchUpdate(DescribeWatch(c.status()), c.joined_revision());
    }
    if (msg.has_operation_status()) {
        if (!operation_ || !IsLiveCommand(operation_->action) || request != operation_->request ||
            msg.session_id() != id_ || msg.room_id() != operation_->room)
            throw std::runtime_error("CORRELATION_MISMATCH");
        const auto& op = msg.operation_status();
        const auto action = operation_->action;
        if ((action == Action::Start && op.kind() != client::v1::START) ||
            (action == Action::Stop &&
             (op.kind() != client::v1::STOP || op.live_id() != operation_->target)) ||
            (action == Action::Query && op.operation_id() != operation_->target))
            throw std::runtime_error("CORRELATION_MISMATCH");
        if (action == Action::Start &&
            (op.status() == client::v1::PROCESSING || op.status() == client::v1::PENDING)) {
            publishing_ = op.live_id();
            publish_operation_ = op.operation_id();
        }
        operation_.reset();
        Receipt receipt{op.kind() == client::v1::START ? "start" : "stop", op.live_id(), op.operation_id(),
                        client::v1::OperationState_Name(op.status()), op.reason()};
        return {Kind::Operation, request, {}, {}, std::move(receipt)};
    }
    if (msg.has_room_snapshot() || msg.has_live_snapshot() || msg.has_publish_access()) {
        if (!Connected() || msg.session_id() != id_) throw std::runtime_error("CORRELATION_MISMATCH");
        if (!view_.room) return {Kind::Ignored};
        if (msg.room_id() != view_.room) throw std::runtime_error("CORRELATION_MISMATCH");
        if (msg.has_publish_access()) {
            const auto& a = msg.publish_access();
            if (a.live_id() != view_.live.id || view_.live.phase != "PREPARING" ||
                a.live_id() != publishing_ || a.operation_id() != publish_operation_)
                throw std::runtime_error("CORRELATION_MISMATCH");
            publishing_.clear();
            publish_operation_.clear();
            // Local simulation only. Do not retain or display the opaque value.
            return {Kind::Access};
        }
        if (msg.has_live_snapshot()) {
            if (msg.live_snapshot().revision() <= view_.live.revision) return {Kind::Ignored};
            if (view_.live.id != msg.live_snapshot().live_id() ||
                msg.live_snapshot().phase() != client::v1::LIVE)
                watch_.reset();
            view_.live = FromSnapshot(msg.live_snapshot());
            if (view_.live.phase == "ENDED" || view_.live.id != publishing_) {
                publishing_.clear();
                publish_operation_.clear();
            }
            View change{};
            change.room = view_.room;
            change.live = view_.live;
            return {Kind::Live, {}, std::move(change)};
        }
        const auto& roster = msg.room_snapshot().roster();
        if (roster.revision() <= view_.revision) return {Kind::Ignored};
        auto next = MakeView(roster, view_.room, view_.title, view_.self);
        next.live = view_.live;
        view_ = std::move(next);
        // A push does not complete any outstanding operation.
        return {Kind::Snapshot, "room-event-" + std::to_string(view_.revision), view_};
    }
    if (msg.has_joined() || msg.has_left()) {
        if (!operation_ || request != operation_->request || id_ != msg.session_id() ||
            msg.room_id() != operation_->room ||
            operation_->action != (msg.has_joined() ? Action::Join : Action::Leave))
            throw std::runtime_error("CORRELATION_MISMATCH");
        if (msg.has_left()) {
            if (view_.room && view_.room != msg.room_id()) throw std::runtime_error("CORRELATION_MISMATCH");
            const auto room = operation_->room;
            operation_.reset();
            watch_.reset();
            joined_ = 0;
            view_ = {};
            publishing_.clear();
            publish_operation_.clear();
            return {Kind::Left, request, View{room, msg.left().revision(), {}, {}, {}}};
        }
        const auto& j = msg.joined();
        if (view_.room && (view_.room != msg.room_id() || view_.self != j.self_user_id()))
            throw std::runtime_error("CORRELATION_MISMATCH");
        if (!view_.room) joined_ = j.roster().revision();
        auto live = view_.live;
        if (j.has_live() && j.live().revision() > live.revision) live = FromSnapshot(j.live());
        if (!view_.room || j.roster().revision() > view_.revision)
            view_ = MakeView(j.roster(), msg.room_id(), j.room_title(), j.self_user_id());
        if (live.id != view_.live.id || live.phase != "LIVE") watch_.reset();
        view_.live = std::move(live);
        operation_.reset();
        return {Kind::Joined, request, view_};
    }
    if (msg.has_error() && operation_ && request == operation_->request) {
        const auto& code = msg.error().code();
        if (code == "INVALID_SESSION" || code == "UNAUTHENTICATED")
            throw std::runtime_error(code + " " + request);
        const bool watchError =
            operation_->action == Action::WatchQuery && (code == "WATCH_NOT_FOUND" || code == "NOT_IN_ROOM");
        const bool liveError =
            IsLiveCommand(operation_->action) &&
            (code == "HOST_REQUIRED" || code == "NOT_IN_ROOM" || code == "REQUEST_CONFLICT" ||
             code == "LIVE_ENDED" || code == "LIVE_NOT_FOUND" || code == "OPERATION_NOT_FOUND");
        if (code != "ROOM_BUSY" && code != "ROOM_NOT_FOUND" && code != "INVALID_NICKNAME" && !liveError &&
            !watchError)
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
