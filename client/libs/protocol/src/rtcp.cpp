#include "livemesh/protocol/rtcp.hpp"

#include <algorithm>
#include <bit>

namespace livemesh::protocol {
namespace {

constexpr std::uint8_t kSrType = 200;
constexpr std::uint8_t kRrType = 201;
constexpr std::uint8_t kNackType = 205;
constexpr std::uint8_t kPliType = 206;
constexpr std::size_t kSrSize = 28;
constexpr std::size_t kRrSize = 32;
constexpr std::size_t kFeedbackBaseSize = 12;
constexpr std::size_t kNackEntrySize = 4;
constexpr std::int32_t kSigned24Limit = 0x800000;

// Callers verify the full packet shape before accessing fields.
template <std::size_t Bytes>
std::uint32_t read_be(std::span<const std::uint8_t> data, std::size_t offset) noexcept {
    std::uint32_t value = 0;
    for (std::size_t i = 0; i < Bytes; ++i) value = (value << 8) | data[offset + i];
    return value;
}

template <std::size_t Bytes>
void write_be(std::span<std::uint8_t> out, std::size_t offset, std::uint32_t value) noexcept {
    for (std::size_t i = Bytes; i > 0; --i) {
        out[offset + i - 1] = static_cast<std::uint8_t>(value);
        value >>= 8;
    }
}

bool write_header(std::span<std::uint8_t> out, std::size_t size, std::uint8_t type,
                  std::uint8_t count, std::uint32_t sender_ssrc) noexcept {
    if (out.size() < size) return false;
    out[0] = static_cast<std::uint8_t>(0x80 | count);
    out[1] = type;
    write_be<2>(out, 2, static_cast<std::uint32_t>(size / 4 - 1));
    write_be<4>(out, 4, sender_ssrc);
    return true;
}

bool valid_nack(const RtcpNack& nack) noexcept {
    if (nack.entry_count == 0 || nack.entry_count > nack.entries.size()) return false;
    std::size_t total = nack.entry_count;
    for (std::size_t i = 0; i < nack.entry_count; ++i) total += std::popcount(nack.entries[i].blp);
    return total <= kRtcpMaxNackSequences;
}
}  // namespace

std::optional<RtcpPacket> parse_rtcp(std::span<const std::uint8_t> data) noexcept {
    if (data.size() < 4 || data.size() > kRtcpDatagramLimit || (data[0] & 0xe0) != 0x80 ||
        (read_be<2>(data, 2) + 1) * 4 != data.size()) return std::nullopt;
    const auto count = data[0] & 0x1f;
    if (data[1] == kSrType && count == 0 && data.size() == kSrSize) {
        const auto ntp = (static_cast<std::uint64_t>(read_be<4>(data, 8)) << 32) | read_be<4>(data, 12);
        return RtcpSenderReport{read_be<4>(data, 4), ntp, read_be<4>(data, 16), read_be<4>(data, 20),
                                read_be<4>(data, 24)};
    }
    if (data[1] == kRrType && count == 1 && data.size() == kRrSize) {
        auto loss = static_cast<std::int32_t>(read_be<3>(data, 13));
        if (loss >= kSigned24Limit) loss -= 2 * kSigned24Limit;
        return RtcpReceiverReport{read_be<4>(data, 4), read_be<4>(data, 8), data[12], loss,
                                  read_be<4>(data, 16), read_be<4>(data, 20), read_be<4>(data, 24),
                                  read_be<4>(data, 28)};
    }
    if (data[1] == kPliType && count == 1 && data.size() == kFeedbackBaseSize)
        return RtcpPli{read_be<4>(data, 4), read_be<4>(data, 8)};
    if (data[1] == kNackType && count == 1 && data.size() > kFeedbackBaseSize &&
        data.size() <= kFeedbackBaseSize + kNackEntrySize * kRtcpMaxNackEntries) {
        RtcpNack nack{read_be<4>(data, 4), read_be<4>(data, 8), {},
                      (data.size() - kFeedbackBaseSize) / kNackEntrySize};
        for (std::size_t i = 0; i < nack.entry_count; ++i) {
            const auto offset = kFeedbackBaseSize + kNackEntrySize * i;
            nack.entries[i] = {static_cast<std::uint16_t>(read_be<2>(data, offset)),
                               static_cast<std::uint16_t>(read_be<2>(data, offset + 2))};
        }
        if (valid_nack(nack)) return nack;
    }
    return std::nullopt;
}

std::size_t serialize_rtcp_into(const RtcpPacket& packet, std::span<std::uint8_t> out) noexcept {
    if (const auto* sr = std::get_if<RtcpSenderReport>(&packet)) {
        if (!write_header(out, kSrSize, kSrType, 0, sr->sender_ssrc)) return 0;
        write_be<4>(out, 8, static_cast<std::uint32_t>(sr->ntp_timestamp >> 32));
        write_be<4>(out, 12, static_cast<std::uint32_t>(sr->ntp_timestamp));
        write_be<4>(out, 16, sr->rtp_timestamp);
        write_be<4>(out, 20, sr->packet_count);
        write_be<4>(out, 24, sr->octet_count);
        return kSrSize;
    }
    if (const auto* rr = std::get_if<RtcpReceiverReport>(&packet)) {
        if (rr->cumulative_lost < -kSigned24Limit || rr->cumulative_lost >= kSigned24Limit ||
            !write_header(out, kRrSize, kRrType, 1, rr->sender_ssrc)) return 0;
        write_be<4>(out, 8, rr->media_ssrc);
        out[12] = rr->fraction_lost;
        write_be<3>(out, 13, static_cast<std::uint32_t>(rr->cumulative_lost));
        write_be<4>(out, 16, rr->extended_highest_sequence);
        write_be<4>(out, 20, rr->jitter);
        write_be<4>(out, 24, rr->lsr);
        write_be<4>(out, 28, rr->dlsr);
        return kRrSize;
    }
    if (const auto* pli = std::get_if<RtcpPli>(&packet)) {
        if (!write_header(out, kFeedbackBaseSize, kPliType, 1, pli->sender_ssrc)) return 0;
        write_be<4>(out, 8, pli->media_ssrc);
        return kFeedbackBaseSize;
    }
    if (const auto* nack = std::get_if<RtcpNack>(&packet)) {
        if (!valid_nack(*nack)) return 0;
        const auto size = kFeedbackBaseSize + kNackEntrySize * nack->entry_count;
        if (!write_header(out, size, kNackType, 1, nack->sender_ssrc)) return 0;
        write_be<4>(out, 8, nack->media_ssrc);
        for (std::size_t i = 0; i < nack->entry_count; ++i) {
            const auto offset = kFeedbackBaseSize + kNackEntrySize * i;
            write_be<2>(out, offset, nack->entries[i].pid);
            write_be<2>(out, offset + 2, nack->entries[i].blp);
        }
        return size;
    }
    return 0;
}

std::optional<RtcpNackSequences> expand_rtcp_nack(const RtcpNack& nack) noexcept {
    if (!valid_nack(nack)) return std::nullopt;
    RtcpNackSequences expanded;
    const auto append_unique = [&expanded](std::uint16_t sequence) {
        const auto seen = std::span(expanded.sequences).first(expanded.count);
        if (std::ranges::find(seen, sequence) == seen.end())
            expanded.sequences[expanded.count++] = sequence;
    };
    for (std::size_t i = 0; i < nack.entry_count; ++i) {
        const auto [pid, blp] = nack.entries[i];
        append_unique(pid);
        for (unsigned bit = 0; bit < 16; ++bit) {
            if (blp & (1u << bit)) append_unique(static_cast<std::uint16_t>(pid + bit + 1));
        }
    }
    return expanded;
}

}  // namespace livemesh::protocol
