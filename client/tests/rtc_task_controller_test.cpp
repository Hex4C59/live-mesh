#include "../src/rtc_task_controller.hpp"

#include <gtest/gtest.h>

#include <chrono>
#include <future>
#include <utility>

namespace {
using namespace livemesh;
using namespace std::chrono_literals;

TEST(RtcTaskControllerTest, SerializesCleanupAndCancelsOnlyMatchingGenerationAC157) {
    std::promise<std::stop_token> first_started;
    std::promise<std::pair<std::uint64_t, std::stop_token>> next_started;
    std::promise<void> release_first;
    auto first = first_started.get_future();
    auto next = next_started.get_future();
    auto cleanup_gate = release_first.get_future();
    RtcTaskController worker([&](RtcGrant grant, std::stop_token stop) {
        if (grant.generation == 1) {
            first_started.set_value(stop);
            (void)cleanup_gate.wait_for(5s);  // Simulate cleanup after cancellation, not network progress.
        } else {
            next_started.set_value({grant.generation, stop});
            // Keep the task current until the test cancels it or the worker shuts down.
            std::mutex mu;
            std::condition_variable_any done;
            std::unique_lock lock(mu);
            done.wait_for(lock, stop, 5s, [] { return false; });
        }
    });
    const auto grant = [](std::uint64_t gen) { return RtcGrant{rtc::Role::Listen, {}, gen, {}}; };
    worker.StartRtc(grant(1));
    ASSERT_EQ(first.wait_for(2s), std::future_status::ready);
    auto old_token = first.get();
    EXPECT_FALSE(old_token.stop_requested());

    worker.StartRtc(grant(2));
    EXPECT_TRUE(old_token.stop_requested());
    worker.StopRtc(2);
    worker.StartRtc(grant(3));
    EXPECT_EQ(next.wait_for(0s), std::future_status::timeout);
    release_first.set_value();

    ASSERT_EQ(next.wait_for(2s), std::future_status::ready);
    const auto [generation, current_token] = next.get();
    EXPECT_EQ(generation, 3u);
    worker.StopRtc(1);
    EXPECT_FALSE(current_token.stop_requested());
    worker.StopRtc(3);
    EXPECT_TRUE(current_token.stop_requested());
}
}  // namespace
