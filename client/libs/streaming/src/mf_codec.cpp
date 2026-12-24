#include "livemesh/streaming/mf_codec.hpp"
#include "livemesh/streaming/flv.hpp"

#include <windows.h>
#include <codecapi.h>
#include <icodecapi.h>
#include <mfapi.h>
#include <mferror.h>
#include <mfidl.h>
#include <mftransform.h>
#include <objbase.h>

#include <algorithm>
#include <cmath>
#include <cstdio>
#include <cstring>
#include <vector>

namespace livemesh::streaming {
namespace {

class ScopedCom {
public:
    ScopedCom() {
        const HRESULT hr = CoInitializeEx(nullptr, COINIT_MULTITHREADED);
        init_ = (hr == S_OK || hr == S_FALSE);
    }
    ~ScopedCom() {
        if (init_) CoUninitialize();
    }
    ScopedCom(const ScopedCom&) = delete;
    ScopedCom& operator=(const ScopedCom&) = delete;

private:
    bool init_ = false;
};

class ScopedMF {
public:
    ScopedMF() { ok_ = SUCCEEDED(MFStartup(MF_VERSION, MFSTARTUP_NOSOCKET)); }
    ~ScopedMF() {
        if (ok_) MFShutdown();
    }
    bool ok() const { return ok_; }

private:
    bool ok_ = false;
};

std::string HrMsg(const char* prefix, HRESULT hr) {
    char buf[128];
    std::snprintf(buf, sizeof(buf), "%s (hr=0x%08lX)", prefix, static_cast<unsigned long>(hr));
    return buf;
}

IMFTransform* ActivateFirstMft(const GUID& category,
                               const MFT_REGISTER_TYPE_INFO* in_type,
                               const MFT_REGISTER_TYPE_INFO* out_type) {
    IMFActivate** activates = nullptr;
    UINT32 count = 0;
    const UINT32 flags = MFT_ENUM_FLAG_SYNCMFT | MFT_ENUM_FLAG_LOCALMFT | MFT_ENUM_FLAG_SORTANDFILTER;
    HRESULT hr = MFTEnumEx(category, flags, in_type, out_type, &activates, &count);
    if (FAILED(hr) || count == 0 || !activates) {
        return nullptr;
    }
    IMFTransform* transform = nullptr;
    for (UINT32 i = 0; i < count; ++i) {
        if (!transform) {
            if (FAILED(activates[i]->ActivateObject(IID_PPV_ARGS(&transform)))) {
                transform = nullptr;
            }
        }
        activates[i]->Release();
    }
    CoTaskMemFree(activates);
    return transform;
}

void Bgra32ToNv12(const std::uint8_t* bgra,
                  std::uint32_t width,
                  std::uint32_t height,
                  std::uint32_t stride,
                  std::uint8_t* nv12) {
    std::uint8_t* y_plane = nv12;
    std::uint8_t* uv_plane = nv12 + static_cast<std::size_t>(width) * height;
    for (std::uint32_t y = 0; y < height; ++y) {
        const std::uint8_t* row = bgra + static_cast<std::size_t>(y) * stride;
        for (std::uint32_t x = 0; x < width; ++x) {
            const int b = row[x * 4 + 0];
            const int g = row[x * 4 + 1];
            const int r = row[x * 4 + 2];
            int y_val = ((66 * r + 129 * g + 25 * b + 128) >> 8) + 16;
            y_plane[static_cast<std::size_t>(y) * width + x] =
                static_cast<std::uint8_t>(std::clamp(y_val, 0, 255));
            if ((y & 1) == 0 && (x & 1) == 0) {
                int u_val = ((-38 * r - 74 * g + 112 * b + 128) >> 8) + 128;
                int v_val = ((112 * r - 94 * g - 18 * b + 128) >> 8) + 128;
                const std::size_t uv_idx =
                    static_cast<std::size_t>(y / 2) * width + (x & ~1U);
                uv_plane[uv_idx + 0] = static_cast<std::uint8_t>(std::clamp(u_val, 0, 255));
                uv_plane[uv_idx + 1] = static_cast<std::uint8_t>(std::clamp(v_val, 0, 255));
            }
        }
    }
}

void Nv12ToBgra32(const std::uint8_t* nv12,
                  std::uint32_t width,
                  std::uint32_t height,
                  std::uint32_t src_stride,
                  std::uint8_t* bgra) {
    const std::uint8_t* y_plane = nv12;
    const std::uint8_t* uv_plane = nv12 + static_cast<std::size_t>(src_stride) * height;
    for (std::uint32_t y = 0; y < height; ++y) {
        const std::uint8_t* y_row = y_plane + static_cast<std::size_t>(y) * src_stride;
        const std::uint8_t* uv_row = uv_plane + static_cast<std::size_t>(y / 2) * src_stride;
        std::uint8_t* dst = bgra + static_cast<std::size_t>(y) * width * 4;
        for (std::uint32_t x = 0; x < width; ++x) {
            const int c = static_cast<int>(y_row[x]) - 16;
            const std::size_t uv_x = (x & ~1U);
            const int d = static_cast<int>(uv_row[uv_x + 0]) - 128;
            const int e = static_cast<int>(uv_row[uv_x + 1]) - 128;
            const int r = (298 * c + 409 * e + 128) >> 8;
            const int g = (298 * c - 100 * d - 208 * e + 128) >> 8;
            const int b = (298 * c + 516 * d + 128) >> 8;
            dst[x * 4 + 0] = static_cast<std::uint8_t>(std::clamp(b, 0, 255));
            dst[x * 4 + 1] = static_cast<std::uint8_t>(std::clamp(g, 0, 255));
            dst[x * 4 + 2] = static_cast<std::uint8_t>(std::clamp(r, 0, 255));
            dst[x * 4 + 3] = 255;
        }
    }
}

IMFSample* CreateSampleFromBytes(const std::uint8_t* data,
                                 std::size_t size,
                                 LONGLONG time_100ns,
                                 LONGLONG duration_100ns) {
    IMFMediaBuffer* buf = nullptr;
    if (FAILED(MFCreateMemoryBuffer(static_cast<DWORD>(size), &buf)) || !buf) {
        return nullptr;
    }
    BYTE* dst = nullptr;
    if (FAILED(buf->Lock(&dst, nullptr, nullptr)) || !dst) {
        buf->Release();
        return nullptr;
    }
    if (data && size > 0) {
        std::memcpy(dst, data, size);
    }
    buf->Unlock();
    buf->SetCurrentLength(static_cast<DWORD>(size));

    IMFSample* sample = nullptr;
    if (FAILED(MFCreateSample(&sample)) || !sample) {
        buf->Release();
        return nullptr;
    }
    sample->AddBuffer(buf);
    sample->SetSampleTime(time_100ns);
    sample->SetSampleDuration(duration_100ns);
    buf->Release();
    return sample;
}

bool ProcessOutputDrain(IMFTransform* mft,
                        std::vector<std::uint8_t>& out_bytes,
                        std::int64_t& out_pts_ms,
                        bool& got_sample,
                        const GUID* preferred_subtype = nullptr) {
    got_sample = false;
    for (int attempt = 0; attempt < 4; ++attempt) {
        MFT_OUTPUT_STREAM_INFO info{};
        if (FAILED(mft->GetOutputStreamInfo(0, &info))) return false;

        const bool mft_allocates =
            (info.dwFlags & (MFT_OUTPUT_STREAM_PROVIDES_SAMPLES |
                             MFT_OUTPUT_STREAM_CAN_PROVIDE_SAMPLES)) != 0;

        MFT_OUTPUT_DATA_BUFFER odb{};
        odb.dwStreamID = 0;
        IMFSample* caller_sample = nullptr;
        if (!mft_allocates) {
            const DWORD sz = std::max<DWORD>(info.cbSize, 65536);
            IMFMediaBuffer* buf = nullptr;
            HRESULT bhr = (info.cbAlignment > 1)
                              ? MFCreateAlignedMemoryBuffer(sz, info.cbAlignment - 1, &buf)
                              : MFCreateMemoryBuffer(sz, &buf);
            if (FAILED(bhr) || !buf) return false;
            buf->SetCurrentLength(0);
            if (FAILED(MFCreateSample(&caller_sample)) || !caller_sample) {
                buf->Release();
                return false;
            }
            caller_sample->AddBuffer(buf);
            buf->Release();
            odb.pSample = caller_sample;
        }

        DWORD status = 0;
        HRESULT hr = mft->ProcessOutput(0, 1, &odb, &status);
        if (odb.pEvents) odb.pEvents->Release();

        if (hr == MF_E_TRANSFORM_STREAM_CHANGE) {
            if (caller_sample) caller_sample->Release();
            bool selected = false;
            if (preferred_subtype) {
                for (DWORD i = 0;; ++i) {
                    IMFMediaType* cand = nullptr;
                    if (FAILED(mft->GetOutputAvailableType(0, i, &cand)) || !cand) break;
                    GUID sub{};
                    cand->GetGUID(MF_MT_SUBTYPE, &sub);
                    if (IsEqualGUID(sub, *preferred_subtype)) {
                        if (SUCCEEDED(mft->SetOutputType(0, cand, 0))) {
                            selected = true;
                            cand->Release();
                            break;
                        }
                    }
                    cand->Release();
                }
            }
            if (!selected) {
                IMFMediaType* new_type = nullptr;
                if (SUCCEEDED(mft->GetOutputAvailableType(0, 0, &new_type)) && new_type) {
                    mft->SetOutputType(0, new_type, 0);
                    new_type->Release();
                }
            }
            continue;
        }

        if (FAILED(hr) || !odb.pSample) {
            if (caller_sample) caller_sample->Release();
            return false;
        }

        LONGLONG ts = 0;
        if (SUCCEEDED(odb.pSample->GetSampleTime(&ts))) {
            out_pts_ms = ts / 10000;
        }

        IMFMediaBuffer* buf = nullptr;
        if (SUCCEEDED(odb.pSample->ConvertToContiguousBuffer(&buf)) && buf) {
            BYTE* ptr = nullptr;
            DWORD cur_len = 0;
            if (SUCCEEDED(buf->Lock(&ptr, nullptr, &cur_len)) && ptr && cur_len > 0) {
                out_bytes.assign(ptr, ptr + cur_len);
                got_sample = true;
                buf->Unlock();
            }
            buf->Release();
        }

        odb.pSample->Release();
        return got_sample;
    }
    return false;
}

}  // namespace

// ============================================================
// H264Encoder
// ============================================================
struct H264Encoder::Impl {
    ScopedCom com;
    ScopedMF mf;
    IMFTransform* mft = nullptr;
    H264EncoderConfig cfg;
    std::vector<std::uint8_t> nv12_buf;
    std::vector<std::uint8_t> sps;
    std::vector<std::uint8_t> pps;
    std::vector<std::uint8_t> avc_config;
    std::int64_t frame_index = 0;
};

H264Encoder::H264Encoder() : impl_(std::make_unique<Impl>()) {}
H264Encoder::~H264Encoder() { Close(); }

media::MediaStatus H264Encoder::Open(const H264EncoderConfig& cfg) {
    Close();
    if (!impl_->mf.ok()) {
        return media::MediaStatus::Error(media::MediaErrorCode::kPlatformError, "MFStartup failed");
    }
    impl_->cfg = cfg;
    if (impl_->cfg.width == 0 || impl_->cfg.height == 0 || impl_->cfg.fps == 0) {
        return media::MediaStatus::Error(media::MediaErrorCode::kInvalidArgument,
                                         "invalid encoder dimensions or fps");
    }

    MFT_REGISTER_TYPE_INFO out_info{MFMediaType_Video, MFVideoFormat_H264};
    impl_->mft = ActivateFirstMft(MFT_CATEGORY_VIDEO_ENCODER, nullptr, &out_info);
    if (!impl_->mft) {
        return media::MediaStatus::Error(media::MediaErrorCode::kPlatformError,
                                         "no H.264 encoder MFT found");
    }

    // Configure output type (H.264).
    IMFMediaType* out_type = nullptr;
    HRESULT hr = MFCreateMediaType(&out_type);
    if (FAILED(hr) || !out_type) {
        Close();
        return media::MediaStatus::Error(media::MediaErrorCode::kPlatformError,
                                         HrMsg("MFCreateMediaType out failed", hr));
    }
    out_type->SetGUID(MF_MT_MAJOR_TYPE, MFMediaType_Video);
    out_type->SetGUID(MF_MT_SUBTYPE, MFVideoFormat_H264);
    out_type->SetUINT32(MF_MT_AVG_BITRATE, impl_->cfg.bitrate_kbps * 1000);
    out_type->SetUINT32(MF_MT_INTERLACE_MODE, MFVideoInterlace_Progressive);
    out_type->SetUINT32(MF_MT_MPEG2_PROFILE, eAVEncH264VProfile_Base);
    MFSetAttributeSize(out_type, MF_MT_FRAME_SIZE, impl_->cfg.width, impl_->cfg.height);
    MFSetAttributeRatio(out_type, MF_MT_FRAME_RATE, impl_->cfg.fps, 1);
    MFSetAttributeRatio(out_type, MF_MT_PIXEL_ASPECT_RATIO, 1, 1);
    hr = impl_->mft->SetOutputType(0, out_type, 0);
    out_type->Release();
    if (FAILED(hr)) {
        Close();
        return media::MediaStatus::Error(media::MediaErrorCode::kPlatformError,
                                         HrMsg("H264 SetOutputType failed", hr));
    }

    // Configure input type (NV12).
    IMFMediaType* in_type = nullptr;
    hr = MFCreateMediaType(&in_type);
    if (FAILED(hr) || !in_type) {
        Close();
        return media::MediaStatus::Error(media::MediaErrorCode::kPlatformError,
                                         HrMsg("MFCreateMediaType in failed", hr));
    }
    in_type->SetGUID(MF_MT_MAJOR_TYPE, MFMediaType_Video);
    in_type->SetGUID(MF_MT_SUBTYPE, MFVideoFormat_NV12);
    in_type->SetUINT32(MF_MT_INTERLACE_MODE, MFVideoInterlace_Progressive);
    MFSetAttributeSize(in_type, MF_MT_FRAME_SIZE, impl_->cfg.width, impl_->cfg.height);
    MFSetAttributeRatio(in_type, MF_MT_FRAME_RATE, impl_->cfg.fps, 1);
    MFSetAttributeRatio(in_type, MF_MT_PIXEL_ASPECT_RATIO, 1, 1);
    hr = impl_->mft->SetInputType(0, in_type, 0);
    in_type->Release();
    if (FAILED(hr)) {
        Close();
        return media::MediaStatus::Error(media::MediaErrorCode::kPlatformError,
                                         HrMsg("H264 SetInputType NV12 failed", hr));
    }

    // Optional low-latency, zero B-frames, CBR + GOP tuning via ICodecAPI (best-effort).
    ICodecAPI* codec_api = nullptr;
    if (SUCCEEDED(impl_->mft->QueryInterface(IID_PPV_ARGS(&codec_api))) && codec_api) {
        VARIANT v{};
        v.vt = VT_UI4;
        v.ulVal = eAVEncCommonRateControlMode_CBR;
        codec_api->SetValue(&CODECAPI_AVEncCommonRateControlMode, &v);
        v.ulVal = impl_->cfg.bitrate_kbps * 1000;
        codec_api->SetValue(&CODECAPI_AVEncCommonMeanBitRate, &v);
        v.ulVal = std::max<UINT32>(1, impl_->cfg.fps * impl_->cfg.gop_sec);
        codec_api->SetValue(&CODECAPI_AVEncMPVGOPSize, &v);
        v.ulVal = 0;
        codec_api->SetValue(&CODECAPI_AVEncMPVDefaultBPictureCount, &v);
        VARIANT ll{};
        ll.vt = VT_BOOL;
        ll.boolVal = VARIANT_TRUE;
        codec_api->SetValue(&CODECAPI_AVLowLatencyMode, &ll);
        codec_api->Release();
    }

    impl_->mft->ProcessMessage(MFT_MESSAGE_NOTIFY_BEGIN_STREAMING, 0);
    impl_->mft->ProcessMessage(MFT_MESSAGE_NOTIFY_START_OF_STREAM, 0);

    impl_->nv12_buf.resize(static_cast<std::size_t>(impl_->cfg.width) * impl_->cfg.height * 3 / 2);
    impl_->sps.clear();
    impl_->pps.clear();
    impl_->avc_config.clear();
    impl_->frame_index = 0;

    return media::MediaStatus::Ok();
}

media::MediaStatus H264Encoder::EncodeBgra32(const media::VideoFrame& frame,
                                             std::vector<EncodedVideoPacket>& out_packets) {
    out_packets.clear();
    if (!impl_->mft) {
        return media::MediaStatus::Error(media::MediaErrorCode::kInvalidArgument,
                                         "encoder not open");
    }
    if (frame.width != impl_->cfg.width || frame.height != impl_->cfg.height ||
        frame.data.size() < static_cast<std::size_t>(frame.stride) * frame.height) {
        return media::MediaStatus::Error(media::MediaErrorCode::kInvalidArgument,
                                         "frame dimension mismatch");
    }

    Bgra32ToNv12(frame.data.data(), impl_->cfg.width, impl_->cfg.height, frame.stride,
                 impl_->nv12_buf.data());

    const LONGLONG dur = 10000000LL / std::max<std::uint32_t>(1, impl_->cfg.fps);
    const LONGLONG ts = frame.pts_us * 10;
    IMFSample* sample = CreateSampleFromBytes(impl_->nv12_buf.data(), impl_->nv12_buf.size(), ts, dur);
    if (!sample) {
        return media::MediaStatus::Error(media::MediaErrorCode::kPlatformError,
                                         "CreateSample failed");
    }

    HRESULT hr = impl_->mft->ProcessInput(0, sample, 0);
    sample->Release();
    if (FAILED(hr) && hr != MF_E_NOTACCEPTING) {
        return media::MediaStatus::Error(media::MediaErrorCode::kPlatformError,
                                         HrMsg("H264 ProcessInput failed", hr));
    }

    std::vector<std::uint8_t> raw;
    std::int64_t out_pts_ms = frame.pts_us / 1000;
    bool got = false;
    while (ProcessOutputDrain(impl_->mft, raw, out_pts_ms, got) && got) {
        bool is_kf = false;
        std::vector<std::uint8_t> sps_tmp, pps_tmp;
        auto avcc = AnnexBToAvcc(raw.data(), raw.size(), is_kf, &sps_tmp, &pps_tmp);
        if (!sps_tmp.empty()) impl_->sps = std::move(sps_tmp);
        if (!pps_tmp.empty()) impl_->pps = std::move(pps_tmp);
        if (!impl_->sps.empty() && !impl_->pps.empty() && impl_->avc_config.empty()) {
            impl_->avc_config = BuildAvcDecoderConfigRecord(impl_->sps, impl_->pps);
        }
        if (!avcc.empty()) {
            out_packets.push_back(EncodedVideoPacket{std::move(avcc), out_pts_ms, out_pts_ms, is_kf});
        }
    }

    ++impl_->frame_index;
    return media::MediaStatus::Ok();
}

media::MediaStatus H264Encoder::Flush(std::vector<EncodedVideoPacket>& out_packets) {
    out_packets.clear();
    if (!impl_->mft) {
        return media::MediaStatus::Error(media::MediaErrorCode::kInvalidArgument,
                                         "encoder not open");
    }
    impl_->mft->ProcessMessage(MFT_MESSAGE_COMMAND_DRAIN, 0);
    std::vector<std::uint8_t> raw;
    std::int64_t out_pts_ms = 0;
    bool got = false;
    while (ProcessOutputDrain(impl_->mft, raw, out_pts_ms, got) && got) {
        bool is_kf = false;
        std::vector<std::uint8_t> sps_tmp, pps_tmp;
        auto avcc = AnnexBToAvcc(raw.data(), raw.size(), is_kf, &sps_tmp, &pps_tmp);
        if (!sps_tmp.empty()) impl_->sps = std::move(sps_tmp);
        if (!pps_tmp.empty()) impl_->pps = std::move(pps_tmp);
        if (!impl_->sps.empty() && !impl_->pps.empty() && impl_->avc_config.empty()) {
            impl_->avc_config = BuildAvcDecoderConfigRecord(impl_->sps, impl_->pps);
        }
        if (!avcc.empty()) {
            out_packets.push_back(EncodedVideoPacket{std::move(avcc), out_pts_ms, out_pts_ms, is_kf});
        }
    }
    return media::MediaStatus::Ok();
}

void H264Encoder::Close() {
    if (impl_->mft) {
        impl_->mft->ProcessMessage(MFT_MESSAGE_NOTIFY_END_OF_STREAM, 0);
        impl_->mft->Release();
        impl_->mft = nullptr;
    }
    impl_->nv12_buf.clear();
}

const std::vector<std::uint8_t>& H264Encoder::avc_config_record() const {
    return impl_->avc_config;
}
bool H264Encoder::has_config() const { return !impl_->avc_config.empty(); }

// ============================================================
// H264Decoder
// ============================================================
struct H264Decoder::Impl {
    ScopedCom com;
    ScopedMF mf;
    IMFTransform* mft = nullptr;
    std::vector<std::uint8_t> sps;
    std::vector<std::uint8_t> pps;
    bool sent_sps_pps = false;
    std::uint32_t width = 640;
    std::uint32_t height = 360;
    std::uint32_t stride = 640;
    std::uint64_t seq = 0;

    void RefreshOutputDimensions() {
        if (!mft) return;
        IMFMediaType* cur = nullptr;
        if (SUCCEEDED(mft->GetOutputCurrentType(0, &cur)) && cur) {
            UINT32 w = 0, h = 0;
            if (SUCCEEDED(MFGetAttributeSize(cur, MF_MT_FRAME_SIZE, &w, &h)) && w > 0 && h > 0) {
                width = w;
                height = h;
                UINT32 st = 0;
                stride = SUCCEEDED(cur->GetUINT32(MF_MT_DEFAULT_STRIDE, &st)) ? st : w;
            }
            cur->Release();
        }
    }
};

H264Decoder::H264Decoder() : impl_(std::make_unique<Impl>()) {}
H264Decoder::~H264Decoder() { Close(); }

media::MediaStatus H264Decoder::Open(const std::vector<std::uint8_t>& avc_config_record) {
    Close();
    if (!impl_->mf.ok()) {
        return media::MediaStatus::Error(media::MediaErrorCode::kPlatformError, "MFStartup failed");
    }
    if (!ParseAvcDecoderConfigRecord(avc_config_record.data(), avc_config_record.size(),
                                     impl_->sps, impl_->pps)) {
        return media::MediaStatus::Error(media::MediaErrorCode::kInvalidArgument,
                                         "invalid AVCDecoderConfigurationRecord");
    }

    MFT_REGISTER_TYPE_INFO in_info{MFMediaType_Video, MFVideoFormat_H264};
    impl_->mft = ActivateFirstMft(MFT_CATEGORY_VIDEO_DECODER, &in_info, nullptr);
    if (!impl_->mft) {
        return media::MediaStatus::Error(media::MediaErrorCode::kPlatformError,
                                         "no H.264 decoder MFT found");
    }

    IMFMediaType* in_type = nullptr;
    HRESULT hr = MFCreateMediaType(&in_type);
    if (FAILED(hr) || !in_type) {
        Close();
        return media::MediaStatus::Error(media::MediaErrorCode::kPlatformError,
                                         HrMsg("H264Dec CreateMediaType failed", hr));
    }
    in_type->SetGUID(MF_MT_MAJOR_TYPE, MFMediaType_Video);
    in_type->SetGUID(MF_MT_SUBTYPE, MFVideoFormat_H264);
    hr = impl_->mft->SetInputType(0, in_type, 0);
    in_type->Release();
    if (FAILED(hr)) {
        Close();
        return media::MediaStatus::Error(media::MediaErrorCode::kPlatformError,
                                         HrMsg("H264Dec SetInputType failed", hr));
    }

    // Prefer NV12 output.
    for (DWORD i = 0;; ++i) {
        IMFMediaType* out_type = nullptr;
        if (FAILED(impl_->mft->GetOutputAvailableType(0, i, &out_type)) || !out_type) break;
        GUID subtype{};
        out_type->GetGUID(MF_MT_SUBTYPE, &subtype);
        if (IsEqualGUID(subtype, MFVideoFormat_NV12)) {
            impl_->mft->SetOutputType(0, out_type, 0);
            out_type->Release();
            break;
        }
        out_type->Release();
    }

    // Request low-latency decoding so frames are emitted without 30+ frame buffering.
    // MF_LOW_LATENCY GUID: {9C27891A-ED7A-40E1-88E8-B22727A024EE}
    static constexpr GUID kMfLowLatency = {
        0x9c27891a, 0xed7a, 0x40e1, {0x88, 0xe8, 0xb2, 0x27, 0x27, 0xa0, 0x24, 0xee}};
    IMFAttributes* dec_attrs = nullptr;
    if (SUCCEEDED(impl_->mft->GetAttributes(&dec_attrs)) && dec_attrs) {
        dec_attrs->SetUINT32(kMfLowLatency, TRUE);
        dec_attrs->Release();
    }
    ICodecAPI* dec_api = nullptr;
    if (SUCCEEDED(impl_->mft->QueryInterface(IID_PPV_ARGS(&dec_api))) && dec_api) {
        VARIANT ll{};
        ll.vt = VT_BOOL;
        ll.boolVal = VARIANT_TRUE;
        dec_api->SetValue(&CODECAPI_AVLowLatencyMode, &ll);
        dec_api->Release();
    }

    impl_->mft->ProcessMessage(MFT_MESSAGE_NOTIFY_BEGIN_STREAMING, 0);
    impl_->mft->ProcessMessage(MFT_MESSAGE_NOTIFY_START_OF_STREAM, 0);
    impl_->sent_sps_pps = false;
    impl_->RefreshOutputDimensions();
    return media::MediaStatus::Ok();
}

media::MediaStatus H264Decoder::DecodeAvcc(const std::uint8_t* avcc_data,
                                           std::size_t avcc_size,
                                           std::int64_t pts_ms,
                                           std::vector<media::VideoFrame>& out_frames) {
    out_frames.clear();
    if (!impl_->mft) {
        return media::MediaStatus::Error(media::MediaErrorCode::kInvalidArgument,
                                         "decoder not open");
    }

    std::vector<std::uint8_t> annexb;
    if (!impl_->sent_sps_pps) {
        annexb.insert(annexb.end(), {0, 0, 0, 1});
        annexb.insert(annexb.end(), impl_->sps.begin(), impl_->sps.end());
        annexb.insert(annexb.end(), {0, 0, 0, 1});
        annexb.insert(annexb.end(), impl_->pps.begin(), impl_->pps.end());
        impl_->sent_sps_pps = true;
    }
    auto body = AvccToAnnexB(avcc_data, avcc_size);
    if (body.empty()) {
        return media::MediaStatus::Ok();
    }
    annexb.insert(annexb.end(), body.begin(), body.end());

    IMFSample* sample = CreateSampleFromBytes(annexb.data(), annexb.size(), pts_ms * 10000, 333333);
    if (!sample) {
        return media::MediaStatus::Error(media::MediaErrorCode::kPlatformError,
                                         "CreateSample failed");
    }
    HRESULT hr = impl_->mft->ProcessInput(0, sample, 0);
    sample->Release();
    if (FAILED(hr) && hr != MF_E_NOTACCEPTING) {
        return media::MediaStatus::Error(media::MediaErrorCode::kPlatformError,
                                         HrMsg("H264Dec ProcessInput failed", hr));
    }

    std::vector<std::uint8_t> raw;
    std::int64_t out_pts_ms = pts_ms;
    bool got = false;
    while (ProcessOutputDrain(impl_->mft, raw, out_pts_ms, got, &MFVideoFormat_NV12) && got) {
        impl_->RefreshOutputDimensions();
        const std::size_t need_nv12 =
            static_cast<std::size_t>(impl_->stride) * impl_->height * 3 / 2;
        if (raw.size() < need_nv12) continue;

        media::VideoFrame frame;
        frame.width = impl_->width;
        frame.height = impl_->height;
        frame.stride = impl_->width * 4;
        frame.format = media::PixelFormat::kBgra32;
        frame.pts_us = out_pts_ms * 1000;
        frame.frame_seq = ++impl_->seq;
        media::CopySourceTag(frame.source_tag, "stream:h264");
        frame.data.resize(static_cast<std::size_t>(frame.stride) * frame.height);
        Nv12ToBgra32(raw.data(), impl_->width, impl_->height, impl_->stride, frame.data.data());
        out_frames.push_back(std::move(frame));
    }

    return media::MediaStatus::Ok();
}

void H264Decoder::Close() {
    if (impl_->mft) {
        impl_->mft->ProcessMessage(MFT_MESSAGE_NOTIFY_END_OF_STREAM, 0);
        impl_->mft->Release();
        impl_->mft = nullptr;
    }
    impl_->sent_sps_pps = false;
}

bool H264Decoder::is_open() const { return impl_->mft != nullptr; }

// ============================================================
// AacEncoder
// ============================================================
struct AacEncoder::Impl {
    ScopedCom com;
    ScopedMF mf;
    IMFTransform* mft = nullptr;
    AacEncoderConfig cfg;
    std::vector<std::uint8_t> asc;
    std::vector<std::int16_t> pcm16_buf;
};

AacEncoder::AacEncoder() : impl_(std::make_unique<Impl>()) {}
AacEncoder::~AacEncoder() { Close(); }

media::MediaStatus AacEncoder::Open(const AacEncoderConfig& cfg) {
    Close();
    if (!impl_->mf.ok()) {
        return media::MediaStatus::Error(media::MediaErrorCode::kPlatformError, "MFStartup failed");
    }
    impl_->cfg = cfg;

    MFT_REGISTER_TYPE_INFO out_info{MFMediaType_Audio, MFAudioFormat_AAC};
    impl_->mft = ActivateFirstMft(MFT_CATEGORY_AUDIO_ENCODER, nullptr, &out_info);
    if (!impl_->mft) {
        return media::MediaStatus::Error(media::MediaErrorCode::kPlatformError,
                                         "no AAC encoder MFT found");
    }

    IMFMediaType* in_type = nullptr;
    HRESULT hr = MFCreateMediaType(&in_type);
    if (FAILED(hr) || !in_type) {
        Close();
        return media::MediaStatus::Error(media::MediaErrorCode::kPlatformError,
                                         HrMsg("AacEnc CreateMediaType in failed", hr));
    }
    in_type->SetGUID(MF_MT_MAJOR_TYPE, MFMediaType_Audio);
    in_type->SetGUID(MF_MT_SUBTYPE, MFAudioFormat_PCM);
    in_type->SetUINT32(MF_MT_AUDIO_BITS_PER_SAMPLE, 16);
    in_type->SetUINT32(MF_MT_AUDIO_SAMPLES_PER_SECOND, cfg.sample_rate);
    in_type->SetUINT32(MF_MT_AUDIO_NUM_CHANNELS, cfg.channels);
    hr = impl_->mft->SetInputType(0, in_type, 0);
    in_type->Release();
    if (FAILED(hr)) {
        Close();
        return media::MediaStatus::Error(media::MediaErrorCode::kPlatformError,
                                         HrMsg("AacEnc SetInputType failed", hr));
    }

    IMFMediaType* out_type = nullptr;
    hr = MFCreateMediaType(&out_type);
    if (FAILED(hr) || !out_type) {
        Close();
        return media::MediaStatus::Error(media::MediaErrorCode::kPlatformError,
                                         HrMsg("AacEnc CreateMediaType out failed", hr));
    }
    out_type->SetGUID(MF_MT_MAJOR_TYPE, MFMediaType_Audio);
    out_type->SetGUID(MF_MT_SUBTYPE, MFAudioFormat_AAC);
    out_type->SetUINT32(MF_MT_AUDIO_BITS_PER_SAMPLE, 16);
    out_type->SetUINT32(MF_MT_AUDIO_SAMPLES_PER_SECOND, cfg.sample_rate);
    out_type->SetUINT32(MF_MT_AUDIO_NUM_CHANNELS, cfg.channels);
    out_type->SetUINT32(MF_MT_AUDIO_AVG_BYTES_PER_SECOND, (cfg.bitrate_kbps * 1000) / 8);
    out_type->SetUINT32(MF_MT_AAC_PAYLOAD_TYPE, 0);  // Raw AAC (no ADTS)
    hr = impl_->mft->SetOutputType(0, out_type, 0);
    out_type->Release();
    if (FAILED(hr)) {
        Close();
        return media::MediaStatus::Error(media::MediaErrorCode::kPlatformError,
                                         HrMsg("AacEnc SetOutputType failed", hr));
    }

    // Extract 2-byte AudioSpecificConfig from MF_MT_USER_DATA trailing bytes.
    IMFMediaType* cur_out = nullptr;
    if (SUCCEEDED(impl_->mft->GetOutputCurrentType(0, &cur_out)) && cur_out) {
        UINT32 ud_size = 0;
        if (SUCCEEDED(cur_out->GetBlobSize(MF_MT_USER_DATA, &ud_size)) && ud_size >= 2) {
            std::vector<std::uint8_t> ud(ud_size);
            if (SUCCEEDED(cur_out->GetBlob(MF_MT_USER_DATA, ud.data(), ud_size, nullptr))) {
                // HEAACWAVEINFO is 12 bytes followed by AudioSpecificConfig.
                if (ud_size >= 14) {
                    impl_->asc.assign(ud.begin() + 12, ud.end());
                } else {
                    impl_->asc = ud;
                }
            }
        }
        cur_out->Release();
    }
    if (impl_->asc.empty()) {
        // Fallback AAC-LC 48kHz stereo AudioSpecificConfig: 0x11 0x90
        impl_->asc = {0x11, 0x90};
    }

    impl_->mft->ProcessMessage(MFT_MESSAGE_NOTIFY_BEGIN_STREAMING, 0);
    impl_->mft->ProcessMessage(MFT_MESSAGE_NOTIFY_START_OF_STREAM, 0);
    return media::MediaStatus::Ok();
}

media::MediaStatus AacEncoder::EncodeFloatPcm(const media::AudioBlock& block,
                                              std::vector<EncodedAudioPacket>& out_packets) {
    out_packets.clear();
    if (!impl_->mft) {
        return media::MediaStatus::Error(media::MediaErrorCode::kInvalidArgument,
                                         "AAC encoder not open");
    }
    if (block.samples.empty()) return media::MediaStatus::Ok();

    impl_->pcm16_buf.resize(block.samples.size());
    for (std::size_t i = 0; i < block.samples.size(); ++i) {
        const float s = std::clamp(block.samples[i], -1.0f, 1.0f);
        impl_->pcm16_buf[i] = static_cast<std::int16_t>(s * 32767.0f);
    }

    const std::size_t bytes = impl_->pcm16_buf.size() * sizeof(std::int16_t);
    const LONGLONG dur =
        (static_cast<LONGLONG>(block.frame_count) * 10000000LL) / std::max<std::uint32_t>(1, block.sample_rate);
    IMFSample* sample = CreateSampleFromBytes(
        reinterpret_cast<const std::uint8_t*>(impl_->pcm16_buf.data()), bytes, block.pts_us * 10, dur);
    if (!sample) {
        return media::MediaStatus::Error(media::MediaErrorCode::kPlatformError,
                                         "AacEnc CreateSample failed");
    }

    HRESULT hr = impl_->mft->ProcessInput(0, sample, 0);
    sample->Release();
    if (FAILED(hr) && hr != MF_E_NOTACCEPTING) {
        return media::MediaStatus::Error(media::MediaErrorCode::kPlatformError,
                                         HrMsg("AacEnc ProcessInput failed", hr));
    }

    std::vector<std::uint8_t> raw;
    std::int64_t out_pts_ms = block.pts_us / 1000;
    bool got = false;
    while (ProcessOutputDrain(impl_->mft, raw, out_pts_ms, got) && got) {
        if (!raw.empty()) {
            out_packets.push_back(EncodedAudioPacket{std::move(raw), out_pts_ms});
        }
    }
    return media::MediaStatus::Ok();
}

void AacEncoder::Close() {
    if (impl_->mft) {
        impl_->mft->ProcessMessage(MFT_MESSAGE_NOTIFY_END_OF_STREAM, 0);
        impl_->mft->Release();
        impl_->mft = nullptr;
    }
    impl_->pcm16_buf.clear();
}

const std::vector<std::uint8_t>& AacEncoder::audio_specific_config() const { return impl_->asc; }
bool AacEncoder::has_config() const { return !impl_->asc.empty(); }

// ============================================================
// AacDecoder
// ============================================================
struct AacDecoder::Impl {
    ScopedCom com;
    ScopedMF mf;
    IMFTransform* mft = nullptr;
    std::uint32_t sample_rate = 48000;
    std::uint32_t channels = 2;
    std::uint64_t seq = 0;
};

AacDecoder::AacDecoder() : impl_(std::make_unique<Impl>()) {}
AacDecoder::~AacDecoder() { Close(); }

media::MediaStatus AacDecoder::Open(const std::vector<std::uint8_t>& audio_specific_config) {
    Close();
    if (!impl_->mf.ok()) {
        return media::MediaStatus::Error(media::MediaErrorCode::kPlatformError, "MFStartup failed");
    }
    if (audio_specific_config.size() < 2) {
        return media::MediaStatus::Error(media::MediaErrorCode::kInvalidArgument,
                                         "invalid AudioSpecificConfig");
    }

    // Parse sample rate index & channel configuration from ASC.
    static constexpr std::uint32_t kRates[13] = {96000, 88200, 64000, 48000, 44100, 32000, 24000,
                                                 22050, 16000, 12000, 11025, 8000,  7350};
    const std::uint8_t sr_idx = static_cast<std::uint8_t>(
        ((audio_specific_config[0] & 0x07) << 1) | ((audio_specific_config[1] >> 7) & 0x01));
    const std::uint8_t ch_cfg = static_cast<std::uint8_t>((audio_specific_config[1] >> 3) & 0x0F);
    if (sr_idx < 13) impl_->sample_rate = kRates[sr_idx];
    if (ch_cfg > 0 && ch_cfg <= 8) impl_->channels = ch_cfg;

    MFT_REGISTER_TYPE_INFO in_info{MFMediaType_Audio, MFAudioFormat_AAC};
    impl_->mft = ActivateFirstMft(MFT_CATEGORY_AUDIO_DECODER, &in_info, nullptr);
    if (!impl_->mft) {
        return media::MediaStatus::Error(media::MediaErrorCode::kPlatformError,
                                         "no AAC decoder MFT found");
    }

    // Build HEAACWAVEINFO + ASC user data blob (12 zero bytes + ASC).
    std::vector<std::uint8_t> user_data(12 + audio_specific_config.size(), 0);
    std::memcpy(user_data.data() + 12, audio_specific_config.data(), audio_specific_config.size());

    IMFMediaType* in_type = nullptr;
    HRESULT hr = MFCreateMediaType(&in_type);
    if (FAILED(hr) || !in_type) {
        Close();
        return media::MediaStatus::Error(media::MediaErrorCode::kPlatformError,
                                         HrMsg("AacDec CreateMediaType failed", hr));
    }
    in_type->SetGUID(MF_MT_MAJOR_TYPE, MFMediaType_Audio);
    in_type->SetGUID(MF_MT_SUBTYPE, MFAudioFormat_AAC);
    in_type->SetUINT32(MF_MT_AUDIO_SAMPLES_PER_SECOND, impl_->sample_rate);
    in_type->SetUINT32(MF_MT_AUDIO_NUM_CHANNELS, impl_->channels);
    in_type->SetUINT32(MF_MT_AAC_PAYLOAD_TYPE, 0);
    in_type->SetBlob(MF_MT_USER_DATA, user_data.data(), static_cast<UINT32>(user_data.size()));
    hr = impl_->mft->SetInputType(0, in_type, 0);
    in_type->Release();
    if (FAILED(hr)) {
        Close();
        return media::MediaStatus::Error(media::MediaErrorCode::kPlatformError,
                                         HrMsg("AacDec SetInputType failed", hr));
    }

    // Prefer float32 PCM output.
    bool set_out = false;
    for (DWORD i = 0;; ++i) {
        IMFMediaType* out_type = nullptr;
        if (FAILED(impl_->mft->GetOutputAvailableType(0, i, &out_type)) || !out_type) break;
        GUID subtype{};
        out_type->GetGUID(MF_MT_SUBTYPE, &subtype);
        if (IsEqualGUID(subtype, MFAudioFormat_Float)) {
            if (SUCCEEDED(impl_->mft->SetOutputType(0, out_type, 0))) {
                set_out = true;
                out_type->Release();
                break;
            }
        }
        out_type->Release();
    }
    if (!set_out) {
        IMFMediaType* out_type = nullptr;
        if (SUCCEEDED(impl_->mft->GetOutputAvailableType(0, 0, &out_type)) && out_type) {
            impl_->mft->SetOutputType(0, out_type, 0);
            out_type->Release();
        }
    }

    impl_->mft->ProcessMessage(MFT_MESSAGE_NOTIFY_BEGIN_STREAMING, 0);
    impl_->mft->ProcessMessage(MFT_MESSAGE_NOTIFY_START_OF_STREAM, 0);
    return media::MediaStatus::Ok();
}

media::MediaStatus AacDecoder::DecodeRawAac(const std::uint8_t* data,
                                            std::size_t size,
                                            std::int64_t pts_ms,
                                            std::vector<media::AudioBlock>& out_blocks) {
    out_blocks.clear();
    if (!impl_->mft) {
        return media::MediaStatus::Error(media::MediaErrorCode::kInvalidArgument,
                                         "AAC decoder not open");
    }
    if (!data || size == 0) return media::MediaStatus::Ok();

    IMFSample* sample = CreateSampleFromBytes(data, size, pts_ms * 10000, 213333);
    if (!sample) {
        return media::MediaStatus::Error(media::MediaErrorCode::kPlatformError,
                                         "AacDec CreateSample failed");
    }
    HRESULT hr = impl_->mft->ProcessInput(0, sample, 0);
    sample->Release();
    if (FAILED(hr) && hr != MF_E_NOTACCEPTING) {
        return media::MediaStatus::Error(media::MediaErrorCode::kPlatformError,
                                         HrMsg("AacDec ProcessInput failed", hr));
    }

    std::vector<std::uint8_t> raw;
    std::int64_t out_pts_ms = pts_ms;
    bool got = false;
    while (ProcessOutputDrain(impl_->mft, raw, out_pts_ms, got, &MFAudioFormat_Float) && got) {
        const std::size_t num_floats = raw.size() / sizeof(float);
        if (num_floats == 0) continue;
        media::AudioBlock block;
        block.sample_rate = impl_->sample_rate;
        block.channels = impl_->channels;
        block.frame_count =
            static_cast<std::uint32_t>(num_floats / std::max<std::uint32_t>(1, impl_->channels));
        block.pts_us = out_pts_ms * 1000;
        block.block_seq = ++impl_->seq;
        media::CopySourceTag(block.source_tag, "stream:aac");
        block.samples.resize(num_floats);
        std::memcpy(block.samples.data(), raw.data(), num_floats * sizeof(float));

        double sum_sq = 0.0;
        float peak = 0.0f;
        for (float s : block.samples) {
            const float a = std::fabs(s);
            if (a > peak) peak = a;
            sum_sq += static_cast<double>(s) * static_cast<double>(s);
        }
        block.rms = static_cast<float>(std::sqrt(sum_sq / num_floats));
        block.peak = peak;
        out_blocks.push_back(std::move(block));
    }
    return media::MediaStatus::Ok();
}

void AacDecoder::Close() {
    if (impl_->mft) {
        impl_->mft->ProcessMessage(MFT_MESSAGE_NOTIFY_END_OF_STREAM, 0);
        impl_->mft->Release();
        impl_->mft = nullptr;
    }
}

bool AacDecoder::is_open() const { return impl_->mft != nullptr; }

}  // namespace livemesh::streaming
