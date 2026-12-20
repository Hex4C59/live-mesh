#include "livemesh/session/session.hpp"
#include "livemesh/signaling/codec.hpp"

#include <windows.h>
#include <bcrypt.h>

#include <algorithm>
#include <charconv>
#include <stdexcept>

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

bool KnownRejection(const std::string& code) {
    for (auto value : {"ROOM_NOT_FOUND", "NOT_IN_ROOM", "STALE_MEMBERSHIP", "LIVE_NOT_ACTIVE",
                       "WATCH_REQUIRED", "INVALID_CHAT_TEXT", "CHAT_RATE_LIMITED",
                       "CHAT_EVENT_CONFLICT", "CHAT_BUSY"})
        if (code == value) return true;
    return false;
}
}  // namespace

std::string Session::SendChat(const std::string& text, Time now) {
    auto reject = [&](const char* reason) {
        chat_error_ = reason;
        return std::string{};
    };
    if (!signaling::ValidChatText(text)) return reject("INVALID_CHAT_TEXT");
    if (!view_.room) return reject("NOT_IN_ROOM");
    if (view_.live.phase != "LIVE") return reject("LIVE_NOT_ACTIVE");
    if (chats_.size() >= 4) return reject("CHAT_PENDING_LIMIT");
    auto id = event_id_ ? event_id_() : RandomId();
    if (id.size() != 16) return reject("CHAT_ID_FAILED");
    chat_error_.clear();
    Envelope e;
    e.set_version(1);
    e.set_session_id(id_);
    e.set_room_id(view_.room);
    e.set_request_id("chat-" + std::to_string(++chat_sequence_));
    auto* m = e.mutable_send_chat();
    m->set_live_id(view_.live.id);
    m->set_joined_revision(joined_);
    m->set_event_id(id);
    m->set_text(text);
    chats_.push_back({e.request_id(), std::move(id), now + 5s});
    return e.SerializeAsString();
}

std::optional<Event> Session::ExpireChat(Time now) {
    if (chats_.empty() || now < chats_.front().expires) return {};
    Event e{Kind::Rejected, chats_.front().request, {}, "CHAT_RESULT_UNKNOWN"};
    chats_.pop_front();
    return e;
}

Event Session::ChatReply(const Envelope& msg, Time now) {
    const auto& request = msg.request_id();
    if (!Connected() || (!msg.has_error() && msg.session_id() != id_))
        throw std::runtime_error("CORRELATION_MISMATCH");
    if (msg.has_error()) {
        const auto& code = msg.error().code();
        if (code == "UNAUTHENTICATED" || code == "INVALID_SESSION") throw std::runtime_error(code);
        if (!KnownRejection(code)) throw std::runtime_error("INVALID_ENVELOPE");
    }
    const auto pending = std::find_if(chats_.begin(), chats_.end(),
                                      [&](const auto& p) { return p.request == request; });
    if (pending == chats_.end()) {
        // The sequence never restarts on leave or a change of broadcast.
        if (request.starts_with("chat-")) {
            std::uint64_t n{};
            const auto end = request.data() + request.size();
            const auto [p, ec] = std::from_chars(request.data() + 5, end, n);
            if (ec == std::errc{} && p == end && n && n <= chat_sequence_ &&
                request == "chat-" + std::to_string(n))
                return {Kind::Ignored};
        }
        throw std::runtime_error("CORRELATION_MISMATCH");
    }
    const auto& ack = msg.interaction_ack();
    if (!msg.has_error() &&
        (msg.room_id() != view_.room || ack.joined_revision() != joined_ ||
         ack.live_id() != view_.live.id || ack.event_id() != pending->event_id))
        throw std::runtime_error("CORRELATION_MISMATCH");
    const bool expired = now >= pending->expires;
    chats_.erase(pending);
    if (expired) return {Kind::Rejected, request, {}, "CHAT_RESULT_UNKNOWN"};
    if (msg.has_error()) return {Kind::Rejected, request, {}, msg.error().code()};
    return {ack.duplicate() ? Kind::ChatDuplicate : Kind::ChatAccepted, request};
}

Event Session::DisplayBatch(const Envelope& msg) {
    if (!Connected() || msg.session_id() != id_ || (view_.room && msg.room_id() != view_.room))
        throw std::runtime_error("CORRELATION_MISMATCH");
    const auto& b = msg.interaction_batch();
    if (!view_.room || b.joined_revision() != joined_ || view_.live.phase != "LIVE" ||
        b.live_id() != view_.live.id || b.batch_id() <= last_batch_)
        return {Kind::Ignored};
    Event event{Kind::ChatBatch};
    event.chat.live = b.live_id();
    event.chat.id = b.batch_id();
    for (const auto& line : b.chats()) event.chat.lines.push_back({line.user_id(), line.text()});
    last_batch_ = b.batch_id();
    return event;
}

void Session::ClearChat() {
    chats_.clear();
    last_batch_ = 0;
}
}  // namespace livemesh::session
