#pragma once

#include "livemesh/rtc/transport.hpp"
#include "livemesh/session/session.hpp"

#include <cstdint>
#include <optional>
#include <string>
#include <string_view>
#include <unordered_map>

namespace livemesh {
struct RtcGrant {
    rtc::Role role;
    rtc::Endpoint endpoint;
    std::uint64_t generation;
    rtc::Clock::time_point received_at;
};

class RtcMediaSink {
public:
    virtual ~RtcMediaSink() = default;
    virtual void StartRtc(RtcGrant grant) = 0;
    virtual void StopRtc(std::uint64_t generation) = 0;
    virtual void RejectRtc(std::string_view code) = 0;
};

class RtcMediaBridge {
public:
    explicit RtcMediaBridge(RtcMediaSink& sink) : sink_(sink) {}
    void OnEvent(const session::Event& event, rtc::Clock::time_point now = rtc::Clock::now());
    void Reset();

private:
    struct Active {
        rtc::Role role;
        std::string user, application;
        std::uint64_t mic_revision, generation;
    };
    void Reconcile(const session::View& view, bool full);
    void Seat(const session::Seat& seat);
    void Mic(const session::Event& event, rtc::Clock::time_point now);
    void Stop();

    RtcMediaSink& sink_;
    std::optional<Active> active_;
    session::Broadcast live_;
    session::Seat seat_;
    std::uint64_t room_ = 0;
    std::uint64_t generation_ = 0;
    std::string self_;
    bool host_ = false;
    bool joined_ = false;
    // Keyed only within the current room and live. Kept over same-live reconnects.
    std::unordered_map<std::string, std::uint64_t> consumed_;
    session::Watch watch_;
};
}  // namespace livemesh
