#pragma once

#include <atomic>
#include <chrono>
#include <cstdint>

namespace livemesh::streaming {

enum class SyncAction : std::uint8_t {
    kRender = 0,
    kWait = 1,
    kDropLate = 2,
};

struct SyncDecision {
    SyncAction action = SyncAction::kRender;
    std::int64_t wait_ms = 0;
    std::int64_t offset_ms = 0;
};

struct TimingMetrics {
    std::int64_t auth_granted_at_ms = -1;
    std::int64_t stream_ready_at_ms = -1;
    std::int64_t first_frame_at_ms = -1;
    std::int64_t ttff_ms = -1;
    std::int64_t av_offset_ms = 0;
    std::uint64_t av_dropped_late = 0;
};

// Audio-clock master synchronization engine with monotonic clock fallback.
class AvSyncEngine {
public:
    static constexpr std::int64_t kEarlyThresholdMs = 40;
    static constexpr std::int64_t kLateDropThresholdMs = -80;
    static constexpr std::int64_t kMaxWaitMs = 100;

    AvSyncEngine();

    void Reset();
    void MarkAuthGranted();
    void MarkStreamReady();
    void MarkFirstFrameRendered();

    // Advances the audio master clock using decoded audio timestamp (ms).
    void UpdateAudioClockMs(std::int64_t audio_pts_ms);
    std::int64_t MasterClockMs() const;

    // Evaluates whether a video frame at `video_pts_ms` should render now, wait, or drop.
    SyncDecision EvaluateVideo(std::int64_t video_pts_ms);

    TimingMetrics GetMetrics() const;

private:
    std::int64_t ElapsedMs() const;

    std::chrono::steady_clock::time_point start_tp_;
    std::atomic<bool> has_audio_clock_{false};
    std::atomic<std::int64_t> audio_pts_ms_{0};
    std::atomic<std::int64_t> audio_wall_ms_{0};

    std::atomic<std::int64_t> auth_granted_at_ms_{-1};
    std::atomic<std::int64_t> stream_ready_at_ms_{-1};
    std::atomic<std::int64_t> first_frame_at_ms_{-1};
    std::atomic<std::int64_t> last_offset_ms_{0};
    std::atomic<std::uint64_t> dropped_late_{0};
};

}  // namespace livemesh::streaming
