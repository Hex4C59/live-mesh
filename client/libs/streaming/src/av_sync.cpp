#include "livemesh/streaming/av_sync.hpp"

#include <algorithm>
#include <limits>

namespace livemesh::streaming {

AvSyncEngine::AvSyncEngine() { Reset(); }

void AvSyncEngine::Reset() {
    start_tp_ = std::chrono::steady_clock::now();
    has_audio_clock_.store(false, std::memory_order_release);
    audio_pts_ms_.store(0, std::memory_order_relaxed);
    audio_wall_ms_.store(0, std::memory_order_relaxed);
    has_auth_clock_.store(false, std::memory_order_release);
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
    bool expected = false;
    if (has_auth_clock_.compare_exchange_strong(expected, true, std::memory_order_acq_rel)) {
        auth_granted_at_ms_.store(ElapsedMs(), std::memory_order_release);
    }
}

void AvSyncEngine::MarkAuthGrantedOffsetMs(std::int64_t offset_ms) {
    bool expected = false;
    if (has_auth_clock_.compare_exchange_strong(expected, true, std::memory_order_acq_rel)) {
        auth_granted_at_ms_.store(ElapsedMs() + offset_ms, std::memory_order_release);
    }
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

SyncDecision AvSyncEngine::DecideVideo(std::int64_t video_pts_ms, std::int64_t playhead_ms) {
    // Saturate an extreme difference instead of overflowing on mismatched epochs.
    constexpr auto lo = std::numeric_limits<std::int64_t>::min();
    constexpr auto hi = std::numeric_limits<std::int64_t>::max();
    const auto diff = playhead_ms > 0 && video_pts_ms < lo + playhead_ms ? lo :
                      playhead_ms < 0 && video_pts_ms > hi + playhead_ms ? hi :
                      video_pts_ms - playhead_ms;
    if (diff < kLateDropThresholdMs) return {SyncAction::kDropLate, 0, diff};
    if (diff > kEarlyThresholdMs) {
        return {SyncAction::kWait, std::min(diff - kEarlyThresholdMs, kMaxWaitMs), diff};
    }
    return {SyncAction::kRender, 0, diff};
}

SyncDecision AvSyncEngine::EvaluateVideo(std::int64_t video_pts_ms) {
    const auto decision = DecideVideo(video_pts_ms, MasterClockMs());
    last_offset_ms_.store(decision.offset_ms, std::memory_order_relaxed);
    if (decision.action == SyncAction::kDropLate) dropped_late_.fetch_add(1, std::memory_order_relaxed);
    return decision;
}

TimingMetrics AvSyncEngine::GetMetrics() const {
    TimingMetrics m;
    m.auth_granted_recorded = has_auth_clock_.load(std::memory_order_acquire);
    if (m.auth_granted_recorded) {
        m.auth_granted_at_ms = auth_granted_at_ms_.load(std::memory_order_acquire);
    }
    m.stream_ready_at_ms = stream_ready_at_ms_.load(std::memory_order_relaxed);
    m.first_frame_at_ms = first_frame_at_ms_.load(std::memory_order_relaxed);
    if (m.auth_granted_recorded) {
        if (m.stream_ready_at_ms >= 0) {
            m.auth_to_ready_ms = m.stream_ready_at_ms - m.auth_granted_at_ms;
        }
        if (m.first_frame_at_ms >= 0) {
            m.auth_to_first_frame_ms = m.first_frame_at_ms - m.auth_granted_at_ms;
        }
    }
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
