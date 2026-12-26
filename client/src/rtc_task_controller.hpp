#pragma once

#include "rtc_media_bridge.hpp"

#include <condition_variable>
#include <functional>
#include <mutex>
#include <stop_token>
#include <thread>

namespace livemesh {

// Serializes generations: the next grant may queue while the old task is
// shutting down, but cannot open devices until the old runner has returned.
class RtcTaskController final : public RtcMediaSink {
public:
    using Runner = std::function<void(RtcGrant, std::stop_token)>;
    explicit RtcTaskController(Runner run);
    ~RtcTaskController() override;
    void StartRtc(RtcGrant grant) override;
    void StopRtc(std::uint64_t generation) override;
    void RejectRtc(std::string_view code) override;

private:
    void Loop(std::stop_token shutdown);

    Runner run_;
    std::mutex mu_;
    std::condition_variable_any wake_;
    std::optional<RtcGrant> pending_;
    std::stop_source active_stop_{std::nostopstate};
    std::uint64_t active_generation_ = 0, latest_generation_ = 0;
    std::jthread worker_;
};

}  // namespace livemesh
