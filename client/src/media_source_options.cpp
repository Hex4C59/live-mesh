#include "media_source_options.hpp"

#include <charconv>

namespace livemesh {
namespace {
bool ParseIndex(std::string_view text, std::size_t& out) {
    if (text.empty()) return false;
    const auto end = text.data() + text.size();
    const auto [ptr, ec] = std::from_chars(text.data(), end, out);
    return ec == std::errc{} && ptr == end;
}
}  // namespace

media::MediaStatus MakeVideoSource(std::string_view spec, media::VideoSourceConfig config,
                                   std::unique_ptr<media::IVideoSource>& out) {
    out.reset();
    if (spec == "none") return media::MediaStatus::Ok();
    if (spec == "synthetic" || spec == "synthetic:motion") {
        config.motion_pattern = spec == "synthetic:motion";
        out = media::CreateSyntheticVideoSource(config);
        return media::MediaStatus::Ok();
    }
    if (spec == "camera") return media::CreateCameraVideoSource(0, config, out);
    if (spec.starts_with("camera:")) {
        std::size_t idx = 0;
        if (!ParseIndex(spec.substr(7), idx))
            return media::MediaStatus::Error(media::MediaErrorCode::kInvalidArgument, "invalid camera index");
        return media::CreateCameraVideoSource(idx, config, out);
    }
    return media::MediaStatus::Error(media::MediaErrorCode::kInvalidArgument,
                                     "unknown video source: " + std::string(spec));
}

media::MediaStatus MakeAudioSource(std::string_view spec, media::AudioSourceConfig config,
                                   std::unique_ptr<media::IAudioSource>& out) {
    out.reset();
    if (spec == "none") return media::MediaStatus::Ok();
    if (spec == "synthetic") {
        out = media::CreateSyntheticAudioSource(config);
        return media::MediaStatus::Ok();
    }
    if (spec == "mic") return media::CreateMicrophoneAudioSource(0, config, out);
    if (spec.starts_with("mic:")) {
        std::size_t idx = 0;
        if (!ParseIndex(spec.substr(4), idx))
            return media::MediaStatus::Error(media::MediaErrorCode::kInvalidArgument, "invalid mic index");
        return media::CreateMicrophoneAudioSource(idx, config, out);
    }
    return media::MediaStatus::Error(media::MediaErrorCode::kInvalidArgument,
                                     "unknown audio source: " + std::string(spec));
}
}  // namespace livemesh
