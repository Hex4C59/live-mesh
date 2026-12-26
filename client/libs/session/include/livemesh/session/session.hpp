#pragma once

#include <chrono>
#include <cstdint>
#include <deque>
#include <functional>
#include <optional>
#include <string>
#include <unordered_map>
#include <utility>
#include <vector>

namespace livemesh::client::v1 {
class Envelope;
}

namespace livemesh::session {
using Clock = std::chrono::steady_clock;
using Time = Clock::time_point;

enum class Action {
    Chat,
    Like,
    Rank,
    Hot,
    GetRoom,
    Join,
    Leave,
    Start,
    Stop,
    Query,
    CommandResult,
    WatchQuery,
    MicApply,
    MicApprove,
    MicReject,
    MicLeave,
    MicQuery,
    Quit
};
struct Command {
    Action action;
    std::uint64_t room = 0;
    std::string nickname{}, target{}, live{}, text{};
    std::uint32_t limit = 10;
    std::string command_id{};
};
struct Member {
    std::string id;
    std::string nickname;
    bool host;
    bool operator==(const Member&) const = default;
};
struct Broadcast {
    std::string id, phase;
    std::uint64_t revision = 0;
};
struct Receipt {
    std::string kind, live, operation, status, reason;
};
// Public display fields plus private per-grant access (set only on fresh private grants).
struct Watch {
    std::string id, live, state, reason, revoke, revoke_reason;
    std::uint64_t generation = 0, revision = 0;
    std::string access{};
};
struct Mic {
    std::string id, live, user, state, reason, revoke, revoke_reason;
    std::uint64_t revision = 0;
    // Private per-grant access values (set only on fresh private grants, never in public views/logs).
    std::string access{}, subscribe_access{};
};
struct Seat {
    std::string user;
    std::uint64_t revision = 0;
};
struct View {
    std::uint64_t room = 0, revision = 0;
    std::string title, self;
    std::vector<Member> members;
    Broadcast live{};
    Seat seat{};
    std::uint64_t like_total = 0;
};

struct Profile {
    std::uint64_t room;
    std::string title, owner;
    std::int64_t version;
};

struct ChatLine {
    std::string user, text;
};
struct ChatBatch {
    std::string live;
    std::uint64_t id = 0;
    std::vector<ChatLine> lines;
};

struct LikeBatch {
    std::string live;
    std::uint64_t id = 0;
    std::uint32_t delta = 0;
    std::uint64_t total = 0;
};

struct RankEntry {
    std::string user;
    std::uint64_t score, position;
};
struct RankSnapshot {
    std::string live;
    std::uint64_t version;
    std::int64_t as_of_ms;
    std::uint64_t lag_ms;
    std::vector<RankEntry> entries;
    std::optional<RankEntry> self;
};

struct HeatEntry {
    std::uint32_t position;
    std::uint64_t room;
    std::string live;
    std::uint64_t score;
};
struct HeatSnapshot {
    std::int64_t start, end, as_of_ms;
    std::vector<HeatEntry> entries;
};

struct CommandResultInfo {
    std::string command_id, action, outcome;
    std::optional<Receipt> receipt;
    std::optional<Mic> mic;
    std::string error_code;
};

enum class Kind {
    Protection,
    Heat,
    Rank,
    LikeAccepted,
    LikeDuplicate,
    Likes,
    ChatAccepted,
    ChatDuplicate,
    ChatBatch,
    Profile,
    Connected,
    Reconnecting,
    Resumed,
    Pong,
    Joined,
    Left,
    Snapshot,
    Live,
    Operation,
    CommandIssued,
    CommandResult,
    Access,
    WatchUpdate,
    Mic,
    Seat,
    Rejected,
    Ignored
};
struct Event {
    Kind kind;
    std::string request{};
    View view{};
    std::string error{};
    Receipt receipt{};
    Watch watch{};
    Mic mic{};
    Profile profile{};
    ChatBatch chat{};
    LikeBatch likes{};
    RankSnapshot rank{};
    HeatSnapshot heat{};
    std::uint32_t level = 0, retry_after_ms = 0;
    std::chrono::microseconds round_trip{};
    std::string recovery{};
    std::string command_id{};
    CommandResultInfo command_result{};
    std::string access{};
};

class Session {
public:
    using EventIdSource = std::function<std::string()>;
    using CommandIdSource = std::function<std::string()>;
    explicit Session(Time start, EventIdSource event_id = {}, CommandIdSource command_id = {});
    std::optional<Event> ExpireInteraction(Time now);
    const std::string& InteractionError() const { return interaction_error_; }
    const std::string& CommandError() const { return command_error_; }
    const std::string& PendingCommandId() const;
    std::string PendingCommandAction() const;
    static std::string Connect(std::string credential);
    std::string BeginResume(Time now);
    std::string Control(Time now);
    bool Recovering() const { return frozen_.has_value() || gap_; }
    bool Uncertain() const;
    Event Receive(const std::string& bytes, Time now);
    std::string Issue(const Command& cmd, Time now);
    std::string Poll(Time now);
    Time Next() const;
    bool Connected() const { return !id_.empty(); }
    bool ExpireHeat(Time now);
    const std::string& HeatError() const { return heat_error_; }
    bool ExpireRank(Time now);
    bool RankPending() const { return rank_.has_value(); }
    const std::string& RankError() const { return rank_error_; }
    bool ExpireQuery(Time now);
    bool QueryPending() const { return query_.has_value(); }
    bool Busy() const { return operation_.has_value(); }

private:
    struct Frozen {
        View view;
        std::uint64_t joined, seq;
        std::string previous, key;
    };
    std::optional<Frozen> frozen_;
    std::string credential_, last_change_, last_recovery_, refresh_;
    std::uint64_t control_seq_ = 0, control_request_ = 0;
    bool gap_ = false, ack_ = false;
    Time refresh_deadline_{};
    Event Handle(const client::v1::Envelope& msg, Time now);
    void ValidateRecovery(const client::v1::Envelope& msg) const;
    struct PendingInteraction {
        std::string request, event_id;
        Time expires;
    };
    struct Stream {
        std::deque<PendingInteraction> pending;
        std::uint64_t sequence = 0, last_batch = 0;
    };
    std::string SendInteraction(const Command& cmd, Time now);
    Event InteractionReply(const client::v1::Envelope& msg, Time now);
    Event DisplayBatch(const client::v1::Envelope& msg);
    void ClearInteractions();
    EventIdSource event_id_;
    CommandIdSource command_id_;
    Stream chats_, likes_;
    std::string interaction_error_;
    std::string command_error_;

    struct Operation {
        Action action;
        std::string request;
        std::uint64_t room;
        Time expires;
        std::string target, live, command_id;
    };
    struct RankRequest {
        std::string request;
        std::uint32_t limit;
        Time expires;
    };
    std::optional<RankRequest> heat_;
    std::uint64_t heat_sequence_ = 0;
    std::string heat_error_;
    Event HeatReply(const client::v1::Envelope& msg, Time now);
    std::optional<RankRequest> rank_;
    std::uint64_t rank_sequence_ = 0;
    std::string rank_error_;
    Event RankReply(const client::v1::Envelope& msg, Time now);
    void CheckDeadline(Time now) const;
    std::string id_;
    std::deque<std::pair<std::string, Time>> pending_;
    std::uint64_t sequence_ = 0, room_sequence_ = 0, live_sequence_ = 0;
    std::string publishing_, publish_operation_;
    std::optional<Operation> operation_, query_;
    std::uint64_t query_sequence_ = 0;
    Event WatchUpdate(Watch next, std::uint64_t joined);
    Event Protection(const client::v1::Envelope& msg);
    std::uint64_t pressure_revision_ = 0;
    std::uint32_t pressure_level_ = 0;
    std::uint64_t joined_ = 0;
    std::optional<Watch> watch_;
    bool IsHost() const;
    Event MicReply(Mic result, const std::string& request);
    Event MicUpdate(Mic next, bool requested, const std::string& access = {},
                    const std::string& subscribe_access = {});
    std::unordered_map<std::string, Mic> mics_;
    View view_;
    Time expires_;
    Time next_ping_;
};
}  // namespace livemesh::session
