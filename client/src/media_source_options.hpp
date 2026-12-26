#pragma once

#include "livemesh/media/sources.hpp"

#include <string_view>

namespace livemesh {

media::MediaStatus MakeVideoSource(std::string_view spec, media::VideoSourceConfig config,
                                   std::unique_ptr<media::IVideoSource>& out);
media::MediaStatus MakeAudioSource(std::string_view spec, media::AudioSourceConfig config,
                                   std::unique_ptr<media::IAudioSource>& out);

}  // namespace livemesh
