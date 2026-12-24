#pragma once

#include <cstddef>
#include <cstdint>
#include <functional>
#include <string>
#include <string_view>
#include <vector>

namespace livemesh::streaming {

enum class FlvTagType : std::uint8_t {
    kAudio = 8,
    kVideo = 9,
    kScript = 18,
};

struct FlvTag {
    FlvTagType type = FlvTagType::kVideo;
    std::uint32_t timestamp_ms = 0;
    std::vector<std::uint8_t> payload;
};

struct FlvVideoInfo {
    bool is_sequence_header = false;
    bool is_keyframe = false;
    bool is_end_of_sequence = false;
    std::int32_t composition_time_ms = 0;
    const std::uint8_t* data = nullptr;
    std::size_t size = 0;
};

struct FlvAudioInfo {
    bool is_sequence_header = false;
    const std::uint8_t* data = nullptr;
    std::size_t size = 0;
};

// Minimal AMF0 writer for RTMP commands and FLV onMetaData.
class Amf0Writer {
public:
    void WriteNumber(double value);
    void WriteBoolean(bool value);
    void WriteString(std::string_view value);
    void WriteNull();
    void WriteObjectBegin();
    void WritePropertyName(std::string_view name);
    void WriteObjectEnd();

    const std::vector<std::uint8_t>& bytes() const { return buf_; }
    std::vector<std::uint8_t> TakeBytes() { return std::move(buf_); }

private:
    std::vector<std::uint8_t> buf_;
};

// FLV header + Tag serialization helpers.
class FlvMuxer {
public:
    static std::vector<std::uint8_t> BuildHeader(bool has_audio, bool has_video);
    static std::vector<std::uint8_t> BuildTag(FlvTagType type,
                                              std::uint32_t timestamp_ms,
                                              const std::uint8_t* payload,
                                              std::size_t size);

    static std::vector<std::uint8_t> BuildAvcSequenceHeaderTag(
        const std::vector<std::uint8_t>& avc_config_record);
    static std::vector<std::uint8_t> BuildAvcNaluPayload(
        bool is_keyframe,
        std::int32_t composition_time_ms,
        const std::uint8_t* avcc_data,
        std::size_t avcc_size);

    static std::vector<std::uint8_t> BuildAacSequenceHeaderPayload(
        const std::vector<std::uint8_t>& audio_specific_config);
    static std::vector<std::uint8_t> BuildAacRawPayload(const std::uint8_t* data, std::size_t size);
};

// Streaming FLV demuxer handling arbitrary input fragmentation and strict bounds checks.
class FlvDemuxer {
public:
    static constexpr std::size_t kMaxTagPayloadSize = 4 * 1024 * 1024;  // 4 MiB

    using TagCallback = std::function<void(const FlvTag&)>;

    explicit FlvDemuxer(std::size_t max_tag_payload = kMaxTagPayloadSize);

    void Reset();
    bool Feed(const std::uint8_t* data, std::size_t size, const TagCallback& on_tag);
    bool header_parsed() const { return header_parsed_; }
    const std::string& error() const { return error_; }

private:
    enum class State {
        kHeader,
        kPrevTagSize,
        kTagHeader,
        kTagBody,
        kFailed,
    };

    std::size_t max_tag_payload_;
    State state_ = State::kHeader;
    bool header_parsed_ = false;
    std::vector<std::uint8_t> buffer_;
    FlvTag current_tag_;
    std::size_t current_body_size_ = 0;
    std::string error_;
};

// H.264 Annex B <-> AVCC helpers.
std::vector<std::vector<std::uint8_t>> SplitAnnexBNalus(const std::uint8_t* data, std::size_t size);
std::vector<std::uint8_t> BuildAvcDecoderConfigRecord(const std::vector<std::uint8_t>& sps,
                                                      const std::vector<std::uint8_t>& pps);
bool ParseAvcDecoderConfigRecord(const std::uint8_t* data,
                                 std::size_t size,
                                 std::vector<std::uint8_t>& out_sps,
                                 std::vector<std::uint8_t>& out_pps);
std::vector<std::uint8_t> AvccToAnnexB(const std::uint8_t* data, std::size_t size);
std::vector<std::uint8_t> AnnexBToAvcc(const std::uint8_t* data,
                                       std::size_t size,
                                       bool& out_is_keyframe,
                                       std::vector<std::uint8_t>* out_sps = nullptr,
                                       std::vector<std::uint8_t>* out_pps = nullptr);

bool ParseFlvVideoPayload(const std::vector<std::uint8_t>& payload, FlvVideoInfo& out);
bool ParseFlvAudioPayload(const std::vector<std::uint8_t>& payload, FlvAudioInfo& out);

}  // namespace livemesh::streaming
