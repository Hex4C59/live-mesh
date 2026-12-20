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
    GetRoom,
    Join,
    Leave,
    Start,
    Stop,
    Query,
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
};
struct Member {
    std::string id;
    std::string nickname;
    bool host;
};
struct Broadcast {
    std::string id, phase;
    std::uint64_t revision = 0;
};
struct Receipt {
    std::string kind, live, operation, status, reason;
};
// Public display data only. The simulated access value never leaves Receive.
struct Watch {
    std::string id, live, state, reason, revoke, revoke_reason;
    std::uint64_t generation = 0, revision = 0;
};
struct Mic {
    std::string id, live, user, state, reason, revoke, revoke_reason;
    std::uint64_t revision = 0;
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

enum class Kind {
    ChatAccepted,
    ChatDuplicate,
    ChatBatch,
    Profile,
    Connected,
    Pong,
    Joined,
    Left,
    Snapshot,
    Live,
    Operation,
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
};

class Session {
public:
    using EventIdSource = std::function<std::string()>;
    explicit Session(Time start, EventIdSource event_id = {});
    std::optional<Event> ExpireChat(Time now);
    const std::string& ChatError() const { return chat_error_; }
    static std::string Connect(std::string credential);
    Event Receive(const std::string& bytes, Time now);
    std::string Issue(const Command& cmd, Time now);
    std::string Poll(Time now);
    Time Next() const;
    bool Connected() const { return !id_.empty(); }
    bool ExpireQuery(Time now);
    bool QueryPending() const { return query_.has_value(); }
    bool Busy() const { return operation_.has_value(); }

private:
    struct PendingChat {
        std::string request, event_id;
        Time expires;
    };
    std::string SendChat(const std::string& text, Time now);
    Event ChatReply(const client::v1::Envelope& msg, Time now);
    Event DisplayBatch(const client::v1::Envelope& msg);
    void ClearChat();
    EventIdSource event_id_;
    std::deque<PendingChat> chats_;
    std::string chat_error_;
    std::uint64_t chat_sequence_ = 0, last_batch_ = 0;

    struct Operation {
        Action action;
        std::string request;
        std::uint64_t room;
        Time expires;
        std::string target, live;
    };
    void CheckDeadline(Time now) const;
    std::string id_;
    std::deque<std::pair<std::string, Time>> pending_;
    std::uint64_t sequence_ = 0, room_sequence_ = 0, live_sequence_ = 0;
    std::string publishing_, publish_operation_;
    std::optional<Operation> operation_, query_;
    std::uint64_t query_sequence_ = 0;
    Event WatchUpdate(Watch next, std::uint64_t joined);
    std::uint64_t joined_ = 0;
    std::optional<Watch> watch_;
    bool IsHost() const;
    Event MicReply(Mic result, const std::string& request);
    Event MicUpdate(Mic next, bool requested, bool access);
    std::unordered_map<std::string, Mic> mics_;
    View view_;
    Time expires_;
    Time next_ping_;
};
}  // namespace livemesh::session
