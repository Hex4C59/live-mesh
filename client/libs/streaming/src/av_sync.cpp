#include "livemesh/streaming/av_sync.hpp"

#include <algorithm>

namespace livemesh::streaming {

AvSyncEngine::AvSyncEngine() { Reset(); }

void AvSyncEngine::Reset() {
    start_tp_ = std::chrono::steady_clock::now();
    has_audio_clock_.store(false, std::memory_order_release);
    audio_pts_ms_.store(0, std::memory_order_relaxed);
    audio_wall_ms_.store(0, std::memory_order_relaxed);
    auth_granted_at_ms_.store(-1, std::memory_order_relaxed);
    stream_ready_at_ms_.store(-1, std::memory_order_relaxed);
    first_frame_at_ms_.store(-1, std::memory_order_relaxed);
    last_offset_ms_.store(0, std::memory_order_relaxed);
    dropped_late_.store(0, std::memory_order_relaxed);
}

std::int64_t AvSyncEngine::ElapsedMs() const {
    return std::chrono::duration_cast<std::chrono::milliseconds>(
               std::chrono::steady_clock::now() - start_tp_)
        .count();
}

void AvSyncEngine::MarkAuthGranted() {
    std::int64_t expected = -1;
    auth_granted_at_ms_.compare_exchange_strong(expected, ElapsedMs(),
                                                  std::memory_order_acq_rel);
}

void AvSyncEngine::MarkStreamReady() {
    std::int64_t expected = -1;
    stream_ready_at_ms_.compare_exchange_strong(expected, ElapsedMs(),
                                                  std::memory_order_acq_rel);
}

void AvSyncEngine::MarkFirstFrameRendered() {
    std::int64_t expected = -1;
    first_frame_at_ms_.compare_exchange_strong(expected, ElapsedMs(),
                                                 std::memory_order_acq_rel);
}

void AvSyncEngine::UpdateAudioClockMs(std::int64_t audio_pts_ms) {
    audio_pts_ms_.store(audio_pts_ms, std::memory_order_relaxed);
    audio_wall_ms_.store(ElapsedMs(), std::memory_order_relaxed);
    has_audio_clock_.store(true, std::memory_order_release);
}

std::int64_t AvSyncEngine::MasterClockMs() const {
    if (has_audio_clock_.load(std::memory_order_acquire)) {
        const std::int64_t base_pts = audio_pts_ms_.load(std::memory_order_relaxed);
        const std::int64_t base_wall = audio_wall_ms_.load(std::memory_order_relaxed);
        return base_pts + std::max<std::int64_t>(0, ElapsedMs() - base_wall);
    }
    return ElapsedMs();
}

SyncDecision AvSyncEngine::EvaluateVideo(std::int64_t video_pts_ms) {
    SyncDecision d;
    const std::int64_t master = MasterClockMs();
    const std::int64_t diff = video_pts_ms - master;
    d.offset_ms = diff;
    last_offset_ms_.store(diff, std::memory_order_relaxed);

    if (diff < kLateDropThresholdMs) {
        dropped_late_.fetch_add(1, std::memory_order_relaxed);
        d.action = SyncAction::kDropLate;
        d.wait_ms = 0;
        return d;
    }
    if (diff > kEarlyThresholdMs) {
        d.action = SyncAction::kWait;
        d.wait_ms = std::min<std::int64_t>(diff - kEarlyThresholdMs, kMaxWaitMs);
        return d;
    }
    d.action = SyncAction::kRender;
    d.wait_ms = 0;
    return d;
}

TimingMetrics AvSyncEngine::GetMetrics() const {
    TimingMetrics m;
    m.auth_granted_at_ms = auth_granted_at_ms_.load(std::memory_order_relaxed);
    m.stream_ready_at_ms = stream_ready_at_ms_.load(std::memory_order_relaxed);
    m.first_frame_at_ms = first_frame_at_ms_.load(std::memory_order_relaxed);
    if (m.first_frame_at_ms >= 0) {
        m.ttff_ms = (m.stream_ready_at_ms >= 0)
                        ? std::max<std::int64_t>(0, m.first_frame_at_ms - m.stream_ready_at_ms)
                        : m.first_frame_at_ms;
    }
    m.av_offset_ms = last_offset_ms_.load(std::memory_order_relaxed);
    m.av_dropped_late = dropped_late_.load(std::memory_order_relaxed);
    return m;
}

}  // namespace livemesh::streaming
