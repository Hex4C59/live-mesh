#include "livemesh/rtc/playout.hpp"

#include <gtest/gtest.h>

namespace {
using namespace livemesh;
using namespace livemesh::rtc;
using namespace std::chrono_literals;

class ShortWriter final : public media::IAudioMonitor {
public:
    media::MediaStatus Start(std::uint32_t, std::uint32_t) override { return {}; }
    void Stop() override {}
    std::uint32_t buffer_capacity_frames() const override { return 2048; }
    media::MediaStatus GetPaddingFrames(std::uint32_t& out) override { out = padding; return {}; }
    media::MediaStatus WriteFrames(const media::AudioBlock& block, std::uint32_t offset,
                                   std::uint32_t& written) override {
        last_offset = offset;
        written = std::min(block.frame_count - offset, allowance);
        padding += written;
        allowance -= written;
        return {};
    }
    std::uint32_t padding = 0, allowance = 0, last_offset = 0;
};

media::AudioBlock* Block(media::FramePool<media::AudioBlock>& pool, std::int64_t pts) {
    auto* block = pool.Acquire();
    block->frame_count = 1024;
    block->pts_us = pts;
    return block;
}

TEST(RtcPlayout, PartialWritesAndConsumptionAC164) {
    const Clock::time_point now{};
    media::FramePool<media::AudioBlock> pool(8);
    ShortWriter device;
    AudioPlayout audio(pool, &device);
    audio.Queue(Block(pool, 100'000));
    device.allowance = 480;
    ASSERT_TRUE(audio.Tick(now));
    EXPECT_EQ(pool.in_use(), 1u);
    EXPECT_EQ(device.padding, 480u);
    EXPECT_EQ(audio.cursor_us(), 100'000);
    EXPECT_EQ(audio.played(), 0u);
    device.padding = 240;
    device.allowance = 544;
    ASSERT_TRUE(audio.Tick(now + 5ms));
    EXPECT_EQ(device.last_offset, 480u);
    EXPECT_EQ(pool.in_use(), 0u);
    EXPECT_NEAR(*audio.cursor_us(), 105'000, 1);
    EXPECT_EQ(audio.played(), 0u);
    device.padding = 0;
    ASSERT_TRUE(audio.Tick(now + 22ms));
    EXPECT_EQ(audio.played(), 1u);
    EXPECT_EQ(audio.cursor_us(), 121'333);
    audio.Queue(Block(pool, 121'333));
    ASSERT_TRUE(audio.Tick(now + 24ms));
    audio.Reset();
    EXPECT_EQ(pool.in_use(), 0u);
    EXPECT_FALSE(audio.cursor_us());
}

TEST(RtcPlayout, VirtualSampleClockStopsAtUnderrunAndDoesNotCountSilenceAC164) {
    const Clock::time_point now{};
    media::FramePool<media::AudioBlock> pool(8);
    AudioPlayout audio(pool, nullptr);
    audio.Queue(Block(pool, 0));
    ASSERT_TRUE(audio.Tick(now));
    ASSERT_TRUE(audio.Tick(now + 10ms));
    EXPECT_EQ(audio.cursor_us(), 10'000);
    audio.Queue(Block(pool, 42'666));
    ASSERT_TRUE(audio.Tick(now + 22ms));
    EXPECT_EQ(audio.concealed(), 1u);
    EXPECT_EQ(audio.played(), 1u);
    ASSERT_TRUE(audio.Tick(now + 45ms));
    EXPECT_EQ(audio.played(), 1u);
    ASSERT_TRUE(audio.Tick(now + 70ms));
    EXPECT_EQ(audio.played(), 2u);
    EXPECT_NEAR(*audio.cursor_us(), 64'000, 1);
    ASSERT_TRUE(audio.Tick(now + 1s));
    EXPECT_FALSE(audio.cursor_us());
    audio.Queue(Block(pool, 2'000'000));
    ASSERT_TRUE(audio.Tick(now + 2s));
    EXPECT_EQ(audio.cursor_us(), 2'000'000);
    EXPECT_EQ(audio.concealed(), 1u);
    audio.Reset();
    EXPECT_EQ(pool.in_use(), 0u);
}
TEST(RtcPlayout, GapIsFilledAtDeadlineAndBacklogDoesNotPlayHistoryAC162) {
    const Clock::time_point start{};
    media::FramePool<media::AudioBlock> pool(10);
    AudioPlayout audio(pool, nullptr);
    audio.Queue(Block(pool, 0));
    ASSERT_TRUE(audio.Tick(start));
    audio.Gap();
    ASSERT_TRUE(audio.Tick(start + 22ms));
    EXPECT_EQ(audio.concealed(), 1u);
    ASSERT_TRUE(audio.Tick(start + 36ms));
    EXPECT_NEAR(*audio.cursor_us(), 35'333, 2);
    EXPECT_EQ(audio.played(), 1u);
    for (int i = 2; i < 10; ++i) audio.Queue(Block(pool, i * 1'000'000LL * 1024 / 48000));
    ASSERT_TRUE(audio.Tick(start + 45ms));
    ASSERT_TRUE(audio.Tick(start + 65ms));
    EXPECT_GE(*audio.cursor_us(), 150'000);
    EXPECT_GE(audio.dropped(), 5u);
    EXPECT_EQ(audio.concealed(), 1u);
    audio.Reset();
    EXPECT_EQ(pool.in_use(), 0u);
}

TEST(RtcPlayout, ShrinkingJitterDelayDoesNotBecomePermanentPcmBacklogAC164) {
    // After a burst the compressed buffer shrinks from 200 to 60 ms in
    // 5 ms steps. A second FIFO draining strictly at 48 kHz would keep the
    // entire 140 ms delay forever and overflow the video wait queue.
    const Clock::time_point start{};
    media::FramePool<media::AudioBlock> pool(8);
    AudioPlayout audio(pool, nullptr);
    for (int i = 0; i < 500; ++i) {
        const auto pts = i * 1'000'000LL * 1024 / 48000;
        const auto delay = 200ms - std::min(i / 12, 28) * 5ms;
        audio.Queue(Block(pool, pts));
        ASSERT_TRUE(audio.Tick(start + std::chrono::microseconds(pts) + delay));
        ASSERT_TRUE(audio.cursor_us());
        if (i > 350) { ASSERT_LE(pts - *audio.cursor_us(), 45'000); }
    }
    ASSERT_TRUE(audio.Tick(start + 11s));  // drain all samples submitted before 10.8 s
    EXPECT_EQ(audio.concealed(), 0u);
    EXPECT_GT(audio.dropped(), 0u);
    EXPECT_GE(audio.played(), 490u);
    EXPECT_EQ(audio.played() + audio.dropped(), 500u);
    EXPECT_EQ(pool.in_use(), 0u);
}

TEST(RtcPlayout, StallIsCountedEvenIfNeitherTrackResumesInWindowAC166) {
    QualityWindow q;
    const Clock::time_point start{};
    q.Audio(start);
    q.Video(start, 0, 0);
    q.NextWindow();
    q.Tick(start + 700ms);
    EXPECT_EQ(q.max_audio_ms, 700);
    EXPECT_EQ(q.max_video_ms, 700);
    EXPECT_FALSE(q.continuous);
}

TEST(RtcPlayout, ContinuityAndAbsoluteOffsetUseConsumedAndPresentedMediaAC166) {
    QualityWindow q;
    const Clock::time_point t{};
    q.Audio(t);
    q.Video(t + 5ms, 5000, 19'400);
    q.Video(t + 25ms, 30'000, 15'900);
    EXPECT_EQ(q.histogram[14], 2u);
    EXPECT_EQ(q.max_video_ms, 20);
    EXPECT_EQ(q.continuous, t + 5ms);
    q.NextWindow();
    EXPECT_EQ(q.histogram[14], 0u);
    q.Video(t + 100ms, 99'000, std::nullopt);
    EXPECT_EQ(q.histogram[0], 0u);
    q.Tick(t + 151ms);
    EXPECT_FALSE(q.continuous);
    q.Audio(t + 1s);
    EXPECT_FALSE(q.continuous);
    q.Video(t + 1100ms, 700'000, 100'000);
    EXPECT_EQ(q.max_audio_ms, 1000);
    EXPECT_EQ(q.max_video_ms, 1000);
    EXPECT_EQ(q.histogram[600], 1u);
    EXPECT_EQ(q.continuous, t + 1100ms);
}
}  // namespace
