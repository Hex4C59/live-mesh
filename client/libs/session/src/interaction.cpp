#include "livemesh/session/session.hpp"
#include "livemesh/signaling/codec.hpp"

#include <windows.h>
#include <bcrypt.h>

#include <algorithm>
#include <charconv>
#include <stdexcept>
#include <string_view>

namespace livemesh::session {
namespace {
using client::v1::Envelope;
using namespace std::chrono_literals;

std::string RandomId() {
    std::string id(16, '\0');
    if (BCryptGenRandom(nullptr, reinterpret_cast<PUCHAR>(id.data()), 16,
                         BCRYPT_USE_SYSTEM_PREFERRED_RNG) != 0)
        return {};
    return id;
}

bool KnownRejection(const std::string& code, bool like) {
    for (auto value : {"ROOM_NOT_FOUND", "NOT_IN_ROOM", "STALE_MEMBERSHIP", "LIVE_NOT_ACTIVE",
                       "WATCH_REQUIRED"})
        if (code == value) return true;
    if (like) return code == "VIEWER_REQUIRED" || code == "LIKE_RATE_LIMITED" || code == "LIKE_BUSY";
    return code == "INVALID_CHAT_TEXT" || code == "CHAT_RATE_LIMITED" ||
           code == "CHAT_EVENT_CONFLICT" || code == "CHAT_BUSY";
}
}  // namespace

std::string Session::SendInteraction(const Command& cmd, Time now) {
    const bool like = cmd.action == Action::Like;
    auto& stream = like ? likes_ : chats_;
    auto reject = [&](const char* reason) {
        interaction_error_ = reason;
        return std::string{};
    };
    if (!like && !signaling::ValidChatText(cmd.text)) return reject("INVALID_CHAT_TEXT");
    if (!view_.room) return reject("NOT_IN_ROOM");
    if (view_.live.phase != "LIVE") return reject("LIVE_NOT_ACTIVE");
    if (stream.pending.size() >= (like ? 10u : 4u))
        return reject(like ? "LIKE_PENDING_LIMIT" : "CHAT_PENDING_LIMIT");
    auto id = event_id_ ? event_id_() : RandomId();
    if (id.size() != 16) return reject(like ? "LIKE_ID_FAILED" : "CHAT_ID_FAILED");
    interaction_error_.clear();
    Envelope e;
    e.set_version(1);
    e.set_session_id(id_);
    e.set_room_id(view_.room);
    e.set_request_id((like ? "like-" : "chat-") + std::to_string(++stream.sequence));
    const auto identify = [&](auto* message) {
        message->set_live_id(view_.live.id);
        message->set_joined_revision(joined_);
        message->set_event_id(id);
    };
    if (like) {
        identify(e.mutable_like());
    } else {
        identify(e.mutable_send_chat());
        e.mutable_send_chat()->set_text(cmd.text);
    }
    stream.pending.push_back({e.request_id(), std::move(id), now + 5s});
    return e.SerializeAsString();
}

std::optional<Event> Session::ExpireInteraction(Time now) {
    for (auto* stream : {&chats_, &likes_}) {
        auto& queue = stream->pending;
        if (queue.empty() || now < queue.front().expires) continue;
        Event event{Kind::Rejected, queue.front().request, {},
                    stream == &likes_ ? "LIKE_RESULT_UNKNOWN" : "CHAT_RESULT_UNKNOWN"};
        queue.pop_front();
        return event;
    }
    return {};
}

Event Session::InteractionReply(const Envelope& msg, Time now) {
    const auto& request = msg.request_id();
    const bool like = request.starts_with("like-");
    if (!Connected() || (!like && !request.starts_with("chat-")) ||
        (!msg.has_error() && msg.session_id() != id_))
        throw std::runtime_error("CORRELATION_MISMATCH");
    if (msg.has_error()) {
        const auto& code = msg.error().code();
        if (code == "UNAUTHENTICATED" || code == "INVALID_SESSION") throw std::runtime_error(code);
        if (!KnownRejection(code, like)) throw std::runtime_error("INVALID_ENVELOPE");
    }
    auto& stream = like ? likes_ : chats_;
    auto& queue = stream.pending;
    const auto pending = std::find_if(queue.begin(), queue.end(),
                                      [&](const auto& p) { return p.request == request; });
    if (pending == queue.end()) {
        // Each sequence is gapless and never restarts during this connection.
        const std::string_view prefix = like ? "like-" : "chat-";
        std::uint64_t n{};
        const auto end = request.data() + request.size();
        const auto [p, ec] = std::from_chars(request.data() + prefix.size(), end, n);
        if (ec == std::errc{} && p == end && n && n <= stream.sequence &&
            request[prefix.size()] != '0')
            return {Kind::Ignored};
        throw std::runtime_error("CORRELATION_MISMATCH");
    }
    const auto& ack = msg.interaction_ack();
    const auto kind = like ? client::v1::INTERACTION_LIKE : client::v1::INTERACTION_CHAT;
    if (!msg.has_error() &&
        (ack.kind() != kind || msg.room_id() != view_.room || ack.joined_revision() != joined_ ||
         ack.live_id() != view_.live.id || ack.event_id() != pending->event_id))
        throw std::runtime_error("CORRELATION_MISMATCH");
    const bool expired = now >= pending->expires;
    queue.erase(pending);
    if (expired) return {Kind::Rejected, request, {}, like ? "LIKE_RESULT_UNKNOWN" : "CHAT_RESULT_UNKNOWN"};
    if (msg.has_error()) return {Kind::Rejected, request, {}, msg.error().code()};
    if (like) return {ack.duplicate() ? Kind::LikeDuplicate : Kind::LikeAccepted, request};
    return {ack.duplicate() ? Kind::ChatDuplicate : Kind::ChatAccepted, request};
}

Event Session::DisplayBatch(const Envelope& msg) {
    if (!Connected() || msg.session_id() != id_ || (view_.room && msg.room_id() != view_.room))
        throw std::runtime_error("CORRELATION_MISMATCH");
    const auto& b = msg.interaction_batch();
    auto& stream = b.has_likes() ? likes_ : chats_;
    if (!view_.room || b.joined_revision() != joined_ || view_.live.phase != "LIVE" ||
        b.live_id() != view_.live.id || b.batch_id() <= stream.last_batch)
        return {Kind::Ignored};
    stream.last_batch = b.batch_id();
    if (b.has_likes()) {
        const auto total = b.likes().total();
        if (total <= view_.like_total) return {Kind::Ignored};
        // A repeated Joined can already include part of this batch. Gaps only change the total.
        const auto unseen = std::min<std::uint64_t>(b.likes().delta(), total - view_.like_total);
        view_.like_total = total;
        Event event{Kind::Likes};
        event.likes = {b.live_id(), b.batch_id(), static_cast<std::uint32_t>(unseen), total};
        return event;
    }
    Event event{Kind::ChatBatch};
    event.chat.live = b.live_id();
    event.chat.id = b.batch_id();
    for (const auto& line : b.chats()) event.chat.lines.push_back({line.user_id(), line.text()});
    return event;
}

Event Session::Protection(const client::v1::Envelope& msg) {
    const auto& change = msg.degradation_changed();
    if (!Connected() || msg.session_id() != id_ || (view_.room && msg.room_id() != view_.room))
        throw std::runtime_error("CORRELATION_MISMATCH");
    if (!view_.room || change.joined_revision() < joined_) return {Kind::Ignored};
    if (change.joined_revision() > joined_) throw std::runtime_error("CORRELATION_MISMATCH");
    if (view_.live.phase != "LIVE" || change.live_id() != view_.live.id || change.revision() < pressure_revision_)
        return {Kind::Ignored};
    if (change.revision() == pressure_revision_ && change.level() != pressure_level_)
        throw std::runtime_error("INVALID_ENVELOPE");
    pressure_revision_ = change.revision();
    if (change.level() == pressure_level_) return {Kind::Ignored};
    pressure_level_ = change.level();
    Event e{Kind::Protection};
    e.level = pressure_level_;
    return e;
}

void Session::ClearInteractions() {
    pressure_revision_ = 0;
    pressure_level_ = 0;
    rank_.reset();
    for (auto* stream : {&chats_, &likes_}) {
        stream->pending.clear();
        stream->last_batch = 0;
    }
    view_.like_total = 0;
}
}  // namespace livemesh::session
