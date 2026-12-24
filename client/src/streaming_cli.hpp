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
};

struct PlayCliOptions {
    std::string http_flv_url;
    bool monitor = false;
    bool headless = false;
    std::uint32_t duration_ms = 0;
};

int RunPublishStream(const PublishCliOptions& opts, std::atomic_bool& stop_flag);
int RunPlayStream(const PlayCliOptions& opts, std::atomic_bool& stop_flag);

}  // namespace livemesh
