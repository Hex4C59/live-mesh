#pragma once

#include "livemesh/media/types.hpp"

#include <cstdint>
#include <functional>
#include <memory>
#include <span>
#include <vector>

namespace livemesh::media {
template <typename T>
class FramePool;
}

namespace livemesh::streaming {

// Callbacks run synchronously and must not re-enter the same codec. Encoded
// byte views are borrowed until return; all callback timestamps are in µs.
// Pooled decode callbacks take ownership of each delivered slot.
using EncodedVideoSink = std::function<void(std::span<const std::uint8_t>, std::int64_t, bool)>;
using EncodedAudioSink = std::function<void(std::span<const std::uint8_t>, std::int64_t)>;
using DecodedVideoSink = std::function<void(media::VideoFrame*)>;
using DecodedAudioSink = std::function<void(media::AudioBlock*)>;

struct EncodedVideoPacket {
    std::vector<std::uint8_t> avcc_data;
    std::int64_t pts_ms = 0;
    std::int64_t dts_ms = 0;
    bool is_keyframe = false;
};

struct EncodedAudioPacket {
    std::vector<std::uint8_t> aac_data;
    std::int64_t pts_ms = 0;
};

struct H264EncoderConfig {
    std::uint32_t width = 640;
    std::uint32_t height = 360;
    std::uint32_t fps = 30;
    std::uint32_t bitrate_kbps = 1500;
    std::uint32_t gop_sec = 2;
};

struct AacEncoderConfig {
    std::uint32_t sample_rate = 48000;
    std::uint32_t channels = 2;
    std::uint32_t bitrate_kbps = 96;
};

class H264Encoder {
public:
    H264Encoder();
    ~H264Encoder();

    H264Encoder(const H264Encoder&) = delete;
    H264Encoder& operator=(const H264Encoder&) = delete;

    media::MediaStatus Open(const H264EncoderConfig& cfg);
    // Owner-thread controls. An unchanged value is a no-op; implementations that
    // explicitly lack runtime bitrate control can reopen with the same video format.
    media::MediaStatus SetBitrateKbps(std::uint32_t bitrate_kbps);
    std::uint32_t applied_bitrate_kbps() const;
    // Coalesces requests before the next valid input. Output keyframe is based on NAL type 5.
    void RequestIdr();
    media::MediaStatus EncodeBgra32(const media::VideoFrame& frame,
                                    std::vector<EncodedVideoPacket>& out_packets);
    // Each AVCC access unit excludes SPS/PPS (see avc_config_record()).
    media::MediaStatus EncodeBgra32To(const media::VideoFrame& frame, const EncodedVideoSink& sink);
    media::MediaStatus Flush(std::vector<EncodedVideoPacket>& out_packets);
    void Close();

    const std::vector<std::uint8_t>& avc_config_record() const;
    bool has_config() const;

private:
    struct Impl;
    std::unique_ptr<Impl> impl_;
};

class H264Decoder {
public:
    H264Decoder();
    ~H264Decoder();

    H264Decoder(const H264Decoder&) = delete;
    H264Decoder& operator=(const H264Decoder&) = delete;

    media::MediaStatus Open(const std::vector<std::uint8_t>& avc_config_record);
    media::MediaStatus DecodeAvcc(const std::uint8_t* avcc_data,
                                  std::size_t avcc_size,
                                  std::int64_t pts_ms,
                                  std::vector<media::VideoFrame>& out_frames);
    // One complete RTC access unit (no B frames), without start codes or lengths.
    // In-band SPS/PPS are not duplicated. Reserve BGRA storage in each pool slot;
    // an exhausted pool drops output, and undersized storage is a format error.
    media::MediaStatus DecodeNalusTo(std::span<const std::span<const std::uint8_t>> nalus,
                                    std::int64_t pts_us, media::FramePool<media::VideoFrame>& pool,
                                    const DecodedVideoSink& sink);
    void Close();
    bool is_open() const;

private:
    struct Impl;
    std::unique_ptr<Impl> impl_;
};

class AacEncoder {
public:
    AacEncoder();
    ~AacEncoder();

    AacEncoder(const AacEncoder&) = delete;
    AacEncoder& operator=(const AacEncoder&) = delete;

    media::MediaStatus Open(const AacEncoderConfig& cfg);
    media::MediaStatus EncodeFloatPcm(const media::AudioBlock& block,
                                      std::vector<EncodedAudioPacket>& out_packets);
    media::MediaStatus EncodeFloatPcmTo(const media::AudioBlock& block, const EncodedAudioSink& sink);
    void Close();

    const std::vector<std::uint8_t>& audio_specific_config() const;
    bool has_config() const;
    // True only for ASC from the negotiated MFT type, not the C3 fallback.
    bool has_native_config() const;

private:
    struct Impl;
    std::unique_ptr<Impl> impl_;
};

class AacDecoder {
public:
    AacDecoder();
    ~AacDecoder();

    AacDecoder(const AacDecoder&) = delete;
    AacDecoder& operator=(const AacDecoder&) = delete;

    media::MediaStatus Open(const std::vector<std::uint8_t>& audio_specific_config);
    media::MediaStatus DecodeRawAac(const std::uint8_t* data,
                                    std::size_t size,
                                    std::int64_t pts_ms,
                                    std::vector<media::AudioBlock>& out_blocks);
    // One raw AAC access unit. The pool must have reserved float PCM storage.
    // An exhausted pool drops output; undersized storage is a format error.
    media::MediaStatus DecodeRawAacTo(std::span<const std::uint8_t> bytes, std::int64_t pts_us,
                                     media::FramePool<media::AudioBlock>& pool,
                                     const DecodedAudioSink& sink);
    void Close();
    bool is_open() const;

private:
    struct Impl;
    std::unique_ptr<Impl> impl_;
};

}  // namespace livemesh::streaming
