#pragma once

#include <cstddef>
#include <cstdint>
#include <span>
#include <vector>

namespace livemesh::protocol {

// RFC 3550 §5.1
inline constexpr std::uint8_t kRtpVersion = 2;
inline constexpr std::size_t kRtpFixedHeaderSize = 12;
inline constexpr std::size_t kRtpExtensionPrefixSize = 4;
inline constexpr std::size_t kMaxCsrcCount = 15;

// 头扩展：profile 2 字节 + 以 32 位字为单位的 payload。
struct RtpHeaderExtension {
    std::uint16_t profile = 0;
    std::vector<std::uint8_t> payload;

    friend bool operator==(const RtpHeaderExtension&, const RtpHeaderExtension&) = default;
};

// 只描述 RTP 头，不持有载荷。载荷由调用方按自身 slice 处理，避免整帧拷贝。
struct RtpHeader {
    bool padding = false;
    bool marker = false;
    std::uint8_t payload_type = 0;
    std::uint16_t sequence_number = 0;
    std::uint32_t timestamp = 0;
    std::uint32_t ssrc = 0;
    std::vector<std::uint32_t> csrcs;
    bool has_extension = false;
    RtpHeaderExtension extension;

    friend bool operator==(const RtpHeader&, const RtpHeader&) = default;
};

enum class RtpStatus {
    Ok,
    BufferTooShort,
    UnsupportedVersion,
    CsrcListTruncated,
    ExtensionTruncated,
};

struct RtpParseResult {
    RtpStatus status = RtpStatus::BufferTooShort;
    RtpHeader header;

    [[nodiscard]] bool ok() const noexcept { return status == RtpStatus::Ok; }
};

// 解析 RTP 头。成功时 status 为 Ok，失败时 header 内容无意义。
[[nodiscard]] RtpParseResult parse_rtp_header(std::span<const std::uint8_t> data);

// 序列化 RTP 头。扩展 payload 若不足 4 字节对齐，用 0 补齐。
[[nodiscard]] std::vector<std::uint8_t> serialize_rtp_header(const RtpHeader& header);

}  // namespace livemesh::protocol
