#include <gtest/gtest.h>

#include "livemesh/protocol/aac_rtp.hpp"
#include "livemesh/protocol/h264_rtp.hpp"
#include "livemesh/protocol/rtp.hpp"

#include <cstdint>
#include <functional>
#include <initializer_list>
#include <span>
#include <utility>
#include <vector>

using livemesh::protocol::AacAccessUnit;
using livemesh::protocol::AacDepacketizer;
using livemesh::protocol::AacFeedStatus;
using livemesh::protocol::AacPacketizeStatus;
using livemesh::protocol::AacPacketizer;
using livemesh::protocol::AacPacketizerConfig;
using livemesh::protocol::H264AccessUnit;
using livemesh::protocol::kAacSamplesPerFrame;
using livemesh::protocol::H264Depacketizer;
using livemesh::protocol::H264FeedStatus;
using livemesh::protocol::H264PacketizeStatus;
using livemesh::protocol::H264Packetizer;
using livemesh::protocol::H264PacketizerConfig;
using livemesh::protocol::RtpHeader;
using livemesh::protocol::kMaxPacketsPerAccessUnit;
using livemesh::protocol::parse_rtp_header;
using livemesh::protocol::rtp_header_size;
using livemesh::protocol::rtp_timestamp_from_micros;
using livemesh::protocol::serialize_rtp_header;
using livemesh::protocol::serialize_rtp_header_into;

namespace {

std::vector<std::uint8_t> MakeRtpHeader(std::uint8_t second, std::uint16_t sequence_number,
                                        std::uint32_t timestamp, std::uint32_t ssrc) {
    return {
        0x80,
        second,
        static_cast<std::uint8_t>(sequence_number >> 8),
        static_cast<std::uint8_t>(sequence_number & 0xFF),
        static_cast<std::uint8_t>(timestamp >> 24),
        static_cast<std::uint8_t>((timestamp >> 16) & 0xFF),
        static_cast<std::uint8_t>((timestamp >> 8) & 0xFF),
        static_cast<std::uint8_t>(timestamp & 0xFF),
        static_cast<std::uint8_t>(ssrc >> 24),
        static_cast<std::uint8_t>((ssrc >> 16) & 0xFF),
        static_cast<std::uint8_t>((ssrc >> 8) & 0xFF),
        static_cast<std::uint8_t>(ssrc & 0xFF),
    };
}

std::vector<std::span<const std::uint8_t>> Views(
    std::initializer_list<std::reference_wrapper<const std::vector<std::uint8_t>>> nalus) {
    std::vector<std::span<const std::uint8_t>> out;
    for (const auto& nalu : nalus) {
        out.emplace_back(nalu.get());
    }
    return out;
}

std::vector<std::uint8_t> MakeNalu(std::uint8_t first, std::size_t size, std::uint8_t seed) {
    std::vector<std::uint8_t> out(size, 0);
    if (size > 0) {
        out[0] = first;
        for (std::size_t i = 1; i < size; ++i) {
            out[i] = static_cast<std::uint8_t>(seed + i);
        }
    }
    return out;
}

std::vector<std::uint8_t> MakePacket(std::uint16_t sequence_number, std::uint32_t timestamp,
                                     std::uint32_t ssrc, bool marker,
                                     std::span<const std::uint8_t> payload,
                                     std::uint8_t payload_type = 96) {
    RtpHeader header;
    header.payload_type = payload_type;
    header.marker = marker;
    header.sequence_number = sequence_number;
    header.timestamp = timestamp;
    header.ssrc = ssrc;
    std::vector<std::uint8_t> packet = serialize_rtp_header(header);
    packet.insert(packet.end(), payload.begin(), payload.end());
    return packet;
}

TEST(RtpMediaClock, ConvertsMicrosToVideoAndAudioTimestamps) {
    EXPECT_EQ(rtp_timestamp_from_micros(0, 90000), 0u);
    EXPECT_EQ(rtp_timestamp_from_micros(1'000'000, 90000), 90000u);
    EXPECT_EQ(rtp_timestamp_from_micros(33'333, 90000), 2999u);
    EXPECT_EQ(rtp_timestamp_from_micros(1'000'000, 48000), 48000u);
    EXPECT_EQ(rtp_timestamp_from_micros(50'000'000'000ULL, 90000), 205032704u);
    EXPECT_EQ(rtp_timestamp_from_micros(123456, 0), 0u);
}

TEST(RtpMediaHeader, SerializeIntoMatchesVectorAndRejectsShortBuffer) {
    RtpHeader header;
    header.payload_type = 96;
    header.marker = true;
    header.sequence_number = 0x1234;
    header.timestamp = 0x00015F90;
    header.ssrc = 0x11223344;
    const auto expected = serialize_rtp_header(header);
    EXPECT_EQ(rtp_header_size(header), 12u);
    std::vector<std::uint8_t> out(12, 0xAA);
    EXPECT_EQ(serialize_rtp_header_into(header, out), 12u);
    EXPECT_EQ(out, expected);

    std::vector<std::uint8_t> too_small(11, 0xAA);
    EXPECT_EQ(serialize_rtp_header_into(header, too_small), 0u);
    EXPECT_EQ(too_small, std::vector<std::uint8_t>(11, 0xAA));

    RtpHeader with_extension;
    with_extension.has_extension = true;
    with_extension.extension.profile = 0xBEDE;
    with_extension.extension.payload = {1, 2, 3};
    EXPECT_EQ(rtp_header_size(with_extension), 20u);
    std::vector<std::uint8_t> ext_out(20, 0);
    EXPECT_EQ(serialize_rtp_header_into(with_extension, ext_out), 20u);
    EXPECT_EQ(ext_out, serialize_rtp_header(with_extension));
}

TEST(RtpMediaH264Packetize, SingleNaluMatchesGoldenBytesAndMultiNaluSharesTimestamp) {
    constexpr std::uint32_t kSsrc = 0x11223344;
    constexpr std::uint16_t kSeq = 0x1234;
    constexpr std::uint32_t kTs = 0x00015F90;
    const std::vector<std::uint8_t> idr = {0x65, 0xAA, 0xBB, 0xCC, 0xDD};
    const std::vector<std::uint8_t> sps = {0x67, 0x42, 0x00, 0x1F};
    const std::vector<std::uint8_t> pps = {0x68, 0xCE, 0x3C, 0x80};
    const std::vector<std::uint8_t> idr2 = {0x65, 0x88, 0x84, 0x21};

    H264PacketizerConfig config;
    config.ssrc = kSsrc;
    config.initial_sequence_number = kSeq;
    H264Packetizer packetizer(config);
    std::vector<std::vector<std::uint8_t>> packets;

    ASSERT_EQ(packetizer.Packetize(Views({idr}), kTs, packets), H264PacketizeStatus::Ok);
    ASSERT_EQ(packets.size(), 1u);
    std::vector<std::uint8_t> expected = MakeRtpHeader(0xE0, kSeq, kTs, kSsrc);
    expected.insert(expected.end(), idr.begin(), idr.end());
    EXPECT_EQ(packets[0], expected);
    EXPECT_EQ(packetizer.next_sequence_number(), static_cast<std::uint16_t>(kSeq + 1));

    ASSERT_EQ(packetizer.Packetize(Views({sps, pps, idr2}), kTs, packets), H264PacketizeStatus::Ok);
    ASSERT_EQ(packets.size(), 3u);
    const std::vector<std::uint8_t>* payloads[3] = {&sps, &pps, &idr2};
    for (std::size_t i = 0; i < packets.size(); ++i) {
        const auto parsed = parse_rtp_header(packets[i]);
        ASSERT_TRUE(parsed.ok());
        EXPECT_EQ(parsed.header.payload_type, 96);
        EXPECT_EQ(parsed.header.timestamp, kTs);
        EXPECT_EQ(parsed.header.ssrc, kSsrc);
        EXPECT_EQ(parsed.header.sequence_number, static_cast<std::uint16_t>(kSeq + 1 + i));
        EXPECT_EQ(parsed.header.marker, i == 2);
        EXPECT_FALSE(parsed.header.padding);
        EXPECT_FALSE(parsed.header.has_extension);
        EXPECT_TRUE(parsed.header.csrcs.empty());
        const std::vector<std::uint8_t> payload(packets[i].begin() + 12, packets[i].end());
        EXPECT_EQ(payload, *payloads[i]);
    }
    EXPECT_EQ(packetizer.next_sequence_number(), static_cast<std::uint16_t>(kSeq + 4));
}

TEST(RtpMediaH264Packetize, RejectsInvalidInputWithoutAdvancingSequence) {
    H264PacketizerConfig config;
    config.ssrc = 1;
    config.initial_sequence_number = 0xFFFF;
    H264Packetizer packetizer(config);
    std::vector<std::vector<std::uint8_t>> packets;
    std::vector<std::span<const std::uint8_t>> empty;
    EXPECT_EQ(packetizer.Packetize(empty, 0, packets), H264PacketizeStatus::EmptyAccessUnit);

    const std::vector<std::uint8_t> empty_nalu;
    EXPECT_EQ(packetizer.Packetize(Views({empty_nalu}), 0, packets),
              H264PacketizeStatus::InvalidNalu);

    for (const std::uint8_t first :
         {std::uint8_t{0xE5}, std::uint8_t{0x60}, std::uint8_t{0x78}, std::uint8_t{0x7C}}) {
        const std::vector<std::uint8_t> bad_nalu = {first, 0x01};
        EXPECT_EQ(packetizer.Packetize(Views({bad_nalu}), 0, packets),
                  H264PacketizeStatus::InvalidNalu);
        EXPECT_TRUE(packets.empty());
        EXPECT_EQ(packetizer.next_sequence_number(), 0xFFFF);
    }

    H264PacketizerConfig bad_config;
    bad_config.mtu = 14;
    H264Packetizer bad_packetizer(bad_config);
    const std::vector<std::uint8_t> idr = {0x65, 0x01};
    EXPECT_EQ(bad_packetizer.Packetize(Views({idr}), 0, packets),
              H264PacketizeStatus::InvalidConfig);
    EXPECT_TRUE(packets.empty());
    EXPECT_EQ(bad_packetizer.next_sequence_number(), 0);
}

TEST(RtpMediaH264FuA, FragmentsByMtuAndReassembles) {
    constexpr std::uint32_t kSsrc = 0x0A0B0C0D;
    constexpr std::uint32_t kTs = 90000;
    H264PacketizerConfig config;
    config.ssrc = kSsrc;
    config.initial_sequence_number = 100;
    H264Packetizer packetizer(config);
    std::vector<std::vector<std::uint8_t>> packets;

    const auto exact = MakeNalu(0x65, 1200 - 12, 3);
    ASSERT_EQ(packetizer.Packetize(Views({exact}), kTs, packets), H264PacketizeStatus::Ok);
    ASSERT_EQ(packets.size(), 1u);
    EXPECT_EQ(packets[0].size(), 1200u);
    EXPECT_EQ(std::vector<std::uint8_t>(packets[0].begin() + 12, packets[0].end()), exact);

    const auto over = MakeNalu(0x65, 1200 - 11, 5);
    ASSERT_EQ(packetizer.Packetize(Views({over}), kTs + 3000, packets), H264PacketizeStatus::Ok);
    ASSERT_EQ(packets.size(), 2u);
    EXPECT_EQ(packets[0].size(), 1200u);
    EXPECT_EQ(packets[0][12], 0x7C);
    EXPECT_EQ(packets[0][13], 0x85);
    EXPECT_EQ(packets[1].size(), 12u + 2u + 2u);
    EXPECT_EQ(packets[1][12], 0x7C);
    EXPECT_EQ(packets[1][13], 0x45);
    EXPECT_FALSE(parse_rtp_header(packets[0]).header.marker);
    EXPECT_TRUE(parse_rtp_header(packets[1]).header.marker);

    H264Depacketizer depacketizer;
    H264AccessUnit unit;
    for (std::size_t i = 0; i < packets.size(); ++i) {
        const auto status = depacketizer.Feed(packets[i], unit);
        if (i + 1 == packets.size()) {
            ASSERT_EQ(status, H264FeedStatus::AccessUnitReady);
        } else {
            ASSERT_EQ(status, H264FeedStatus::Ok);
        }
    }
    ASSERT_EQ(unit.nalus.size(), 1u);
    EXPECT_EQ(unit.nalus[0], over);
    EXPECT_TRUE(unit.keyframe);

    const auto big = MakeNalu(0x65, 4000, 7);
    ASSERT_EQ(packetizer.Packetize(Views({big}), kTs + 6000, packets), H264PacketizeStatus::Ok);
    ASSERT_EQ(packets.size(), 4u);
    for (std::size_t i = 0; i < packets.size(); ++i) {
        EXPECT_LE(packets[i].size(), 1200u);
        const auto parsed = parse_rtp_header(packets[i]);
        ASSERT_TRUE(parsed.ok());
        EXPECT_EQ(parsed.header.timestamp, kTs + 6000);
        EXPECT_EQ(parsed.header.ssrc, kSsrc);
        EXPECT_EQ(parsed.header.sequence_number, static_cast<std::uint16_t>(103 + i));
        EXPECT_EQ(parsed.header.marker, i + 1 == packets.size());
        EXPECT_EQ(packets[i][12], 0x7C);
        const std::uint8_t fu_header = packets[i][13];
        EXPECT_EQ(fu_header & 0x1F, 5);
        EXPECT_EQ((fu_header & 0x80) != 0, i == 0);
        EXPECT_EQ((fu_header & 0x40) != 0, i + 1 == packets.size());
    }

    H264Depacketizer big_depacketizer;
    for (std::size_t i = 0; i < packets.size(); ++i) {
        const auto status = big_depacketizer.Feed(packets[i], unit);
        if (i + 1 == packets.size()) {
            EXPECT_EQ(status, H264FeedStatus::AccessUnitReady);
        }
    }
    ASSERT_EQ(unit.nalus.size(), 1u);
    EXPECT_EQ(unit.nalus[0], big);
}

TEST(RtpMediaH264FuA, CustomMtuPayloadBoundary) {
    H264PacketizerConfig config;
    config.ssrc = 7;
    config.mtu = 64;
    H264Packetizer packetizer(config);
    std::vector<std::vector<std::uint8_t>> packets;

    const auto exact = MakeNalu(0x65, 52, 1);
    ASSERT_EQ(packetizer.Packetize(Views({exact}), 1000, packets), H264PacketizeStatus::Ok);
    ASSERT_EQ(packets.size(), 1u);
    EXPECT_EQ(packets[0].size(), 64u);

    const auto over = MakeNalu(0x65, 53, 2);
    ASSERT_EQ(packetizer.Packetize(Views({over}), 1000, packets), H264PacketizeStatus::Ok);
    ASSERT_EQ(packets.size(), 2u);
    EXPECT_EQ(packets[0].size(), 64u);
    EXPECT_EQ(packets[1].size(), 12u + 2u + 2u);
    EXPECT_EQ(packets[0][12], 0x7C);
    EXPECT_EQ(packets[0][13], 0x85);
    EXPECT_EQ(packets[1][12], 0x7C);
    EXPECT_EQ(packets[1][13], 0x45);

    H264Depacketizer depacketizer;
    H264AccessUnit unit;
    ASSERT_EQ(depacketizer.Feed(packets[0], unit), H264FeedStatus::Ok);
    ASSERT_EQ(depacketizer.Feed(packets[1], unit), H264FeedStatus::AccessUnitReady);
    ASSERT_EQ(unit.nalus.size(), 1u);
    EXPECT_EQ(unit.nalus[0], over);
}

TEST(RtpMediaH264Framing, AccessUnitKeyframeSpsPpsAndNonKeyframe) {
    constexpr std::uint32_t kSsrc = 0x11223344;
    constexpr std::uint32_t kTs = 90000;
    const auto sps = MakeNalu(0x67, 8, 1);
    const auto pps = MakeNalu(0x68, 4, 2);
    const auto idr = MakeNalu(0x65, 4000, 3);
    const auto p_nalu = MakeNalu(0x41, 6, 4);

    H264PacketizerConfig config;
    config.ssrc = kSsrc;
    H264Packetizer packetizer(config);
    std::vector<std::vector<std::uint8_t>> p_packets;
    std::vector<std::vector<std::uint8_t>> kf_packets;
    std::vector<std::vector<std::uint8_t>> p_packets2;
    ASSERT_EQ(packetizer.Packetize(Views({p_nalu}), kTs, p_packets), H264PacketizeStatus::Ok);
    ASSERT_EQ(packetizer.Packetize(Views({sps, pps, idr}), kTs + 3000, kf_packets),
              H264PacketizeStatus::Ok);
    ASSERT_EQ(packetizer.Packetize(Views({p_nalu}), kTs + 6000, p_packets2),
              H264PacketizeStatus::Ok);

    H264Depacketizer depacketizer;
    H264AccessUnit out;
    out.timestamp = 0xDEAD;
    for (const auto& packet : p_packets) {
        EXPECT_EQ(depacketizer.Feed(packet, out), H264FeedStatus::Ok);
    }
    EXPECT_EQ(out.timestamp, 0xDEADu);
    EXPECT_EQ(depacketizer.Stats().access_units_dropped_non_keyframe, 1u);
    EXPECT_EQ(depacketizer.Stats().access_units_emitted, 0u);

    for (std::size_t i = 0; i + 1 < kf_packets.size(); ++i) {
        EXPECT_EQ(depacketizer.Feed(kf_packets[i], out), H264FeedStatus::Ok);
        EXPECT_EQ(out.timestamp, 0xDEADu);
    }
    ASSERT_EQ(depacketizer.Feed(kf_packets.back(), out), H264FeedStatus::AccessUnitReady);
    ASSERT_EQ(out.nalus.size(), 3u);
    EXPECT_EQ(out.nalus[0], sps);
    EXPECT_EQ(out.nalus[1], pps);
    EXPECT_EQ(out.nalus[2], idr);
    EXPECT_EQ(out.timestamp, kTs + 3000);
    EXPECT_EQ(out.ssrc, kSsrc);
    EXPECT_TRUE(out.keyframe);
    EXPECT_TRUE(out.has_sps);
    EXPECT_TRUE(out.has_pps);
    EXPECT_EQ(depacketizer.Stats().access_units_emitted, 1u);

    for (std::size_t i = 0; i + 1 < p_packets2.size(); ++i) {
        EXPECT_EQ(depacketizer.Feed(p_packets2[i], out), H264FeedStatus::Ok);
    }
    ASSERT_EQ(depacketizer.Feed(p_packets2.back(), out), H264FeedStatus::AccessUnitReady);
    ASSERT_EQ(out.nalus.size(), 1u);
    EXPECT_EQ(out.nalus[0], p_nalu);
    EXPECT_EQ(out.timestamp, kTs + 6000);
    EXPECT_FALSE(out.keyframe);
    EXPECT_FALSE(out.has_sps);
    EXPECT_FALSE(out.has_pps);
}

TEST(RtpMediaH264Ordering, ReorderDuplicateLateAndSequenceWrap) {
    constexpr std::uint32_t kSsrc = 0x55667788;
    constexpr std::uint32_t kTs = 1000;
    const auto idr = MakeNalu(0x65, 3000, 9);
    const auto p_nalu = MakeNalu(0x41, 5, 4);

    H264PacketizerConfig config;
    config.ssrc = kSsrc;
    config.initial_sequence_number = 0xFFFE;
    H264Packetizer packetizer(config);
    std::vector<std::vector<std::uint8_t>> kf_packets;
    std::vector<std::vector<std::uint8_t>> p_packets;
    ASSERT_EQ(packetizer.Packetize(Views({idr}), kTs, kf_packets), H264PacketizeStatus::Ok);
    ASSERT_EQ(kf_packets.size(), 3u);
    EXPECT_EQ(parse_rtp_header(kf_packets[0]).header.sequence_number, 0xFFFE);
    EXPECT_EQ(parse_rtp_header(kf_packets[1]).header.sequence_number, 0xFFFF);
    EXPECT_EQ(parse_rtp_header(kf_packets[2]).header.sequence_number, 0x0000);
    ASSERT_EQ(packetizer.Packetize(Views({p_nalu}), kTs + 3000, p_packets),
              H264PacketizeStatus::Ok);
    EXPECT_EQ(parse_rtp_header(p_packets[0]).header.sequence_number, 0x0001);

    H264Depacketizer depacketizer;
    H264AccessUnit out;
    EXPECT_EQ(depacketizer.Feed(kf_packets[2], out), H264FeedStatus::Ok);
    EXPECT_EQ(depacketizer.Feed(kf_packets[2], out), H264FeedStatus::Ok);
    EXPECT_EQ(depacketizer.Feed(kf_packets[0], out), H264FeedStatus::Ok);
    ASSERT_EQ(depacketizer.Feed(kf_packets[1], out), H264FeedStatus::AccessUnitReady);
    ASSERT_EQ(out.nalus.size(), 1u);
    EXPECT_EQ(out.nalus[0], idr);
    EXPECT_EQ(out.timestamp, kTs);
    EXPECT_EQ(depacketizer.Stats().packets_duplicate, 1u);
    EXPECT_EQ(depacketizer.Stats().packets_lost, 0u);

    H264PacketizerConfig late_config;
    late_config.ssrc = kSsrc;
    late_config.initial_sequence_number = 500;
    H264Packetizer late_packetizer(late_config);
    std::vector<std::vector<std::uint8_t>> late_packets;
    ASSERT_EQ(late_packetizer.Packetize(Views({p_nalu}), kTs - 3000, late_packets),
              H264PacketizeStatus::Ok);
    EXPECT_EQ(depacketizer.Feed(late_packets[0], out), H264FeedStatus::Ok);
    EXPECT_EQ(depacketizer.Stats().packets_late, 1u);

    ASSERT_EQ(depacketizer.Feed(p_packets[0], out), H264FeedStatus::AccessUnitReady);
    ASSERT_EQ(out.nalus.size(), 1u);
    EXPECT_EQ(out.nalus[0], p_nalu);
    EXPECT_EQ(out.timestamp, kTs + 3000);
    EXPECT_FALSE(out.keyframe);
    EXPECT_EQ(depacketizer.Stats().packets_lost, 0u);
    EXPECT_EQ(depacketizer.Stats().access_units_emitted, 2u);
}

TEST(RtpMediaH264Loss, MissingFragmentOrMarkerDropsWholeAccessUnitUntilKeyframe) {
    constexpr std::uint32_t kSsrc = 0x22334455;
    constexpr std::uint32_t kTs = 5000;
    const auto idr_big = MakeNalu(0x65, 3000, 11);
    const auto p_nalu = MakeNalu(0x41, 5, 12);
    const auto idr2 = MakeNalu(0x65, 6, 13);

    H264PacketizerConfig config;
    config.ssrc = kSsrc;
    H264Packetizer packetizer(config);
    std::vector<std::vector<std::uint8_t>> kf1;
    std::vector<std::vector<std::uint8_t>> p1;
    std::vector<std::vector<std::uint8_t>> kf2;
    std::vector<std::vector<std::uint8_t>> kf3;
    std::vector<std::vector<std::uint8_t>> kf4;
    ASSERT_EQ(packetizer.Packetize(Views({idr_big}), kTs, kf1), H264PacketizeStatus::Ok);
    ASSERT_EQ(kf1.size(), 3u);
    ASSERT_EQ(packetizer.Packetize(Views({p_nalu}), kTs + 3000, p1), H264PacketizeStatus::Ok);
    ASSERT_EQ(packetizer.Packetize(Views({idr2}), kTs + 6000, kf2), H264PacketizeStatus::Ok);
    ASSERT_EQ(packetizer.Packetize(Views({idr_big}), kTs + 9000, kf3), H264PacketizeStatus::Ok);
    ASSERT_EQ(packetizer.Packetize(Views({idr2}), kTs + 12000, kf4), H264PacketizeStatus::Ok);

    H264Depacketizer depacketizer;
    H264AccessUnit out;
    out.timestamp = 0xDEAD;
    EXPECT_EQ(depacketizer.Feed(kf1[0], out), H264FeedStatus::Ok);
    EXPECT_EQ(depacketizer.Feed(kf1[2], out), H264FeedStatus::Ok);
    EXPECT_EQ(out.timestamp, 0xDEADu);
    EXPECT_EQ(depacketizer.Feed(p1[0], out), H264FeedStatus::Ok);
    EXPECT_EQ(out.timestamp, 0xDEADu);
    EXPECT_EQ(depacketizer.Stats().access_units_dropped_incomplete, 1u);
    EXPECT_EQ(depacketizer.Stats().packets_lost, 1u);
    EXPECT_EQ(depacketizer.Stats().access_units_dropped_non_keyframe, 1u);

    ASSERT_EQ(depacketizer.Feed(kf2[0], out), H264FeedStatus::AccessUnitReady);
    EXPECT_EQ(out.nalus[0], idr2);
    EXPECT_EQ(depacketizer.Stats().access_units_emitted, 1u);

    EXPECT_EQ(depacketizer.Feed(kf3[0], out), H264FeedStatus::Ok);
    EXPECT_EQ(depacketizer.Feed(kf3[1], out), H264FeedStatus::Ok);
    EXPECT_EQ(depacketizer.Feed(kf4[0], out), H264FeedStatus::AccessUnitReady);
    EXPECT_EQ(out.nalus[0], idr2);
    EXPECT_EQ(depacketizer.Stats().access_units_dropped_incomplete, 2u);
    EXPECT_EQ(depacketizer.Stats().packets_lost, 2u);
    EXPECT_EQ(depacketizer.Stats().access_units_emitted, 2u);
}

TEST(RtpMediaH264Loss, MissingFirstSliceDoesNotEmitPartialIdrAC156) {
    const auto sps = MakeNalu(0x67, 8, 1);
    const auto pps = MakeNalu(0x68, 4, 2);
    const auto idr1 = MakeNalu(0x65, 16, 3);
    const auto idr2 = MakeNalu(0x65, 16, 4);
    H264Packetizer sender({1, 100, 1200});
    std::vector<std::vector<std::uint8_t>> good, incomplete, later;
    ASSERT_EQ(sender.Packetize(Views({sps, pps, idr1, idr2}), 3000, good), H264PacketizeStatus::Ok);
    ASSERT_EQ(sender.Packetize(Views({idr1, idr2}), 6000, incomplete), H264PacketizeStatus::Ok);
    ASSERT_EQ(sender.Packetize(Views({sps, pps, idr1, idr2}), 9000, later), H264PacketizeStatus::Ok);
    ASSERT_EQ(incomplete.size(), 2u);
    H264Depacketizer receiver;
    H264AccessUnit out;
    std::size_t used = 0;
    for (const auto& packet : good) receiver.Feed(packet, out, used);
    ASSERT_EQ(used, good.size());
    EXPECT_EQ(receiver.Feed(incomplete.back(), out, used), H264FeedStatus::Ok);
    EXPECT_EQ(used, 0u);
    for (const auto& packet : later) receiver.Feed(packet, out, used);
    EXPECT_EQ(used, later.size());
    EXPECT_EQ(receiver.Stats().access_units_emitted, 2u);
    EXPECT_EQ(receiver.Stats().access_units_dropped_incomplete, 1u);
    EXPECT_EQ(receiver.Stats().packets_lost, 1u);
}

TEST(RtpMediaH264Reject, HeaderLevelRejectsDoNotChangeAccessUnitState) {
    constexpr std::uint32_t kSsrc = 0x33445566;
    constexpr std::uint32_t kTs = 7000;
    const auto idr = MakeNalu(0x65, 8, 1);
    const auto p_nalu = MakeNalu(0x41, 5, 2);
    H264PacketizerConfig config;
    config.ssrc = kSsrc;
    H264Packetizer packetizer(config);
    std::vector<std::vector<std::uint8_t>> kf;
    std::vector<std::vector<std::uint8_t>> p;
    ASSERT_EQ(packetizer.Packetize(Views({idr}), kTs, kf), H264PacketizeStatus::Ok);
    ASSERT_EQ(packetizer.Packetize(Views({p_nalu}), kTs + 3000, p), H264PacketizeStatus::Ok);

    H264Depacketizer depacketizer;
    H264AccessUnit out;
    ASSERT_EQ(depacketizer.Feed(kf[0], out), H264FeedStatus::AccessUnitReady);

    const std::vector<std::uint8_t> truncated = {0x80, 0x60, 0x00};
    EXPECT_EQ(depacketizer.Feed(truncated, out), H264FeedStatus::Rejected);
    auto wrong_version = kf[0];
    wrong_version[0] = 0x40;
    EXPECT_EQ(depacketizer.Feed(wrong_version, out), H264FeedStatus::Rejected);
    {
        RtpHeader header;
        header.payload_type = 96;
        header.csrcs = {0x01020304};
        header.timestamp = kTs + 3000;
        header.ssrc = kSsrc;
        auto packet = serialize_rtp_header(header);
        packet.push_back(0x41);
        EXPECT_EQ(depacketizer.Feed(packet, out), H264FeedStatus::Rejected);
    }
    {
        RtpHeader header;
        header.payload_type = 96;
        header.has_extension = true;
        header.extension.profile = 0xBEDE;
        header.extension.payload = {0};
        header.timestamp = kTs + 3000;
        header.ssrc = kSsrc;
        auto packet = serialize_rtp_header(header);
        packet.push_back(0x41);
        EXPECT_EQ(depacketizer.Feed(packet, out), H264FeedStatus::Rejected);
    }
    {
        RtpHeader header;
        header.payload_type = 96;
        header.padding = true;
        header.timestamp = kTs + 3000;
        header.ssrc = kSsrc;
        auto packet = serialize_rtp_header(header);
        packet.push_back(0x41);
        EXPECT_EQ(depacketizer.Feed(packet, out), H264FeedStatus::Rejected);
    }
    const std::vector<std::uint8_t> payload = {0x65, 0x00};
    EXPECT_EQ(depacketizer.Feed(MakePacket(99, kTs + 3000, kSsrc, true, payload, 98), out),
              H264FeedStatus::Rejected);
    const std::vector<std::uint8_t> oversized(1500 - 12 + 1, 0x41);
    EXPECT_EQ(depacketizer.Feed(MakePacket(100, kTs + 3000, kSsrc, true, oversized), out),
              H264FeedStatus::Rejected);

    EXPECT_EQ(depacketizer.Stats().packets_rejected, 7u);
    EXPECT_EQ(depacketizer.Stats().access_units_dropped_incomplete, 0u);
    EXPECT_EQ(depacketizer.Stats().access_units_emitted, 1u);
    ASSERT_EQ(depacketizer.Feed(p[0], out), H264FeedStatus::AccessUnitReady);
    EXPECT_EQ(out.nalus[0], p_nalu);
    EXPECT_EQ(depacketizer.Stats().access_units_emitted, 2u);
}

TEST(RtpMediaH264Reject, InvalidOrUnsupportedPayloadsInvalidateAccessUnit) {
    constexpr std::uint32_t kSsrc = 0x44556677;
    const auto idr = MakeNalu(0x65, 8, 1);

    struct Case {
        std::vector<std::uint8_t> payload;
        bool unsupported;
    };
    const std::vector<Case> cases = {
        {{}, false},
        {{0xE5, 0x00}, false},
        {{0x60, 0x00}, false},
        {{0x78, 0x00}, true},
        {{0x79, 0x00}, true},
        {{0x7A, 0x00}, true},
        {{0x7E, 0x00}, true},
        {{0x7C, 0x85}, false},
        {{0x7C, 0xC5, 0x00}, false},
        {{0x7C, 0x98, 0x00}, false},
    };
    for (const auto& test_case : cases) {
        H264Depacketizer depacketizer;
        H264AccessUnit out;
        out.timestamp = 0xDEAD;
        const std::vector<std::uint8_t> first_payload = {0x41, 0x01};
        ASSERT_EQ(depacketizer.Feed(MakePacket(1, 100, kSsrc, false, first_payload), out),
                  H264FeedStatus::Ok);
        EXPECT_EQ(depacketizer.Feed(MakePacket(2, 100, kSsrc, true, test_case.payload), out),
                  H264FeedStatus::Rejected);
        EXPECT_EQ(out.timestamp, 0xDEADu);
        if (test_case.unsupported) {
            EXPECT_EQ(depacketizer.Stats().packets_unsupported, 1u);
        } else {
            EXPECT_EQ(depacketizer.Stats().packets_malformed, 1u);
        }
        EXPECT_EQ(depacketizer.Stats().access_units_dropped_incomplete, 1u);
        EXPECT_EQ(depacketizer.Stats().access_units_emitted, 0u);

        const std::vector<std::uint8_t> tail_payload = {0x41, 0x02};
        EXPECT_EQ(depacketizer.Feed(MakePacket(3, 100, kSsrc, true, tail_payload), out),
                  H264FeedStatus::Ok);
        EXPECT_EQ(depacketizer.Stats().access_units_emitted, 0u);

        H264PacketizerConfig kf_config;
        kf_config.ssrc = kSsrc;
        kf_config.initial_sequence_number = 10;
        H264Packetizer kf_packetizer(kf_config);
        std::vector<std::vector<std::uint8_t>> kf_packets;
        ASSERT_EQ(kf_packetizer.Packetize(Views({idr}), 200, kf_packets), H264PacketizeStatus::Ok);
        ASSERT_EQ(depacketizer.Feed(kf_packets[0], out), H264FeedStatus::AccessUnitReady);
        EXPECT_EQ(out.nalus[0], idr);
        EXPECT_EQ(depacketizer.Stats().access_units_emitted, 1u);
    }
}

TEST(RtpMediaH264Reject, FuAStructureErrorsDropAccessUnit) {
    constexpr std::uint32_t kSsrc = 0x55667788;
    {
        // 仅收到无起始的续片：等待起始分片，直到下一时间戳才作废并计入畸形。
        H264Depacketizer depacketizer;
        H264AccessUnit out;
        const std::vector<std::uint8_t> payload = {0x7C, 0x05, 0x11};
        EXPECT_EQ(depacketizer.Feed(MakePacket(1, 100, kSsrc, true, payload), out),
                  H264FeedStatus::Ok);
        EXPECT_EQ(depacketizer.Stats().packets_malformed, 0u);
        EXPECT_EQ(depacketizer.Stats().access_units_emitted, 0u);
        const std::vector<std::uint8_t> idr_payload = {0x65, 0x01};
        EXPECT_EQ(depacketizer.Feed(MakePacket(2, 200, kSsrc, true, idr_payload), out),
                  H264FeedStatus::AccessUnitReady);
        EXPECT_EQ(depacketizer.Stats().packets_malformed, 1u);
        EXPECT_EQ(depacketizer.Stats().access_units_dropped_incomplete, 1u);
        EXPECT_EQ(depacketizer.Stats().access_units_emitted, 1u);
    }
    {
        H264Depacketizer depacketizer;
        H264AccessUnit out;
        const std::vector<std::uint8_t> payload = {0x7C, 0x85, 0x11};
        EXPECT_EQ(depacketizer.Feed(MakePacket(1, 100, kSsrc, true, payload), out),
                  H264FeedStatus::Ok);
        EXPECT_EQ(depacketizer.Stats().packets_malformed, 1u);
        EXPECT_EQ(depacketizer.Stats().access_units_dropped_incomplete, 1u);
        EXPECT_EQ(depacketizer.Stats().access_units_emitted, 0u);
    }
    {
        H264Depacketizer depacketizer;
        H264AccessUnit out;
        const std::vector<std::uint8_t> start = {0x7C, 0x85, 0x11};
        const std::vector<std::uint8_t> mismatch = {0x7C, 0x41, 0x22};
        EXPECT_EQ(depacketizer.Feed(MakePacket(1, 100, kSsrc, false, start), out),
                  H264FeedStatus::Ok);
        EXPECT_EQ(depacketizer.Feed(MakePacket(2, 100, kSsrc, true, mismatch), out),
                  H264FeedStatus::Ok);
        EXPECT_EQ(depacketizer.Stats().packets_malformed, 1u);
        EXPECT_EQ(depacketizer.Stats().access_units_dropped_incomplete, 1u);
        EXPECT_EQ(depacketizer.Stats().access_units_emitted, 0u);
    }
}

TEST(RtpMediaH264Framing, SsrcChangeResetsAndRequiresKeyframe) {
    constexpr std::uint32_t kSsrcA = 0x11111111;
    constexpr std::uint32_t kSsrcB = 0x22222222;
    const auto idr_a = MakeNalu(0x65, 8, 1);
    const auto p_b = MakeNalu(0x41, 5, 2);
    const auto idr_b = MakeNalu(0x65, 9, 3);
    H264PacketizerConfig a_config;
    a_config.ssrc = kSsrcA;
    H264Packetizer a(a_config);
    H264PacketizerConfig b_config;
    b_config.ssrc = kSsrcB;
    H264Packetizer b(b_config);
    std::vector<std::vector<std::uint8_t>> idr_a_packets;
    std::vector<std::vector<std::uint8_t>> p_b_packets;
    std::vector<std::vector<std::uint8_t>> idr_b_packets;
    ASSERT_EQ(a.Packetize(Views({idr_a}), 100, idr_a_packets), H264PacketizeStatus::Ok);
    ASSERT_EQ(b.Packetize(Views({p_b}), 100, p_b_packets), H264PacketizeStatus::Ok);
    ASSERT_EQ(b.Packetize(Views({idr_b}), 4000, idr_b_packets), H264PacketizeStatus::Ok);

    H264Depacketizer depacketizer;
    H264AccessUnit out;
    ASSERT_EQ(depacketizer.Feed(idr_a_packets[0], out), H264FeedStatus::AccessUnitReady);
    EXPECT_EQ(out.ssrc, kSsrcA);
    EXPECT_EQ(depacketizer.Feed(p_b_packets[0], out), H264FeedStatus::Ok);
    EXPECT_EQ(depacketizer.Stats().ssrc_changes, 1u);
    EXPECT_EQ(depacketizer.Stats().access_units_dropped_non_keyframe, 1u);
    EXPECT_EQ(depacketizer.Stats().access_units_emitted, 1u);
    ASSERT_EQ(depacketizer.Feed(idr_b_packets[0], out), H264FeedStatus::AccessUnitReady);
    EXPECT_EQ(out.ssrc, kSsrcB);
    EXPECT_EQ(out.nalus[0], idr_b);
}

TEST(RtpMediaH264Reject, AccessUnitPacketCapDropsAndRequiresKeyframe) {
    constexpr std::uint32_t kSsrc = 0x66778899;
    H264Depacketizer depacketizer;
    H264AccessUnit out;
    const std::vector<std::uint8_t> payload = {0x41, 0x01};
    for (std::size_t i = 0; i < kMaxPacketsPerAccessUnit; ++i) {
        const auto packet = MakePacket(static_cast<std::uint16_t>(i), 100, kSsrc, false, payload);
        ASSERT_EQ(depacketizer.Feed(packet, out), H264FeedStatus::Ok);
    }
    EXPECT_EQ(depacketizer.Stats().access_units_emitted, 0u);
    const auto overflow =
        MakePacket(static_cast<std::uint16_t>(kMaxPacketsPerAccessUnit), 100, kSsrc, true, payload);
    EXPECT_EQ(depacketizer.Feed(overflow, out), H264FeedStatus::Rejected);
    EXPECT_EQ(depacketizer.Stats().access_units_dropped_incomplete, 1u);
    EXPECT_EQ(depacketizer.Stats().access_units_emitted, 0u);
}

TEST(RtpMediaAac, GoldenBytesClockAndRoundTrip) {
    constexpr std::uint32_t kSsrc = 0x11223344;
    constexpr std::uint16_t kSeq = 0x0102;
    const std::uint32_t ts1 = rtp_timestamp_from_micros(1'000'000, 48000);
    EXPECT_EQ(ts1, 48000u);
    EXPECT_EQ(kAacSamplesPerFrame, 1024u);
    const std::vector<std::uint8_t> au1 = {0x21, 0x10, 0x04, 0x60, 0x8C, 0x1C, 0x00};
    const std::vector<std::uint8_t> au2 = {0x55, 0x66, 0x77};

    AacPacketizerConfig config;
    config.ssrc = kSsrc;
    config.initial_sequence_number = kSeq;
    AacPacketizer packetizer(config);
    std::vector<std::uint8_t> packet;

    ASSERT_EQ(packetizer.Packetize(au1, ts1, packet), AacPacketizeStatus::Ok);
    std::vector<std::uint8_t> expected = MakeRtpHeader(97, kSeq, ts1, kSsrc);
    expected.insert(expected.end(), {0x00, 0x10, 0x00, static_cast<std::uint8_t>(au1.size() << 3)});
    expected.insert(expected.end(), au1.begin(), au1.end());
    EXPECT_EQ(packet, expected);
    EXPECT_EQ(packet.size(), 12u + 4u + au1.size());
    EXPECT_EQ(packetizer.next_sequence_number(), static_cast<std::uint16_t>(kSeq + 1));
    const std::vector<std::uint8_t> first_packet = packet;

    const std::uint32_t ts2 = ts1 + kAacSamplesPerFrame;
    ASSERT_EQ(packetizer.Packetize(au2, ts2, packet), AacPacketizeStatus::Ok);
    const auto parsed = parse_rtp_header(packet);
    ASSERT_TRUE(parsed.ok());
    EXPECT_EQ(parsed.header.payload_type, 97);
    EXPECT_FALSE(parsed.header.marker);
    EXPECT_EQ(parsed.header.sequence_number, static_cast<std::uint16_t>(kSeq + 1));
    EXPECT_EQ(parsed.header.timestamp, ts1 + 1024);
    EXPECT_EQ(parsed.header.ssrc, kSsrc);
    EXPECT_EQ(std::vector<std::uint8_t>(packet.begin() + 12, packet.begin() + 16),
              std::vector<std::uint8_t>({0x00, 0x10, 0x00, static_cast<std::uint8_t>(au2.size() << 3)}));

    AacDepacketizer depacketizer;
    AacAccessUnit out;
    ASSERT_EQ(depacketizer.Feed(first_packet, out), AacFeedStatus::AccessUnitReady);
    EXPECT_EQ(out.payload, au1);
    EXPECT_EQ(out.timestamp, ts1);
    EXPECT_EQ(out.ssrc, kSsrc);
    ASSERT_EQ(depacketizer.Feed(packet, out), AacFeedStatus::AccessUnitReady);
    EXPECT_EQ(out.payload, au2);
    EXPECT_EQ(out.timestamp, ts2);
    EXPECT_EQ(depacketizer.Stats().access_units_emitted, 2u);
    EXPECT_EQ(depacketizer.Stats().packets_lost, 0u);
}

TEST(RtpMediaAac, RejectsMalformedAndInvalidInputs) {
    constexpr std::uint32_t kSsrc = 0x0A0B0C0D;
    const std::vector<std::uint8_t> au = {0x21, 0x22, 0x23, 0x24};
    AacPacketizerConfig config;
    config.ssrc = kSsrc;
    config.initial_sequence_number = 0x0100;
    AacPacketizer packetizer(config);
    std::vector<std::uint8_t> p1;
    std::vector<std::uint8_t> p2;
    std::vector<std::uint8_t> p3;
    ASSERT_EQ(packetizer.Packetize(au, 48000, p1), AacPacketizeStatus::Ok);
    ASSERT_EQ(packetizer.Packetize(au, 48000 + 1024, p2), AacPacketizeStatus::Ok);

    AacDepacketizer depacketizer;
    AacAccessUnit out;
    ASSERT_EQ(depacketizer.Feed(p1, out), AacFeedStatus::AccessUnitReady);
    ASSERT_EQ(depacketizer.Feed(p2, out), AacFeedStatus::AccessUnitReady);

    const std::vector<std::uint8_t> good_payload = {0x00, 0x10, 0x00, 0x20, 0x01, 0x02, 0x03, 0x04};
    const std::vector<std::uint8_t> bad_len = {0x00, 0x08, 0x00, 0x20, 0x01, 0x02, 0x03, 0x04};
    const std::vector<std::uint8_t> bad_index = {0x00, 0x10, 0x00, 0x21, 0x01, 0x02, 0x03, 0x04};
    const std::vector<std::uint8_t> zero_size = {0x00, 0x10, 0x00, 0x00};
    const std::vector<std::uint8_t> mismatch = {0x00, 0x10, 0x00, 0x18, 0x01, 0x02, 0x03, 0x04};
    const std::vector<std::uint8_t> truncated = {0x00, 0x10, 0x00};
    const std::vector<std::pair<std::vector<std::uint8_t>, std::uint8_t>> cases = {
        {bad_len, 97},  {bad_index, 97}, {zero_size, 97},
        {mismatch, 97}, {truncated, 97}, {good_payload, 96},
    };
    std::uint16_t seq = 0x0103;
    for (const auto& test_case : cases) {
        const auto packet =
            MakePacket(seq++, 48000 + 2048, kSsrc, false, test_case.first, test_case.second);
        EXPECT_EQ(depacketizer.Feed(packet, out), AacFeedStatus::Rejected);
    }
    EXPECT_EQ(depacketizer.Stats().packets_rejected, cases.size());
    EXPECT_EQ(depacketizer.Stats().access_units_emitted, 2u);
    EXPECT_EQ(depacketizer.Stats().packets_lost, 0u);
    EXPECT_EQ(depacketizer.Stats().packets_duplicate, 0u);
    EXPECT_EQ(depacketizer.Stats().packets_late, 0u);

    ASSERT_EQ(packetizer.Packetize(au, 48000 + 2048, p3), AacPacketizeStatus::Ok);
    ASSERT_EQ(depacketizer.Feed(p3, out), AacFeedStatus::AccessUnitReady);
    EXPECT_EQ(out.payload, au);
    EXPECT_EQ(depacketizer.Stats().access_units_emitted, 3u);
    EXPECT_EQ(depacketizer.Stats().packets_lost, 0u);

    const auto marker_packet = MakePacket(0x0103, 48000 + 3072, kSsrc, true, good_payload, 97);
    ASSERT_EQ(depacketizer.Feed(marker_packet, out), AacFeedStatus::AccessUnitReady);
    EXPECT_EQ(out.payload, std::vector<std::uint8_t>({0x01, 0x02, 0x03, 0x04}));
    EXPECT_EQ(depacketizer.Stats().packets_lost, 0u);

    AacPacketizerConfig small_config;
    small_config.initial_sequence_number = 0xFFFF;
    AacPacketizer small(small_config);
    std::vector<std::uint8_t> out_packet;
    const std::vector<std::uint8_t> empty;
    EXPECT_EQ(small.Packetize(empty, 0, out_packet), AacPacketizeStatus::EmptyAccessUnit);
    EXPECT_TRUE(out_packet.empty());
    const std::vector<std::uint8_t> one_byte = {0x55};
    ASSERT_EQ(small.Packetize(one_byte, 0, out_packet), AacPacketizeStatus::Ok);
    EXPECT_EQ(small.next_sequence_number(), 0u);
    const std::vector<std::uint8_t> too_big_for_mtu(1200 - 12 - 4 + 1, 0x11);
    EXPECT_EQ(small.Packetize(too_big_for_mtu, 0, out_packet),
              AacPacketizeStatus::AccessUnitTooLarge);
    EXPECT_TRUE(out_packet.empty());
    EXPECT_EQ(small.next_sequence_number(), 0u);

    AacPacketizerConfig big_config;
    big_config.mtu = 12000;
    AacPacketizer big(big_config);
    const std::vector<std::uint8_t> max_au(8191, 0x22);
    ASSERT_EQ(big.Packetize(max_au, 0, out_packet), AacPacketizeStatus::Ok);
    EXPECT_EQ(out_packet.size(), 12u + 4u + 8191u);
    const std::vector<std::uint8_t> over_max_au(8192, 0x22);
    EXPECT_EQ(big.Packetize(over_max_au, 0, out_packet), AacPacketizeStatus::AccessUnitTooLarge);
    EXPECT_TRUE(out_packet.empty());

    AacPacketizerConfig bad_config;
    bad_config.mtu = 16;
    AacPacketizer bad(bad_config);
    EXPECT_EQ(bad.Packetize(one_byte, 0, out_packet), AacPacketizeStatus::InvalidConfig);
    EXPECT_TRUE(out_packet.empty());
    EXPECT_EQ(bad.next_sequence_number(), 0);
}

TEST(RtpMediaAac, DuplicateGapLateWrapAndSsrcChange) {
    constexpr std::uint32_t kSsrcA = 0x11112222;
    constexpr std::uint32_t kSsrcB = 0x33334444;
    const std::vector<std::uint8_t> au = {0x21, 0x22, 0x23};
    AacPacketizerConfig a_config;
    a_config.ssrc = kSsrcA;
    a_config.initial_sequence_number = 0xFFFE;
    AacPacketizer a(a_config);
    std::vector<std::vector<std::uint8_t>> packets(4);
    std::uint32_t ts = 1000;
    for (auto& packet : packets) {
        ASSERT_EQ(a.Packetize(au, ts, packet), AacPacketizeStatus::Ok);
        ts += kAacSamplesPerFrame;
    }
    EXPECT_EQ(parse_rtp_header(packets[0]).header.sequence_number, 0xFFFE);
    EXPECT_EQ(parse_rtp_header(packets[1]).header.sequence_number, 0xFFFF);
    EXPECT_EQ(parse_rtp_header(packets[2]).header.sequence_number, 0x0000);
    EXPECT_EQ(parse_rtp_header(packets[3]).header.sequence_number, 0x0001);

    AacDepacketizer depacketizer;
    AacAccessUnit out;
    ASSERT_EQ(depacketizer.Feed(packets[0], out), AacFeedStatus::AccessUnitReady);
    EXPECT_EQ(depacketizer.Feed(packets[0], out), AacFeedStatus::Ok);
    EXPECT_EQ(depacketizer.Stats().packets_duplicate, 1u);
    ASSERT_EQ(depacketizer.Feed(packets[2], out), AacFeedStatus::AccessUnitReady);
    EXPECT_EQ(out.timestamp, 1000 + 2 * kAacSamplesPerFrame);
    EXPECT_EQ(depacketizer.Stats().packets_lost, 1u);
    ASSERT_EQ(depacketizer.Feed(packets[3], out), AacFeedStatus::AccessUnitReady);
    EXPECT_EQ(depacketizer.Stats().packets_lost, 1u);
    EXPECT_EQ(depacketizer.Feed(packets[1], out), AacFeedStatus::Ok);
    EXPECT_EQ(depacketizer.Stats().packets_late, 1u);
    EXPECT_EQ(depacketizer.Stats().access_units_emitted, 3u);

    AacPacketizerConfig b_config;
    b_config.ssrc = kSsrcB;
    b_config.initial_sequence_number = 0x0001;
    AacPacketizer b(b_config);
    std::vector<std::uint8_t> b_packet;
    ASSERT_EQ(b.Packetize(au, 9000, b_packet), AacPacketizeStatus::Ok);
    ASSERT_EQ(depacketizer.Feed(b_packet, out), AacFeedStatus::AccessUnitReady);
    EXPECT_EQ(out.ssrc, kSsrcB);
    EXPECT_EQ(out.timestamp, 9000u);
    EXPECT_EQ(depacketizer.Stats().ssrc_changes, 1u);
}

TEST(RtpMediaH264Framing, PacketAndNaluSlotsSurviveSmallerAccessUnitAC156) {
    const auto sps = MakeNalu(0x67, 12, 1);
    const auto pps = MakeNalu(0x68, 7, 2);
    const auto idr = MakeNalu(0x65, 200, 3);
    const auto delta = MakeNalu(0x61, 16, 4);
    H264Packetizer encoder({12, 1, 64});
    H264Depacketizer decoder;
    H264AccessUnit out;
    std::vector<std::vector<std::uint8_t>> slots;
    std::size_t used = 0;
    std::size_t nalus = 0;
    ASSERT_EQ(encoder.Packetize(Views({sps, pps, idr}), 0, slots, used), H264PacketizeStatus::Ok);
    ASSERT_GT(used, 3u);
    for (std::size_t i = 0; i < used; ++i) decoder.Feed(slots[i], out, nalus);
    ASSERT_EQ(nalus, 3u);
    const auto* packet_slot = slots[3].data();
    const auto* nalu_slot = out.nalus[2].data();
    ASSERT_EQ(encoder.Packetize(Views({delta}), 3000, slots, used), H264PacketizeStatus::Ok);
    EXPECT_EQ(used, 1u);
    ASSERT_GT(slots.size(), 3u);
    EXPECT_EQ(slots[3].data(), packet_slot);
    ASSERT_EQ(decoder.Feed(slots[0], out, nalus), H264FeedStatus::AccessUnitReady);
    EXPECT_EQ(nalus, 1u);
    ASSERT_GE(out.nalus.size(), 3u);
    EXPECT_EQ(out.nalus[0], delta);
    EXPECT_EQ(out.nalus[2].data(), nalu_slot);
}
}  // namespace
