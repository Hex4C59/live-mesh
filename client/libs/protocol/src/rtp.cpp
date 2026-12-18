#include "livemesh/protocol/rtp.hpp"

#include <algorithm>

namespace livemesh::protocol {
namespace {

// RTP 所有多字节字段都是网络字节序（大端）。
constexpr std::uint8_t read_u8(std::span<const std::uint8_t> data, std::size_t offset) {
    return data[offset];
}

std::uint16_t read_u16(std::span<const std::uint8_t> data, std::size_t offset) {
    return static_cast<std::uint16_t>(
        (static_cast<std::uint16_t>(data[offset]) << 8) |
        static_cast<std::uint16_t>(data[offset + 1]));
}

std::uint32_t read_u32(std::span<const std::uint8_t> data, std::size_t offset) {
    return (static_cast<std::uint32_t>(data[offset]) << 24) |
           (static_cast<std::uint32_t>(data[offset + 1]) << 16) |
           (static_cast<std::uint32_t>(data[offset + 2]) << 8) |
           static_cast<std::uint32_t>(data[offset + 3]);
}

void write_u16(std::vector<std::uint8_t>& out, std::size_t offset, std::uint16_t value) {
    out[offset] = static_cast<std::uint8_t>(value >> 8);
    out[offset + 1] = static_cast<std::uint8_t>(value & 0xFF);
}

void write_u32(std::vector<std::uint8_t>& out, std::size_t offset, std::uint32_t value) {
    out[offset] = static_cast<std::uint8_t>(value >> 24);
    out[offset + 1] = static_cast<std::uint8_t>((value >> 16) & 0xFF);
    out[offset + 2] = static_cast<std::uint8_t>((value >> 8) & 0xFF);
    out[offset + 3] = static_cast<std::uint8_t>(value & 0xFF);
}

// 扩展长度字段以 32 位字为单位，向上取整。
constexpr std::size_t ext_words(std::size_t byte_count) {
    return (byte_count + 3) / 4;
}

}  // namespace

RtpParseResult parse_rtp_header(std::span<const std::uint8_t> data) {
    if (data.size() < kRtpFixedHeaderSize) {
        return {RtpStatus::BufferTooShort, {}};
    }

    const std::uint8_t first = read_u8(data, 0);
    const std::uint8_t version = static_cast<std::uint8_t>(first >> 6);
    if (version != kRtpVersion) {
        return {RtpStatus::UnsupportedVersion, {}};
    }

    RtpHeader header;
    header.padding = (first & 0x20) != 0;
    header.has_extension = (first & 0x10) != 0;
    const std::size_t csrc_count = first & 0x0F;

    const std::uint8_t second = read_u8(data, 1);
    header.marker = (second & 0x80) != 0;
    header.payload_type = static_cast<std::uint8_t>(second & 0x7F);
    header.sequence_number = read_u16(data, 2);
    header.timestamp = read_u32(data, 4);
    header.ssrc = read_u32(data, 8);

    std::size_t offset = kRtpFixedHeaderSize;
    const std::size_t csrc_octets = csrc_count * 4;
    if (data.size() < offset + csrc_octets) {
        return {RtpStatus::CsrcListTruncated, {}};
    }
    header.csrcs.reserve(csrc_count);
    for (std::size_t i = 0; i < csrc_count; ++i) {
        header.csrcs.push_back(read_u32(data, offset));
        offset += 4;
    }

    if (header.has_extension) {
        if (data.size() < offset + kRtpExtensionPrefixSize) {
            return {RtpStatus::ExtensionTruncated, {}};
        }
        header.extension.profile = read_u16(data, offset);
        const std::size_t words = read_u16(data, offset + 2);
        const std::size_t payload_octets = words * 4;
        offset += kRtpExtensionPrefixSize;

        if (data.size() < offset + payload_octets) {
            return {RtpStatus::ExtensionTruncated, {}};
        }
        header.extension.payload.assign(data.begin() + static_cast<std::ptrdiff_t>(offset),
                                        data.begin() + static_cast<std::ptrdiff_t>(offset + payload_octets));
    }

    return {RtpStatus::Ok, std::move(header)};
}

std::vector<std::uint8_t> serialize_rtp_header(const RtpHeader& header) {
    // 前置条件：csrcs 不超过 15 个，CC 字段只有 4 位。
    const std::size_t csrc_count = std::min(header.csrcs.size(), kMaxCsrcCount);

    std::size_t ext_octets = 0;
    std::size_t ext_word_count = 0;
    if (header.has_extension) {
        ext_word_count = ext_words(header.extension.payload.size());
        ext_octets = kRtpExtensionPrefixSize + ext_word_count * 4;
    }

    const std::size_t total = kRtpFixedHeaderSize + csrc_count * 4 + ext_octets;
    std::vector<std::uint8_t> out(total, 0);

    std::uint8_t first = static_cast<std::uint8_t>(kRtpVersion << 6);
    if (header.padding) {
        first |= 0x20;
    }
    if (header.has_extension) {
        first |= 0x10;
    }
    first |= static_cast<std::uint8_t>(csrc_count);
    out[0] = first;

    std::uint8_t second = static_cast<std::uint8_t>(header.payload_type & 0x7F);
    if (header.marker) {
        second |= 0x80;
    }
    out[1] = second;

    write_u16(out, 2, header.sequence_number);
    write_u32(out, 4, header.timestamp);
    write_u32(out, 8, header.ssrc);

    std::size_t offset = kRtpFixedHeaderSize;
    for (std::size_t i = 0; i < csrc_count; ++i) {
        write_u32(out, offset, header.csrcs[i]);
        offset += 4;
    }

    if (header.has_extension) {
        write_u16(out, offset, header.extension.profile);
        write_u16(out, offset + 2, static_cast<std::uint16_t>(ext_word_count));
        offset += kRtpExtensionPrefixSize;
        std::copy(header.extension.payload.begin(), header.extension.payload.end(),
                  out.begin() + static_cast<std::ptrdiff_t>(offset));
    }

    return out;
}

}  // namespace livemesh::protocol
