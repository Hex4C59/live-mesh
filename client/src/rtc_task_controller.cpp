#include "rtc_task_controller.hpp"

#include <iostream>
#include <syncstream>
#include <utility>

namespace livemesh {

RtcTaskController::RtcTaskController(Runner run)
    : run_(std::move(run)), worker_([this](std::stop_token stop) { Loop(stop); }) {}

RtcTaskController::~RtcTaskController() {
    worker_.request_stop();
    std::stop_source stop(std::nostopstate);
    {
        std::lock_guard lock(mu_);
        pending_.reset();
        stop = active_stop_;
    }
    stop.request_stop();
    worker_.join();
}

void RtcTaskController::StartRtc(RtcGrant grant) {
    std::stop_source previous(std::nostopstate);
    {
        std::lock_guard lock(mu_);
        if (grant.generation <= latest_generation_) return;
        latest_generation_ = grant.generation;
        pending_ = std::move(grant);
        previous = active_stop_;
    }
    previous.request_stop();
    wake_.notify_one();
}

void RtcTaskController::StopRtc(std::uint64_t generation) {
    std::stop_source stop(std::nostopstate);
    {
        std::lock_guard lock(mu_);
        if (pending_ && pending_->generation == generation) pending_.reset();
        if (active_generation_ == generation) stop = active_stop_;
    }
    stop.request_stop();
}

void RtcTaskController::RejectRtc(std::string_view code) {
    std::osyncstream(std::cout) << "RTC_REJECTED reason=" << code << std::endl;
}

void RtcTaskController::Loop(std::stop_token shutdown) {
    for (;;) {
        std::unique_lock lock(mu_);
        wake_.wait(lock, shutdown, [&] { return pending_.has_value(); });
        if (shutdown.stop_requested()) return;
        auto grant = std::move(*pending_);
        pending_.reset();
        active_generation_ = grant.generation;
        active_stop_ = std::stop_source{};
        const auto stop = active_stop_.get_token();
        lock.unlock();

        const auto role = grant.role == rtc::Role::Listen ? "listen" : "publish";
        const auto generation = grant.generation;
        try {
            run_(std::move(grant), stop);
        } catch (...) {
            // Exception messages may embed inputs; report only the local task tag.
            std::osyncstream(std::cout) << "RTC_STOP role=" << role << " gen=" << generation
                                       << " reason=INTERNAL_ERROR" << std::endl;
        }
        lock.lock();
        active_generation_ = 0;
        active_stop_ = std::stop_source(std::nostopstate);
    }
}

}  // namespace livemesh
