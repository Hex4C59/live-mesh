#include "livemesh/media/frame_pool.hpp"
#include "livemesh/rtc/media_framing.hpp"
#include "livemesh/streaming/flv.hpp"
#include "livemesh/streaming/mf_codec.hpp"

#include <gtest/gtest.h>

#include <array>
#include <vector>

namespace {
using namespace livemesh;
using namespace livemesh::rtc;

TEST(RtcFraming, PrependsParameterSetsOnlyToIdrAndChecksAvccAC156) {
    VideoRtpOutput encoder(0x11223344, 10);
    const std::array<std::uint8_t, 16> config{1, 66, 0, 31, 0xff, 0xe1, 0, 4, 0x67, 66, 0, 31,
                                              1, 0, 1, 0x68};
    const std::array<std::uint8_t, 6> delta{0, 0, 0, 2, 0x61, 0x44};
    std::vector<std::uint8_t> idr(2404, 0x25);
    idr[0] = 0;
    idr[1] = 0;
    idr[2] = 9;
    idr[3] = 96;
    idr[4] = 0x65;
    const auto packets = encoder.Packetize(idr, config, 1'000'000);
    ASSERT_EQ(packets.size(), 5u);
    EXPECT_EQ(packets[0], (std::vector<std::uint8_t>{0x80, 96, 0, 10, 0, 1, 0x5f, 0x90,
                                                     0x11, 0x22, 0x33, 0x44, 0x67, 66, 0, 31}));
    EXPECT_EQ(packets[1][12], 0x68);
    EXPECT_EQ(packets[2].size(), 1200u);
    EXPECT_EQ(packets[2][13], 0x85);
    EXPECT_EQ(packets.back()[1], 0xe0);
    EXPECT_EQ(packets.back()[13], 0x45);
    EXPECT_TRUE(encoder.Packetize(idr, {}, 2'000'000).empty());
    EXPECT_TRUE(encoder.Packetize(Bytes(idr).first(18), config, 2'000'000).empty());
    const auto next = encoder.Packetize(delta, config, 2'000'000);
    ASSERT_EQ(next.size(), 1u);
    EXPECT_EQ(next[0][3], 15);
    EXPECT_EQ(next[0][12], 0x61);
}

TEST(RtcFraming, ClockWrapAndAacUsesSampleTicksAC156) {
    AacRtpTime audio;
    EXPECT_EQ(audio.Next(1'000'000), 48'000u);
    EXPECT_EQ(audio.Next(1'020'000), 49'024u);
    EXPECT_EQ(audio.Next(1'042'907), 50'048u);
    RtpTime input(48'000);
    EXPECT_EQ(input.Update(0xffffff00, 1), 0);
    EXPECT_EQ(input.Update(0x00000300, 1), 21'333);
    EXPECT_EQ(input.Update(0x00000700, 1), 42'666);
    EXPECT_EQ(input.Update(0x00000400, 2), 0);
    RtpTime video(90'000);
    EXPECT_EQ(video.Update(2000, 1), 0);
    EXPECT_EQ(video.Update(5000, 1), 33'333);
}
TEST(RtcFraming, PreservesInterTrackOffsetAndAppliesOnlyFreshReportsAC164) {
    using namespace std::chrono_literals;
    RtpTime video(90'000), audio(48'000);
    SenderEpoch epoch;
    const Clock::time_point t{};
    EXPECT_EQ(audio.Presentation(480'000, 1, epoch, t), 10'000'000);
    EXPECT_EQ(video.Presentation(909'000, 2, epoch, t), 10'100'000);
    constexpr auto ntp = std::uint64_t{100} << 32;
    EXPECT_TRUE(audio.Observe({1, ntp, 528'000, 0, 0}, epoch, t));
    EXPECT_TRUE(video.Observe({2, ntp, 990'090, 0, 0}, epoch, t));
    EXPECT_EQ(video.Presentation(1'080'090, 2, epoch, t + 1s), 12'000'000);
    EXPECT_FALSE(video.Observe({2, ntp, 12, 0, 0}, epoch, t + 2s));
    EXPECT_FALSE(video.Observe({2, ntp + (1ull << 32), 900, 0, 0}, epoch, t + 2s));
    EXPECT_FALSE(video.Observe({3, ntp + (1ull << 32), 1'080'090, 0, 0}, epoch, t + 2s));
    EXPECT_EQ(video.Presentation(1'170'090, 2, epoch, t + 4s), 13'000'000);
    EXPECT_FALSE(video.Fresh(t + 4s));
    RtpTime rollover(48'000);
    SenderEpoch none;
    const auto before = rollover.Presentation(0xffffff00, 1, none, t);
    const auto after = rollover.Presentation(0x300, 1, none, t + 21ms);
    EXPECT_NEAR(after - before, 21'333, 1);
}

TEST(RtcFraming, EarlySenderReportsRespectSourceAndWrappedTrackAC164) {
    using namespace std::chrono_literals;
    constexpr auto ntp = std::uint64_t{100} << 32;
    const Clock::time_point t{};
    RtpTime video(90'000), audio(48'000);
    SenderEpoch epoch;
    // A late join after 50,000 seconds: video has wrapped, audio has not.
    ASSERT_TRUE(audio.Observe({1, ntp, 2'400'000'000u, 0, 0}, epoch, t));
    EXPECT_FALSE(audio.Observe({3, ntp + (1ull << 32), 2'400'048'000u, 0, 0}, epoch, t + 1s));
    constexpr auto wrapped = static_cast<std::uint32_t>(4'500'000'000ull);
    ASSERT_TRUE(video.Observe({2, ntp, wrapped, 0, 0}, epoch, t));
    EXPECT_EQ(video.Presentation(wrapped + 9000, 2, epoch, t + 100ms), 50'000'100'000LL);
    EXPECT_EQ(audio.Presentation(2'400'004'800u, 1, epoch, t + 100ms), 50'000'100'000LL);
    RtpTime v2(90'000), a2(48'000);
    SenderEpoch reverse;
    ASSERT_TRUE(v2.Observe({2, ntp, wrapped, 0, 0}, reverse, t));
    ASSERT_TRUE(a2.Observe({1, ntp, 2'400'000'000u, 0, 0}, reverse, t));
    EXPECT_NEAR(v2.Presentation(wrapped, 2, reverse, t), a2.Presentation(2'400'000'000u, 1, reverse, t), 1);
}

TEST(RtcFraming, LaterMediaFoundationIdrSurvivesRtpAndDecodesAC156) {
    using namespace protocol;
    constexpr std::uint32_t kWidth = 320, kHeight = 180;
    constexpr std::size_t kBytes = kWidth * kHeight * 4;
    streaming::H264Encoder encoder;
    ASSERT_TRUE(encoder.Open({kWidth, kHeight, 30, 800, 1}).ok());
    streaming::H264Decoder decoder;
    media::FramePool<media::VideoFrame> pool(2, [](auto& frame) { frame.data.reserve(kBytes); });
    VideoRtpOutput sender(12, 20);
    H264Depacketizer receiver;
    H264AccessUnit unit;
    RtpTime video_time(kVideoRtpClockRate);
    std::vector<Bytes> views;
    views.reserve(kMaxPacketsPerAccessUnit);
    media::VideoFrame input;
    input.width = kWidth;
    input.height = kHeight;
    input.stride = kWidth * 4;
    input.data.resize(kBytes);
    for (std::size_t offset = 0; offset < input.data.size(); offset += 4) {
        input.data[offset] = 40;
        input.data[offset + 1] = 100;
        input.data[offset + 2] = 220;
        input.data[offset + 3] = 255;
    }
    unsigned keyframes = 0, decoded = 0;
    for (std::int64_t i = 0; i < 100 && decoded < 3; ++i) {
        input.pts_us = i * 33'333;
        auto status = encoder.EncodeBgra32To(input, [&](Bytes avcc, std::int64_t pts, bool keyframe) {
            if (keyframe) ++keyframes;
            const auto packets = sender.Packetize(avcc, encoder.avc_config_record(), pts);
            ASSERT_FALSE(packets.empty());
            // Listener arrives after the first IDR; its following deltas cannot start decoding.
            if (i < 5) return;
            for (const auto& packet : packets) {
                std::size_t used = 0;
                if (receiver.Feed(packet, unit, used) != H264FeedStatus::AccessUnitReady) continue;
                views.clear();
                for (const auto& nalu : std::span(unit.nalus).first(used)) views.emplace_back(nalu);
                if (!decoder.is_open()) {
                    ASSERT_TRUE(unit.keyframe && unit.has_sps && unit.has_pps);
                    ASSERT_GE(keyframes, 2u);
                    ASSERT_GE(views.size(), 3u);
                    const std::vector<std::uint8_t> sps(views[0].begin(), views[0].end());
                    const std::vector<std::uint8_t> pps(views[1].begin(), views[1].end());
                    ASSERT_TRUE(decoder.Open(streaming::BuildAvcDecoderConfigRecord(sps, pps)).ok());
                }
                const auto us = video_time.Update(unit.timestamp, unit.ssrc);
                auto result = decoder.DecodeNalusTo(views, us, pool, [&](media::VideoFrame* frame) {
                    EXPECT_EQ(frame->width, kWidth);
                    EXPECT_EQ(frame->height, kHeight);
                    EXPECT_EQ(frame->data.size(), kBytes);
                    if (frame->data.size() >= 3) {
                        EXPECT_NEAR(frame->data[2], 220, 12);
                    }
                    ++decoded;
                    pool.Release(frame);
                });
                EXPECT_TRUE(result.ok()) << result.message;
            }
        });
        ASSERT_TRUE(status.ok()) << status.message;
    }
    EXPECT_GT(receiver.Stats().access_units_dropped_non_keyframe, 0u);
    EXPECT_GE(decoded, 3u);
    EXPECT_EQ(pool.in_use(), 0u);
}
}  // namespace
