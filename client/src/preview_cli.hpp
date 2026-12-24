#pragma once

#include <atomic>
#include <cstdint>
#include <string>

namespace livemesh {

struct PreviewCliOptions {
    std::string video_spec = "synthetic";  // synthetic | camera | camera:<idx> | none
    std::string audio_spec = "synthetic";  // synthetic | mic | mic:<idx> | none
    bool monitor = false;
    bool muted = false;
    bool headless = false;
    bool list_devices_only = false;
    std::uint32_t duration_ms = 0;  // 0 = interactive until quit/Ctrl+C/window close
};

int RunLocalPreview(const PreviewCliOptions& opts, std::atomic_bool& stop_flag);

}  // namespace livemesh
