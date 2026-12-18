#pragma once
#include "livemesh/signaling/codec.hpp"
#include <chrono>
#include <deque>
#include <utility>

namespace livemesh::session {
using Clock = std::chrono::steady_clock;
using Time = Clock::time_point;

class Session {
public:
    explicit Session(Time start);
    static std::string Connect(std::string credential);
    std::string Receive(const std::string& bytes, Time now);
    std::string Poll(Time now);
    Time Next() const;

private:
    void CheckDeadline(Time now) const;
    std::string id_;
    std::deque<std::pair<std::string, Time>> pending_;
    unsigned long long sequence_ = 0;
    Time expires_;
    Time next_ping_;
};
}  // namespace livemesh::session
