#include <gtest/gtest.h>

#include "livemesh/protocol/rtp.hpp"

#include <cstdint>
#include <vector>

using livemesh::protocol::RtpHeader;
using livemesh::protocol::RtpHeaderExtension;
using livemesh::protocol::RtpStatus;
using livemesh::protocol::parse_rtp_header;
using livemesh::protocol::serialize_rtp_header;

namespace {

// 一个最小合法头：V=2, PT=96, seq=0x1234, ts=0xDEADBEEF, ssrc=0xCAFEBABE
const std::vector<std::uint8_t> kMinimalHeader = {
    0x80, 0x60, 0x12, 0x34, 0xDE, 0xAD, 0xBE, 0xEF, 0xCA, 0xFE, 0xBA, 0xBE,
};

}  // namespace

TEST(RtpHeaderParse, ParsesMinimalHeader) {
    const auto result = parse_rtp_header(kMinimalHeader);
    ASSERT_TRUE(result.ok());
    EXPECT_FALSE(result.header.padding);
    EXPECT_FALSE(result.header.marker);
    EXPECT_FALSE(result.header.has_extension);
    EXPECT_EQ(result.header.payload_type, 96);
    EXPECT_EQ(result.header.sequence_number, 0x1234);
    EXPECT_EQ(result.header.timestamp, 0xDEADBEEF);
    EXPECT_EQ(result.header.ssrc, 0xCAFEBABE);
    EXPECT_TRUE(result.header.csrcs.empty());
}

TEST(RtpHeaderParse, RejectsBufferShorterThanFixedHeader) {
    const std::vector<std::uint8_t> too_short = {0x80, 0x60, 0x12};
    const auto result = parse_rtp_header(too_short);
    EXPECT_EQ(result.status, RtpStatus::BufferTooShort);
}

TEST(RtpHeaderParse, RejectsWrongVersion) {
    std::vector<std::uint8_t> bad = kMinimalHeader;
    bad[0] = 0x40;  // V=1
    const auto result = parse_rtp_header(bad);
    EXPECT_EQ(result.status, RtpStatus::UnsupportedVersion);
}

TEST(RtpHeaderParse, ReadsMarkerAndPayloadType) {
    std::vector<std::uint8_t> data = kMinimalHeader;
    data[1] = 0xEF;  // M=1, PT=0x6F=111
    const auto result = parse_rtp_header(data);
    ASSERT_TRUE(result.ok());
    EXPECT_TRUE(result.header.marker);
    EXPECT_EQ(result.header.payload_type, 111);
}

TEST(RtpHeaderParse, ReadsCsrcList) {
    // CC=2，两个 CSRC 跟在固定头后
    std::vector<std::uint8_t> data = kMinimalHeader;
    data[0] = 0x82;
    const std::vector<std::uint8_t> two_csrcs = {0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x02};
    data.insert(data.end(), two_csrcs.begin(), two_csrcs.end());

    const auto result = parse_rtp_header(data);
    ASSERT_TRUE(result.ok());
    ASSERT_EQ(result.header.csrcs.size(), 2U);
    EXPECT_EQ(result.header.csrcs[0], 1U);
    EXPECT_EQ(result.header.csrcs[1], 2U);
}

TEST(RtpHeaderParse, RejectsTruncatedCsrcList) {
    std::vector<std::uint8_t> data = kMinimalHeader;
    data[0] = 0x82;  // 声明 2 个 CSRC，但只给 4 字节
    data.resize(data.size() + 4);
    const auto result = parse_rtp_header(data);
    EXPECT_EQ(result.status, RtpStatus::CsrcListTruncated);
}

TEST(RtpHeaderParse, RejectsTruncatedExtension) {
    std::vector<std::uint8_t> data = kMinimalHeader;
    data[0] = 0x90;  // X=1
    // 只放扩展前缀的一半
    data.push_back(0xBE);
    data.push_back(0xDE);
    const auto result = parse_rtp_header(data);
    EXPECT_EQ(result.status, RtpStatus::ExtensionTruncated);
}

TEST(RtpHeaderSerialize, RoundTripsMinimalHeader) {
    RtpHeader header;
    header.payload_type = 96;
    header.sequence_number = 0x1234;
    header.timestamp = 0xDEADBEEF;
    header.ssrc = 0xCAFEBABE;

    const auto bytes = serialize_rtp_header(header);
    EXPECT_EQ(bytes, kMinimalHeader);
}

TEST(RtpHeaderSerialize, RoundTripsFullHeader) {
    RtpHeader header;
    header.padding = true;
    header.marker = true;
    header.payload_type = 111;
    header.sequence_number = 0xFFFF;
    header.timestamp = 0x01020304;
    header.ssrc = 0xAABBCCDD;
    header.csrcs = {1, 2, 3};
    header.has_extension = true;
    header.extension.profile = 0xBEDE;
    header.extension.payload = {0xAA, 0xBB, 0xCC, 0xDD};

    const auto bytes = serialize_rtp_header(header);
    const auto parsed = parse_rtp_header(bytes);
    ASSERT_TRUE(parsed.ok());
    EXPECT_EQ(parsed.header, header);
}

TEST(RtpHeaderSerialize, PadsExtensionToWordBoundary) {
    RtpHeader header;
    header.payload_type = 96;
    header.has_extension = true;
    header.extension.profile = 0xBEDE;
    header.extension.payload = {0xAA};  // 1 字节，补齐到 4 字节

    const auto bytes = serialize_rtp_header(header);
    // 12 固定 + 4 扩展前缀 + 4 补齐 = 20
    EXPECT_EQ(bytes.size(), 20U);

    const auto parsed = parse_rtp_header(bytes);
    ASSERT_TRUE(parsed.ok());
    ASSERT_EQ(parsed.header.extension.payload.size(), 4U);
    EXPECT_EQ(parsed.header.extension.payload[0], 0xAA);
    EXPECT_EQ(parsed.header.extension.payload[1], 0x00);
    EXPECT_EQ(parsed.header.extension.payload[2], 0x00);
    EXPECT_EQ(parsed.header.extension.payload[3], 0x00);
}

TEST(RtpHeaderSerialize, CapsCsrcsAtFifteen) {
    RtpHeader header;
    header.ssrc = 1;
    header.csrcs.assign(20, 7);  // 超过 4 位 CC 上限

    const auto bytes = serialize_rtp_header(header);
    // 12 固定 + 15*4
    EXPECT_EQ(bytes.size(), 72U);
    EXPECT_EQ(bytes[0] & 0x0F, 15);
}
