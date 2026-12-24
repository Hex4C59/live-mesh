#pragma once

#include "livemesh/media/types.hpp"

#include <atomic>
#include <cstdint>
#include <memory>
#include <string>
#include <string_view>
#include <vector>

namespace livemesh::streaming {

struct RtmpUrl {
    std::string host;
    std::uint16_t port = 1935;
    std::string app;
    std::string stream;

    std::string tc_url() const {
        return "rtmp://" + host + ":" + std::to_string(port) + "/" + app;
    }
};

bool ParseRtmpUrl(std::string_view url, RtmpUrl& out, std::string& error);

struct RtmpPublisherStats {
    bool connected = false;
    std::uint64_t video_frames_sent = 0;
    std::uint64_t audio_frames_sent = 0;
    std::uint64_t bytes_sent = 0;
};

// Minimal Winsock2 RTMP publisher supporting C0/C1/C2 handshake, connect,
// createStream, publish, and FLV video/audio tag transmission.
class RtmpPublisher {
public:
    RtmpPublisher();
    ~RtmpPublisher();

    RtmpPublisher(const RtmpPublisher&) = delete;
    RtmpPublisher& operator=(const RtmpPublisher&) = delete;

    media::MediaStatus Connect(const std::string& rtmp_url);
    media::MediaStatus SendVideoPayload(std::uint32_t timestamp_ms,
                                        const std::vector<std::uint8_t>& flv_video_payload);
    media::MediaStatus SendAudioPayload(std::uint32_t timestamp_ms,
                                        const std::vector<std::uint8_t>& flv_audio_payload);
    void Close();

    bool IsConnected() const;
    RtmpPublisherStats GetStats() const;

private:
    struct Impl;
    std::unique_ptr<Impl> impl_;
};

}  // namespace livemesh::streaming
