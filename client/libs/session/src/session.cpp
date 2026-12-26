#include "livemesh/session/session.hpp"
#include "livemesh/signaling/codec.hpp"

#include <windows.h>
#include <bcrypt.h>

#include <algorithm>
#include <array>
#include <charconv>
#include <stdexcept>
#include <utility>

namespace livemesh::session {
namespace {
using namespace std::chrono_literals;
using client::v1::Envelope;
constexpr auto interval = 5s;
constexpr auto timeout = 15s;


Envelope Request(const std::string& id) {
    Envelope value;
    value.set_version(1);
    value.set_request_id(id);
    return value;
}
// Sequences advance only on issue. Ignore retired requests, never guessed future IDs.
bool WasIssued(const std::string& id, const std::string& prefix, std::uint64_t last) {
    if (!id.starts_with(prefix)) return false;
    std::uint64_t n{};
    auto end = id.data() + id.size();
    auto [ptr, err] = std::from_chars(id.data() + prefix.size(), end, n);
    return err == std::errc{} && ptr == end && n && n <= last && id == prefix + std::to_string(n);
}

std::string RandomCommandId() {
    std::array<unsigned char, 16> raw{};
    if (BCryptGenRandom(nullptr, raw.data(), static_cast<ULONG>(raw.size()),
                        BCRYPT_USE_SYSTEM_PREFERRED_RNG) != 0)
        return {};
    static constexpr char hex[] = "0123456789abcdef";
    std::string out(32, '0');
    for (std::size_t i = 0; i < raw.size(); ++i) {
        out[2 * i] = hex[raw[i] >> 4];
        out[2 * i + 1] = hex[raw[i] & 0x0f];
    }
    return out;
}

bool RequiresCommandId(Action action) {
    return action == Action::Start || action == Action::Stop || action == Action::MicApply ||
           action == Action::MicApprove || action == Action::MicReject || action == Action::MicLeave;
}

std::string ActionLabel(Action action) {
    switch (action) {
        case Action::Start: return "start";
        case Action::Stop: return "stop";
        case Action::MicApply: return "mic-apply";
        case Action::MicApprove: return "mic-approve";
        case Action::MicReject: return "mic-reject";
        case Action::MicLeave: return "mic-leave";
        default: return {};
    }
}

std::string CommandActionLabel(client::v1::CommandAction action) {
    switch (action) {
        case client::v1::COMMAND_START_LIVE: return "start";
        case client::v1::COMMAND_STOP_LIVE: return "stop";
        case client::v1::COMMAND_APPLY_MIC: return "mic-apply";
        case client::v1::COMMAND_APPROVE_MIC: return "mic-approve";
        case client::v1::COMMAND_REJECT_MIC: return "mic-reject";
        case client::v1::COMMAND_LEAVE_MIC: return "mic-leave";
        default: return {};
    }
}

std::string CommandOutcomeLabel(client::v1::CommandOutcome outcome) {
    switch (outcome) {
        case client::v1::COMMAND_ACCEPTED: return "ACCEPTED";
        case client::v1::COMMAND_REJECTED: return "REJECTED";
        case client::v1::COMMAND_STOP_PENDING: return "STOP_PENDING";
        case client::v1::COMMAND_RESULT_UNKNOWN: return "RESULT_UNKNOWN";
        default: return {};
    }
}

bool IsMicCommand(Action action) {
    return action == Action::MicApply || action == Action::MicApprove || action == Action::MicReject ||
           action == Action::MicLeave || action == Action::MicQuery;
}
bool MicError(const std::string& code) {
    for (auto known : {"MIC_NOT_FOUND", "MIC_FULL", "MIC_CLOSED", "MIC_EXISTS", "RTC_UNSUPPORTED",
                       "WATCH_REQUIRED", "LIVE_NOT_ACTIVE", "HOST_ABSENT", "VIEWER_REQUIRED", "HOST_REQUIRED",
                       "NOT_IN_ROOM", "REQUEST_CONFLICT", "CONTROL_UNAVAILABLE", "RESULT_UNKNOWN"}) {
        if (code == known) return true;
    }
    return false;
}
Mic DescribeMic(const client::v1::MicStatus& s) {
    return {s.application_id(),
            s.live_id(),
            s.user_id(),
            client::v1::MicState_Name(s.state()).substr(4),
            s.reason(),
            s.revoke() == client::v1::OPERATION_STATE_UNSPECIFIED
                ? "NONE"
                : client::v1::OperationState_Name(s.revoke()),
            s.revoke_reason(),
            s.revision()};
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

bool HasViewer(const View& view, const std::string& user) {
    return std::any_of(view.members.begin(), view.members.end(),
                       [&](const Member& m) { return !m.host && m.id == user; });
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

Session::Session(Time start, EventIdSource event_id, CommandIdSource command_id)
    : event_id_(std::move(event_id)),
      command_id_(std::move(command_id)),
      expires_(start + interval),
      next_ping_(expires_) {}

const std::string& Session::PendingCommandId() const {
    static const std::string empty;
    return operation_ ? operation_->command_id : empty;
}

std::string Session::PendingCommandAction() const {
    return operation_ ? ActionLabel(operation_->action) : std::string{};
}

std::string Session::Connect(std::string credential) {
    auto request = Request("connect-1");
    request.mutable_connect()->set_credential(std::move(credential));
    return request.SerializeAsString();
}

void Session::CheckDeadline(Time now) const {
    if (!refresh_.empty() && now >= refresh_deadline_) throw std::runtime_error("RESYNC_TIMEOUT");
    if (operation_ && operation_->expires < expires_ && now >= operation_->expires)
        throw std::runtime_error(IsMicCommand(operation_->action)           ? "MIC_REQUEST_TIMEOUT"
                                 : operation_->action == Action::WatchQuery ? "WATCH_REQUEST_TIMEOUT"
                                 : (IsLiveCommand(operation_->action) ||
                                    operation_->action == Action::CommandResult)
                                                                            ? "LIVE_REQUEST_TIMEOUT"
                                                                            : "ROOM_REQUEST_TIMEOUT");
    if (now >= expires_) throw std::runtime_error(id_.empty() ? "AUTH_TIMEOUT" : "HEARTBEAT_TIMEOUT");
}

std::string Session::Issue(const Command& cmd, Time now) {
    CheckDeadline(now);
    if (!Connected() || Recovering() || cmd.action == Action::Quit) return {};
    if (cmd.action == Action::Chat || cmd.action == Action::Like) return SendInteraction(cmd, now);
    if (cmd.action == Action::Hot) {
        heat_error_.clear();
        if (!cmd.limit || cmd.limit > 50) heat_error_ = "INVALID_HEAT_LIMIT";
        else if (heat_) heat_error_ = "HEAT_QUERY_PENDING";
        if (!heat_error_.empty()) return {};
        auto msg = Request("hot-" + std::to_string(++heat_sequence_));
        msg.set_session_id(id_);
        msg.mutable_get_hot_rooms()->set_limit(cmd.limit);
        heat_ = RankRequest{msg.request_id(), cmd.limit, now + 5s};
        return msg.SerializeAsString();
    }
    if (cmd.action == Action::Rank) {
        rank_error_.clear();
        if (!view_.room) rank_error_ = "NOT_IN_ROOM";
        else if (view_.live.phase != "LIVE") rank_error_ = "LIVE_NOT_ACTIVE";
        else if (!cmd.limit || cmd.limit > 50) rank_error_ = "INVALID_RANK_LIMIT";
        else if (rank_) rank_error_ = "RANK_QUERY_PENDING";
        if (!rank_error_.empty()) return {};
        auto msg = Request("rank-" + std::to_string(++rank_sequence_));
        msg.set_room_id(view_.room);
        msg.set_session_id(id_);
        auto* query = msg.mutable_get_room_rank();
        query->set_live_id(view_.live.id);
        query->set_joined_revision(joined_);
        query->set_limit(cmd.limit);
        rank_ = RankRequest{msg.request_id(), cmd.limit, now + 5s};
        return msg.SerializeAsString();
    }
    if (Busy()) return {};
    if (cmd.action == Action::GetRoom) {
        if (query_ || !cmd.room) return {};
        auto msg = Request("profile-" + std::to_string(++query_sequence_));
        msg.set_room_id(cmd.room);
        msg.set_session_id(id_);
        msg.mutable_get_room();
        query_ = Operation{cmd.action, msg.request_id(), cmd.room, now + 5s, {}, {}, {}};
        return msg.SerializeAsString();
    }
    command_error_.clear();
    const bool live = IsMicCommand(cmd.action) || IsLiveCommand(cmd.action) ||
                      cmd.action == Action::WatchQuery || cmd.action == Action::CommandResult;
    const auto room = live ? view_.room : cmd.room;
    if (!room) return {};
    std::string cid;
    std::string target = cmd.target;
    if (cmd.action == Action::CommandResult) {
        target = !cmd.command_id.empty() ? cmd.command_id : cmd.target;
        if (!signaling::ValidCommandId(target)) {
            command_error_ = "INVALID_COMMAND_ID";
            return {};
        }
    } else if (RequiresCommandId(cmd.action)) {
        if (!cmd.command_id.empty()) {
            if (!signaling::ValidCommandId(cmd.command_id)) {
                command_error_ = "INVALID_COMMAND_ID";
                return {};
            }
            cid = cmd.command_id;
        } else {
            cid = command_id_ ? command_id_() : RandomCommandId();
            if (!signaling::ValidCommandId(cid)) {
                command_error_ = "COMMAND_ID_FAILED";
                return {};
            }
        }
    }
    auto msg = Request(live ? "live-" + std::to_string(++live_sequence_)
                            : "room-" + std::to_string(++room_sequence_));
    msg.set_room_id(room);
    msg.set_session_id(id_);
    if (!cid.empty()) msg.set_command_id(cid);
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
            msg.mutable_stop_live()->set_live_id(target);
            break;
        case Action::MicApply:
            msg.mutable_apply_mic()->set_live_id(cmd.live);
            break;
        case Action::MicApprove:
        case Action::MicReject: {
            auto* d = msg.mutable_decide_mic();
            d->set_application_id(target);
            d->set_live_id(cmd.live);
            d->set_decision(cmd.action == Action::MicApprove ? client::v1::MIC_APPROVE
                                                             : client::v1::MIC_REJECT);
            break;
        }
        case Action::MicLeave:
            msg.mutable_leave_mic()->set_live_id(cmd.live);
            msg.mutable_leave_mic()->set_application_id(target);
            break;
        case Action::MicQuery:
            msg.mutable_mic_query()->set_application_id(target);
            break;
        case Action::WatchQuery:
            msg.mutable_watch_query()->set_watch_id(target);
            break;
        case Action::Query:
            msg.mutable_get_operation()->set_operation_id(target);
            break;
        case Action::CommandResult:
            msg.mutable_get_command_result()->set_command_id(target);
            break;
        case Action::Chat:
        case Action::Like:
        case Action::Hot:
        case Action::Rank:
        case Action::GetRoom:
        case Action::Quit:
            return {};
    }
    operation_ = Operation{cmd.action, msg.request_id(), room, now + 5s, std::move(target), cmd.live, std::move(cid)};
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

bool Session::IsHost() const {
    return std::any_of(view_.members.begin(), view_.members.end(),
                       [this](const Member& m) { return m.id == view_.self && m.host; });
}

Event Session::MicReply(Mic m, const std::string& request) {
    if (!operation_ || !IsMicCommand(operation_->action) || request != operation_->request ||
        operation_->room != view_.room)
        throw std::runtime_error("CORRELATION_MISMATCH");
    const auto action = operation_->action;
    const bool host = IsHost();
    if ((host ? m.user == view_.self : m.user != view_.self) ||
        (action != Action::MicApply && operation_->target != m.id))
        throw std::runtime_error("CORRELATION_MISMATCH");

    // History is read-only, including when the application belongs to an older live.
    if (action != Action::MicQuery) {
        if (operation_->live != m.live || view_.live.id != m.live || view_.live.phase != "LIVE" ||
            !HasViewer(view_, m.user))
            throw std::runtime_error("CORRELATION_MISMATCH");
        auto old = mics_.find(m.id);
        if (action == Action::MicApply) {
            if (host || m.state != "WAITING" || old != mics_.end())
                throw std::runtime_error("CORRELATION_MISMATCH");
        } else {
            if (old == mics_.end() || old->second.user != m.user || old->second.state == "ENDED" ||
                m.revision <= old->second.revision)
                throw std::runtime_error("CORRELATION_MISMATCH");
            if (action != Action::MicLeave && (!host || old->second.state != "WAITING"))
                throw std::runtime_error("CORRELATION_MISMATCH");
            if (m.state != "ENDED" && !(action == Action::MicApprove && m.state == "RESERVED"))
                throw std::runtime_error("CORRELATION_MISMATCH");
        }
        mics_[m.id] = m;
    }
    operation_.reset();
    Event e{Kind::Mic, request};
    e.mic = std::move(m);
    return e;
}

Event Session::MicUpdate(Mic next, bool requested, const std::string& access,
                         const std::string& subscribe_access) {
    if (next.live != view_.live.id || view_.live.phase != "LIVE") return {Kind::Ignored};
    const bool host = IsHost();
    if (requested && !HasViewer(view_, next.user)) throw std::runtime_error("CORRELATION_MISMATCH");
    if (host ? !access.empty() || next.user == view_.self
             : requested || next.user != view_.self || !subscribe_access.empty())
        throw std::runtime_error("CORRELATION_MISMATCH");
    auto prior = mics_.find(next.id);
    if (prior != mics_.end()) {
        const auto& old = prior->second;
        if (old.user != next.user) throw std::runtime_error("CORRELATION_MISMATCH");
        if (next.revision <= old.revision) return {Kind::Ignored};
        if (old.state == "ENDED" || requested ||
            (next.state != "ENDED" && !(old.state == "WAITING" && next.state == "RESERVED") &&
             !(old.state == "RESERVED" && next.state == "ACTIVE")))
            throw std::runtime_error("CORRELATION_MISMATCH");
    } else if (!host || (!requested && (next.state != "ACTIVE" || view_.seat.user != next.user))) {
        throw std::runtime_error("CORRELATION_MISMATCH");
    }
    // Check the current seat only for a fresh grant: a duplicate can arrive after release.
    if (!subscribe_access.empty() && (next.state != "ACTIVE" || view_.seat.user != next.user))
        throw std::runtime_error("CORRELATION_MISMATCH");
    if (!host && next.state == "ACTIVE" && (access.empty() || !watch_ || watch_->state != "GRANTED"))
        throw std::runtime_error("CORRELATION_MISMATCH");
    // Store only status for correlation. Private values belong to the one outgoing event.
    mics_[next.id] = next;
    Event e{Kind::Mic};
    e.mic = std::move(next);
    e.mic.access = access;
    e.mic.subscribe_access = subscribe_access;
    return e;
}

bool Session::ExpireHeat(Time now) {
    if (!heat_ || now < heat_->expires) return false;
    heat_.reset();
    return true;
}

Event Session::HeatReply(const Envelope& msg, Time now) {
    const auto& request = msg.request_id();
    if (!WasIssued(request, "hot-", heat_sequence_) || (!msg.has_error() && msg.session_id() != id_))
        throw std::runtime_error("CORRELATION_MISMATCH");
    if (!heat_ || heat_->request != request) return {Kind::Ignored};
    if (ExpireHeat(now)) return {Kind::Rejected, request, {}, "HEAT_QUERY_TIMEOUT"};
    if (msg.has_error()) {
        const auto& code = msg.error().code();
        if (code == "INVALID_SESSION" || code == "UNAUTHENTICATED")
            throw std::runtime_error(code + " " + request);
        if (code != "ROOM_BUSY" && code != "INVALID_HEAT_LIMIT" && code != "RANK_UNAVAILABLE")
            throw std::runtime_error("INVALID_ENVELOPE");
        heat_.reset();
        Event rejection{Kind::Rejected, request, {}, code};
        rejection.retry_after_ms = msg.error().retry_after_ms();
        return rejection;
    }
    const auto& h = msg.heat_snapshot();
    if (h.limit() != heat_->limit) throw std::runtime_error("CORRELATION_MISMATCH");
    Event event{Kind::Heat, request};
    event.heat = {h.window_start_ms(), h.window_end_ms(), h.as_of_ms(), {}};
    for (const auto& row : h.entries())
        event.heat.entries.push_back({row.position(), row.room_id(), row.live_id(), row.score()});
    heat_.reset();
    return event;
}

bool Session::ExpireRank(Time now) {
    if (!rank_ || now < rank_->expires) return false;
    rank_.reset();
    return true;
}

Event Session::RankReply(const Envelope& msg, Time now) {
    const auto& request = msg.request_id();
    if (!WasIssued(request, "rank-", rank_sequence_) || (!msg.has_error() && msg.session_id() != id_))
        throw std::runtime_error("CORRELATION_MISMATCH");
    if (!rank_ || rank_->request != request) return {Kind::Ignored};
    if (ExpireRank(now)) return {Kind::Rejected, request, {}, "RANK_QUERY_TIMEOUT"};
    if (msg.has_error()) {
        const auto& code = msg.error().code();
        if (code == "INVALID_SESSION" || code == "UNAUTHENTICATED")
            throw std::runtime_error(code + " " + request);
        if (code != "ROOM_BUSY" && code != "ROOM_NOT_FOUND" && code != "NOT_IN_ROOM" &&
            code != "STALE_MEMBERSHIP" && code != "LIVE_NOT_ACTIVE" && code != "INVALID_RANK_LIMIT" &&
            code != "RANK_UNAVAILABLE")
            throw std::runtime_error("INVALID_ENVELOPE");
        rank_.reset();
        Event rejection{Kind::Rejected, request, {}, code};
        rejection.retry_after_ms = msg.error().retry_after_ms();
        return rejection;
    }
    const auto& r = msg.rank_snapshot();
    if (msg.room_id() != view_.room || r.live_id() != view_.live.id || r.joined_revision() != joined_ ||
        r.limit() != rank_->limit)
        throw std::runtime_error("CORRELATION_MISMATCH");
    if (r.has_self() && r.self().user_id() != view_.self) throw std::runtime_error("INVALID_ENVELOPE");
    Event event{Kind::Rank, request};
    event.rank = {r.live_id(), r.version(), r.as_of_ms(), r.lag_ms(), {}, {}};
    for (const auto& row : r.entries()) {
        if (row.user_id() == view_.self && !r.has_self()) throw std::runtime_error("INVALID_ENVELOPE");
        event.rank.entries.push_back({row.user_id(), row.score(), row.position()});
    }
    if (r.has_self()) event.rank.self = RankEntry{view_.self, r.self().score(), r.self().position()};
    rank_.reset();
    return event;
}

Event Session::Handle(const Envelope& msg, Time now) {
    const auto& request = msg.request_id();
    if (msg.has_degradation_changed()) return Protection(msg);
    if (msg.has_error() && msg.error().has_retry_after_ms() && !request.starts_with("hot-") &&
        !request.starts_with("rank-") &&
        (!operation_ || operation_->action != Action::Join || request != operation_->request))
        throw std::runtime_error("INVALID_ENVELOPE");
    if (msg.has_interaction_batch()) return DisplayBatch(msg);
    if (msg.has_interaction_ack() ||
        (msg.has_error() && (request.starts_with("chat-") || request.starts_with("like-"))))
        return InteractionReply(msg, now);
    if (msg.has_heat_snapshot() || (msg.has_error() && request.starts_with("hot-")))
        return HeatReply(msg, now);
    if (msg.has_rank_snapshot() || (msg.has_error() && request.starts_with("rank-")))
        return RankReply(msg, now);
    if (msg.has_room_profile() || (msg.has_error() && request.starts_with("profile-"))) {
        if (!query_ || query_->request != request) {
            if (WasIssued(request, "profile-", query_sequence_) && (msg.has_error() || msg.session_id() == id_))
                return {Kind::Ignored};
            throw std::runtime_error("CORRELATION_MISMATCH");
        }
        if (ExpireQuery(now)) {
            return {Kind::Rejected, request, {}, "PROFILE_QUERY_TIMEOUT"};
        }
        if (msg.has_error()) {
            const auto& code = msg.error().code();
            if (code == "INVALID_SESSION" || code == "UNAUTHENTICATED")
                throw std::runtime_error(code + " " + request);
            if (code != "ROOM_NOT_FOUND" && code != "ROOM_BUSY" && code != "PROFILE_UNAVAILABLE")
                throw std::runtime_error("INVALID_ENVELOPE");
            query_.reset();
            return {Kind::Rejected, request, {}, code};
        }
        if (msg.session_id() != id_ || msg.room_id() != query_->room)
            throw std::runtime_error("CORRELATION_MISMATCH");
        const auto& p = msg.room_profile();
        Event event{Kind::Profile, request};
        event.profile = {msg.room_id(), p.room_title(), p.owner_id(), p.profile_version()};
        query_.reset();
        return event;
    }
    if (msg.has_mic_status()) {
        if (msg.session_id() != id_ || msg.room_id() != view_.room)
            throw std::runtime_error("CORRELATION_MISMATCH");
        return MicReply(DescribeMic(msg.mic_status()), request);
    }
    if (msg.has_mic_requested() || msg.has_mic_updated() || msg.has_mic_changed()) {
        if (!Connected() || msg.session_id() != id_) throw std::runtime_error("CORRELATION_MISMATCH");
        if (!view_.room) return {Kind::Ignored};
        if (msg.room_id() != view_.room) throw std::runtime_error("CORRELATION_MISMATCH");
        if (msg.has_mic_changed()) {
            const auto& m = msg.mic_changed();
            if (m.live_id() != view_.live.id || view_.live.phase != "LIVE" ||
                m.revision() <= view_.seat.revision)
                return {Kind::Ignored};
            if (!m.user_id().empty() && !HasViewer(view_, m.user_id()))
                throw std::runtime_error("CORRELATION_MISMATCH");
            view_.seat = {m.user_id(), m.revision()};
            View v{};
            v.live = view_.live;
            v.seat = view_.seat;
            return {Kind::Seat, {}, std::move(v)};
        }
        if (msg.has_mic_requested()) {
            const auto& q = msg.mic_requested();
            if (q.joined_revision() != joined_) return {Kind::Ignored};
            return MicUpdate(DescribeMic(q.status()), true);
        }
        const auto& u = msg.mic_updated();
        if (u.joined_revision() != joined_) return {Kind::Ignored};
        return MicUpdate(DescribeMic(u.status()), false, u.access(), u.subscribe_access());
    }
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
        Watch w = DescribeWatch(c.status());
        w.access = c.access();
        return WatchUpdate(std::move(w), c.joined_revision());
    }
    if (msg.has_command_result()) {
        const auto& cr = msg.command_result();
        if (!operation_ || operation_->action != Action::CommandResult || request != operation_->request ||
            msg.session_id() != id_ || msg.room_id() != operation_->room ||
            cr.command_id() != operation_->target)
            throw std::runtime_error("CORRELATION_MISMATCH");
        CommandResultInfo info{cr.command_id(), CommandActionLabel(cr.action()),
                               CommandOutcomeLabel(cr.outcome()), std::nullopt, std::nullopt, {}};
        if (cr.outcome() == client::v1::COMMAND_ACCEPTED) {
            if (cr.has_operation()) {
                const auto& op = cr.operation();
                info.receipt = Receipt{op.kind() == client::v1::START ? "start" : "stop", op.live_id(),
                                       op.operation_id(), client::v1::OperationState_Name(op.status()),
                                       op.reason()};
            } else if (cr.has_mic()) {
                info.mic = DescribeMic(cr.mic());
            }
        } else if (cr.outcome() == client::v1::COMMAND_REJECTED) {
            info.error_code = cr.error_code();
        }
        operation_.reset();
        Event event{Kind::CommandResult, request};
        event.command_id = info.command_id;
        event.command_result = std::move(info);
        return event;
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
            (op.status() == client::v1::PROCESSING || op.status() == client::v1::PENDING) &&
            (view_.live.id.empty() || view_.live.phase == "ENDED" || view_.live.id == op.live_id())) {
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
            // Pass the private publish access to the media bridge only; never store in View or logs.
            Event ev{Kind::Access, {}, view_};
            ev.access = a.access();
            return ev;
        }
        if (msg.has_live_snapshot()) {
            if (msg.live_snapshot().revision() <= view_.live.revision) return {Kind::Ignored};
            if (view_.live.id != msg.live_snapshot().live_id() ||
                msg.live_snapshot().phase() != client::v1::LIVE) {
                ClearInteractions();
                watch_.reset();
                mics_.clear();
                view_.seat = {};
            }
            view_.live = FromSnapshot(msg.live_snapshot());
            if (view_.live.phase == "LIVE" && !view_.seat.revision) view_.seat.revision = 1;
            if (view_.live.phase == "ENDED" || view_.live.id != publishing_) {
                publishing_.clear();
                publish_operation_.clear();
            }
            View change{};
            change.room = view_.room;
            change.live = view_.live;
            change.like_total = view_.like_total;
            return {Kind::Live, {}, std::move(change)};
        }
        const auto& roster = msg.room_snapshot().roster();
        if (roster.revision() <= view_.revision) return {Kind::Ignored};
        auto next = MakeView(roster, view_.room, view_.title, view_.self);
        next.live = view_.live;
        next.seat = view_.seat;
        next.like_total = view_.like_total;
        view_ = std::move(next);
        // A push does not complete any outstanding operation.
        return {Kind::Snapshot, "room-event-" + std::to_string(view_.revision), view_};
    }
    if (msg.has_joined() || msg.has_left()) {
        const bool refresh = !refresh_.empty() && request == refresh_;
        if (refresh) {
            if (!msg.has_joined() || msg.session_id()!=id_ || msg.room_id()!=view_.room)
                throw std::runtime_error("CORRELATION_MISMATCH");
        } else if (!operation_ || request != operation_->request || id_ != msg.session_id() ||
            msg.room_id() != operation_->room ||
            operation_->action != (msg.has_joined() ? Action::Join : Action::Leave))
            throw std::runtime_error("CORRELATION_MISMATCH");
        if (msg.has_left()) {
            if (view_.room && view_.room != msg.room_id()) throw std::runtime_error("CORRELATION_MISMATCH");
            const auto room = operation_->room;
            operation_.reset();
            watch_.reset();
            ClearInteractions();
            joined_ = 0;
            mics_.clear();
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
        auto seat = view_.seat;
        const auto old_live = live.id;
        const auto previous_total = view_.like_total;
        if (j.has_live() && j.live().revision() > live.revision) live = FromSnapshot(j.live());
        if (!view_.room || j.roster().revision() > view_.revision)
            view_ = MakeView(j.roster(), msg.room_id(), j.room_title(), j.self_user_id());
        if (live.id != old_live || live.phase != "LIVE") {
            ClearInteractions();
            watch_.reset();
            mics_.clear();
            seat = {};
        }
        if (j.has_mic() && j.mic().live_id() == live.id && live.phase == "LIVE" &&
            j.mic().revision() > seat.revision)
            seat = {j.mic().user_id(), j.mic().revision()};
        if (!seat.user.empty() && !HasViewer(view_, seat.user))
            throw std::runtime_error("CORRELATION_MISMATCH");
        view_.seat = std::move(seat);
        if (live.phase == "LIVE") {
            view_.like_total = live.id == old_live ? previous_total : 0;
            if (j.has_like_total() && j.live().live_id() == live.id)
                view_.like_total = std::max(view_.like_total, j.like_total());
        }
        view_.live = std::move(live);
        if (!refresh) operation_.reset();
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
             code == "LIVE_ENDED" || code == "LIVE_NOT_FOUND" || code == "OPERATION_NOT_FOUND" ||
             code == "CONTROL_UNAVAILABLE" || code == "RESULT_UNKNOWN" ||
             (operation_->action == Action::Stop && code == "STOP_PENDING"));
        const bool resultError =
            operation_->action == Action::CommandResult &&
            (code == "NOT_IN_ROOM" || code == "COMMAND_NOT_FOUND" || code == "CONTROL_UNAVAILABLE" ||
             code == "RESULT_UNKNOWN");
        if (code != "ROOM_BUSY" && code != "ROOM_NOT_FOUND" && code != "INVALID_NICKNAME" && !liveError &&
            !watchError && !resultError && !(IsMicCommand(operation_->action) && MicError(code)))
            throw std::runtime_error("INVALID_ENVELOPE");
        Event rejection{Kind::Rejected, request, {}, code};
        rejection.retry_after_ms = msg.error().retry_after_ms();
        if (!operation_->command_id.empty()) {
            rejection.command_id = operation_->command_id;
        } else if (operation_->action == Action::CommandResult) {
            rejection.command_id = operation_->target;
        }
        operation_.reset();
        return rejection;
    }
    const auto pending = std::find_if(pending_.begin(), pending_.end(), [&](const auto& item) {
        return item.first == request && now < item.second;
    });
    if (id_.empty() ? request != (frozen_ ? "resume-1" : "connect-1") : pending == pending_.end())
        throw std::runtime_error("CORRELATION_MISMATCH");
    if (msg.has_error()) {
        if (id_.empty() && frozen_) throw std::runtime_error("REAUTH_REQUIRED");
        // Only report known codes. Never echo arbitrary server payloads.
        const auto& code = msg.error().code();
        for (const char* known :
             {"AUTH_FAILED", "SESSION_IN_USE", "INVALID_SESSION", "UNAUTHENTICATED", "ALREADY_CONNECTED"}) {
            if (code == known) throw std::runtime_error(code + " " + request);
        }
        throw std::runtime_error("INVALID_ENVELOPE");
    }
    if (id_.empty()) {
        if (frozen_) {
            if (!msg.has_resumed() || msg.session_id() == frozen_->previous ||
                msg.resumed().resume_credential() == frozen_->key)
                throw std::runtime_error("CORRELATION_MISMATCH");
            credential_ = msg.resumed().resume_credential();
            frozen_->key.clear();
        } else {
            if (!msg.has_connected()) throw std::runtime_error("UNEXPECTED_PAYLOAD");
            credential_ = msg.connected().resume_credential();
        }
        id_ = msg.session_id();
        expires_ = now + timeout;
        next_ping_ = now + interval;
        if (frozen_) {
            if (!frozen_->view.room) frozen_.reset();
            return {Kind::Resumed};
        }
        return {Kind::Connected, request};
    }
    if (!msg.has_pong()) throw std::runtime_error("UNEXPECTED_PAYLOAD");
    if (msg.session_id() != id_) throw std::runtime_error("CORRELATION_MISMATCH");
    Event pong{Kind::Pong, request};
    pong.round_trip = std::chrono::duration_cast<std::chrono::microseconds>(now - (pending->second - timeout));
    pending_.erase(pending);
    expires_ = now + timeout;
    return pong;
}

bool Session::ExpireQuery(Time now) {
    if (!query_ || now < query_->expires) return false;
    query_.reset();
    return true;
}

Time Session::Next() const {
    auto next = std::min(next_ping_, expires_);
    if (!refresh_.empty()) next = std::min(next, refresh_deadline_);
    for (const auto* stream : {&chats_, &likes_})
        if (!stream->pending.empty()) next = std::min(next, stream->pending.front().expires);
    if (heat_) next = std::min(next, heat_->expires);
    if (rank_) next = std::min(next, rank_->expires);
    if (query_) next = std::min(next, query_->expires);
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
