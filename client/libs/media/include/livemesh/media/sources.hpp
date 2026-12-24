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
};

struct AudioSourceConfig {
    std::uint32_t sample_rate = 48000;
    std::uint32_t channels = 2;
    std::uint32_t block_ms = 20;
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
    virtual void Write(const AudioBlock& block) = 0;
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

std::unique_ptr<IAudioMonitor> CreateWasapiAudioMonitor();

}  // namespace livemesh::media
