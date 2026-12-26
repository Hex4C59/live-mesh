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
// 客户端 RTP 默认整包上限（含 12 字节头）与接收单包字节上限。
inline constexpr std::size_t kDefaultRtpMtuBytes = 1200;
inline constexpr std::size_t kMaxIncomingRtpPacketBytes = 1500;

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

// 序列化 RTP 头所需的字节数（CSRC 最多 15 个，扩展按 32 位字对齐）。
[[nodiscard]] std::size_t rtp_header_size(const RtpHeader& header) noexcept;

// 序列化 RTP 头到调用方缓冲区，返回写入字节数；out 不足时返回 0 且不写入。
[[nodiscard]] std::size_t serialize_rtp_header_into(const RtpHeader& header,
                                                    std::span<std::uint8_t> out) noexcept;

// 把微秒 PTS 换算为 RTP 时间戳：向下取整并按 2^32 回绕；clock_rate 为 0 时返回 0。
[[nodiscard]] std::uint32_t rtp_timestamp_from_micros(std::uint64_t micros,
                                                      std::uint32_t clock_rate) noexcept;

}  // namespace livemesh::protocol
