#include "livemesh/protocol/rtcp.hpp"

#include <gtest/gtest.h>

#include <algorithm>
#include <array>
#include <span>
#include <vector>

namespace {
using namespace livemesh::protocol;

// Independently specified wire samples: length is the number of 32-bit words minus one.
constexpr std::array<std::uint8_t, 28> kSr{
    0x80, 200, 0, 6, 1, 2, 3, 4, 0xd1, 0x23, 0x45, 0x67, 0x89, 0xab, 0xcd, 0xef,
    0xfe, 0xdc, 0xba, 0x98, 0, 1, 0x23, 0x45, 0, 0x67, 0x89, 0xab};
constexpr std::array<std::uint8_t, 32> kRr{
    0x81, 201, 0, 7, 4, 3, 2, 1, 1, 2, 3, 4, 0x81, 0xff, 0x12, 0x34,
    0, 2, 3, 4, 0, 0, 5, 6, 0x12, 0x34, 0x56, 0x78, 0, 0, 0x80, 0};
constexpr std::array<std::uint8_t, 12> kPli{0x81, 206, 0, 2, 4, 3, 2, 1, 1, 2, 3, 4};
constexpr std::array<std::uint8_t, 20> kNack{
    0x81, 205, 0, 4, 4, 3, 2, 1, 1, 2, 3, 4, 0xff, 0xff, 0x80, 0x03, 0, 1, 0, 1};

void ExpectWire(const RtcpPacket& packet, std::span<const std::uint8_t> expected) {
    std::array<std::uint8_t, kRtcpMaxPacketSize + 1> out;
    out.fill(0xaa);
    ASSERT_EQ(serialize_rtcp_into(packet, out), expected.size());
    EXPECT_TRUE(std::equal(expected.begin(), expected.end(), out.begin()));
    EXPECT_EQ(out[expected.size()], 0xaa);
}

TEST(Rtcp, SenderReportWireAC161) {
    const auto packet = parse_rtcp(kSr);
    ASSERT_TRUE(packet);
    const auto* sr = std::get_if<RtcpSenderReport>(&*packet);
    ASSERT_NE(sr, nullptr);
    EXPECT_EQ(sr->sender_ssrc, 0x01020304u);
    EXPECT_EQ(sr->ntp_timestamp, 0xd123456789abcdefULL);
    EXPECT_EQ(sr->rtp_timestamp, 0xfedcba98u);
    EXPECT_EQ(sr->packet_count, 0x00012345u);
    EXPECT_EQ(sr->octet_count, 0x006789abu);
    ExpectWire(RtcpSenderReport{0x01020304u, 0xd123456789abcdefULL, 0xfedcba98u,
                                0x00012345u, 0x006789abu}, kSr);
}

TEST(Rtcp, ReceiverReportUsesSigned24BitLossAC161) {
    const auto packet = parse_rtcp(kRr);
    ASSERT_TRUE(packet);
    const auto* rr = std::get_if<RtcpReceiverReport>(&*packet);
    ASSERT_NE(rr, nullptr);
    EXPECT_EQ(rr->sender_ssrc, 0x04030201u);
    EXPECT_EQ(rr->media_ssrc, 0x01020304u);
    EXPECT_EQ(rr->fraction_lost, 0x81);
    EXPECT_EQ(rr->cumulative_lost, -60876);
    EXPECT_EQ(rr->extended_highest_sequence, 0x00020304u);
    EXPECT_EQ(rr->jitter, 0x0506u);
    EXPECT_EQ(rr->lsr, 0x12345678u);
    EXPECT_EQ(rr->dlsr, 0x8000u);
    RtcpReceiverReport report{0x04030201u, 0x01020304u, 0x81, -60876, 0x00020304u,
                              0x0506u, 0x12345678u, 0x8000u};
    ExpectWire(report, kRr);
    for (const auto loss : {-0x800000, 0, 0x7fffff}) {
        report.cumulative_lost = loss;
        auto bytes = kRr;
        bytes[13] = loss < 0 ? 0x80 : loss > 0 ? 0x7f : 0;
        bytes[14] = bytes[15] = loss > 0 ? 0xff : 0;
        ExpectWire(report, bytes);
        const auto decoded = parse_rtcp(bytes);
        ASSERT_TRUE(decoded);
        EXPECT_EQ(std::get<RtcpReceiverReport>(*decoded).cumulative_lost, loss);
    }
    std::array<std::uint8_t, kRtcpMaxPacketSize> out;
    out.fill(0xaa);
    for (const auto loss : {-0x800001, 0x800000}) {
        report.cumulative_lost = loss;
        EXPECT_EQ(serialize_rtcp_into(report, out), 0u);
        EXPECT_TRUE(std::ranges::all_of(out, [](std::uint8_t b) { return b == 0xaa; }));
    }
}

TEST(Rtcp, PliWireAC161) {
    const auto packet = parse_rtcp(kPli);
    ASSERT_TRUE(packet);
    const auto* pli = std::get_if<RtcpPli>(&*packet);
    ASSERT_NE(pli, nullptr);
    EXPECT_EQ(pli->sender_ssrc, 0x04030201u);
    EXPECT_EQ(pli->media_ssrc, 0x01020304u);
    ExpectWire(RtcpPli{0x04030201u, 0x01020304u}, kPli);
}

TEST(Rtcp, GenericNackWireExpansionWrapsAndDeduplicatesAC161) {
    const auto packet = parse_rtcp(kNack);
    ASSERT_TRUE(packet);
    const auto* nack = std::get_if<RtcpNack>(&*packet);
    ASSERT_NE(nack, nullptr);
    EXPECT_EQ(nack->sender_ssrc, 0x04030201u);
    EXPECT_EQ(nack->media_ssrc, 0x01020304u);
    ASSERT_EQ(nack->entry_count, 2u);
    EXPECT_EQ(nack->entries[0].pid, 65535u);
    EXPECT_EQ(nack->entries[0].blp, 0x8003u);
    EXPECT_EQ(nack->entries[1].pid, 1u);
    EXPECT_EQ(nack->entries[1].blp, 1u);
    const RtcpNack feedback{0x04030201u, 0x01020304u, {{{65535, 0x8003}, {1, 1}}}, 2};
    ExpectWire(feedback, kNack);
    const auto expanded = expand_rtcp_nack(feedback);
    ASSERT_TRUE(expanded);
    constexpr std::array<std::uint16_t, 5> expected{65535, 0, 1, 15, 2};
    ASSERT_EQ(expanded->count, expected.size());
    EXPECT_TRUE(std::equal(expected.begin(), expected.end(), expanded->sequences.begin()));
}

TEST(Rtcp, RejectsMalformedOrCompoundDatagramsAndLeavesShortOutputUntouchedAC161) {
    const std::array<std::span<const std::uint8_t>, 4> packets{kSr, kRr, kPli, kNack};
    for (const auto bytes : packets) {
        SCOPED_TRACE(bytes[1]);
        const auto parsed = parse_rtcp(bytes);
        ASSERT_TRUE(parsed);
        std::array<std::uint8_t, kRtcpMaxPacketSize> out;
        out.fill(0xaa);
        for (std::size_t prefix = 0; prefix < bytes.size(); ++prefix) {
            SCOPED_TRACE(prefix);
            EXPECT_FALSE(parse_rtcp(bytes.first(prefix)));
            EXPECT_EQ(serialize_rtcp_into(*parsed, std::span(out).first(prefix)), 0u);
            EXPECT_TRUE(std::ranges::all_of(out, [](std::uint8_t b) { return b == 0xaa; }));
        }
        auto wrong = std::vector<std::uint8_t>(bytes.begin(), bytes.end());
        wrong[0] ^= 0x40;  // Version != 2.
        EXPECT_FALSE(parse_rtcp(wrong));
        wrong[0] ^= 0x60;  // Version 2, with padding.
        EXPECT_FALSE(parse_rtcp(wrong));
        wrong[0] = bytes[0] ^ 1;  // Wrong RC/FMT.
        EXPECT_FALSE(parse_rtcp(wrong));
        wrong[0] = bytes[0];
        wrong[1] = 202;  // Unsupported SDES.
        EXPECT_FALSE(parse_rtcp(wrong));
        wrong[1] = bytes[1];
        wrong[3]--;
        EXPECT_FALSE(parse_rtcp(wrong));
        wrong[3] += 2;
        EXPECT_FALSE(parse_rtcp(wrong));
        wrong[3] = bytes[3];
        wrong.push_back(0);
        EXPECT_FALSE(parse_rtcp(wrong));
        wrong.pop_back();
        wrong.insert(wrong.end(), kPli.begin(), kPli.end());
        EXPECT_FALSE(parse_rtcp(wrong));
        wrong[3] += 3;  // Even a length claiming the trailing PLI must be rejected.
        EXPECT_FALSE(parse_rtcp(wrong));
        wrong.resize(1204, 0);
        wrong[2] = 1;
        wrong[3] = 44;
        EXPECT_FALSE(parse_rtcp(wrong));
    }
}

TEST(Rtcp, NackBoundsApplyBeforeDeduplicationAC161) {
    constexpr std::array<std::uint8_t, 28> four_entries{
        0x81, 205, 0, 6, 4, 3, 2, 1, 1, 2, 3, 4,
        0, 1, 0, 0x7f, 0, 1, 0, 0x7f, 0, 1, 0, 0x7f, 0, 1, 0, 0x7f};
    const auto at_cap = parse_rtcp(four_entries);
    ASSERT_TRUE(at_cap);
    const auto& nack = std::get<RtcpNack>(*at_cap);
    ASSERT_EQ(nack.entry_count, kRtcpMaxNackEntries);
    const auto expanded = expand_rtcp_nack(nack);
    ASSERT_TRUE(expanded);
    EXPECT_EQ(expanded->count, 8u);  // 32 raw sequences, eight distinct.
    ExpectWire(nack, four_entries);

    auto at_limit = four_entries;
    at_limit[17] = 0x11;
    at_limit[21] = 0x21;
    at_limit[25] = 0x31;
    const auto unique = parse_rtcp(at_limit);
    ASSERT_TRUE(unique);
    const auto expanded_unique = expand_rtcp_nack(std::get<RtcpNack>(*unique));
    ASSERT_TRUE(expanded_unique);
    EXPECT_EQ(expanded_unique->count, kRtcpMaxNackSequences);

    auto too_many = four_entries;
    too_many[15] = 0xff;  // One more raw sequence, but only nine distinct.
    EXPECT_FALSE(parse_rtcp(too_many));
    auto malformed = nack;
    malformed.entries[0].blp = 0xff;
    EXPECT_FALSE(expand_rtcp_nack(malformed));
    std::array<std::uint8_t, kRtcpMaxPacketSize> out;
    out.fill(0xaa);
    EXPECT_EQ(serialize_rtcp_into(malformed, out), 0u);
    for (const std::size_t count : {0u, 5u}) {
        malformed.entry_count = count;
        EXPECT_FALSE(expand_rtcp_nack(malformed));
        EXPECT_EQ(serialize_rtcp_into(malformed, out), 0u);
    }
    EXPECT_TRUE(std::ranges::all_of(out, [](std::uint8_t b) { return b == 0xaa; }));

    auto five_entries = std::vector<std::uint8_t>(four_entries.begin(), four_entries.end());
    five_entries.insert(five_entries.end(), {0, 1, 0, 0});
    five_entries[3] = 7;
    EXPECT_FALSE(parse_rtcp(five_entries));
    auto zero_entries = std::vector<std::uint8_t>(four_entries.begin(), four_entries.begin() + 12);
    zero_entries[3] = 2;
    EXPECT_FALSE(parse_rtcp(zero_entries));
    auto one_entry = std::vector<std::uint8_t>(four_entries.begin(), four_entries.begin() + 16);
    one_entry[3] = 3;
    const auto minimum = parse_rtcp(one_entry);
    ASSERT_TRUE(minimum);
    EXPECT_EQ(std::get<RtcpNack>(*minimum).entry_count, 1u);
}
}  // namespace
