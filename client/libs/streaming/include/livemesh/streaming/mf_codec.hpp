#pragma once

#include "livemesh/media/types.hpp"

#include <cstdint>
#include <memory>
#include <string>
#include <vector>

namespace livemesh::streaming {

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
    media::MediaStatus EncodeBgra32(const media::VideoFrame& frame,
                                    std::vector<EncodedVideoPacket>& out_packets);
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
    void Close();

    const std::vector<std::uint8_t>& audio_specific_config() const;
    bool has_config() const;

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
    void Close();
    bool is_open() const;

private:
    struct Impl;
    std::unique_ptr<Impl> impl_;
};

}  // namespace livemesh::streaming
