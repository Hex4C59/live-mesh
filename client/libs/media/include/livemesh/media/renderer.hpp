#pragma once

#include "livemesh/media/frame_pool.hpp"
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

struct RenderCounters {
    std::uint64_t presented = 0;
    std::uint64_t discarded = 0;  // accepted frames that were never presented
    std::chrono::steady_clock::time_point first_presentation{};
    // Valid when presented is nonzero; sampled when rendering completes, not on submission.
    std::chrono::steady_clock::time_point last_presentation{};
    std::int64_t last_pts_us = 0;
};

class IVideoRenderer {
public:
    virtual ~IVideoRenderer() = default;
    virtual MediaStatus Start() = 0;
    virtual void Render(const VideoFrame& frame, const PreviewStats& stats) = 0;

    // Consumes a frame acquired from pool, even if rejected. The caller must not
    // access or release it again. The pool must outlive the renderer. Returns
    // true when rendered or queued; a queued frame can be replaced before paint.
    virtual bool RenderPooled(VideoFrame* frame, FramePool<VideoFrame>& pool,
                              const PreviewStats& stats) {
        const auto release = [&pool](VideoFrame* owned) { pool.Release(owned); };
        const std::unique_ptr<VideoFrame, decltype(release)> owned(frame, release);
        if (!owned || IsClosed()) return false;
        Render(*owned, stats);
        return true;
    }

    virtual RenderCounters GetRenderCounters() const { return {}; }
    virtual bool IsClosed() const { return false; }
    virtual void Stop() = 0;
};

class HeadlessVideoRenderer final : public IVideoRenderer {
public:
    MediaStatus Start() override {
        std::lock_guard<std::mutex> lock(mu_);
        counters_ = {};
        closed_.store(false, std::memory_order_release);
        return MediaStatus::Ok();
    }

    void Render(const VideoFrame& frame, const PreviewStats& /*stats*/) override {
        const auto delay_ms = artificial_delay_ms_.load(std::memory_order_acquire);
        if (delay_ms > 0) {
            std::this_thread::sleep_for(std::chrono::milliseconds(delay_ms));
        }
        std::lock_guard<std::mutex> lock(mu_);
        if (IsClosed()) return;
        last_width_ = frame.width;
        last_height_ = frame.height;
        last_source_tag_ = frame.source_tag;
        last_non_zero_ = false;
        const std::size_t check_len = std::min<std::size_t>(frame.data.size(), 4096);
        for (std::size_t i = 0; i < check_len; ++i) {
            if (frame.data[i] != 0) {
                last_non_zero_ = true;
                break;
            }
        }
        counters_.last_presentation = std::chrono::steady_clock::now();
        counters_.last_pts_us = frame.pts_us;
        if (++counters_.presented == 1) counters_.first_presentation = counters_.last_presentation;
    }

    bool IsClosed() const override { return closed_.load(std::memory_order_acquire); }
    void Stop() override { closed_.store(true, std::memory_order_release); }

    void SetArtificialDelayMs(std::uint32_t delay_ms) {
        artificial_delay_ms_.store(delay_ms, std::memory_order_release);
    }

    RenderCounters GetRenderCounters() const override {
        std::lock_guard<std::mutex> lock(mu_);
        return counters_;
    }

    std::int64_t last_pts_us() const {
        std::lock_guard<std::mutex> lock(mu_);
        return counters_.last_pts_us;
    }

    std::string last_source_tag() const {
        std::lock_guard<std::mutex> lock(mu_);
        return last_source_tag_.data();
    }

    bool last_non_zero() const {
        std::lock_guard<std::mutex> lock(mu_);
        return last_non_zero_;
    }

private:
    mutable std::mutex mu_;
    RenderCounters counters_;
    std::uint32_t last_width_ = 0;
    std::uint32_t last_height_ = 0;
    std::array<char, 64> last_source_tag_{};
    bool last_non_zero_ = false;
    std::atomic<std::uint32_t> artificial_delay_ms_{0};
    std::atomic<bool> closed_{true};
};

std::unique_ptr<IVideoRenderer> CreateWin32PreviewRenderer(
    std::string title = "LiveMesh C2 Preview");

}  // namespace livemesh::media
