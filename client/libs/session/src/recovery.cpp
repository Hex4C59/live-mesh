#include "livemesh/session/session.hpp"
#include "livemesh/signaling/codec.hpp"

#include <algorithm>
#include <stdexcept>

namespace livemesh::session {
namespace {
using namespace std::chrono_literals;
namespace pb = client::v1;
using pb::Envelope;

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

[[noreturn]] void Invalid() {
    throw std::runtime_error("INVALID_ENVELOPE");
}

std::vector<Member> Members(const pb::Roster& roster) {
    std::vector<Member> result;
    for (const auto& m : roster.members())
        result.push_back({m.user_id(), m.nickname(), m.role() == pb::HOST});
    return result;
}
} // namespace

bool Session::Uncertain() const {
    if (!chats_.pending.empty() || !likes_.pending.empty()) return true;
    if (!operation_) return false;
    const auto a = operation_->action;
    return a != Action::Query && a != Action::WatchQuery && a != Action::MicQuery &&
           a != Action::CommandResult;
}

std::string Session::BeginResume(Time now) {
    if (!Connected() || credential_.empty()) throw std::runtime_error("REAUTH_REQUIRED");
    const bool return_to_room = view_.room && (!operation_ || operation_->action != Action::Leave);
    Envelope msg;
    msg.set_version(1);
    msg.set_request_id("resume-1");
    auto* r = msg.mutable_resume();
    r->set_previous_session_id(id_);
    r->set_resume_credential(credential_);
    if (return_to_room && !gap_) {
        auto* cursor = r->mutable_cursor();
        cursor->set_room_id(view_.room);
        cursor->set_joined_revision(joined_);
        cursor->set_event_seq(control_seq_);
        cursor->set_live_id(view_.live.id);
    }
    // Replace the entire connection state, including private approvals, reads
    // and pending writes. Only the frozen public baseline crosses the boundary.
    Session fresh(now, std::move(event_id_), std::move(command_id_));
    fresh.room_sequence_ = room_sequence_;
    fresh.frozen_ = Frozen{return_to_room ? std::move(view_) : View{}, joined_, gap_ ? 0 : control_seq_,
                           std::move(id_), std::move(credential_)};
    *this = std::move(fresh);
    return msg.SerializeAsString();
}

std::string Session::Control(Time now) {
    CheckDeadline(now);
    if (!Connected()) return {};
    Envelope msg;
    msg.set_version(1);
    msg.set_session_id(id_);
    if (frozen_) {
        if (operation_) return {};
        const auto& old = frozen_->view;
        const auto self = std::ranges::find(old.members, old.self, &Member::id);
        if (self == old.members.end()) Invalid();
        msg.set_request_id("room-" + std::to_string(++room_sequence_));
        msg.set_room_id(old.room);
        msg.mutable_join_room()->set_recover(true);
        msg.mutable_join_room()->set_nickname(self->nickname);
        operation_ = Operation{Action::Join, msg.request_id(), old.room, now + 5s, {}, {}, {}};
    } else if (gap_) {
        if (!refresh_.empty() || (operation_ && operation_->action == Action::Leave)) return {};
        refresh_ = "refresh-" + std::to_string(++control_request_);
        refresh_deadline_ = now + 5s;
        msg.set_room_id(view_.room);
        msg.set_request_id(refresh_);
        msg.mutable_join_room();
    } else if (ack_) {
        ack_ = false;
        msg.set_request_id("ack-" + std::to_string(++control_request_));
        msg.set_room_id(view_.room);
        msg.mutable_ack_events()->set_joined_revision(joined_);
        msg.mutable_ack_events()->set_event_seq(control_seq_);
    } else
        return {};
    return msg.SerializeAsString();
}

void Session::ValidateRecovery(const Envelope& msg) const {
    const auto& j = msg.joined();
    if (j.has_recovery() != frozen_.has_value()) Invalid();
    if (j.has_protection() && j.protection().joined_revision() != (joined_ ? joined_ : j.roster().revision()))
        Invalid();
    if (!frozen_) return;
    auto next = frozen_->view;
    if (next.room != msg.room_id() || next.self != j.self_user_id() ||
        j.roster().revision() <= frozen_->joined || msg.event_seq() <= frozen_->seq)
        Invalid();
    const auto& recovery = j.recovery();
    if (recovery.mode() == pb::Recovery::SNAPSHOT) return;
    if (!frozen_->seq || next.live.id != j.live().live_id() || next.live.phase != "LIVE") Invalid();
    auto seq = frozen_->seq;
    for (const auto& item : recovery.batch().events()) {
        if (item.event_seq() != ++seq) Invalid();
        if (item.has_room()) {
            const auto& roster = item.room().roster();
            if (roster.revision() != next.revision + 1) Invalid();
            next.members = Members(roster);
            next.revision = roster.revision();
        } else if (item.has_mic()) {
            const auto& seat = item.mic();
            if (seat.revision() != next.seat.revision + 1) Invalid();
            if (!seat.user_id().empty() && std::ranges::none_of(next.members, [&](const Member& m) {
                    return !m.host && m.id == seat.user_id();
                }))
                Invalid();
            next.seat = {seat.user_id(), seat.revision()};
        } else {
            const auto& live = item.live();
            if (live.phase() != pb::LIVE || live.revision() != next.live.revision + 1) Invalid();
            next.live.revision = live.revision();
        }
    }
    if (seq != msg.event_seq() || next.revision != j.roster().revision() ||
        next.members != Members(j.roster()) || next.seat.user != j.mic().user_id() ||
        next.seat.revision != j.mic().revision() || next.live.revision != j.live().revision())
        Invalid();
}

Event Session::Receive(const std::string& bytes, Time now) {
    CheckDeadline(now);
    const auto result = signaling::DecodeSession(bytes);
    if (const auto* error = std::get_if<signaling::DecodeError>(&result))
        throw std::runtime_error(ErrorName(*error));
    const auto& msg = std::get<Envelope>(result);
    const bool refresh = !refresh_.empty() && msg.request_id() == refresh_;
    if (refresh && !msg.has_joined()) throw std::runtime_error("RESYNC_FAILED");
    if (msg.has_joined()) {
        if (msg.joined().has_recovery() && !frozen_ && bytes == last_recovery_) return {Kind::Ignored};
        ValidateRecovery(msg);
        if (msg.event_seq() < control_seq_) Invalid();
    } else if (msg.event_seq()) {
        if (msg.session_id() != id_ || !Connected() || (view_.room && msg.room_id() != view_.room))
            throw std::runtime_error("CORRELATION_MISMATCH");
        if (!view_.room || gap_) return {Kind::Ignored};
        if (msg.event_seq() <= control_seq_) {
            if (msg.event_seq() == control_seq_ && !last_change_.empty() && last_change_ != bytes) Invalid();
            return {Kind::Ignored};
        }
        if (msg.event_seq() != control_seq_ + 1) {
            gap_ = true;
            return {Kind::Ignored};
        }
    }
    auto event = Handle(msg, now);
    if (event.kind == Kind::Left) {
        control_seq_ = 0;
        ack_ = gap_ = false;
        refresh_.clear();
        last_change_.clear();
        last_recovery_.clear();
    }
    if (event.kind == Kind::Rejected && frozen_) frozen_.reset();
    if (msg.event_seq()) {
        control_seq_ = msg.event_seq();
        ack_ = true;
        last_change_ = msg.has_joined() ? std::string{} : bytes;
    }
    if (msg.has_joined()) {
        const auto& j = msg.joined();
        if (j.has_protection()) {
            pressure_revision_ = j.protection().revision();
            if (pressure_level_ != j.protection().level()) event.level = j.protection().level();
            pressure_level_ = j.protection().level();
        } else if (refresh)
            pressure_level_ = 0;
        if (frozen_) last_recovery_ = bytes;
        if (frozen_ || refresh) {
            if (j.recovery().mode() == pb::Recovery::REPLAY) {
                event.recovery = "REPLAY from=" + std::to_string(frozen_->seq + 1) +
                                 " to=" + std::to_string(control_seq_) +
                                 " count=" + std::to_string(j.recovery().batch().events_size());
            } else
                event.recovery = "SNAPSHOT seq=" + std::to_string(control_seq_);
            frozen_.reset();
            gap_ = false;
            refresh_.clear();
        }
    }
    return event;
}
} // namespace livemesh::session
