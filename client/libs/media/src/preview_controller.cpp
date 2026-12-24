#include "livemesh/media/preview_controller.hpp"

#include <chrono>
#include <thread>

namespace livemesh::media {

PreviewController::PreviewController(PreviewConfig config,
                                     std::unique_ptr<IVideoRenderer> renderer,
                                     std::unique_ptr<IAudioMonitor> monitor)
    : config_(config),
      renderer_(std::move(renderer)),
      monitor_(std::move(monitor)),
      video_pool_(config.video_pool_capacity,
                  [w = config.max_video_width, h = config.max_video_height](VideoFrame& f) {
                      f.data.reserve(static_cast<std::size_t>(w) * h * 4);
                  }),
      video_queue_(config.video_queue_capacity),
      audio_pool_(config.audio_pool_capacity,
                  [n = config.max_audio_samples](AudioBlock& b) { b.samples.reserve(n); }),
      audio_queue_(config.audio_queue_capacity),
      muted_(config.start_muted),
      monitor_enabled_(config.enable_audio_monitor) {}

PreviewController::~PreviewController() { Stop(); }

MediaStatus PreviewController::Start(std::unique_ptr<IVideoSource> video_source,
                                     std::unique_ptr<IAudioSource> audio_source) {
    Stop();
    std::lock_guard<std::mutex> lock(ctrl_mu_);

    if (!renderer_) {
        return MediaStatus::Error(MediaErrorCode::kInvalidArgument, "renderer is null");
    }

    clock_.Reset();
    started_at_ = std::chrono::steady_clock::now();
    video_captured_.store(0, std::memory_order_relaxed);
    video_rendered_.store(0, std::memory_order_relaxed);
    video_dropped_.store(0, std::memory_order_relaxed);
    audio_captured_.store(0, std::memory_order_relaxed);
    audio_consumed_.store(0, std::memory_order_relaxed);
    audio_dropped_.store(0, std::memory_order_relaxed);
    last_video_pts_us_.store(0, std::memory_order_relaxed);
    last_audio_pts_us_.store(0, std::memory_order_relaxed);
    audio_rms_.store(0.0f, std::memory_order_relaxed);
    audio_peak_.store(0.0f, std::memory_order_relaxed);

    const MediaStatus r_status = renderer_->Start();
    if (!r_status.ok()) {
        return r_status;
    }

    stop_consumers_.store(false, std::memory_order_release);
    video_consumer_thread_ = std::thread([this]() { VideoConsumerLoop(); });
    audio_consumer_thread_ = std::thread([this]() { AudioConsumerLoop(); });

    if (video_source) {
        const MediaStatus vs = video_source->Start(video_pool_, video_queue_, clock_,
                                                   video_captured_, video_dropped_);
        if (!vs.ok()) {
            stop_consumers_.store(true, std::memory_order_release);
            if (video_consumer_thread_.joinable()) video_consumer_thread_.join();
            if (audio_consumer_thread_.joinable()) audio_consumer_thread_.join();
            DrainVideoQueue();
            DrainAudioQueue();
            renderer_->Stop();
            return vs;
        }
        video_source_name_ = video_source->Name();
        video_source_ = std::move(video_source);
    } else {
        video_source_name_ = "none";
    }

    if (audio_source) {
        const MediaStatus as = audio_source->Start(audio_pool_, audio_queue_, clock_, muted_,
                                                   audio_captured_, audio_dropped_);
        if (!as.ok()) {
            if (video_source_) {
                video_source_->Stop();
                video_source_.reset();
            }
            stop_consumers_.store(true, std::memory_order_release);
            if (video_consumer_thread_.joinable()) video_consumer_thread_.join();
            if (audio_consumer_thread_.joinable()) audio_consumer_thread_.join();
            DrainVideoQueue();
            DrainAudioQueue();
            renderer_->Stop();
            return as;
        }
        audio_source_name_ = audio_source->Name();
        audio_source_ = std::move(audio_source);
    } else {
        audio_source_name_ = "none";
    }

    running_ = true;
    return MediaStatus::Ok();
}

void PreviewController::Stop() {
    std::lock_guard<std::mutex> lock(ctrl_mu_);

    // Stage 1: Stop producers first so no new frames enter queues or pools.
    if (video_source_) {
        video_source_->Stop();
        video_source_.reset();
    }
    if (audio_source_) {
        audio_source_->Stop();
        audio_source_.reset();
    }

    // Stage 2: Stop consumers and drain any remaining queued frames back to pools.
    stop_consumers_.store(true, std::memory_order_release);
    if (video_consumer_thread_.joinable()) {
        video_consumer_thread_.join();
    }
    if (audio_consumer_thread_.joinable()) {
        audio_consumer_thread_.join();
    }
    DrainVideoQueue();
    DrainAudioQueue();

    // Stage 3: Stop monitor and renderer.
    {
        std::lock_guard<std::mutex> mlock(monitor_mu_);
        if (monitor_ && monitor_started_.load(std::memory_order_acquire)) {
            monitor_->Stop();
            monitor_started_.store(false, std::memory_order_release);
        }
    }
    if (renderer_) {
        renderer_->Stop();
    }
    running_ = false;
}

bool PreviewController::IsRunning() const {
    std::lock_guard<std::mutex> lock(ctrl_mu_);
    return running_;
}

MediaStatus PreviewController::SwitchVideoSource(std::unique_ptr<IVideoSource> video_source) {
    std::lock_guard<std::mutex> lock(ctrl_mu_);
    if (!running_) {
        return MediaStatus::Error(MediaErrorCode::kInvalidArgument, "preview is not running");
    }

    if (video_source_) {
        video_source_->Stop();
        video_source_.reset();
    }
    DrainVideoQueue();

    if (!video_source) {
        video_source_name_ = "none";
        return MediaStatus::Ok();
    }

    const MediaStatus st = video_source->Start(video_pool_, video_queue_, clock_, video_captured_,
                                               video_dropped_);
    if (!st.ok()) {
        video_source_name_ = "none";
        return st;
    }
    video_source_name_ = video_source->Name();
    video_source_ = std::move(video_source);
    return MediaStatus::Ok();
}

MediaStatus PreviewController::SwitchAudioSource(std::unique_ptr<IAudioSource> audio_source) {
    std::lock_guard<std::mutex> lock(ctrl_mu_);
    if (!running_) {
        return MediaStatus::Error(MediaErrorCode::kInvalidArgument, "preview is not running");
    }

    if (audio_source_) {
        audio_source_->Stop();
        audio_source_.reset();
    }
    DrainAudioQueue();

    if (!audio_source) {
        audio_source_name_ = "none";
        audio_rms_.store(0.0f, std::memory_order_relaxed);
        audio_peak_.store(0.0f, std::memory_order_relaxed);
        return MediaStatus::Ok();
    }

    const MediaStatus st = audio_source->Start(audio_pool_, audio_queue_, clock_, muted_,
                                               audio_captured_, audio_dropped_);
    if (!st.ok()) {
        audio_source_name_ = "none";
        return st;
    }
    audio_source_name_ = audio_source->Name();
    audio_source_ = std::move(audio_source);
    return MediaStatus::Ok();
}

void PreviewController::SetMuted(bool muted) {
    muted_.store(muted, std::memory_order_release);
    if (muted) {
        audio_rms_.store(0.0f, std::memory_order_relaxed);
        audio_peak_.store(0.0f, std::memory_order_relaxed);
    }
}

bool PreviewController::IsMuted() const { return muted_.load(std::memory_order_acquire); }

MediaStatus PreviewController::SetMonitorEnabled(bool enabled) {
    monitor_enabled_.store(enabled, std::memory_order_release);
    if (!enabled) {
        std::lock_guard<std::mutex> mlock(monitor_mu_);
        if (monitor_ && monitor_started_.load(std::memory_order_acquire)) {
            monitor_->Stop();
            monitor_started_.store(false, std::memory_order_release);
        }
    }
    return MediaStatus::Ok();
}

bool PreviewController::IsMonitorEnabled() const {
    return monitor_enabled_.load(std::memory_order_acquire);
}

bool PreviewController::IsWindowClosed() const {
    return renderer_ ? renderer_->IsClosed() : false;
}

PreviewStats PreviewController::GetStats() const {
    PreviewStats s;
    {
        std::lock_guard<std::mutex> lock(ctrl_mu_);
        s.video_source = video_source_name_;
        s.audio_source = audio_source_name_;
        if (running_) {
            const double sec = std::chrono::duration<double>(
                                   std::chrono::steady_clock::now() - started_at_)
                                   .count();
            if (sec > 0.05) {
                s.video_capture_fps =
                    static_cast<double>(video_captured_.load(std::memory_order_relaxed)) / sec;
                s.video_render_fps =
                    static_cast<double>(video_rendered_.load(std::memory_order_relaxed)) / sec;
            }
        }
    }
    s.width = last_width_.load(std::memory_order_relaxed);
    s.height = last_height_.load(std::memory_order_relaxed);
    s.video_captured = video_captured_.load(std::memory_order_relaxed);
    s.video_rendered = video_rendered_.load(std::memory_order_relaxed);
    s.video_dropped = video_dropped_.load(std::memory_order_relaxed);
    s.audio_captured = audio_captured_.load(std::memory_order_relaxed);
    s.audio_consumed = audio_consumed_.load(std::memory_order_relaxed);
    s.audio_dropped = audio_dropped_.load(std::memory_order_relaxed);
    s.last_video_pts_us = last_video_pts_us_.load(std::memory_order_relaxed);
    s.last_audio_pts_us = last_audio_pts_us_.load(std::memory_order_relaxed);
    s.audio_rms = audio_rms_.load(std::memory_order_relaxed);
    s.audio_peak = audio_peak_.load(std::memory_order_relaxed);
    s.muted = muted_.load(std::memory_order_acquire);
    s.monitor_enabled = monitor_enabled_.load(std::memory_order_acquire);
    s.video_pool_in_use = video_pool_.in_use();
    s.audio_pool_in_use = audio_pool_.in_use();
    s.video_pool_misses = video_pool_.alloc_misses();
    s.audio_pool_misses = audio_pool_.alloc_misses();
    return s;
}

void PreviewController::VideoConsumerLoop() {
    while (!stop_consumers_.load(std::memory_order_acquire)) {
        VideoFrame* frame = nullptr;
        if (!video_queue_.TryPop(frame) || !frame) {
            std::this_thread::sleep_for(std::chrono::milliseconds(2));
            continue;
        }
        last_width_.store(frame->width, std::memory_order_relaxed);
        last_height_.store(frame->height, std::memory_order_relaxed);
        last_video_pts_us_.store(frame->pts_us, std::memory_order_relaxed);
        video_rendered_.fetch_add(1, std::memory_order_relaxed);

        // Snapshot minimal stats without taking ctrl_mu_ on every frame.
        PreviewStats snap;
        snap.video_source = frame->source_tag.data();
        snap.audio_source = muted_.load(std::memory_order_acquire) ? "audio" : "audio";
        snap.width = frame->width;
        snap.height = frame->height;
        snap.video_captured = video_captured_.load(std::memory_order_relaxed);
        snap.video_rendered = video_rendered_.load(std::memory_order_relaxed);
        snap.video_dropped = video_dropped_.load(std::memory_order_relaxed);
        snap.audio_rms = audio_rms_.load(std::memory_order_relaxed);
        snap.muted = muted_.load(std::memory_order_acquire);
        const double sec = std::chrono::duration<double>(
                               std::chrono::steady_clock::now() - started_at_)
                               .count();
        if (sec > 0.05) {
            snap.video_capture_fps = static_cast<double>(snap.video_captured) / sec;
            snap.video_render_fps = static_cast<double>(snap.video_rendered) / sec;
        }

        if (renderer_) {
            renderer_->Render(*frame, snap);
        }
        video_pool_.Release(frame);
    }
}

void PreviewController::AudioConsumerLoop() {
    while (!stop_consumers_.load(std::memory_order_acquire)) {
        AudioBlock* block = nullptr;
        if (!audio_queue_.TryPop(block) || !block) {
            std::this_thread::sleep_for(std::chrono::milliseconds(2));
            continue;
        }
        last_audio_pts_us_.store(block->pts_us, std::memory_order_relaxed);
        audio_rms_.store(block->muted ? 0.0f : block->rms, std::memory_order_relaxed);
        audio_peak_.store(block->muted ? 0.0f : block->peak, std::memory_order_relaxed);
        audio_consumed_.fetch_add(1, std::memory_order_relaxed);

        if (monitor_enabled_.load(std::memory_order_acquire)) {
            std::lock_guard<std::mutex> mlock(monitor_mu_);
            if (monitor_) {
                if (!monitor_started_.load(std::memory_order_acquire)) {
                    if (monitor_->Start(block->sample_rate, block->channels).ok()) {
                        monitor_started_.store(true, std::memory_order_release);
                    }
                }
                if (monitor_started_.load(std::memory_order_acquire)) {
                    monitor_->Write(*block);
                }
            }
        }
        audio_pool_.Release(block);
    }
}

void PreviewController::DrainVideoQueue() {
    VideoFrame* f = nullptr;
    while (video_queue_.TryPop(f)) {
        if (f) video_pool_.Release(f);
    }
}

void PreviewController::DrainAudioQueue() {
    AudioBlock* b = nullptr;
    while (audio_queue_.TryPop(b)) {
        if (b) audio_pool_.Release(b);
    }
}

}  // namespace livemesh::media
