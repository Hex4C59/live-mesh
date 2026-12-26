#include "../libs/rtc/src/pipeline_steps.hpp"

#include "livemesh/protocol/aac_rtp.hpp"
#include "livemesh/protocol/rtp.hpp"
#include "livemesh/rtc/playout.hpp"

#include <gtest/gtest.h>

#include <algorithm>
#include <array>
#include <chrono>
#include <cstdint>
#include <deque>
#include <span>
#include <variant>

namespace livemesh::rtc {
namespace {
using namespace protocol;
using namespace std::chrono_literals;
constexpr auto kStart = Clock::time_point{};
constexpr std::uint32_t kVideo = 211, kAudio = 212;

void Rtp(std::span<std::uint8_t> bytes, bool video, std::uint16_t seq, std::uint32_t timestamp) {
    RtpHeader header;
    header.marker = true;
    header.payload_type = video ? 96 : 97;
    header.sequence_number = seq;
    header.timestamp = timestamp;
    header.ssrc = video ? kVideo : kAudio;
    ASSERT_EQ(serialize_rtp_header_into(header, bytes), kRtpFixedHeaderSize);
}

TEST(RtcPipelineSim, SharedJitterBudgetDrainsWhileVideoKeepsPresentingAC164) {
    JitterBuffer audio(false, 41), video(true, 41);
    RtpTime audio_clock(48'000), video_clock(90'000);
    SenderEpoch epoch;
    media::FramePool<media::AudioBlock> pcm_pool(8);
    AudioPlayout playout(pcm_pool, nullptr);
    media::FramePool<media::VideoFrame> frames(6);
    media::BoundedFrameQueue<media::VideoFrame> decoded(4);
    media::VideoFrame* waiting = nullptr;
    QualityWindow quality;
    Clock::time_point now;
    std::uint64_t presented = 0, late = 0, overflow = 0, rr = 0;
    std::uint64_t settled_presented = 0, settled_audio = 0;
    auto peak = 0ms, current = 0ms;
    const JitterBuffer::Deliver fake_aac = [&](Bytes bytes) {
        const auto h = parse_rtp_header(bytes).header;
        auto* block = pcm_pool.Acquire();
        ASSERT_NE(block, nullptr);
        block->frame_count = kAacSamplesPerFrame;
        block->pts_us = audio_clock.Presentation(h.timestamp, h.ssrc, epoch, now);
        playout.Queue(block);
    };
    const JitterBuffer::Deliver fake_h264 = [&](Bytes bytes) {
        const auto h = parse_rtp_header(bytes).header;
        auto* frame = frames.Acquire();
        ASSERT_NE(frame, nullptr);
        frame->pts_us = video_clock.Presentation(h.timestamp, h.ssrc, epoch, now);
        media::VideoFrame* evicted = nullptr;
        if (!decoded.PushDropOldest(frame, evicted)) { frames.Release(frame); ++overflow; }
        if (evicted) { frames.Release(evicted); ++overflow; }
    };
    const JitterBuffer::Feedback feedback = [&](const RtcpPacket& p) {
        if (std::holds_alternative<RtcpReceiverReport>(p)) ++rr;
    };
    const JitterBuffer::Gap audio_gap = [&](std::uint16_t) { playout.Gap(); };
    std::uint16_t aseq = 0, vseq = 0;
    for (auto ms = 0ms; ms <= 14s; ms += 1ms) {
        now = kStart + ms;
        const auto tick = std::chrono::duration_cast<std::chrono::microseconds>(ms).count();
        if (tick >= (static_cast<std::int64_t>(aseq) * 1024 * 1'000'000 / 48'000)) {
            std::array<std::uint8_t, 13> bytes{};
            Rtp(bytes, false, aseq, aseq * 1024u);
            ASSERT_TRUE(audio.Push(bytes, now));
            ++aseq;
        }
        // Hold the 2 s frame for 190 ms: with the 15 ms transit margin,
        // the shared target hits 200 ms without expiring the delayed frame.
        // That target must not migrate to a permanent PCM FIFO on recovery.
        const bool delayed = ms >= 2s && ms < 2190ms;
        while (!delayed && tick >= (static_cast<std::int64_t>(vseq) * 1'000'000 / 30)) {
            std::array<std::uint8_t, 13> bytes{};
            Rtp(bytes, true, vseq, vseq * 3000u);
            ASSERT_TRUE(video.Push(bytes, now));
            ++vseq;
        }
        current = detail::AdvanceReceive(audio, video, now, fake_aac, fake_h264, feedback, audio_gap, {});
        peak = std::max(peak, current);
        ASSERT_TRUE(playout.Tick(now));
        detail::PresentAvailable(decoded, waiting, [&](std::int64_t pts) {
            return playout.cursor_us().value_or(pts);
        }, [] { return true; }, [&](auto* frame, auto action) {
            if (action == streaming::SyncAction::kDropLate) ++late;
            else { ++presented; quality.Video(now, frame->pts_us, playout.cursor_us()); }
            frames.Release(frame);
        });
        if (ms == 11s) {
            settled_presented = presented;
            settled_audio = playout.played();
            quality.NextWindow();
        }
    }
    EXPECT_EQ(peak, 200ms);
    EXPECT_EQ(current, 60ms);
    EXPECT_GT(rr, 20u);
    EXPECT_GE(presented - settled_presented, 88u);  // 3 s × 30 fps, allowing edge frames.
    EXPECT_GE(playout.played() - settled_audio, 138u);
    EXPECT_GT(playout.dropped(), 0u);  // Whole unsubmitted PCM blocks, not clock fiction.
    EXPECT_EQ(playout.concealed(), 0u);
    EXPECT_LE(late + overflow, 20u);
    std::uint32_t samples = 0;
    for (std::size_t i = 0; i < quality.histogram.size(); ++i) {
        samples += quality.histogram[i];
        if (i > 80) { EXPECT_EQ(quality.histogram[i], 0u); }
    }
    EXPECT_GE(samples, 88u);
    playout.Reset();
    frames.Release(waiting);
    while (decoded.TryPop(waiting)) frames.Release(waiting);
    EXPECT_EQ(frames.in_use(), 0u);
    EXPECT_EQ(pcm_pool.in_use(), 0u);
}

// No real sockets: a finite FIFO drains at a fixed packet cadence. A successful
// sender write may still be dropped by this queue, just as on a real bottleneck.
class VideoBottleneck {
public:
    using Packet = std::array<std::uint8_t, 412>;
    bool capped = false;
    unsigned drops = 0;

    bool Send(const Packet& packet, const JitterBuffer::Deliver& receive) {
        if (!capped) receive(packet);
        else if (queued_.size() == 8) ++drops;
        else queued_.push_back(packet);
        return true;
    }
    void Tick(std::chrono::milliseconds ms, const JitterBuffer::Deliver& receive) {
        if (!capped && !queued_.empty()) queued_.clear();
        if (capped && !queued_.empty() && ms.count() % 8 == 0) {
            receive(queued_.front());
            queued_.pop_front();
        }
    }

private:
    std::deque<Packet> queued_;
};

TEST(RtcPipelineSim, RealSenderBudgetControlsBytesDespiteOvershootingFakeCodecAC165) {
    PublishFeedback pub(kVideo, kAudio, 900);
    JitterBuffer video(true, 42);
    VideoBottleneck network;
    Clock::time_point now;
    std::uint16_t seq = 0, audio_seq = 0;
    std::uint64_t skipped = 0, received = 0, idrs = 0, rr = 0, rtx = 0;
    std::uint64_t last_bytes = 0, baseline = 0, capped = 0, released = 0;
    std::uint32_t lowered = 0;
    const JitterBuffer::Deliver receive = [&](Bytes bytes) { video.Push(bytes, now); };
    const auto repaired = [&](Bytes packet) {
        // Preserve the injected bottleneck on repair, too; counting a repair
        // may not charge the production budget for original payload twice.
        VideoBottleneck::Packet bytes{};
        EXPECT_EQ(packet.size(), bytes.size());
        if (packet.size() != bytes.size()) return false;
        std::copy(packet.begin(), packet.end(), bytes.begin());
        ++rtx;
        return network.Send(bytes, receive);
    };
    for (auto ms = 0ms; ms <= 29s; ms += 1ms) {
        now = kStart + ms;
        network.capped = ms >= 4s && ms < 15s;
        network.Tick(ms, receive);
        const auto us = std::chrono::duration_cast<std::chrono::microseconds>(ms).count();
        const auto audio_timestamp = audio_seq * kAacSamplesPerFrame;
        if (us >= static_cast<std::int64_t>(audio_timestamp) * 1'000'000 / 48'000) {
            std::array<std::uint8_t, 92> bytes{};
            Rtp(bytes, false, audio_seq++, audio_timestamp);
            ASSERT_TRUE(detail::SendOriginal(pub, bytes, [](Bytes) { return true; }, [&] { return now; }));
        }
        if (ms.count() % 33 == 0) {
            ASSERT_TRUE(detail::SubmitVideo(pub, now, skipped, [&](bool force_idr) {
                idrs += force_idr;
                // Overshoots regardless of what a codec property says: 6 × 400 B
                // per frame at ~30 fps. Receive only complete original packets.
                for (int i = 0; i < 6; ++i) {
                    VideoBottleneck::Packet bytes{};
                    Rtp(bytes, true, seq++, static_cast<std::uint32_t>(ms.count() * 90));
                    if (!detail::SendOriginal(pub, bytes, [&](Bytes) { return network.Send(bytes, receive); },
                                              [&] { return now; })) return false;
                }
                return true;
            }));
        }
        if (const auto sr = pub.PollSr(true, now, us, (1ull << 32) + (static_cast<std::uint64_t>(us) << 32) / 1'000'000)) {
            pub.OnSrSent(*sr, now);
            video.OnSenderReport(*sr, now);
        }
        video.Tick(now, std::nullopt, [&](Bytes) { ++received; }, [&](const RtcpPacket& p) {
            if (std::holds_alternative<RtcpReceiverReport>(p)) ++rr;
            pub.OnFeedback(p, now + 5ms, repaired);
        }, [&](std::uint16_t) { pub.OnFeedback(RtcpPli{42, kVideo}, now, {}); });
        if (ms == 1s || ms == 11s || ms == 25s) last_bytes = pub.stats().video_payload_bytes;
        if (ms == 4s) baseline = pub.stats().video_payload_bytes - last_bytes;
        if (ms == 14s) { capped = pub.stats().video_payload_bytes - last_bytes; lowered = pub.target_kbps(); }
        if (ms == 28s) released = pub.stats().video_payload_bytes - last_bytes;
    }
    EXPECT_GT(network.drops, 0u);
    EXPECT_GT(rr, 20u);
    EXPECT_GT(skipped, 0u);
    EXPECT_GT(received, 0u);
    EXPECT_GT(idrs, 0u);
    EXPECT_GT(rtx, 0u);
    const auto audio_report = pub.PollSr(false, now, 29'000'000, 30ull << 32);
    ASSERT_TRUE(audio_report);
    EXPECT_EQ(audio_report->packet_count, 1360u);
    EXPECT_EQ(audio_report->octet_count, 1360u * 80);
    EXPECT_LT(lowered, 900u);
    EXPECT_GT(pub.target_kbps(), lowered);
    EXPECT_LT(capped, baseline * 9 / 10);
    EXPECT_GT(released, capped);
    EXPECT_EQ(pub.stats().video_payload_bytes, seq * 400u);
}
}  // namespace
}  // namespace livemesh::rtc
