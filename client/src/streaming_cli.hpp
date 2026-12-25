#pragma once

#include <atomic>
#include <cstdint>
#include <string>

namespace livemesh {

struct PublishCliOptions {
    std::string rtmp_url;
    std::string video_spec = "synthetic";
    std::string audio_spec = "synthetic";
    std::uint32_t width = 640;
    std::uint32_t height = 360;
    std::uint32_t fps = 30;
    std::uint32_t bitrate_kbps = 1500;
    std::uint32_t gop_sec = 2;
    bool headless = false;
    bool muted = false;
    std::uint32_t duration_ms = 0;
    bool ignore_stdin = false;
};

struct PlayCliOptions {
    std::string http_flv_url;
    bool monitor = false;
    bool headless = false;
    std::uint32_t duration_ms = 0;
    // When set, workers do not read stdin (auto-bridge background mode uses session stdin).
    bool ignore_stdin = false;
    // Absolute steady_clock milliseconds when C1 authorization was granted (-1 = unobserved).
    std::int64_t auth_granted_steady_ms = -1;
};

int RunPublishStream(const PublishCliOptions& opts, std::atomic_bool& stop_flag);
int RunPlayStream(const PlayCliOptions& opts, std::atomic_bool& stop_flag);

}  // namespace livemesh
