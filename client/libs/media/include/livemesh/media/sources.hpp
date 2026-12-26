#pragma once

#include "livemesh/media/frame_pool.hpp"
#include "livemesh/media/types.hpp"

#include <atomic>
#include <cstddef>
#include <cstdint>
#include <memory>
#include <string>
#include <vector>

namespace livemesh::media {

struct VideoSourceConfig {
    std::uint32_t width = 640;
    std::uint32_t height = 360;
    std::uint32_t fps = 30;
    // Optional constraints on negotiated camera output; 0 means no limit.
    std::uint32_t max_width = 0;
    std::uint32_t max_height = 0;
    bool require_even_dimensions = false;
    bool motion_pattern = false;  // Opt-in moving texture for real rate-control measurements.

    constexpr bool AcceptsCameraDimensions(std::uint32_t actual_width,
                                           std::uint32_t actual_height) const {
        return actual_width != 0 && actual_height != 0 &&
               (max_width == 0 || actual_width <= max_width) &&
               (max_height == 0 || actual_height <= max_height) &&
               (!require_even_dimensions || ((actual_width | actual_height) & 1U) == 0);
    }
};

struct AudioSourceConfig {
    std::uint32_t sample_rate = 48000;
    std::uint32_t channels = 2;
    std::uint32_t block_ms = 20;
    // Microphones otherwise keep the endpoint mix format. When enabled, WASAPI
    // converts the stream to this rate and channel count in shared mode.
    bool use_requested_format = false;
};

class IVideoSource {
public:
    virtual ~IVideoSource() = default;
    virtual std::string Name() const = 0;
    virtual MediaStatus Start(FramePool<VideoFrame>& pool,
                              BoundedFrameQueue<VideoFrame>& queue,
                              MonotonicClock& clock,
                              std::atomic<std::uint64_t>& captured_count,
                              std::atomic<std::uint64_t>& dropped_count) = 0;
    virtual void Stop() = 0;
};

class IAudioSource {
public:
    virtual ~IAudioSource() = default;
    virtual std::string Name() const = 0;
    virtual MediaStatus Start(FramePool<AudioBlock>& pool,
                              BoundedFrameQueue<AudioBlock>& queue,
                              MonotonicClock& clock,
                              std::atomic<bool>& muted,
                              std::atomic<std::uint64_t>& captured_count,
                              std::atomic<std::uint64_t>& dropped_count) = 0;
    virtual void Stop() = 0;
};

class IAudioMonitor {
public:
    virtual ~IAudioMonitor() = default;
    virtual MediaStatus Start(std::uint32_t sample_rate, std::uint32_t channels) = 0;
    // C2/C3 best-effort write, discarding any unsubmitted remainder.
    void Write(const AudioBlock& block) {
        std::uint32_t ignored = 0;
        (void)WriteFrames(block, 0, ignored);
    }
    // Submit a prefix starting at frame_offset (interleaved frame, not sample).
    // An unavailable device is an error; a full device succeeds with written=0.
    virtual MediaStatus WriteFrames(const AudioBlock& block, std::uint32_t frame_offset,
                                    std::uint32_t& written) = 0;
    virtual MediaStatus GetPaddingFrames(std::uint32_t& frames) = 0;
    virtual std::uint32_t buffer_capacity_frames() const = 0;
    virtual void Stop() = 0;
};

std::vector<DeviceInfo> EnumerateVideoDevices();
std::vector<DeviceInfo> EnumerateAudioCaptureDevices();

std::unique_ptr<IVideoSource> CreateSyntheticVideoSource(VideoSourceConfig cfg = {});
std::unique_ptr<IAudioSource> CreateSyntheticAudioSource(AudioSourceConfig cfg = {});

MediaStatus CreateCameraVideoSource(std::size_t device_index,
                                    VideoSourceConfig cfg,
                                    std::unique_ptr<IVideoSource>& out);

MediaStatus CreateMicrophoneAudioSource(std::size_t device_index,
                                        AudioSourceConfig cfg,
                                        std::unique_ptr<IAudioSource>& out);

// With use_input_format, Start requests that rate/channel count and WASAPI
// converts matching input blocks to the endpoint mix format. Otherwise the
// existing endpoint-mix path is used. Use Start/Write/Stop on the same thread.
std::unique_ptr<IAudioMonitor> CreateWasapiAudioMonitor(bool use_input_format = false);

}  // namespace livemesh::media
