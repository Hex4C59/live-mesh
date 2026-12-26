#pragma once

#include "livemesh/media/sources.hpp"
#include "livemesh/rtc/transport.hpp"

#include <functional>
#include <stop_token>
#include <string_view>

namespace livemesh::rtc {
inline constexpr std::uint32_t kMaxVideoWidth = 1920;
inline constexpr std::uint32_t kMaxVideoHeight = 1080;
inline constexpr std::uint32_t kAudioSampleRate = 48'000;
inline constexpr std::uint32_t kAudioChannels = 2;

// Device/codec selection is resolved by the application; no business credentials here.
struct PublishOptions {
    std::unique_ptr<media::IVideoSource> video;
    std::unique_ptr<media::IAudioSource> audio;
    std::uint32_t fps = 30, bitrate_kbps = 1500, gop_sec = 2;
    bool muted = false;
};
struct ListenOptions { bool headless = false, monitor = false; };

struct Stats {
    std::uint64_t sent_video = 0, sent_audio = 0;
    std::uint64_t rendered_video = 0, decoded_pcm = 0, non_silent_pcm = 0;
    std::uint64_t video_packets = 0, audio_packets = 0;
    std::uint64_t video_lost = 0, audio_lost = 0, local_drop = 0;
    std::size_t video_pool_in_use = 0, audio_pool_in_use = 0;
    double fps = 0;
    std::int64_t auth_to_udp_ms = -1, auth_to_frame_ms = -1, auth_to_pcm_ms = -1;
    std::int64_t auth_to_non_silent_pcm_ms = -1;
};
using Report = std::function<void(std::string_view status, const Stats&)>;

// Called on a single task worker. Owns the association and all codec instances until
// return; the report contains fixed status names and scalar metrics only.
void RunRtcPublish(Endpoint endpoint, PublishOptions options, Clock::time_point authorized,
                   std::stop_token stop, const Report& report);
void RunRtcListen(Endpoint endpoint, ListenOptions options, Clock::time_point authorized,
                  std::stop_token stop, const Report& report);
}  // namespace livemesh::rtc
