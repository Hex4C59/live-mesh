#pragma once

#include <chrono>
#include <cstdint>
#include <deque>
#include <optional>
#include <string>
#include <utility>
#include <vector>

namespace livemesh::session {
using Clock = std::chrono::steady_clock;
using Time = Clock::time_point;

enum class Action { Join, Leave, Start, Stop, Query, Quit };
struct Command {
    Action action;
    std::uint64_t room = 0;
    std::string nickname{}, target{};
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
struct View {
    std::uint64_t room = 0, revision = 0;
    std::string title, self;
    std::vector<Member> members;
    Broadcast live{};
};

enum class Kind { Connected, Pong, Joined, Left, Snapshot, Live, Operation, Access, Rejected, Ignored };
struct Event {
    Kind kind;
    std::string request{};
    View view{};
    std::string error{};
    Receipt receipt{};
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
    bool Busy() const { return operation_.has_value(); }

private:
    struct Operation {
        Action action;
        std::string request;
        std::uint64_t room;
        Time expires;
        std::string target;
    };
    void CheckDeadline(Time now) const;
    std::string id_;
    std::deque<std::pair<std::string, Time>> pending_;
    std::uint64_t sequence_ = 0, room_sequence_ = 0, live_sequence_ = 0;
    std::string publishing_, publish_operation_;
    std::optional<Operation> operation_;
    View view_;
    Time expires_;
    Time next_ping_;
};
}  // namespace livemesh::session
