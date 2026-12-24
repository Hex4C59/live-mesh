#include "livemesh/streaming/flv.hpp"

#include <algorithm>
#include <cstring>

namespace livemesh::streaming {
namespace {

void AppendU16BE(std::vector<std::uint8_t>& buf, std::uint16_t v) {
    buf.push_back(static_cast<std::uint8_t>((v >> 8) & 0xFF));
    buf.push_back(static_cast<std::uint8_t>(v & 0xFF));
}

void AppendU24BE(std::vector<std::uint8_t>& buf, std::uint32_t v) {
    buf.push_back(static_cast<std::uint8_t>((v >> 16) & 0xFF));
    buf.push_back(static_cast<std::uint8_t>((v >> 8) & 0xFF));
    buf.push_back(static_cast<std::uint8_t>(v & 0xFF));
}

void AppendU32BE(std::vector<std::uint8_t>& buf, std::uint32_t v) {
    buf.push_back(static_cast<std::uint8_t>((v >> 24) & 0xFF));
    buf.push_back(static_cast<std::uint8_t>((v >> 16) & 0xFF));
    buf.push_back(static_cast<std::uint8_t>((v >> 8) & 0xFF));
    buf.push_back(static_cast<std::uint8_t>(v & 0xFF));
}

std::uint32_t ReadU24BE(const std::uint8_t* p) {
    return (static_cast<std::uint32_t>(p[0]) << 16) | (static_cast<std::uint32_t>(p[1]) << 8) |
           static_cast<std::uint32_t>(p[2]);
}

std::uint32_t ReadU32BE(const std::uint8_t* p) {
    return (static_cast<std::uint32_t>(p[0]) << 24) | (static_cast<std::uint32_t>(p[1]) << 16) |
           (static_cast<std::uint32_t>(p[2]) << 8) | static_cast<std::uint32_t>(p[3]);
}

}  // namespace

void Amf0Writer::WriteNumber(double value) {
    buf_.push_back(0x00);
    std::uint64_t bits = 0;
    std::memcpy(&bits, &value, sizeof(bits));
    for (int i = 7; i >= 0; --i) {
        buf_.push_back(static_cast<std::uint8_t>((bits >> (i * 8)) & 0xFF));
    }
}

void Amf0Writer::WriteBoolean(bool value) {
    buf_.push_back(0x01);
    buf_.push_back(value ? 0x01 : 0x00);
}

void Amf0Writer::WriteString(std::string_view value) {
    buf_.push_back(0x02);
    const auto len = static_cast<std::uint16_t>(std::min<std::size_t>(value.size(), 65535));
    AppendU16BE(buf_, len);
    buf_.insert(buf_.end(), value.data(), value.data() + len);
}

void Amf0Writer::WriteNull() { buf_.push_back(0x05); }

void Amf0Writer::WriteObjectBegin() { buf_.push_back(0x03); }

void Amf0Writer::WritePropertyName(std::string_view name) {
    const auto len = static_cast<std::uint16_t>(std::min<std::size_t>(name.size(), 65535));
    AppendU16BE(buf_, len);
    buf_.insert(buf_.end(), name.data(), name.data() + len);
}

void Amf0Writer::WriteObjectEnd() {
    buf_.push_back(0x00);
    buf_.push_back(0x00);
    buf_.push_back(0x09);
}

std::vector<std::uint8_t> FlvMuxer::BuildHeader(bool has_audio, bool has_video) {
    std::vector<std::uint8_t> out;
    out.reserve(9);
    out.push_back('F');
    out.push_back('L');
    out.push_back('V');
    out.push_back(0x01);
    std::uint8_t flags = 0;
    if (has_audio) flags |= 0x04;
    if (has_video) flags |= 0x01;
    out.push_back(flags);
    AppendU32BE(out, 9);
    return out;
}

std::vector<std::uint8_t> FlvMuxer::BuildTag(FlvTagType type,
                                             std::uint32_t timestamp_ms,
                                             const std::uint8_t* payload,
                                             std::size_t size) {
    std::vector<std::uint8_t> out;
    out.reserve(11 + size + 4);
    out.push_back(static_cast<std::uint8_t>(type));
    AppendU24BE(out, static_cast<std::uint32_t>(size));
    AppendU24BE(out, timestamp_ms & 0x00FFFFFFU);
    out.push_back(static_cast<std::uint8_t>((timestamp_ms >> 24) & 0xFF));
    AppendU24BE(out, 0);  // StreamID is always 0.
    if (payload && size > 0) {
        out.insert(out.end(), payload, payload + size);
    }
    AppendU32BE(out, static_cast<std::uint32_t>(11 + size));
    return out;
}

std::vector<std::uint8_t> FlvMuxer::BuildAvcSequenceHeaderTag(
    const std::vector<std::uint8_t>& avc_config_record) {
    std::vector<std::uint8_t> payload;
    payload.reserve(5 + avc_config_record.size());
    payload.push_back(0x17);  // Keyframe (1) + AVC (7)
    payload.push_back(0x00);  // AVC sequence header
    AppendU24BE(payload, 0);  // Composition time 0
    payload.insert(payload.end(), avc_config_record.begin(), avc_config_record.end());
    return payload;
}

std::vector<std::uint8_t> FlvMuxer::BuildAvcNaluPayload(bool is_keyframe,
                                                        std::int32_t composition_time_ms,
                                                        const std::uint8_t* avcc_data,
                                                        std::size_t avcc_size) {
    std::vector<std::uint8_t> payload;
    payload.reserve(5 + avcc_size);
    payload.push_back(is_keyframe ? 0x17 : 0x27);
    payload.push_back(0x01);  // AVC NALU
    AppendU24BE(payload, static_cast<std::uint32_t>(composition_time_ms) & 0x00FFFFFFU);
    if (avcc_data && avcc_size > 0) {
        payload.insert(payload.end(), avcc_data, avcc_data + avcc_size);
    }
    return payload;
}

std::vector<std::uint8_t> FlvMuxer::BuildAacSequenceHeaderPayload(
    const std::vector<std::uint8_t>& audio_specific_config) {
    std::vector<std::uint8_t> payload;
    payload.reserve(2 + audio_specific_config.size());
    payload.push_back(0xAF);  // AAC (10), 44/48kHz (3), 16-bit (1), stereo (1)
    payload.push_back(0x00);  // AAC sequence header
    payload.insert(payload.end(), audio_specific_config.begin(), audio_specific_config.end());
    return payload;
}

std::vector<std::uint8_t> FlvMuxer::BuildAacRawPayload(const std::uint8_t* data, std::size_t size) {
    std::vector<std::uint8_t> payload;
    payload.reserve(2 + size);
    payload.push_back(0xAF);
    payload.push_back(0x01);  // AAC raw
    if (data && size > 0) {
        payload.insert(payload.end(), data, data + size);
    }
    return payload;
}

FlvDemuxer::FlvDemuxer(std::size_t max_tag_payload) : max_tag_payload_(max_tag_payload) {}

void FlvDemuxer::Reset() {
    state_ = State::kHeader;
    header_parsed_ = false;
    buffer_.clear();
    current_tag_ = {};
    current_body_size_ = 0;
    error_.clear();
}

bool FlvDemuxer::Feed(const std::uint8_t* data, std::size_t size, const TagCallback& on_tag) {
    if (state_ == State::kFailed) return false;
    if (!data || size == 0) return true;

    buffer_.insert(buffer_.end(), data, data + size);

    std::size_t offset = 0;
    while (true) {
        const std::size_t avail = buffer_.size() - offset;
        if (state_ == State::kHeader) {
            if (avail < 9) break;
            const std::uint8_t* h = buffer_.data() + offset;
            if (h[0] != 'F' || h[1] != 'L' || h[2] != 'V' || h[3] != 0x01) {
                error_ = "INVALID_FLV_HEADER";
                state_ = State::kFailed;
                return false;
            }
            const std::uint32_t data_offset = ReadU32BE(h + 5);
            if (data_offset < 9 || data_offset > 4096) {
                error_ = "INVALID_FLV_HEADER_OFFSET";
                state_ = State::kFailed;
                return false;
            }
            if (avail < data_offset) break;
            offset += data_offset;
            header_parsed_ = true;
            state_ = State::kPrevTagSize;
        } else if (state_ == State::kPrevTagSize) {
            if (avail < 4) break;
            offset += 4;
            state_ = State::kTagHeader;
        } else if (state_ == State::kTagHeader) {
            if (avail < 11) break;
            const std::uint8_t* th = buffer_.data() + offset;
            const std::uint8_t raw_type = th[0];
            if (raw_type != 8 && raw_type != 9 && raw_type != 18) {
                error_ = "INVALID_FLV_TAG_TYPE";
                state_ = State::kFailed;
                return false;
            }
            const std::uint32_t data_size = ReadU24BE(th + 1);
            if (data_size > max_tag_payload_) {
                error_ = "FLV_TAG_TOO_LARGE";
                state_ = State::kFailed;
                return false;
            }
            const std::uint32_t ts_low = ReadU24BE(th + 4);
            const std::uint32_t ts_ext = th[7];
            current_tag_.type = static_cast<FlvTagType>(raw_type);
            current_tag_.timestamp_ms = (ts_ext << 24) | ts_low;
            current_tag_.payload.clear();
            current_body_size_ = data_size;
            offset += 11;
            state_ = State::kTagBody;
        } else if (state_ == State::kTagBody) {
            if (avail < current_body_size_) break;
            const std::uint8_t* body = buffer_.data() + offset;
            current_tag_.payload.assign(body, body + current_body_size_);
            offset += current_body_size_;
            state_ = State::kPrevTagSize;
            if (on_tag) {
                on_tag(current_tag_);
            }
        }
    }

    if (offset > 0) {
        buffer_.erase(buffer_.begin(), buffer_.begin() + static_cast<std::ptrdiff_t>(offset));
    }
    return true;
}

std::vector<std::vector<std::uint8_t>> SplitAnnexBNalus(const std::uint8_t* data, std::size_t size) {
    std::vector<std::vector<std::uint8_t>> nalus;
    if (!data || size < 4) return nalus;

    std::size_t i = 0;
    auto find_start_code = [&](std::size_t pos, std::size_t& sc_len) -> std::size_t {
        while (pos + 3 <= size) {
            if (data[pos] == 0 && data[pos + 1] == 0) {
                if (data[pos + 2] == 1) {
                    sc_len = 3;
                    return pos;
                }
                if (pos + 4 <= size && data[pos + 2] == 0 && data[pos + 3] == 1) {
                    sc_len = 4;
                    return pos;
                }
            }
            ++pos;
        }
        sc_len = 0;
        return size;
    };

    std::size_t sc_len = 0;
    std::size_t start = find_start_code(i, sc_len);
    while (start < size) {
        const std::size_t nalu_begin = start + sc_len;
        std::size_t next_sc_len = 0;
        const std::size_t next = find_start_code(nalu_begin, next_sc_len);
        if (next > nalu_begin) {
            nalus.emplace_back(data + nalu_begin, data + next);
        }
        start = next;
        sc_len = next_sc_len;
    }
    return nalus;
}

std::vector<std::uint8_t> BuildAvcDecoderConfigRecord(const std::vector<std::uint8_t>& sps,
                                                      const std::vector<std::uint8_t>& pps) {
    std::vector<std::uint8_t> rec;
    if (sps.size() < 4 || pps.empty()) return rec;
    rec.reserve(11 + sps.size() + pps.size());
    rec.push_back(0x01);         // configurationVersion
    rec.push_back(sps[1]);       // AVCProfileIndication
    rec.push_back(sps[2]);       // profile_compatibility
    rec.push_back(sps[3]);       // AVCLevelIndication
    rec.push_back(0xFF);         // lengthSizeMinusOne = 3 (4-byte length)
    rec.push_back(0xE1);         // numOfSPS = 1
    AppendU16BE(rec, static_cast<std::uint16_t>(sps.size()));
    rec.insert(rec.end(), sps.begin(), sps.end());
    rec.push_back(0x01);         // numOfPPS = 1
    AppendU16BE(rec, static_cast<std::uint16_t>(pps.size()));
    rec.insert(rec.end(), pps.begin(), pps.end());
    return rec;
}

bool ParseAvcDecoderConfigRecord(const std::uint8_t* data,
                                 std::size_t size,
                                 std::vector<std::uint8_t>& out_sps,
                                 std::vector<std::uint8_t>& out_pps) {
    out_sps.clear();
    out_pps.clear();
    if (!data || size < 7 || data[0] != 0x01) return false;
    std::size_t pos = 5;
    const std::size_t num_sps = data[pos++] & 0x1F;
    for (std::size_t i = 0; i < num_sps; ++i) {
        if (pos + 2 > size) return false;
        const std::size_t sps_len = (static_cast<std::size_t>(data[pos]) << 8) | data[pos + 1];
        pos += 2;
        if (pos + sps_len > size) return false;
        if (i == 0) {
            out_sps.assign(data + pos, data + pos + sps_len);
        }
        pos += sps_len;
    }
    if (pos + 1 > size) return false;
    const std::size_t num_pps = data[pos++];
    for (std::size_t i = 0; i < num_pps; ++i) {
        if (pos + 2 > size) return false;
        const std::size_t pps_len = (static_cast<std::size_t>(data[pos]) << 8) | data[pos + 1];
        pos += 2;
        if (pos + pps_len > size) return false;
        if (i == 0) {
            out_pps.assign(data + pos, data + pos + pps_len);
        }
        pos += pps_len;
    }
    return !out_sps.empty() && !out_pps.empty();
}

std::vector<std::uint8_t> AvccToAnnexB(const std::uint8_t* data, std::size_t size) {
    std::vector<std::uint8_t> out;
    if (!data || size < 4) return out;
    std::size_t pos = 0;
    while (pos + 4 <= size) {
        const std::uint32_t nalu_len = ReadU32BE(data + pos);
        pos += 4;
        if (nalu_len == 0 || pos + nalu_len > size) break;
        out.push_back(0);
        out.push_back(0);
        out.push_back(0);
        out.push_back(1);
        out.insert(out.end(), data + pos, data + pos + nalu_len);
        pos += nalu_len;
    }
    return out;
}

std::vector<std::uint8_t> AnnexBToAvcc(const std::uint8_t* data,
                                       std::size_t size,
                                       bool& out_is_keyframe,
                                       std::vector<std::uint8_t>* out_sps,
                                       std::vector<std::uint8_t>* out_pps) {
    out_is_keyframe = false;
    std::vector<std::uint8_t> out;
    const auto nalus = SplitAnnexBNalus(data, size);
    for (const auto& n : nalus) {
        if (n.empty()) continue;
        const std::uint8_t nal_type = n[0] & 0x1F;
        if (nal_type == 7) {
            if (out_sps) *out_sps = n;
            continue;
        }
        if (nal_type == 8) {
            if (out_pps) *out_pps = n;
            continue;
        }
        if (nal_type == 5) {
            out_is_keyframe = true;
        }
        AppendU32BE(out, static_cast<std::uint32_t>(n.size()));
        out.insert(out.end(), n.begin(), n.end());
    }
    return out;
}

bool ParseFlvVideoPayload(const std::vector<std::uint8_t>& payload, FlvVideoInfo& out) {
    out = {};
    if (payload.size() < 5) return false;
    const std::uint8_t frame_type = (payload[0] >> 4) & 0x0F;
    const std::uint8_t codec_id = payload[0] & 0x0F;
    if (codec_id != 7) return false;  // AVC only
    const std::uint8_t avc_packet_type = payload[1];
    out.is_keyframe = (frame_type == 1);
    out.is_sequence_header = (avc_packet_type == 0);
    out.is_end_of_sequence = (avc_packet_type == 2);
    std::int32_t cts = static_cast<std::int32_t>(ReadU24BE(payload.data() + 2));
    if (cts & 0x00800000) cts |= static_cast<std::int32_t>(0xFF000000);
    out.composition_time_ms = cts;
    out.data = payload.data() + 5;
    out.size = payload.size() - 5;
    return true;
}

bool ParseFlvAudioPayload(const std::vector<std::uint8_t>& payload, FlvAudioInfo& out) {
    out = {};
    if (payload.size() < 2) return false;
    const std::uint8_t sound_format = (payload[0] >> 4) & 0x0F;
    if (sound_format != 10) return false;  // AAC only
    out.is_sequence_header = (payload[1] == 0);
    out.data = payload.data() + 2;
    out.size = payload.size() - 2;
    return true;
}

}  // namespace livemesh::streaming
