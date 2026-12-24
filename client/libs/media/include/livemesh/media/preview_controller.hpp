#pragma once

#include "livemesh/media/frame_pool.hpp"
#include "livemesh/media/renderer.hpp"
#include "livemesh/media/sources.hpp"
#include "livemesh/media/types.hpp"

#include <atomic>
#include <cstddef>
#include <cstdint>
#include <memory>
#include <mutex>
#include <string>
#include <thread>

namespace livemesh::media {

struct PreviewConfig {
    std::size_t video_pool_capacity = 8;
    std::size_t video_queue_capacity = 4;
    std::size_t audio_pool_capacity = 16;
    std::size_t audio_queue_capacity = 8;
    std::uint32_t max_video_width = 1920;
    std::uint32_t max_video_height = 1080;
    std::size_t max_audio_samples = 9600;  // 48kHz * 2ch * 100ms
    bool enable_audio_monitor = false;
    bool start_muted = false;
};

class PreviewController {
public:
    PreviewController(PreviewConfig config,
                      std::unique_ptr<IVideoRenderer> renderer,
                      std::unique_ptr<IAudioMonitor> monitor = nullptr);
    ~PreviewController();

    PreviewController(const PreviewController&) = delete;
    PreviewController& operator=(const PreviewController&) = delete;

    MediaStatus Start(std::unique_ptr<IVideoSource> video_source,
                      std::unique_ptr<IAudioSource> audio_source);
    void Stop();
    bool IsRunning() const;

    MediaStatus SwitchVideoSource(std::unique_ptr<IVideoSource> video_source);
    MediaStatus SwitchAudioSource(std::unique_ptr<IAudioSource> audio_source);

    void SetMuted(bool muted);
    bool IsMuted() const;

    MediaStatus SetMonitorEnabled(bool enabled);
    bool IsMonitorEnabled() const;

    bool IsWindowClosed() const;
    PreviewStats GetStats() const;

private:
    void VideoConsumerLoop();
    void AudioConsumerLoop();
    void DrainVideoQueue();
    void DrainAudioQueue();

    PreviewConfig config_;
    std::unique_ptr<IVideoRenderer> renderer_;
    std::unique_ptr<IAudioMonitor> monitor_;

    FramePool<VideoFrame> video_pool_;
    BoundedFrameQueue<VideoFrame> video_queue_;
    FramePool<AudioBlock> audio_pool_;
    BoundedFrameQueue<AudioBlock> audio_queue_;
    MonotonicClock clock_;

    mutable std::mutex ctrl_mu_;
    std::unique_ptr<IVideoSource> video_source_;
    std::unique_ptr<IAudioSource> audio_source_;
    std::string video_source_name_;
    std::string audio_source_name_;
    bool running_ = false;
    std::chrono::steady_clock::time_point started_at_{};

    std::atomic<bool> stop_consumers_{true};
    std::thread video_consumer_thread_;
    std::thread audio_consumer_thread_;

    std::atomic<bool> muted_{false};
    std::atomic<bool> monitor_enabled_{false};
    std::atomic<bool> monitor_started_{false};
    std::mutex monitor_mu_;

    std::atomic<std::uint64_t> video_captured_{0};
    std::atomic<std::uint64_t> video_rendered_{0};
    std::atomic<std::uint64_t> video_dropped_{0};
    std::atomic<std::uint64_t> audio_captured_{0};
    std::atomic<std::uint64_t> audio_consumed_{0};
    std::atomic<std::uint64_t> audio_dropped_{0};
    std::atomic<std::int64_t> last_video_pts_us_{0};
    std::atomic<std::int64_t> last_audio_pts_us_{0};
    std::atomic<std::uint32_t> last_width_{0};
    std::atomic<std::uint32_t> last_height_{0};
    std::atomic<float> audio_rms_{0.0f};
    std::atomic<float> audio_peak_{0.0f};
};

}  // namespace livemesh::media
