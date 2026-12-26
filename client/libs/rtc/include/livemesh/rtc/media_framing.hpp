#pragma once

#include "livemesh/protocol/h264_rtp.hpp"

#include <cstdint>
#include <span>
#include <vector>

namespace livemesh::rtc {
using Bytes = std::span<const std::uint8_t>;

class VideoRtpOutput {
public:
    VideoRtpOutput(std::uint32_t ssrc, std::uint16_t sequence);
    // The MF encoder exposes four-byte-length AVCC and out-of-band AVC configuration.
    // The returned packet views remain valid until the next call.
    std::span<const std::vector<std::uint8_t>> Packetize(Bytes avcc, Bytes config, std::int64_t pts_us);

private:
    protocol::H264Packetizer packetizer_;
    std::vector<Bytes> nalus_;
    std::vector<std::vector<std::uint8_t>> packets_;
};

// Rebase each independent RTP clock to zero and unwrap timestamps at 2^32.
class RtpTime {
public:
    explicit RtpTime(std::uint32_t rate) : rate_(rate) {}
    std::int64_t Update(std::uint32_t timestamp, std::uint32_t ssrc);

private:
    std::uint32_t rate_;
    bool started_ = false;
    std::uint32_t last_ = 0, ssrc_ = 0;
    std::uint64_t elapsed_ = 0;
};

class AacRtpTime {
public:
    std::uint32_t Next(std::int64_t first_pts_us);
private:
    bool started_ = false;
    std::uint32_t next_ = 0;
};
}  // namespace livemesh::rtc
