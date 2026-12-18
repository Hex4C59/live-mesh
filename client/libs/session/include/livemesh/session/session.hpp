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

enum class Action { Join, Leave, Quit };
struct Command {
    Action action;
    std::uint64_t room = 0;
    std::string nickname{};
};
struct Member {
    std::string id;
    std::string nickname;
    bool host;
};
struct View {
    std::uint64_t room = 0, revision = 0;
    std::string title, self;
    std::vector<Member> members;
};

enum class Kind { Connected, Pong, Joined, Left, Snapshot, Rejected, Ignored };
struct Event {
    Kind kind;
    std::string request{};
    View view{};
    std::string error{};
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
    };
    void CheckDeadline(Time now) const;
    std::string id_;
    std::deque<std::pair<std::string, Time>> pending_;
    std::uint64_t sequence_ = 0, room_sequence_ = 0;
    std::optional<Operation> operation_;
    View view_;
    Time expires_;
    Time next_ping_;
};
}  // namespace livemesh::session
