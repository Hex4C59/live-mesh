#pragma once

#include "livemesh/media/types.hpp"

#include <atomic>
#include <chrono>
#include <cstdint>
#include <memory>
#include <mutex>
#include <string>
#include <thread>

namespace livemesh::media {

struct PreviewStats {
    std::string video_source;
    std::string audio_source;
    std::uint32_t width = 0;
    std::uint32_t height = 0;
    double video_capture_fps = 0.0;
    double video_render_fps = 0.0;
    std::uint64_t video_captured = 0;
    std::uint64_t video_rendered = 0;
    std::uint64_t video_dropped = 0;
    std::uint64_t audio_captured = 0;
    std::uint64_t audio_consumed = 0;
    std::uint64_t audio_dropped = 0;
    std::int64_t last_video_pts_us = 0;
    std::int64_t last_audio_pts_us = 0;
    float audio_rms = 0.0f;
    float audio_peak = 0.0f;
    bool muted = false;
    bool monitor_enabled = false;
    std::size_t video_pool_in_use = 0;
    std::size_t audio_pool_in_use = 0;
    std::uint64_t video_pool_misses = 0;
    std::uint64_t audio_pool_misses = 0;
};

class IVideoRenderer {
public:
    virtual ~IVideoRenderer() = default;
    virtual MediaStatus Start() = 0;
    virtual void Render(const VideoFrame& frame, const PreviewStats& stats) = 0;
    virtual bool IsClosed() const { return false; }
    virtual void Stop() = 0;
};

class HeadlessVideoRenderer final : public IVideoRenderer {
public:
    MediaStatus Start() override {
        closed_.store(false, std::memory_order_release);
        return MediaStatus::Ok();
    }

    void Render(const VideoFrame& frame, const PreviewStats& /*stats*/) override {
        const auto delay_ms = artificial_delay_ms_.load(std::memory_order_acquire);
        if (delay_ms > 0) {
            std::this_thread::sleep_for(std::chrono::milliseconds(delay_ms));
        }
        std::lock_guard<std::mutex> lock(mu_);
        ++rendered_count_;
        last_pts_us_ = frame.pts_us;
        last_width_ = frame.width;
        last_height_ = frame.height;
        last_source_tag_ = frame.source_tag.data();
        last_non_zero_ = false;
        const std::size_t check_len = std::min<std::size_t>(frame.data.size(), 4096);
        for (std::size_t i = 0; i < check_len; ++i) {
            if (frame.data[i] != 0) {
                last_non_zero_ = true;
                break;
            }
        }
    }

    void Stop() override { closed_.store(true, std::memory_order_release); }

    void SetArtificialDelayMs(std::uint32_t delay_ms) {
        artificial_delay_ms_.store(delay_ms, std::memory_order_release);
    }

    std::uint64_t rendered_count() const {
        std::lock_guard<std::mutex> lock(mu_);
        return rendered_count_;
    }

    std::int64_t last_pts_us() const {
        std::lock_guard<std::mutex> lock(mu_);
        return last_pts_us_;
    }

    std::string last_source_tag() const {
        std::lock_guard<std::mutex> lock(mu_);
        return last_source_tag_;
    }

    bool last_non_zero() const {
        std::lock_guard<std::mutex> lock(mu_);
        return last_non_zero_;
    }

private:
    mutable std::mutex mu_;
    std::uint64_t rendered_count_ = 0;
    std::int64_t last_pts_us_ = 0;
    std::uint32_t last_width_ = 0;
    std::uint32_t last_height_ = 0;
    std::string last_source_tag_;
    bool last_non_zero_ = false;
    std::atomic<std::uint32_t> artificial_delay_ms_{0};
    std::atomic<bool> closed_{false};
};

std::unique_ptr<IVideoRenderer> CreateWin32PreviewRenderer(
    std::string title = "LiveMesh C2 Preview");

}  // namespace livemesh::media
