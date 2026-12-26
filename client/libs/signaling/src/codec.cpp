#include "livemesh/signaling/codec.hpp"

#include <utility>
#include <unordered_set>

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
// Console bytes have not yet passed through the Protobuf parser.
bool ValidLine(const std::string& title, std::size_t limit) {
    if (title.empty() || title.size() > limit) return false;
    bool visible = false;
    for (std::size_t i = 0; i < title.size();) {
        const auto first = static_cast<unsigned char>(title[i++]);
        if ((first >= 0x80 && first < 0xc2) || first > 0xf4) return false;
        int extra = first < 0x80 ? 0 : first < 0xe0 ? 1 : first < 0xf0 ? 2 : 3;
        unsigned cp = extra ? first & (0x3f >> extra) : first;
        while (extra-- > 0) {
            if (i == title.size() || (title[i] & 0xc0) != 0x80) return false;
            cp = (cp << 6) | (title[i++] & 0x3f);
        }
        if ((first >= 0xe0 && cp < 0x800) || (first >= 0xf0 && cp < 0x10000) ||
            (cp >= 0xd800 && cp <= 0xdfff) || cp > 0x10ffff)
            return false;
        if (cp < 0x20 || (cp >= 0x7f && cp <= 0x9f) || cp == 0x2028 || cp == 0x2029) return false;
        if (cp != ' ' && cp != 0xa0 && cp != 0x1680 && !(cp >= 0x2000 && cp <= 0x200a) &&
            cp != 0x202f && cp != 0x205f && cp != 0x3000)
            visible = true;
    }
    return visible;
}

bool ValidRoster(const client::v1::Roster& roster, const std::string& self) {
    if (!roster.revision() || roster.members().empty()) return false;
    std::unordered_set<std::string> ids;
    bool host = false;
    for (const auto& member : roster.members()) {
        if (member.user_id().empty() || !ids.insert(member.user_id()).second) return false;
        if (member.role() == client::v1::HOST) {
            if (host) return false;
            host = true;
        } else if (member.role() != client::v1::VIEWER)
            return false;
    }
    return self.empty() || ids.contains(self);
}

bool ValidLive(const client::v1::LiveSnapshot& live) {
    using namespace client::v1;
    return !live.live_id().empty() && live.revision() != 0 &&
           (live.phase() == PREPARING || live.phase() == LIVE || live.phase() == ENDED);
}

bool ValidOperation(const client::v1::OperationStatus& op) {
    using namespace client::v1;
    if (op.live_id().empty() || op.operation_id().empty() || (op.kind() != START && op.kind() != STOP))
        return false;
    switch (op.status()) {
        case PROCESSING:
        case PENDING:
        case SUCCEEDED:
            return op.reason().empty();
        case FAILED:
            return (op.kind() == START ? op.reason() == "PUBLISH_DENIED" : op.reason() == "REVOKE_DENIED");
        case CANCELLED:
            return op.kind() == START && op.reason().empty();
        default:
            return false;
    }
}

bool ValidSeat(const client::v1::MicChanged& m) {
    return !m.live_id().empty() && m.seat() == 1 && m.revision();
}
bool ValidMic(const client::v1::MicStatus& m) {
    using namespace client::v1;
    if (m.application_id().empty() || m.user_id().empty() || m.live_id().empty() || !m.revision())
        return false;
    if (m.state() != MIC_ENDED)
        return (m.state() == MIC_WAITING || m.state() == MIC_RESERVED || m.state() == MIC_ACTIVE) &&
               m.reason().empty() && m.revoke() == OPERATION_STATE_UNSPECIFIED && m.revoke_reason().empty();
    // Never pass arbitrary diagnostic text through to a terminal.
    bool known = false;
    for (const char* reason : {"WITHDRAWN", "REJECTED", "MIC_FULL", "MIC_BUSY", "MIC_DENIED", "MIC_TIMEOUT",
                               "RTC_UNSUPPORTED", "WATCH_REQUIRED", "APPROVAL_TIMEOUT", "DEPARTED", "LEFT",
                               "REMOVED", "LIVE_ENDED", "HOST_ABSENT", "LIVE_NOT_ACTIVE"}) {
        if (m.reason() == reason) {
            known = true;
            break;
        }
    }
    if (!known) return false;
    switch (m.revoke()) {
        case OPERATION_STATE_UNSPECIFIED:
        case PROCESSING:
        case SUCCEEDED:
        case PENDING:
            return m.revoke_reason().empty();
        case FAILED:
            return m.revoke_reason() == "REVOKE_DENIED";
        default:
            return false;
    }
}

bool ValidWatch(const client::v1::WatchStatus& w, bool push) {
    using namespace client::v1;
    if (w.watch_id().empty() || w.live_id().empty() || !w.generation() || !w.revision()) return false;
    switch (w.revoke()) {
        case OPERATION_STATE_UNSPECIFIED:
        case PROCESSING:
        case PENDING:
        case SUCCEEDED:
            if (!w.revoke_reason().empty()) return false;
            break;
        case FAILED:
            if (w.revoke_reason() != "REVOKE_DENIED") return false;
            break;
        default:
            return false;
    }
    if (w.state() == WATCH_FAILED)
        return w.reason() == "WATCH_DENIED" || w.reason() == "WATCH_TIMEOUT" || w.reason() == "WATCH_BUSY";
    if (!w.reason().empty()) return false;
    if (w.state() == WATCH_EXPIRED || w.state() == WATCH_CANCELLED)
        return !push && w.revoke() != OPERATION_STATE_UNSPECIFIED;
    if (w.revoke() != OPERATION_STATE_UNSPECIFIED) return false;
    switch (w.state()) {
        case WATCH_REQUESTING:
            return w.generation() == 1;
        case WATCH_RENEWING:
            return w.generation() > 1;
        case WATCH_GRANTED:
            return true;
        case WATCH_RECOVERABLE:
            return !push;
        default:
            return false;
    }
}

DecodeResult Parse(const std::string& data) {
    Envelope response;
    if (!response.ParseFromString(data)) return DecodeError::MalformedMessage;
    if (response.version() != 1) return DecodeError::UnsupportedVersion;
    if (response.request_id().empty()) return DecodeError::InvalidEnvelope;
    return response;
}
bool ValidHeat(const client::v1::HeatSnapshot& s) {
    if (!s.limit() || s.limit() > 50 || s.entries_size() > static_cast<int>(s.limit()) ||
        s.window_start_ms() <= 0 || s.window_start_ms() % 60000 ||
        s.window_end_ms() <= s.window_start_ms() || s.window_end_ms() - s.window_start_ms() != 60000 ||
        s.as_of_ms() < s.window_start_ms() || s.as_of_ms() >= s.window_end_ms())
        return false;
    std::unordered_set<std::uint64_t> rooms;
    std::uint64_t score = 1ull << 53, room = 0;
    for (const auto& row : s.entries()) {
        if (!row.room_id() || row.live_id().empty() || !rooms.insert(row.room_id()).second ||
            row.position() != rooms.size() || !row.score() || row.score() >= (1ull << 53) ||
            row.score() > score || (row.score() == score && row.room_id() <= room))
            return false;
        score = row.score();
        room = row.room_id();
    }
    return true;
}

bool ValidRank(const client::v1::RankSnapshot& s) {
    if (s.live_id().empty() || !s.joined_revision() || !s.limit() || s.limit() > 50 ||
        s.as_of_ms() <= 0 || s.entries_size() > static_cast<int>(s.limit()) ||
        s.entries().empty() != (s.version() == 0))
        return false;
    auto valid = [](const client::v1::RankEntry& row) {
        return (row.user_id() == "B" || row.user_id() == "C") && row.score() &&
               row.score() < (1ULL << 53) && row.position() && row.position() <= 2;
    };
    auto precedes = [](const auto& a, const auto& b) {
        return a.user_id() != b.user_id() &&
               (a.score() > b.score() || (a.score() == b.score() && a.user_id() < b.user_id()));
    };
    for (int i = 0; i < s.entries_size(); ++i) {
        const auto& row = s.entries(i);
        if (!valid(row) || row.position() != static_cast<unsigned>(i + 1) ||
            (i && !precedes(s.entries(i - 1), row)))
            return false;
    }
    if (!s.has_self()) return true;
    const auto& self = s.self();
    if (!valid(self)) return false;
    if (self.position() > s.limit())
        return s.entries_size() == static_cast<int>(s.limit()) && precedes(s.entries(s.entries_size() - 1), self);
    if (self.position() > static_cast<unsigned>(s.entries_size())) return false;
    const auto& listed = s.entries(static_cast<int>(self.position() - 1));
    return listed.user_id() == self.user_id() && listed.score() == self.score();
}
}  // namespace

bool ValidChatText(const std::string& text) { return ValidLine(text, 300); }

bool ValidCommandId(const std::string& id) {
    if (id.size() != 32) return false;
    for (char c : id) {
        if (!((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f'))) return false;
    }
    return true;
}

namespace {
bool ValidCommandResult(const client::v1::CommandResult& cr) {
    using namespace client::v1;
    if (!ValidCommandId(cr.command_id()) || cr.action() == COMMAND_ACTION_UNSPECIFIED ||
        cr.outcome() == COMMAND_OUTCOME_UNSPECIFIED)
        return false;
    switch (cr.outcome()) {
        case COMMAND_ACCEPTED:
            if (cr.action() == COMMAND_START_LIVE || cr.action() == COMMAND_STOP_LIVE) {
                if (!cr.has_operation() || !ValidOperation(cr.operation())) return false;
                return (cr.action() == COMMAND_START_LIVE) == (cr.operation().kind() == START);
            }
            return cr.has_mic() && ValidMic(cr.mic());
        case COMMAND_REJECTED:
            return cr.has_error_code() && !cr.error_code().empty();
        case COMMAND_STOP_PENDING:
        case COMMAND_RESULT_UNKNOWN:
            return cr.detail_case() == CommandResult::DETAIL_NOT_SET;
        default:
            return false;
    }
}
}  // namespace

DecodeResult DecodeSession(const std::string& data) {
    auto result = Parse(data);
    const auto* response = std::get_if<Envelope>(&result);
    if (!response) return result;
    if (!response->command_id().empty()) return DecodeError::InvalidEnvelope;
    const bool sequenced = response->has_joined() || response->has_room_snapshot() ||
                           response->has_live_snapshot() || response->has_mic_changed();
    if (sequenced != (response->event_seq() != 0)) return DecodeError::InvalidEnvelope;
    if (response->has_command_result()) {
        if (!response->room_id() || response->session_id().empty() ||
            !ValidCommandResult(response->command_result()))
            return DecodeError::InvalidEnvelope;
        return result;
    }
    if (response->has_degradation_changed()) {
        const auto& status = response->degradation_changed();
        if (!response->room_id() || response->session_id().empty() || status.live_id().empty() ||
            !status.joined_revision() || !status.revision() || !status.has_level() || status.level() > 3 ||
            response->request_id() != "degradation-" + std::to_string(status.revision()))
            return DecodeError::InvalidEnvelope;
        return result;
    }
    if (response->has_heat_snapshot()) {
        if (response->room_id() || response->session_id().empty() || !ValidHeat(response->heat_snapshot()))
            return DecodeError::InvalidEnvelope;
        return result;
    }
    if (response->has_rank_snapshot()) {
        if (!response->room_id() || response->session_id().empty() || !ValidRank(response->rank_snapshot()))
            return DecodeError::InvalidEnvelope;
        return result;
    }
    if (response->has_interaction_ack() || response->has_interaction_batch()) {
        if (!response->room_id() || response->session_id().empty()) return DecodeError::InvalidEnvelope;
        if (response->has_interaction_ack()) {
            const auto& a = response->interaction_ack();
            if ((a.kind() != client::v1::INTERACTION_CHAT && a.kind() != client::v1::INTERACTION_LIKE) ||
                a.live_id().empty() || !a.joined_revision() || a.event_id().size() != 16)
                return DecodeError::InvalidEnvelope;
        } else {
            const auto& b = response->interaction_batch();
            if (b.live_id().empty() || !b.joined_revision() || !b.batch_id() ||
                (b.has_likes() == (b.chats_size() != 0)) || b.chats_size() > 4)
                return DecodeError::InvalidEnvelope;
            if (b.has_likes()) {
                const auto& likes = b.likes();
                if (!likes.delta() || likes.delta() > 10 || likes.total() < likes.delta())
                    return DecodeError::InvalidEnvelope;
                return result;
            }
            std::size_t size = 0;
            for (const auto& m : b.chats()) {
                const auto& user = m.user_id();
                if ((user != "A" && user != "B" && user != "C") || !ValidChatText(m.text()))
                    return DecodeError::InvalidEnvelope;
                size += m.text().size();
            }
            if (size > 768) return DecodeError::InvalidEnvelope;
        }
        return result;
    }
    if (response->has_room_profile()) {
        const auto& p = response->room_profile();
        if (!response->room_id() || response->session_id().empty() || p.owner_id() != "A" ||
            p.profile_version() <= 0 || !ValidLine(p.room_title(), 128))
            return DecodeError::InvalidEnvelope;
        return result;
    }
    if (response->has_mic_changed() || response->has_mic_status() || response->has_mic_updated() ||
        response->has_mic_requested() || response->has_joined() || response->has_left() ||
        response->has_room_snapshot() || response->has_live_snapshot() || response->has_watch_changed() ||
        response->has_watch_status() || response->has_operation_status() || response->has_publish_access()) {
        if (!response->room_id() || response->session_id().empty()) return DecodeError::InvalidEnvelope;
        if (response->has_mic_changed() && !ValidSeat(response->mic_changed()))
            return DecodeError::InvalidEnvelope;
        if (response->has_mic_status() && !ValidMic(response->mic_status()))
            return DecodeError::InvalidEnvelope;
        if (response->has_mic_updated()) {
            const auto& u = response->mic_updated();
            if (!u.joined_revision() || !ValidMic(u.status()) ||
                (!u.access().empty() && !u.subscribe_access().empty()) ||
                ((!u.access().empty() || !u.subscribe_access().empty()) &&
                 u.status().state() != client::v1::MIC_ACTIVE))
                return DecodeError::InvalidEnvelope;
        }
        if (response->has_mic_requested()) {
            const auto& q = response->mic_requested();
            if (!q.joined_revision() || !ValidMic(q.status()) ||
                q.status().state() != client::v1::MIC_WAITING)
                return DecodeError::InvalidEnvelope;
        }
        if (response->has_joined()) {
            const auto& j = response->joined();
            const bool live = j.live().phase() == client::v1::LIVE;
            if (j.has_protection()) {
                const auto& p=j.protection();
                if (!live || p.live_id()!=j.live().live_id() || !p.joined_revision() || !p.revision() ||
                    !p.has_level() || p.level()==0 || p.level()>3) return DecodeError::InvalidEnvelope;
            }
            if (j.has_recovery()) {
                const auto& r=j.recovery();
                if (r.mode()==client::v1::Recovery::SNAPSHOT) {
                    if (r.has_batch()) return DecodeError::InvalidEnvelope;
                } else if (r.mode()==client::v1::Recovery::REPLAY) {
                    const auto& entries=r.batch().events();
                    if (!live || entries.empty() || entries.size()>128) return DecodeError::InvalidEnvelope;
                    auto seq=entries.Get(0).event_seq();
                    for (const auto& e:entries) {
                        if (!seq || e.event_seq()!=seq++) return DecodeError::InvalidEnvelope;
                        if (e.has_room()) {
                            const auto& roster=e.room().roster();
                            if (!roster.revision() || (!roster.members().empty() && !ValidRoster(roster,{})))
                                return DecodeError::InvalidEnvelope;
                        } else if (e.has_live()) {
                            if (!ValidLive(e.live()) || e.live().live_id()!=j.live().live_id())
                                return DecodeError::InvalidEnvelope;
                        } else if (!e.has_mic() || !ValidSeat(e.mic()) || e.mic().live_id()!=j.live().live_id())
                            return DecodeError::InvalidEnvelope;
                    }
                    if (seq-1!=response->event_seq()) return DecodeError::InvalidEnvelope;
                } else return DecodeError::InvalidEnvelope;
            }
            if (j.has_like_total() != live || j.has_mic() != live) return DecodeError::InvalidEnvelope;
            if (j.has_mic() && (!ValidSeat(j.mic()) || j.live().phase() != client::v1::LIVE ||
                                j.mic().live_id() != j.live().live_id()))
                return DecodeError::InvalidEnvelope;
            if (j.has_live() && !ValidLive(j.live())) return DecodeError::InvalidEnvelope;
            if (j.self_user_id().empty() || !ValidRoster(j.roster(), j.self_user_id()))
                return DecodeError::InvalidEnvelope;
        }
        if (response->has_live_snapshot() && !ValidLive(response->live_snapshot()))
            return DecodeError::InvalidEnvelope;
        if (response->has_operation_status() && !ValidOperation(response->operation_status()))
            return DecodeError::InvalidEnvelope;
        if (response->has_watch_status() && !ValidWatch(response->watch_status(), false))
            return DecodeError::InvalidEnvelope;
        if (response->has_watch_changed()) {
            const auto& c = response->watch_changed();
            if (!c.joined_revision() || !ValidWatch(c.status(), true) ||
                (c.status().state() == client::v1::WATCH_GRANTED) != !c.access().empty())
                return DecodeError::InvalidEnvelope;
        }
        if (response->has_publish_access()) {
            const auto& access = response->publish_access();
            if (access.live_id().empty() || access.operation_id().empty() || access.access().empty())
                return DecodeError::InvalidEnvelope;
        }
        if (response->has_room_snapshot() && !ValidRoster(response->room_snapshot().roster(), {}))
            return DecodeError::InvalidEnvelope;
        return result;
    }
    if (!response->has_connected() && !response->has_resumed() && !response->has_pong() && !response->has_error())
        return DecodeError::UnexpectedPayload;
    if (response->room_id() != 0) return DecodeError::InvalidEnvelope;
    if (response->has_error()) {
        const auto& error = response->error();
        if (error.has_retry_after_ms() &&
            (error.code() != "ROOM_BUSY" || !error.retry_after_ms() || error.retry_after_ms() > 1000))
            return DecodeError::InvalidEnvelope;
        if (!response->session_id().empty() || error.code().empty())
            return DecodeError::InvalidEnvelope;
    } else if (response->session_id().empty() ||
               (response->has_connected() && (response->connected().heartbeat_interval_ms() != 5000 ||
                                              response->connected().resume_credential().size() != 32)) ||
               (response->has_resumed() && (response->resumed().heartbeat_interval_ms() != 5000 ||
                                            response->resumed().resume_credential().size() != 32))) {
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
