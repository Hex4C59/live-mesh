#pragma once

#include <algorithm>
#include <array>
#include <atomic>
#include <chrono>
#include <cstdint>
#include <cstring>
#include <string>
#include <string_view>
#include <vector>

namespace livemesh::media {

enum class PixelFormat : std::uint8_t {
    kBgra32 = 0,
};

enum class DeviceKind : std::uint8_t {
    kVideo = 0,
    kAudioCapture = 1,
};

struct DeviceInfo {
    std::string id;
    std::string name;
    DeviceKind kind = DeviceKind::kVideo;
    std::uint32_t default_width = 0;
    std::uint32_t default_height = 0;
    std::uint32_t default_fps = 0;
    std::uint32_t default_sample_rate = 0;
    std::uint32_t default_channels = 0;
};

enum class MediaErrorCode : std::uint8_t {
    kOk = 0,
    kInvalidArgument = 1,
    kDeviceNotFound = 2,
    kDeviceOpenFailed = 3,
    kUnsupportedFormat = 4,
    kPlatformError = 5,
};

inline const char* ErrorCodeName(MediaErrorCode code) {
    switch (code) {
        case MediaErrorCode::kOk:
            return "OK";
        case MediaErrorCode::kInvalidArgument:
            return "INVALID_ARGUMENT";
        case MediaErrorCode::kDeviceNotFound:
            return "DEVICE_NOT_FOUND";
        case MediaErrorCode::kDeviceOpenFailed:
            return "DEVICE_OPEN_FAILED";
        case MediaErrorCode::kUnsupportedFormat:
            return "UNSUPPORTED_FORMAT";
        case MediaErrorCode::kPlatformError:
            return "PLATFORM_ERROR";
    }
    return "UNKNOWN_ERROR";
}

struct MediaStatus {
    MediaErrorCode code = MediaErrorCode::kOk;
    std::string message;

    bool ok() const { return code == MediaErrorCode::kOk; }

    static MediaStatus Ok() { return {}; }
    static MediaStatus Error(MediaErrorCode c, std::string msg) {
        return MediaStatus{c, std::move(msg)};
    }
};

inline void CopySourceTag(std::array<char, 64>& dst, std::string_view src) {
    dst.fill('\0');
    const std::size_t n = std::min(src.size(), dst.size() - 1);
    if (n > 0) {
        std::memcpy(dst.data(), src.data(), n);
    }
}

struct VideoFrame {
    std::vector<std::uint8_t> data;
    std::uint32_t width = 0;
    std::uint32_t height = 0;
    std::uint32_t stride = 0;
    PixelFormat format = PixelFormat::kBgra32;
    std::int64_t pts_us = 0;
    std::uint64_t frame_seq = 0;
    std::array<char, 64> source_tag{};
};

struct AudioBlock {
    std::vector<float> samples;
    std::uint32_t sample_rate = 48000;
    std::uint32_t channels = 2;
    std::uint32_t frame_count = 0;
    std::int64_t pts_us = 0;
    std::uint64_t block_seq = 0;
    float rms = 0.0f;
    float peak = 0.0f;
    bool muted = false;
    std::array<char, 64> source_tag{};
};

class MonotonicClock {
public:
    MonotonicClock() : epoch_(std::chrono::steady_clock::now()) {}

    void Reset() {
        epoch_ = std::chrono::steady_clock::now();
        last_video_pts_us_.store(0, std::memory_order_relaxed);
        last_audio_pts_us_.store(0, std::memory_order_relaxed);
    }

    std::int64_t NowUs() const {
        const auto elapsed = std::chrono::steady_clock::now() - epoch_;
        return std::chrono::duration_cast<std::chrono::microseconds>(elapsed).count();
    }

    std::int64_t NextVideoPtsUs() { return Advance(last_video_pts_us_); }
    std::int64_t NextAudioPtsUs() { return Advance(last_audio_pts_us_); }

private:
    std::int64_t Advance(std::atomic<std::int64_t>& last_pts) {
        const std::int64_t raw = NowUs();
        std::int64_t prev = last_pts.load(std::memory_order_relaxed);
        while (true) {
            const std::int64_t next = (raw > prev) ? raw : (prev + 1);
            if (last_pts.compare_exchange_weak(
                    prev, next, std::memory_order_acq_rel, std::memory_order_relaxed)) {
                return next;
            }
        }
    }

    std::chrono::steady_clock::time_point epoch_;
    std::atomic<std::int64_t> last_video_pts_us_{0};
    std::atomic<std::int64_t> last_audio_pts_us_{0};
};

}  // namespace livemesh::media
