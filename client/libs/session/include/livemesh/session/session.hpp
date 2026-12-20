#pragma once

#include <chrono>
#include <cstdint>
#include <deque>
#include <optional>
#include <string>
#include <unordered_map>
#include <utility>
#include <vector>

namespace livemesh::session {
using Clock = std::chrono::steady_clock;
using Time = Clock::time_point;

enum class Action {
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
    std::string nickname{}, target{}, live{};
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

enum class Kind {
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
};

class Session {
public:
    explicit Session(Time start);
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
