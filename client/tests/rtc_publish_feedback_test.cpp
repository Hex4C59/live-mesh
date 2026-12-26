#include "livemesh/rtc/publish_feedback.hpp"

#include <gtest/gtest.h>

#include <cstddef>
#include <cstdint>
#include <vector>

namespace livemesh::rtc {
namespace {
using namespace std::chrono_literals;
using namespace protocol;

constexpr std::uint32_t kVideo = 100, kAudio = 200;
constexpr auto kStart = Clock::time_point{};
constexpr std::uint64_t Ntp(std::uint64_t seconds) { return seconds << 32; }

std::vector<std::uint8_t> Packet(std::uint32_t ssrc, std::uint16_t seq, std::size_t size = 16) {
    std::vector<std::uint8_t> bytes(size, 0xc9);
    RtpHeader header;
    header.marker = true;
    header.payload_type = ssrc == kAudio ? 97 : 96;
    header.sequence_number = seq;
    header.ssrc = ssrc;
    header.timestamp = 3;  // Intentionally unrelated to current producer time.
    EXPECT_EQ(serialize_rtp_header_into(header, bytes), kRtpFixedHeaderSize);
    return bytes;
}

TEST(RtcPublishFeedback, SenderReportsUseCommonClockAndCountOnlyConfirmedSends) {
    PublishFeedback pub(kVideo, kAudio, 1500);
    EXPECT_FALSE(pub.PollSr(true, kStart, 100'000, Ntp(1)));
    pub.OnSent(Packet(300, 1), kStart);
    EXPECT_FALSE(pub.PollSr(true, kStart, 100'000, Ntp(1)));
    pub.OnSent(Packet(kVideo, 50), kStart);
    EXPECT_FALSE(pub.PollSr(false, kStart, 100'000, Ntp(1)));
    pub.OnSent(Packet(kAudio, 100), kStart + 2ms);
    const auto now = kStart + 2ms;
    const auto video = pub.PollSr(true, now, 123'000, Ntp(1));
    ASSERT_TRUE(video);
    ASSERT_TRUE(pub.PollSr(true, now, 123'000, Ntp(1)));  // Failed UDP send can retry.
    EXPECT_EQ(pub.stats().sr, 0u);
    EXPECT_EQ(video->sender_ssrc, kVideo);
    EXPECT_EQ(video->rtp_timestamp, 11070u);
    EXPECT_EQ(video->ntp_timestamp, Ntp(1));
    EXPECT_EQ(video->packet_count, 1u);
    EXPECT_EQ(video->octet_count, 4u);
    pub.OnSrSent(*video, now);
    EXPECT_EQ(pub.stats().sr, 1u);
    const auto audio = pub.PollSr(false, now, 123'000, Ntp(1));
    ASSERT_TRUE(audio);
    EXPECT_EQ(audio->sender_ssrc, kAudio);
    EXPECT_EQ(audio->rtp_timestamp, 5904u);
    EXPECT_EQ(audio->ntp_timestamp, video->ntp_timestamp);
    pub.OnSrSent(*audio, now + 10ms);
    pub.OnSent(Packet(kVideo, 51, 32), now + 999ms);
    EXPECT_FALSE(pub.PollSr(true, now + 999ms, 1'122'000, Ntp(2)));
    const auto next = pub.PollSr(true, now + 1s, 1'123'000, Ntp(2));
    ASSERT_TRUE(next);
    EXPECT_EQ(next->rtp_timestamp, 101070u);
    EXPECT_EQ(next->packet_count, 2u);
    EXPECT_EQ(next->octet_count, 24u);
    EXPECT_FALSE(pub.PollSr(false, now + 1s, 1'123'000, Ntp(2)));
    EXPECT_EQ(pub.stats().video_payload_bytes, 24u);
}

RtcpNack Nack(std::uint32_t ssrc, std::uint16_t pid, std::uint16_t blp = 0) {
    return RtcpNack{90, ssrc, {{{pid, blp}}}, 1};
}

TEST(RtcPublishFeedback, ResendsExactBytesAcrossWrapAndDeduplicatesWithinNack) {
    PublishFeedback pub(kVideo, kAudio, 1500);
    auto bytes = Packet(kVideo, 65535);
    const auto expected = bytes;
    pub.OnSent(bytes, kStart);
    bytes.back() ^= 0xff;  // Reuse packetizer storage; the original must survive.
    pub.OnSent(Packet(kVideo, 0, 32), kStart + 1ms);
    pub.OnSent(Packet(kAudio, 0, 16), kStart + 2ms);
    std::vector<std::vector<std::uint8_t>> sent;
    const auto send = [&](Bytes datagram) {
        sent.emplace_back(datagram.begin(), datagram.end());
        return true;
    };
    auto nack = Nack(kVideo, 65535, 1);
    nack.entries[1] = {0, 0};
    nack.entry_count = 2;
    pub.OnFeedback(nack, kStart + 3ms, send);
    ASSERT_EQ(sent.size(), 2u);
    EXPECT_EQ(sent[0], expected);
    EXPECT_EQ(sent[1], Packet(kVideo, 0, 32));
    pub.OnFeedback(Nack(kAudio, 0), kStart + 4ms, send);
    ASSERT_EQ(sent.size(), 3u);
    EXPECT_EQ(sent[2], Packet(kAudio, 0));
    pub.OnFeedback(Nack(333, 0), kStart + 4ms, send);
    auto oversized = Nack(kVideo, 0, 0xffff);
    oversized.entries[1] = {1, 0xffff};  // Bound is checked before deduplication.
    oversized.entry_count = 2;
    pub.OnFeedback(oversized, kStart + 4ms, send);
    ASSERT_EQ(sent.size(), 3u);
    EXPECT_EQ(pub.stats().nack, 2u);
    EXPECT_EQ(pub.stats().rtx, 3u);
    EXPECT_EQ(pub.stats().rtx_bytes, 64u);
    EXPECT_EQ(pub.stats().video_payload_bytes, 24u);
    const auto sr = pub.PollSr(true, kStart + 5ms, 0, Ntp(1));
    ASSERT_TRUE(sr);
    EXPECT_EQ(sr->packet_count, 4u);
    EXPECT_EQ(sr->octet_count, 48u);
}

TEST(RtcPublishFeedback, RejectsOverwrittenAndExpiredSlotsAndCapsEachPacketAtTwoAttempts) {
    PublishFeedback pub(kVideo, kAudio, 1500);
    pub.OnSent(Packet(kVideo, 41), kStart);
    pub.OnSent(Packet(kVideo, 1065), kStart + 1ms);
    pub.OnSent(Packet(kAudio, 1), kStart);
    pub.OnSent(Packet(kAudio, 129), kStart);
    std::size_t sent = 0;
    const auto send = [&](Bytes) { ++sent; return true; };
    pub.OnFeedback(Nack(kVideo, 41), kStart + 2ms, send);
    pub.OnFeedback(Nack(kAudio, 1), kStart + 2ms, send);
    EXPECT_EQ(pub.stats().miss, 2u);
    pub.OnFeedback(Nack(kVideo, 1065), kStart + 2ms, send);
    pub.OnFeedback(Nack(kVideo, 1065), kStart + 3ms, send);
    pub.OnFeedback(Nack(kVideo, 1065), kStart + 4ms, send);
    EXPECT_EQ(pub.stats().limited, 1u);
    pub.OnFeedback(Nack(kAudio, 129), kStart + 499ms, send);
    EXPECT_EQ(sent, 3u);
    pub.OnFeedback(Nack(kAudio, 129), kStart + 500ms, send);
    EXPECT_EQ(pub.stats().miss, 3u);
    EXPECT_EQ(sent, 3u);

    const auto fail = [](Bytes) { return false; };
    pub.OnSent(Packet(kVideo, 1066), kStart + 501ms);
    pub.OnFeedback(Nack(kVideo, 1066), kStart + 501ms, fail);
    pub.OnFeedback(Nack(kVideo, 1066), kStart + 502ms, send);
    pub.OnFeedback(Nack(kVideo, 1066), kStart + 503ms, send);
    EXPECT_EQ(pub.stats().rtx_failed, 1u);
    EXPECT_EQ(pub.stats().limited, 2u);
    EXPECT_EQ(pub.stats().rtx, 4u);
    EXPECT_EQ(pub.stats().rtx_bytes, 64u);
}

TEST(RtcPublishFeedback, SharesRollingRetransmitBudgetAcrossTracks) {
    PublishFeedback pub(kVideo, kAudio, 24);  // (24 + 96) kbps / 8 * 20% = 3000 bytes/s.
    std::size_t sent = 0;
    const auto send = [&](Bytes) { ++sent; return true; };
    pub.OnSent(Packet(kVideo, 1, 1200), kStart + 999ms);
    pub.OnFeedback(Nack(kVideo, 1), kStart + 999ms, send);
    pub.OnSent(Packet(kAudio, 1, 1200), kStart + 1000ms);
    pub.OnFeedback(Nack(kAudio, 1), kStart + 1000ms, send);
    pub.OnSent(Packet(kVideo, 2, 600), kStart + 1001ms);
    pub.OnFeedback(Nack(kVideo, 2), kStart + 1001ms, send);
    EXPECT_EQ(pub.stats().rtx_bytes, 3000u);
    pub.OnFeedback(Nack(kVideo, 2), kStart + 1002ms, send);
    EXPECT_EQ(pub.stats().limited, 1u);
    pub.OnSent(Packet(kAudio, 2, 1200), kStart + 1800ms);
    pub.OnFeedback(Nack(kAudio, 2), kStart + 1998ms, send);
    EXPECT_EQ(sent, 3u);
    pub.OnFeedback(Nack(kAudio, 2), kStart + 1999ms, send);
    EXPECT_EQ(sent, 4u);
    EXPECT_EQ(pub.stats().rtx_bytes, 4200u);
}

TEST(RtcPublishFeedback, MergesPliAndLimitsRequestsForCurrentVideoOnly) {
    PublishFeedback pub(kVideo, kAudio, 1500);
    const std::function<bool(Bytes)> no_resend;
    pub.OnFeedback(RtcpPli{90, kVideo}, kStart, no_resend);
    EXPECT_FALSE(pub.TakeIdr());
    pub.OnSent(Packet(kVideo, 50), kStart);
    pub.OnSent(Packet(kAudio, 70), kStart);
    pub.OnFeedback(RtcpPli{90, kAudio}, kStart, no_resend);
    pub.OnFeedback(RtcpPli{90, 333}, kStart, no_resend);
    EXPECT_FALSE(pub.TakeIdr());
    pub.OnFeedback(RtcpPli{90, kVideo}, kStart + 1ms, no_resend);
    pub.OnFeedback(RtcpPli{91, kVideo}, kStart + 2ms, no_resend);
    EXPECT_TRUE(pub.TakeIdr());
    EXPECT_FALSE(pub.TakeIdr());
    pub.OnFeedback(RtcpPli{90, kVideo}, kStart + 500ms, no_resend);
    EXPECT_FALSE(pub.TakeIdr());
    pub.OnFeedback(RtcpPli{90, kVideo}, kStart + 501ms, no_resend);
    pub.OnFeedback(RtcpPli{90, kVideo}, kStart + 1001ms, no_resend);  // Still pending.
    EXPECT_TRUE(pub.TakeIdr());
    EXPECT_FALSE(pub.TakeIdr());
    EXPECT_EQ(pub.stats().pli, 5u);
    EXPECT_EQ(pub.stats().pli_limited, 3u);
    EXPECT_EQ(pub.stats().idr_requests, 2u);
}

RtcpReceiverReport Rr(std::uint32_t ssrc, std::uint32_t seq, std::uint8_t loss = 0,
                      std::uint32_t lsr = 0, std::uint32_t dlsr = 0) {
    return {90, ssrc, loss, -2, seq, 90, lsr, dlsr};
}

TEST(RtcPublishFeedback, ReceiverReportFreshnessAndRttUseConfirmedTrackAnchors) {
    PublishFeedback pub(kVideo, kAudio, 1500);
    const std::function<bool(Bytes)> no_resend;
    EXPECT_EQ(pub.feedback_state(true, kStart), FeedbackState::Missing);
    pub.OnSent(Packet(kVideo, 50), kStart);
    pub.OnSent(Packet(kAudio, 70), kStart);
    const auto video = pub.PollSr(true, kStart, 0, Ntp(5));
    ASSERT_TRUE(video);
    pub.OnSrSent(*video, kStart);
    pub.OnFeedback(Rr(kAudio, 70, 1), kStart + 1ms, no_resend);
    ASSERT_TRUE(pub.report(false, kStart + 1ms));
    EXPECT_FALSE(pub.report(false, kStart + 1ms)->rtt_us);
    EXPECT_EQ(pub.feedback_state(true, kStart + 1ms), FeedbackState::Missing);
    const auto lsr = static_cast<std::uint32_t>(video->ntp_timestamp >> 16);
    const auto rr = Rr(kVideo, 50, 13, lsr, 16'384);  // DLSR is 250ms; elapsed is 600ms.
    pub.OnFeedback(rr, kStart + 600ms, no_resend);
    const auto sample = pub.report(true, kStart + 600ms);
    ASSERT_TRUE(sample);
    EXPECT_EQ(sample->rtt_us, 350'000u);
    EXPECT_EQ(sample->fraction_lost, 13u);
    EXPECT_EQ(sample->cumulative_lost, -2);
    EXPECT_EQ(sample->jitter, 90u);
    pub.OnFeedback(rr, kStart + 2500ms, no_resend);  // Same extended sequence.
    pub.OnFeedback(Rr(kVideo, 49, 0, lsr), kStart + 2600ms, no_resend);  // Reordered.
    auto wrong_source = Rr(kVideo, 51, 2, lsr);
    wrong_source.sender_ssrc++;
    pub.OnFeedback(wrong_source, kStart + 2700ms, no_resend);
    pub.OnFeedback(Rr(333, 63, 255, lsr), kStart + 2750ms, no_resend);
    pub.OnFeedback(Rr(kVideo, 51, 1, lsr + 1), kStart + 2800ms, no_resend);
    EXPECT_EQ(pub.stats().rr, 2u);
    EXPECT_EQ(pub.feedback_state(true, kStart + 3600ms), FeedbackState::Fresh);
    EXPECT_EQ(pub.feedback_state(true, kStart + 3601ms), FeedbackState::Stale);
    EXPECT_FALSE(pub.report(true, kStart + 3601ms));
    pub.OnFeedback(Rr(kVideo, 51, 0, lsr), kStart + 3602ms, no_resend);  // Expired SR.
    EXPECT_EQ(pub.feedback_state(true, kStart + 3602ms), FeedbackState::Stale);
    wrong_source = Rr(kVideo, 71, 2);
    wrong_source.sender_ssrc++;
    pub.OnFeedback(wrong_source, kStart + 3603ms, no_resend);
    EXPECT_EQ(pub.feedback_state(true, kStart + 3603ms), FeedbackState::Fresh);
}

TEST(RtcPublishFeedback, RejectsImpossibleRttAndReportsWithReversedAnchors) {
    PublishFeedback pub(kVideo, kAudio, 1500);
    const std::function<bool(Bytes)> no_resend;
    pub.OnSent(Packet(kVideo, 50), kStart);
    const auto first = pub.PollSr(true, kStart, 0, Ntp(5));
    ASSERT_TRUE(first);
    pub.OnSrSent(*first, kStart);
    const auto second = pub.PollSr(true, kStart + 1s, 1'000'000, Ntp(6));
    ASSERT_TRUE(second);
    pub.OnSrSent(*second, kStart + 1s);
    const auto lsr = static_cast<std::uint32_t>(second->ntp_timestamp >> 16);
    pub.OnFeedback(Rr(kVideo, 50, 0, lsr, 32'768), kStart + 1400ms, no_resend);
    ASSERT_TRUE(pub.report(true, kStart + 1400ms));
    EXPECT_FALSE(pub.report(true, kStart + 1400ms)->rtt_us);  // DLSR exceeds elapsed.
    pub.OnFeedback(Rr(kVideo, 51, 0, lsr, 32'768), kStart + 1600ms, no_resend);
    ASSERT_TRUE(pub.report(true, kStart + 1600ms));
    EXPECT_EQ(pub.report(true, kStart + 1600ms)->rtt_us, 100'000u);
    const auto older_lsr = static_cast<std::uint32_t>(first->ntp_timestamp >> 16);
    pub.OnFeedback(Rr(kVideo, 52, 100, older_lsr, 32'768), kStart + 1700ms, no_resend);
    pub.OnFeedback(Rr(kVideo, 52, 100, lsr, 28'000), kStart + 1800ms, no_resend);
    pub.OnFeedback(Rr(kVideo, 52, 100, lsr, 35'000), kStart + 1590ms, no_resend);
    EXPECT_EQ(pub.stats().rr, 2u);
    EXPECT_EQ(pub.report(true, kStart + 1800ms)->rtt_us, 100'000u);
}

TEST(RtcPublishFeedback, ReducesOnlyOnConsecutiveFreshVideoLossAndHonorsCooldownAndFloor) {
    PublishFeedback pub(kVideo, kAudio, 500);
    const std::function<bool(Bytes)> no_resend;
    pub.OnSent(Packet(kVideo, 10), kStart);
    pub.OnSent(Packet(kAudio, 10), kStart);
    const auto video = [&](std::uint32_t seq, std::uint8_t loss, auto time) {
        pub.OnFeedback(Rr(kVideo, seq, loss), kStart + time, no_resend);
    };
    pub.OnFeedback(Rr(kAudio, 10, 255), kStart + 10ms, no_resend);
    pub.OnFeedback(Rr(kAudio, 20, 255), kStart + 20ms, no_resend);
    video(10, 13, 30ms);  // First representable fraction >= 5%.
    video(10, 13, 31ms);  // Replay.
    video(20, 12, 40ms);  // Just below 5%; resets the high loss streak.
    video(30, 13, 50ms);
    EXPECT_EQ(pub.target_kbps(), 500u);
    video(40, 13, 51ms);
    EXPECT_EQ(pub.target_kbps(), 400u);
    video(50, 13, 1s);
    video(60, 13, 2s);
    EXPECT_EQ(pub.target_kbps(), 400u);
    video(70, 13, 2051ms);
    EXPECT_EQ(pub.target_kbps(), 320u);
    video(80, 13, 5100ms);  // Gap greater than 3s also expires the last report.
    EXPECT_EQ(pub.target_kbps(), 320u);
    video(90, 13, 5101ms);
    EXPECT_EQ(pub.target_kbps(), 300u);
    video(100, 13, 7101ms);
    video(110, 13, 7102ms);
    EXPECT_EQ(pub.target_kbps(), 300u);
    PublishFeedback low(kVideo, kAudio, 299);
    low.OnSent(Packet(kVideo, 10), kStart);
    low.OnFeedback(Rr(kVideo, 10, 13), kStart + 1ms, no_resend);
    low.OnFeedback(Rr(kVideo, 20, 13), kStart + 2ms, no_resend);
    EXPECT_EQ(low.target_kbps(), 299u);
}

TEST(RtcPublishFeedback, RaisesOnlyAfterFiveLowLossReportsWithStableJitterAndRtt) {
    PublishFeedback pub(kVideo, kAudio, 500);
    const std::function<bool(Bytes)> no_resend;
    pub.OnSent(Packet(kVideo, 10), kStart);
    pub.OnFeedback(Rr(kVideo, 10, 13), kStart + 1s, no_resend);
    pub.OnFeedback(Rr(kVideo, 20, 13), kStart + 2s, no_resend);
    for (std::uint32_t i = 3; i <= 7; ++i) {
        pub.OnFeedback(Rr(kVideo, i * 10, 0), kStart + i * 1s, no_resend);
    }
    EXPECT_EQ(pub.target_kbps(), 400u);  // No usable RTT samples.
    const auto window = [&](std::uint32_t i, std::uint8_t loss, std::uint32_t jitter, auto last_hop) {
        const auto capture = kStart + i * 1s;
        const auto sr = pub.PollSr(true, capture, i * 1'000'000, Ntp(i));
        ASSERT_TRUE(sr);
        pub.OnSrSent(*sr, capture);
        auto rr = Rr(kVideo, i * 10, loss, static_cast<std::uint32_t>(sr->ntp_timestamp >> 16));
        rr.jitter = jitter;
        pub.OnFeedback(rr, capture + last_hop, no_resend);
    };
    for (std::uint32_t i = 8; i <= 12; ++i) window(i, 0, i * 10, 100ms);
    EXPECT_EQ(pub.target_kbps(), 400u);  // Sustained jitter increase.
    for (std::uint32_t i = 13; i <= 17; ++i) window(i, 0, 120, i * 10ms);
    EXPECT_EQ(pub.target_kbps(), 400u);  // Sustained RTT increase.
    window(18, 3, 90, 100ms);  // Smallest loss fraction >= 1% is not a low-loss window.
    for (std::uint32_t i = 19; i <= 22; ++i) window(i, 2, 90, 100ms);
    EXPECT_EQ(pub.target_kbps(), 400u);
    window(23, 2, 90, 100ms);
    EXPECT_EQ(pub.target_kbps(), 450u);
    for (std::uint32_t i = 24; i <= 28; ++i) window(i, 2, 90, 100ms);
    EXPECT_EQ(pub.target_kbps(), 500u);
    for (std::uint32_t i = 29; i <= 33; ++i) window(i, 2, 90, 100ms);
    EXPECT_EQ(pub.target_kbps(), 500u);
}

TEST(RtcPublishFeedback, MissingOneReportBreaksStreakButVideoFeedbackResumesAcrossRtpWrap) {
    PublishFeedback pub(kVideo, kAudio, 500);
    const std::function<bool(Bytes)> no_resend;
    pub.OnSent(Packet(kVideo, 65535), kStart);
    const auto first = pub.PollSr(true, kStart, 0, Ntp(5));
    ASSERT_TRUE(first);
    pub.OnSrSent(*first, kStart);
    const auto first_rr = Rr(kVideo, 65535, 13, static_cast<std::uint32_t>(first->ntp_timestamp >> 16));
    pub.OnFeedback(first_rr, kStart + 100ms, no_resend);
    EXPECT_EQ(pub.feedback_state(true, kStart + 2s), FeedbackState::Fresh);
    pub.OnSent(Packet(kVideo, 0), kStart + 2s);
    const auto second = pub.PollSr(true, kStart + 2s, 2'000'000, Ntp(7));
    ASSERT_TRUE(second);
    pub.OnSrSent(*second, kStart + 2s);
    const auto lsr = static_cast<std::uint32_t>(second->ntp_timestamp >> 16);
    pub.OnFeedback(Rr(kVideo, 65536, 13, lsr), kStart + 2100ms, no_resend);
    ASSERT_TRUE(pub.report(true, kStart + 2100ms));
    EXPECT_EQ(pub.report(true, kStart + 2100ms)->rtt_us, 100'000u);
    EXPECT_EQ(pub.target_kbps(), 500u);  // 2s interval missed an RR, even though still Fresh.
    pub.OnFeedback(first_rr, kStart + 2101ms, no_resend);
    EXPECT_EQ(pub.stats().rr, 2u);  // Late pre-outage duplicate is not a fresh window.
    pub.OnFeedback(Rr(kVideo, 65537, 13, lsr, 65'536), kStart + 3100ms, no_resend);
    EXPECT_EQ(pub.target_kbps(), 400u);
}

TEST(RtcPublishFeedback, RttRejectsNegativeSamplesBeforeRounding) {
    PublishFeedback pub(kVideo, kAudio, 1500);
    pub.OnSent(Packet(kVideo, 50), kStart);
    const auto sr = pub.PollSr(true, kStart, 0, Ntp(5));
    ASSERT_TRUE(sr);
    pub.OnSrSent(*sr, kStart);
    // DLSR = 1/65536s is slightly over 15us, not a zero RTT sample.
    pub.OnFeedback(Rr(kVideo, 50, 0, static_cast<std::uint32_t>(sr->ntp_timestamp >> 16), 1),
                   kStart + 15us, {});
    const auto sample = pub.report(true, kStart + 15us);
    ASSERT_TRUE(sample);
    EXPECT_FALSE(sample->rtt_us);
}

TEST(RtcPublishFeedback, BoundsOvershootingEncoderBeforeEncodingWithoutChargingAudioOrRepairsAC165) {
    PublishFeedback pub(kVideo, kAudio, 500);
    pub.OnSent(Packet(kVideo, 10), kStart);
    pub.OnFeedback(Rr(kVideo, 10, 13), kStart + 1s, {});
    pub.OnFeedback(Rr(kVideo, 30, 13), kStart + 2s, {});
    ASSERT_EQ(pub.target_kbps(), 400u);
    const auto at = kStart + 2100ms;
    for (int i = 0; i < 10; ++i) pub.OnSent(Packet(kAudio, i, 1200), at);
    EXPECT_TRUE(pub.CanEncodeVideo(at));
    // One complete 5000 B AU costs 100 ms at the current rate, even when
    // the MFT claims it applied the target. Never truncate an encoded frame.
    for (int i = 0; i < 5; ++i) pub.OnSent(Packet(kVideo, 31 + i, 1012), at);
    pub.OnFeedback(Nack(kVideo, 31), at, [](Bytes) { return true; });
    EXPECT_FALSE(pub.CanEncodeVideo(at + 33ms));
    EXPECT_TRUE(pub.CanEncodeVideo(at + 50ms));
    pub.OnFeedback(RtcpPli{90, kVideo}, at + 51ms, {});
    for (int i = 0; i < 20; ++i) pub.OnSent(Packet(kVideo, 36 + i, 1012), at + 51ms);
    EXPECT_TRUE(pub.CanEncodeVideo(at + 51ms));  // Never defer a pending PLI.
    EXPECT_TRUE(pub.TakeIdr());
    EXPECT_FALSE(pub.CanEncodeVideo(at + 52ms));
    EXPECT_TRUE(pub.CanEncodeVideo(at + 251ms));  // Even oversized IDRs cannot starve feedback.
    EXPECT_EQ(pub.stats().video_payload_bytes, 25004u);
    EXPECT_EQ(pub.stats().rtx, 1u);
}

TEST(RtcPublishFeedback, LowerBitrateUsesTheNewBudgetImmediatelyWithoutResettingSpentBytes) {
    PublishFeedback pub(kVideo, kAudio, 400);  // 12400-byte budget before reduction.
    const auto send = [](Bytes) { return true; };
    pub.OnSent(Packet(kVideo, 10), kStart);
    pub.OnFeedback(Rr(kVideo, 10, 13), kStart + 1s, send);
    for (std::uint16_t seq = 11; seq < 20; ++seq) {
        pub.OnSent(Packet(kVideo, seq, 1200), kStart + 1500ms);
        pub.OnFeedback(Nack(kVideo, seq), kStart + 1500ms, send);
    }
    EXPECT_EQ(pub.stats().rtx_bytes, 10800u);
    pub.OnFeedback(Rr(kVideo, 19, 13), kStart + 2s, send);
    ASSERT_EQ(pub.target_kbps(), 320u);  // New budget is only 10400 bytes.
    pub.OnSent(Packet(kVideo, 20), kStart + 2s);
    pub.OnFeedback(Nack(kVideo, 20), kStart + 2s, send);
    EXPECT_EQ(pub.stats().rtx_bytes, 10800u);
    EXPECT_EQ(pub.stats().limited, 1u);
    pub.OnSent(Packet(kVideo, 21), kStart + 2500ms);
    pub.OnFeedback(Nack(kVideo, 21), kStart + 2500ms, send);
    EXPECT_EQ(pub.stats().rtx_bytes, 10816u);
}
}  // namespace
}  // namespace livemesh::rtc
