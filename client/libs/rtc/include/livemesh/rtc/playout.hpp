#pragma once

#include "livemesh/media/sources.hpp"
#include "livemesh/rtc/transport.hpp"

#include <array>
#include <cstdint>
#include <optional>

namespace livemesh::rtc {

struct QualityWindow {
    std::array<std::uint32_t, 1001> histogram{};
    std::int64_t max_video_ms = 0, max_audio_ms = 0;
    std::optional<Clock::time_point> continuous, last_video, last_audio;
    void Audio(Clock::time_point now);
    void Video(Clock::time_point now, std::int64_t pts_us, std::optional<std::int64_t> playhead_us);
    void Tick(Clock::time_point now);
    void NextWindow();
};

// Single RTC worker. Queue takes ownership of a decoded AAC block. Keep only
// presentation stamps, not PCM, after the device has accepted the samples.
class AudioPlayout {
public:
    AudioPlayout(media::FramePool<media::AudioBlock>& pool, media::IAudioMonitor* device);
    ~AudioPlayout() { Reset(); }
    void Queue(media::AudioBlock* block);
    void Gap();
    bool Tick(Clock::time_point now);
    void Reset();
    std::optional<std::int64_t> cursor_us() const { return cursor_; }
    std::uint64_t played() const { return played_; }
    std::uint64_t concealed() const { return concealed_; }
    std::uint64_t dropped() const { return dropped_; }

private:
    struct Stamp {
        std::int64_t pts;
        bool silence;
    };
    void Advance(std::uint64_t frames, Clock::time_point now);
    media::FramePool<media::AudioBlock>& pool_;
    media::IAudioMonitor* device_;
    media::BoundedFrameQueue<media::AudioBlock> pending_{8};
    media::AudioBlock silence_;
    media::AudioBlock* current_ = nullptr;
    std::uint32_t offset_ = 0;
    bool filling_ = false;
    std::uint32_t consecutive_gaps_ = 0;
    std::array<Stamp, 10> stamps_{};
    std::uint64_t submitted_ = 0, consumed_ = 0;
    std::optional<std::int64_t> cursor_, next_pts_;
    Clock::time_point tick_{}, last_audio_{};
    std::int64_t fraction_ = 0;
    std::uint64_t played_ = 0, concealed_ = 0, dropped_ = 0;
};

}  // namespace livemesh::rtc
