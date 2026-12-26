#include "livemesh/streaming/mf_codec.hpp"

#include "livemesh/media/frame_pool.hpp"
#include "livemesh/streaming/flv.hpp"

#include <windows.h>
#include <codecapi.h>
#include <icodecapi.h>
#include <mfapi.h>
#include <mferror.h>
#include <mfidl.h>
#include <mftransform.h>
#include <objbase.h>
#include <oleauto.h>
#include <wrl/client.h>

#include <algorithm>
#include <array>
#include <cmath>
#include <cstdio>
#include <cstring>
#include <limits>
#include <span>
#include <utility>
#include <vector>

namespace livemesh::streaming {
namespace {

using Microsoft::WRL::ComPtr;
using media::MediaErrorCode;
using media::MediaStatus;
using Bytes = std::span<const std::uint8_t>;
using MutableBytes = std::span<std::uint8_t>;

constexpr LONGLONG k100nsPerSecond = 10000000;
constexpr DWORD kCompressedVideoCapacity = 4 * 1024 * 1024;
constexpr DWORD kCompressedAudioCapacity = 8192;
constexpr DWORD kPcm16Capacity = 16 * 1024 * sizeof(std::int16_t);  // Interleaved values.
constexpr auto kNoSampleTime = std::numeric_limits<LONGLONG>::min();
constexpr std::size_t kAacWaveInfoBytes = 12;  // HEAACWAVEINFO fields after WAVEFORMATEX.
constexpr UINT32 kAacLcProfileLevel2 = 0x29;
constexpr std::uint32_t kVideoMaxWidth = 4096;
constexpr std::uint32_t kVideoMaxHeight = 2304;
constexpr GUID kMfLowLatency = {
    0x9c27891a, 0xed7a, 0x40e1, {0x88, 0xe8, 0xb2, 0x27, 0x27, 0xa0, 0x24, 0xee}};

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

MediaStatus MftStatus(const char* operation, HRESULT hr) {
    if (SUCCEEDED(hr)) return MediaStatus::Ok();
    auto code = MediaErrorCode::kPlatformError;
    if (hr == MF_E_INVALIDMEDIATYPE || hr == MF_E_BUFFERTOOSMALL) {
        code = MediaErrorCode::kUnsupportedFormat;
    }
    return MediaStatus::Error(code, HrMsg(operation, hr));
}

bool IsUnsupportedCodecControl(HRESULT hr) {
    return hr == S_FALSE || hr == E_NOTIMPL ||
           hr == HRESULT_FROM_WIN32(ERROR_NOT_SUPPORTED) ||
           hr == HRESULT_FROM_WIN32(ERROR_NOT_FOUND) ||  // E_PROP_ID_UNSUPPORTED
           hr == HRESULT_FROM_WIN32(ERROR_SET_NOT_FOUND);  // E_PROP_SET_UNSUPPORTED
}

bool ValidVideoBitrate(std::uint32_t bitrate_kbps) {
    return bitrate_kbps != 0 && bitrate_kbps <= std::numeric_limits<UINT32>::max() / 1000;
}

bool ScalesTo100ns(std::int64_t time, LONGLONG scale) {
    return time >= std::numeric_limits<LONGLONG>::min() / scale &&
           time <= std::numeric_limits<LONGLONG>::max() / scale;
}

std::int64_t AsMillisecondsInMicroseconds(std::int64_t time) {
    return (time / 1000) * 1000;
}


IMFTransform* ActivateFirstMft(const GUID& category,
                               const MFT_REGISTER_TYPE_INFO* in_type,
                               const MFT_REGISTER_TYPE_INFO* out_type) {
    IMFActivate** activates = nullptr;
    UINT32 count = 0;
    const UINT32 flags = MFT_ENUM_FLAG_SYNCMFT | MFT_ENUM_FLAG_LOCALMFT | MFT_ENUM_FLAG_SORTANDFILTER;
    HRESULT hr = MFTEnumEx(category, flags, in_type, out_type, &activates, &count);
    if (FAILED(hr) || !activates) {
        CoTaskMemFree(activates);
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

void Nv12ToBgra32(const std::uint8_t* y_plane,
                  const std::uint8_t* uv_plane,
                  std::uint32_t width,
                  std::uint32_t height,
                  std::uint32_t src_stride,
                  std::uint8_t* bgra) {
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

class BufferLock {
public:
    explicit BufferLock(IMFMediaBuffer* buffer) : buffer_(buffer) {
        hr = buffer_->Lock(&data, nullptr, &length);
    }
    ~BufferLock() { if (SUCCEEDED(hr)) buffer_->Unlock(); }
    BufferLock(const BufferLock&) = delete;
    BufferLock& operator=(const BufferLock&) = delete;

    BYTE* data = nullptr;
    DWORD length = 0;
    HRESULT hr;

private:
    IMFMediaBuffer* buffer_;
};

struct SampleStorage {
    ComPtr<IMFSample> sample;
    ComPtr<IMFMediaBuffer> buffer;

    HRESULT Allocate(DWORD capacity, DWORD alignment) {
        HRESULT hr = MFCreateSample(sample.ReleaseAndGetAddressOf());
        if (FAILED(hr)) return hr;
        hr = alignment > 1
                 ? MFCreateAlignedMemoryBuffer(capacity, alignment - 1, buffer.ReleaseAndGetAddressOf())
                 : MFCreateMemoryBuffer(capacity, buffer.ReleaseAndGetAddressOf());
        if (FAILED(hr)) return hr;
        return sample->AddBuffer(buffer.Get());
    }
};

class InputSamples {
public:
    HRESULT Configure(IMFTransform* mft, DWORD capacity) {
        HRESULT hr = mft->GetInputStreamInfo(0, &info_);
        if (FAILED(hr)) return hr;
        capacity_ = std::max(capacity, info_.cbSize);
        if (capacity_ == 0) return E_INVALIDARG;
        // A synchronous MFT that doesn't hold its inputs can reuse a sample
        // after draining output. The AAC decoder explicitly holds inputs (even
        // through many output calls); relinquish those small compressed buffers
        // instead of guessing when it is safe to overwrite one.
        holds_ = (info_.dwFlags & (MFT_INPUT_STREAM_HOLDS_BUFFERS |
                                  MFT_INPUT_STREAM_PROCESSES_IN_PLACE)) != 0;
        return holds_ ? S_OK : reusable_.Allocate(capacity_, info_.cbAlignment);
    }

    template <typename Write>
    HRESULT Prepare(std::size_t size, LONGLONG time, LONGLONG duration, Write write,
                    IMFSample*& prepared) {
        if (size > capacity_) return MF_E_BUFFERTOOSMALL;
        auto& storage = holds_ ? in_flight_ : reusable_;
        if (holds_) {
            const auto hr = storage.Allocate(std::max(static_cast<DWORD>(size), info_.cbSize),
                                             info_.cbAlignment);
            if (FAILED(hr)) return hr;
        }
        auto* sample = storage.sample.Get();
        HRESULT hr = sample->DeleteAllItems();
        if (SUCCEEDED(hr)) hr = sample->SetSampleFlags(0);
        if (SUCCEEDED(hr)) hr = sample->SetSampleTime(time);
        if (SUCCEEDED(hr)) hr = sample->SetSampleDuration(duration);
        if (FAILED(hr)) return hr;
        {
            BufferLock locked(storage.buffer.Get());
            if (FAILED(locked.hr)) return locked.hr;
            write(MutableBytes{locked.data, size});
        }
        hr = storage.buffer->SetCurrentLength(static_cast<DWORD>(size));
        if (SUCCEEDED(hr)) prepared = sample;
        return hr;
    }

    void Submitted() { in_flight_ = {}; }

private:
    SampleStorage reusable_, in_flight_;
    MFT_INPUT_STREAM_INFO info_{};
    DWORD capacity_ = 0;
    bool holds_ = false;
};

HRESULT SampleBuffer(IMFSample* sample, ComPtr<IMFMediaBuffer>& buffer) {
    DWORD count = 0;
    HRESULT hr = sample->GetBufferCount(&count);
    if (FAILED(hr)) return hr;
    if (count == 1) return sample->GetBufferByIndex(0, buffer.GetAddressOf());
    if (count == 0) return S_FALSE;
    // The inbox CPU codecs use one buffer. Merge only when a transform
    // explicitly delivers multiple buffers for a sample.
    return sample->ConvertToContiguousBuffer(buffer.GetAddressOf());
}

template <typename Consume>
HRESULT WithSampleBytes(IMFSample* sample, Consume consume) {
    ComPtr<IMFMediaBuffer> buffer;
    HRESULT hr = SampleBuffer(sample, buffer);
    if (hr != S_OK) return hr;
    BufferLock locked(buffer.Get());
    if (FAILED(locked.hr)) return locked.hr;
    return locked.length == 0 ? S_OK : consume(Bytes{locked.data, locked.length});
}

std::int64_t SampleTimeUs(IMFSample* sample, std::int64_t fallback_us) {
    LONGLONG time = kNoSampleTime;
    return SUCCEEDED(sample->GetSampleTime(&time)) && time != kNoSampleTime ? time / 10 : fallback_us;
}

// The low-latency, baseline RTC H.264 stream has no B frames. Queue its RTP
// presentation times in decode order, rather than using the decoder's stream-
// relative clock (which may start at zero even for a late join).
class VideoPresentationTimes {
public:
    bool full() const { return size_ == times_.size(); }
    void Push(std::int64_t pts) { times_[(start_ + size_++) % times_.size()] = pts; }
    std::int64_t Pop(std::int64_t fallback) {
        if (size_ == 0) return fallback;
        const auto pts = times_[start_];
        start_ = (start_ + 1) % times_.size();
        --size_;
        return pts;
    }

private:
    std::array<std::int64_t, 32> times_{};
    std::size_t start_ = 0;
    std::size_t size_ = 0;
};

// Common synchronous, single-stream MFT I/O. Only the reported sample
// allocation models are used; reused output never escapes the drain callback.
class TransformIo {
public:
    HRESULT Configure(IMFTransform* mft, DWORD input_capacity) {
        auto hr = input_.Configure(mft, input_capacity);
        if (SUCCEEDED(hr)) hr = ConfigureOutput(mft);
        input_pending_ = false;
        if (SUCCEEDED(hr)) hr = mft->ProcessMessage(MFT_MESSAGE_NOTIFY_BEGIN_STREAMING, 0);
        if (SUCCEEDED(hr)) hr = mft->ProcessMessage(MFT_MESSAGE_NOTIFY_START_OF_STREAM, 0);
        return hr;
    }

    template <typename Write, typename DrainAll, typename BeforeInput, typename AfterInput>
    HRESULT Submit(IMFTransform* mft, std::size_t size, std::int64_t pts_us, LONGLONG duration,
                   Write write, DrainAll drain, BeforeInput before_input, AfterInput after_input) {
        if (input_pending_) {
            // A previous consumer error may have interrupted ProcessOutput.
            // Don't overwrite the reusable input until draining it succeeds.
            const HRESULT hr = drain();
            if (FAILED(hr)) return hr;
        }
        IMFSample* sample = nullptr;
        HRESULT hr = input_.Prepare(size, pts_us * 10, duration, write, sample);
        if (FAILED(hr)) return hr;
        if (!sample) return E_UNEXPECTED;

        hr = before_input();
        if (SUCCEEDED(hr)) hr = mft->ProcessInput(0, sample, 0);
        if (hr == MF_E_NOTACCEPTING) {
            hr = drain();
            if (SUCCEEDED(hr)) hr = before_input();
            if (SUCCEEDED(hr)) hr = mft->ProcessInput(0, sample, 0);
        }
        input_.Submitted();
        if (FAILED(hr)) return hr;
        input_pending_ = true;
        after_input();
        return drain();
    }

    template <typename Retype, typename Consume>
    HRESULT Drain(IMFTransform* mft, Retype retype, Consume consume) {
        unsigned stream_changes = 0;
        for (;;) {
            auto* supplied = output_.sample.Get();
            if (supplied) {
                HRESULT hr = supplied->DeleteAllItems();
                if (SUCCEEDED(hr)) hr = supplied->SetSampleFlags(0);
                if (SUCCEEDED(hr)) hr = supplied->SetSampleTime(kNoSampleTime);
                if (SUCCEEDED(hr)) hr = output_.buffer->SetCurrentLength(0);
                if (FAILED(hr)) return hr;
            }
            MFT_OUTPUT_DATA_BUFFER odb{};
            odb.pSample = supplied;
            DWORD status = 0;
            HRESULT hr = mft->ProcessOutput(0, 1, &odb, &status);
            ComPtr<IMFCollection> events;
            events.Attach(odb.pEvents);
            ComPtr<IMFSample> owned;
            if (odb.pSample != supplied) owned.Attach(odb.pSample);

            if (hr == MF_E_TRANSFORM_NEED_MORE_INPUT) {
                input_pending_ = false;
                return S_OK;
            }
            if (hr == MF_E_TRANSFORM_STREAM_CHANGE) {
                if (++stream_changes > 4) return hr;
                hr = retype();
                if (SUCCEEDED(hr)) hr = ConfigureOutput(mft);
                if (FAILED(hr)) return hr;
                continue;
            }
            if (FAILED(hr)) return hr;
            if (odb.pSample && (odb.dwStatus & MFT_OUTPUT_DATA_BUFFER_NO_SAMPLE) !=
                                   MFT_OUTPUT_DATA_BUFFER_NO_SAMPLE) {
                hr = consume(odb.pSample);
                if (FAILED(hr)) return hr;
            }
        }
    }

private:
    HRESULT ConfigureOutput(IMFTransform* mft) {
        MFT_OUTPUT_STREAM_INFO info{};
        HRESULT hr = mft->GetOutputStreamInfo(0, &info);
        if (FAILED(hr)) return hr;
        output_ = {};
        if (info.dwFlags & MFT_OUTPUT_STREAM_PROVIDES_SAMPLES) return S_OK;
        // Optional caller allocation is used when the MFT tells us its size.
        if (info.cbSize == 0 && (info.dwFlags & MFT_OUTPUT_STREAM_CAN_PROVIDE_SAMPLES)) return S_OK;
        return output_.Allocate(std::max<DWORD>(info.cbSize, 65536), info.cbAlignment);
    }

    InputSamples input_;
    SampleStorage output_;
    bool input_pending_ = false;
};

void CloseTransform(IMFTransform*& mft, TransformIo& io) {
    if (mft) {
        mft->ProcessMessage(MFT_MESSAGE_NOTIFY_END_OF_STREAM, 0);
        mft->ProcessMessage(MFT_MESSAGE_COMMAND_FLUSH, 0);
        mft->ProcessMessage(MFT_MESSAGE_NOTIFY_END_STREAMING, 0);
        mft->Release();
        mft = nullptr;
    }
    io = {};
}

HRESULT SelectOutputType(IMFTransform* mft, const GUID& preferred, IMFMediaType** selected) {
    for (DWORD index = 0;; ++index) {
        ComPtr<IMFMediaType> type;
        HRESULT hr = mft->GetOutputAvailableType(0, index, type.GetAddressOf());
        if (FAILED(hr)) return hr == MF_E_NO_MORE_TYPES ? MF_E_INVALIDMEDIATYPE : hr;
        GUID subtype{};
        if (SUCCEEDED(type->GetGUID(MF_MT_SUBTYPE, &subtype)) && subtype == preferred &&
            SUCCEEDED(mft->SetOutputType(0, type.Get(), 0))) {
            *selected = type.Detach();
            return S_OK;
        }
    }
}

struct StartCode {
    std::size_t offset;
    std::size_t length;
};

StartCode FindStartCode(Bytes data, std::size_t offset) {
    for (std::size_t i = offset; i + 2 < data.size(); ++i) {
        if (data[i] != 0 || data[i + 1] != 0) continue;
        if (data[i + 2] == 1) return {i, 3};
        if (data[i + 2] == 0 && i + 3 < data.size() && data[i + 3] == 1) return {i, 4};
    }
    return {data.size(), 0};
}

constexpr std::array<std::uint8_t, 4> kAnnexBStartCode{0, 0, 0, 1};

std::uint32_t ReadNaluLength(Bytes bytes) {
    return (std::uint32_t{bytes[0]} << 24) | (std::uint32_t{bytes[1]} << 16) |
           (std::uint32_t{bytes[2]} << 8) | bytes[3];
}

std::uint8_t NaluType(Bytes nalu) { return nalu[0] & 0x1f; }

// Use the same avcC layout as the FLV helper, but keep the hot-path result
// in pre-reserved storage rather than allocating when parameter sets change.
void WriteAvcDecoderConfigRecord(Bytes sps, Bytes pps, std::vector<std::uint8_t>& out) {
    out.clear();
    out.insert(out.end(), {1, sps[1], sps[2], sps[3], 0xff, 0xe1});
    const auto append = [&](Bytes nalu) {
        out.push_back(static_cast<std::uint8_t>(nalu.size() >> 8));
        out.push_back(static_cast<std::uint8_t>(nalu.size()));
        out.insert(out.end(), nalu.begin(), nalu.end());
    };
    append(sps);
    out.push_back(1);
    append(pps);
}

// C3 writes into an owned frame. RTC acquires the actual final destination and
// never grows a pool slot (or stages a duplicate decoded frame).
template <typename T, typename Element, typename Sink, typename Fill>
HRESULT DeliverDecoded(std::vector<T>* owned, media::FramePool<T>* pool, const Sink* sink,
                       std::vector<Element> T::*storage, std::size_t size, Fill fill) {
    if (owned) {
        auto& item = owned->emplace_back();
        (item.*storage).resize(size);
        fill(item);
        return S_OK;
    }
    auto* item = pool->Acquire();
    if (!item) return S_OK;
    if ((item->*storage).capacity() < size) {
        pool->Release(item);
        return MF_E_BUFFERTOOSMALL;
    }
    (item->*storage).resize(size);
    fill(*item);
    (*sink)(item);
    return S_OK;
}

}  // namespace

// ============================================================
// H264Encoder
// ============================================================
struct H264Encoder::Impl {
    ScopedCom com;
    ScopedMF mf;
    IMFTransform* mft = nullptr;
    TransformIo io;
    ComPtr<ICodecAPI> encoder_api;
    HRESULT encoder_api_status = E_NOINTERFACE;
    H264EncoderConfig cfg;
    std::uint32_t applied_bitrate_kbps = 0;
    DWORD nv12_bytes = 0;
    UINT32 gop_frames = 0;
    std::uint64_t submitted_frames = 0;
    bool idr_requested = false;
    std::vector<std::uint8_t> avcc;
    std::vector<std::uint8_t> sps;
    std::vector<std::uint8_t> pps;
    std::vector<std::uint8_t> avc_config;

    HRESULT RequestPeriodicIdr() {
        if (!idr_requested && (gop_frames == 0 || submitted_frames % gop_frames != 0)) return S_OK;
        // GOP size alone can produce non-IDR intra pictures on the inbox MFT.
        // A fresh stream without the property naturally starts at a recovery point.
        if (!encoder_api) return idr_requested && submitted_frames != 0 ? E_NOINTERFACE : S_OK;
        VARIANT force{};
        force.vt = VT_UI4;
        force.ulVal = 1;
        const HRESULT hr = encoder_api->SetValue(&CODECAPI_AVEncVideoForceKeyFrame, &force);
        if (idr_requested && submitted_frames != 0 && hr != S_OK) return FAILED(hr) ? hr : E_FAIL;
        return S_OK;
    }

    MediaStatus VerifyBitrate(UINT32 expected) {
        VARIANT actual{};
        const auto hr = encoder_api->GetValue(&CODECAPI_AVEncCommonMeanBitRate, &actual);
        if (hr == S_OK && actual.vt == VT_UI4 && actual.ulVal == expected) {
            return MediaStatus::Ok();
        }
        // Successful SetValue without the matching readback is not reliable evidence.
        VariantClear(&actual);
        applied_bitrate_kbps = 0;  // Encoder state is now unknown.
        return MediaStatus::Error(MediaErrorCode::kPlatformError,
                                  HrMsg("H.264 runtime bitrate readback did not match", hr));
    }

    HRESULT ReadAccessUnit(Bytes annexb, bool& keyframe, bool config_only = false) {
        avcc.clear();
        keyframe = false;
        bool config_changed = false;
        for (auto start = FindStartCode(annexb, 0); start.length != 0;) {
            const auto begin = start.offset + start.length;
            start = FindStartCode(annexb, begin);
            if (start.offset == begin) continue;
            const auto nalu = annexb.subspan(begin, start.offset - begin);
            const auto type = NaluType(nalu);
            if (type == 7 || type == 8) {
                auto& saved = type == 7 ? sps : pps;
                if (nalu.size() > std::numeric_limits<std::uint16_t>::max()) return MF_E_INVALIDMEDIATYPE;
                if (!std::equal(nalu.begin(), nalu.end(), saved.begin(), saved.end())) {
                    saved.assign(nalu.begin(), nalu.end());
                    config_changed = true;
                }
                continue;
            }
            if (config_only) continue;
            if (avcc.size() + 4 + nalu.size() > avcc.capacity()) return MF_E_BUFFERTOOSMALL;
            const auto n = static_cast<std::uint32_t>(nalu.size());
            avcc.insert(avcc.end(), {static_cast<std::uint8_t>(n >> 24),
                                     static_cast<std::uint8_t>(n >> 16),
                                     static_cast<std::uint8_t>(n >> 8),
                                     static_cast<std::uint8_t>(n)});
            avcc.insert(avcc.end(), nalu.begin(), nalu.end());
            keyframe |= (type == 5);
        }
        if (config_changed && sps.size() >= 4 && !pps.empty()) {
            WriteAvcDecoderConfigRecord(sps, pps, avc_config);
        }
        return S_OK;
    }

    HRESULT ReadSequenceHeader() {
        ComPtr<IMFMediaType> type;
        HRESULT hr = mft->GetOutputCurrentType(0, type.GetAddressOf());
        if (FAILED(hr)) return hr;
        // Some encoders expose SPS/PPS in the media type instead of including
        // them in their output samples. Fetch this once at negotiation.
        BYTE* data = nullptr;
        UINT32 size = 0;
        hr = type->GetAllocatedBlob(MF_MT_MPEG_SEQUENCE_HEADER, &data, &size);
        std::unique_ptr<BYTE, decltype(&CoTaskMemFree)> header(data, CoTaskMemFree);
        if (hr == MF_E_ATTRIBUTENOTFOUND) return S_OK;
        if (FAILED(hr)) return hr;
        bool unused_keyframe = false;
        return ReadAccessUnit({header.get(), size}, unused_keyframe, true);
    }

    HRESULT Drain(std::int64_t fallback_pts, const EncodedVideoSink& sink) {
        return io.Drain(mft, [&] {
            ComPtr<IMFMediaType> type;
            const auto hr = SelectOutputType(mft, MFVideoFormat_H264, type.GetAddressOf());
            return SUCCEEDED(hr) ? ReadSequenceHeader() : hr;
        }, [&](IMFSample* sample) {
            return WithSampleBytes(sample, [&](Bytes raw) {
                bool keyframe = false;
                const HRESULT hr = ReadAccessUnit(raw, keyframe);
                if (SUCCEEDED(hr) && !avcc.empty()) sink(avcc, SampleTimeUs(sample, fallback_pts), keyframe);
                return hr;
            });
        });
    }
};

H264Encoder::H264Encoder() : impl_(std::make_unique<Impl>()) {}
H264Encoder::~H264Encoder() { Close(); }

media::MediaStatus H264Encoder::Open(const H264EncoderConfig& cfg) {
    Close();
    if (!impl_->mf.ok()) {
        return media::MediaStatus::Error(media::MediaErrorCode::kPlatformError, "MFStartup failed");
    }
    impl_->cfg = cfg;
    if (cfg.width == 0 || cfg.width > kVideoMaxWidth || (cfg.width % 2) != 0 ||
        cfg.height == 0 || cfg.height > kVideoMaxHeight || (cfg.height % 2) != 0 ||
        cfg.fps == 0 || cfg.fps > k100nsPerSecond || !ValidVideoBitrate(cfg.bitrate_kbps) ||
        cfg.gop_sec > std::numeric_limits<UINT32>::max() / cfg.fps) {
        return MediaStatus::Error(MediaErrorCode::kInvalidArgument,
                                  "invalid H.264 encoder dimensions, rate or GOP");
    }

    MFT_REGISTER_TYPE_INFO out_info{MFMediaType_Video, MFVideoFormat_H264};
    impl_->mft = ActivateFirstMft(MFT_CATEGORY_VIDEO_ENCODER, nullptr, &out_info);
    if (!impl_->mft) {
        return media::MediaStatus::Error(media::MediaErrorCode::kPlatformError,
                                         "no H.264 encoder MFT found");
    }

    // Static codec properties precede the output media type. Keep ICodecAPI to
    // request a periodic IDR rather than relying on the GOP's intra pictures.
    impl_->gop_frames = std::max<UINT32>(1, cfg.fps * cfg.gop_sec);
    impl_->encoder_api_status = impl_->mft->QueryInterface(IID_PPV_ARGS(impl_->encoder_api.GetAddressOf()));
    if (impl_->encoder_api) {
        VARIANT v{};
        v.vt = VT_UI4;
        v.ulVal = eAVEncCommonRateControlMode_CBR;
        impl_->encoder_api->SetValue(&CODECAPI_AVEncCommonRateControlMode, &v);
        v.ulVal = cfg.bitrate_kbps * 1000;
        impl_->encoder_api->SetValue(&CODECAPI_AVEncCommonMeanBitRate, &v);
        v.ulVal = impl_->gop_frames;
        impl_->encoder_api->SetValue(&CODECAPI_AVEncMPVGOPSize, &v);
        v.ulVal = 0;
        impl_->encoder_api->SetValue(&CODECAPI_AVEncMPVDefaultBPictureCount, &v);
        VARIANT ll{};
        ll.vt = VT_BOOL;
        ll.boolVal = VARIANT_TRUE;
        impl_->encoder_api->SetValue(&CODECAPI_AVLowLatencyMode, &ll);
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

    impl_->nv12_bytes = cfg.width * cfg.height * 3 / 2;
    impl_->avcc.reserve(kCompressedVideoCapacity);
    constexpr auto kMaxParameterSetBytes = std::numeric_limits<std::uint16_t>::max();
    impl_->sps.reserve(kMaxParameterSetBytes);
    impl_->pps.reserve(kMaxParameterSetBytes);
    impl_->avc_config.reserve(11 + 2 * kMaxParameterSetBytes);
    hr = impl_->io.Configure(impl_->mft, impl_->nv12_bytes);
    if (SUCCEEDED(hr)) hr = impl_->ReadSequenceHeader();
    if (FAILED(hr)) Close();
    else impl_->applied_bitrate_kbps = cfg.bitrate_kbps;
    return MftStatus("H.264 encoder stream setup", hr);
}

void H264Encoder::RequestIdr() { impl_->idr_requested = true; }

media::MediaStatus H264Encoder::SetBitrateKbps(std::uint32_t bitrate_kbps) {
    if (!impl_->mft || !ValidVideoBitrate(bitrate_kbps)) {
        return MediaStatus::Error(MediaErrorCode::kInvalidArgument, "encoder not open or invalid H.264 bitrate");
    }
    if (impl_->applied_bitrate_kbps == bitrate_kbps) return MediaStatus::Ok();

    const auto* property = &CODECAPI_AVEncCommonMeanBitRate;
    HRESULT hr = impl_->encoder_api_status;
    if (impl_->encoder_api) {
        hr = impl_->encoder_api->IsSupported(property);
        if (hr == S_OK) hr = impl_->encoder_api->IsModifiable(property);
        if (hr == S_OK) {
            VARIANT rate{};
            rate.vt = VT_UI4;
            rate.ulVal = bitrate_kbps * 1000;
            hr = impl_->encoder_api->SetValue(property, &rate);
            if (hr == S_OK) {
                auto status = impl_->VerifyBitrate(bitrate_kbps * 1000);
                if (status.ok()) {
                    impl_->applied_bitrate_kbps = bitrate_kbps;
                    impl_->cfg.bitrate_kbps = bitrate_kbps;
                }
                return status;
            }
        }
    }
    if (!(IsUnsupportedCodecControl(hr) || (!impl_->encoder_api && hr == E_NOINTERFACE))) {
        return MediaStatus::Error(MediaErrorCode::kPlatformError, HrMsg("H.264 runtime bitrate control failed", hr));
    }

    // Feedback policy limits the call frequency. Only a demonstrated lack of
    // runtime support permits a reopen; keep the format and caller's input PTS.
    auto cfg = impl_->cfg;
    cfg.bitrate_kbps = bitrate_kbps;
    auto status = Open(cfg);
    if (!status.ok()) return status;
    ComPtr<IMFMediaType> type;
    hr = impl_->mft->GetOutputCurrentType(0, type.GetAddressOf());
    UINT32 negotiated_bps = 0;
    if (SUCCEEDED(hr)) hr = type->GetUINT32(MF_MT_AVG_BITRATE, &negotiated_bps);
    if (FAILED(hr) || negotiated_bps != bitrate_kbps * 1000) {
        impl_->applied_bitrate_kbps = 0;
        return MediaStatus::Error(MediaErrorCode::kPlatformError,
                                  HrMsg("reopened H.264 output bitrate did not match", hr));
    }
    RequestIdr();
    return MediaStatus::Ok();
}

std::uint32_t H264Encoder::applied_bitrate_kbps() const { return impl_->applied_bitrate_kbps; }

media::MediaStatus H264Encoder::EncodeBgra32(const media::VideoFrame& frame,
                                             std::vector<EncodedVideoPacket>& out_packets) {
    out_packets.clear();
    return EncodeBgra32To(frame, [&](Bytes avcc, std::int64_t pts_us, bool keyframe) {
        const auto pts_ms = pts_us / 1000;
        out_packets.push_back({{avcc.begin(), avcc.end()}, pts_ms, pts_ms, keyframe});
    });
}

media::MediaStatus H264Encoder::EncodeBgra32To(const media::VideoFrame& frame,
                                               const EncodedVideoSink& sink) {
    if (!impl_->mft || !sink) {
        return MediaStatus::Error(MediaErrorCode::kInvalidArgument, "H.264 encoder or sink unavailable");
    }
    if (frame.format != media::PixelFormat::kBgra32 || frame.width != impl_->cfg.width ||
        frame.height != impl_->cfg.height || frame.stride < frame.width * 4 ||
        frame.data.size() / frame.height < frame.stride || !ScalesTo100ns(frame.pts_us, 10)) {
        return MediaStatus::Error(MediaErrorCode::kInvalidArgument, "invalid BGRA32 frame");
    }
    const HRESULT hr = impl_->io.Submit(
        impl_->mft, impl_->nv12_bytes, frame.pts_us, k100nsPerSecond / impl_->cfg.fps,
        [&](MutableBytes dst) {
            Bgra32ToNv12(frame.data.data(), frame.width, frame.height, frame.stride, dst.data());
        },
        [&] { return impl_->Drain(frame.pts_us, sink); },
        [&] { return impl_->RequestPeriodicIdr(); }, [&] {
            ++impl_->submitted_frames;
            impl_->idr_requested = false;
        });
    return MftStatus("H.264 encode", hr);
}

media::MediaStatus H264Encoder::Flush(std::vector<EncodedVideoPacket>& out_packets) {
    out_packets.clear();
    if (!impl_->mft) {
        return MediaStatus::Error(MediaErrorCode::kInvalidArgument, "H.264 encoder not open");
    }
    HRESULT hr = impl_->mft->ProcessMessage(MFT_MESSAGE_COMMAND_DRAIN, 0);
    if (SUCCEEDED(hr)) {
        hr = impl_->Drain(0, [&](Bytes avcc, std::int64_t pts_us, bool keyframe) {
            const auto pts_ms = pts_us / 1000;
            out_packets.push_back({{avcc.begin(), avcc.end()}, pts_ms, pts_ms, keyframe});
        });
    }
    return MftStatus("H.264 encoder drain", hr);
}

void H264Encoder::Close() {
    impl_->encoder_api.Reset();
    impl_->encoder_api_status = E_NOINTERFACE;
    CloseTransform(impl_->mft, impl_->io);
    impl_->applied_bitrate_kbps = 0;
    impl_->submitted_frames = 0;
    impl_->idr_requested = false;
    impl_->sps.clear();
    impl_->pps.clear();
    impl_->avc_config.clear();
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
    TransformIo io;
    std::vector<std::uint8_t> sps;
    std::vector<std::uint8_t> pps;
    bool sent_sps_pps = false;
    std::uint32_t coded_height = 0;
    std::uint32_t width = 0;
    std::uint32_t height = 0;
    std::uint32_t stride = 0;
    std::uint32_t crop_x = 0;
    std::uint32_t crop_y = 0;
    std::uint64_t seq = 0;
    VideoPresentationTimes rtc_times;

    HRESULT SelectNv12() {
        ComPtr<IMFMediaType> type;
        HRESULT hr = SelectOutputType(mft, MFVideoFormat_NV12, type.GetAddressOf());
        if (FAILED(hr)) return hr;
        UINT32 w = 0, h = 0, pitch = 0;
        hr = MFGetAttributeSize(type.Get(), MF_MT_FRAME_SIZE, &w, &h);
        if (FAILED(hr) || w == 0 || h == 0 || w > kVideoMaxWidth || h > kVideoMaxHeight ||
            ((w | h) & 1) != 0) {
            return MF_E_INVALIDMEDIATYPE;
        }
        coded_height = height = h;
        width = w;
        stride = SUCCEEDED(type->GetUINT32(MF_MT_DEFAULT_STRIDE, &pitch)) ? pitch : w;
        if (stride < w || stride > static_cast<UINT32>(std::numeric_limits<LONG>::max())) {
            return MF_E_INVALIDMEDIATYPE;
        }
        crop_x = crop_y = 0;
        // Coded NV12 dimensions may include macroblock padding; present only the
        // display aperture if the decoder supplies an integral 4:2:0 crop.
        MFVideoArea area{};
        if (SUCCEEDED(type->GetBlob(MF_MT_MINIMUM_DISPLAY_APERTURE,
                                    reinterpret_cast<BYTE*>(&area), sizeof(area), nullptr)) &&
            area.OffsetX.value >= 0 && area.OffsetY.value >= 0 &&
            area.OffsetX.fract == 0 && area.OffsetY.fract == 0 &&
            area.Area.cx > 0 && area.Area.cy > 0 &&
            ((area.OffsetX.value | area.OffsetY.value | area.Area.cx | area.Area.cy) & 1) == 0 &&
            static_cast<std::uint32_t>(area.OffsetX.value) + area.Area.cx <= w &&
            static_cast<std::uint32_t>(area.OffsetY.value) + area.Area.cy <= h) {
            crop_x = area.OffsetX.value;
            crop_y = area.OffsetY.value;
            width = area.Area.cx;
            height = area.Area.cy;
        }
        return S_OK;
    }

    template <typename Consume>
    HRESULT WithNv12(IMFSample* sample, Consume consume) const {
        ComPtr<IMFMediaBuffer> buffer;
        HRESULT hr = SampleBuffer(sample, buffer);
        if (hr != S_OK) return hr;
        auto process = [&](const BYTE* pixels, std::size_t bytes, std::uint32_t pitch) {
            const auto chroma = static_cast<std::size_t>(pitch) * coded_height;
            if (!pixels || pitch < crop_x + width || bytes < chroma + chroma / 2) {
                return MF_E_INVALIDMEDIATYPE;
            }
            return consume(pixels + static_cast<std::size_t>(crop_y) * pitch + crop_x,
                           pixels + chroma + static_cast<std::size_t>(crop_y / 2) * pitch + crop_x,
                           pitch);
        };
        ComPtr<IMF2DBuffer2> surface;
        if (SUCCEEDED(buffer.As(&surface))) {
            // Lock the native planes, not their potentially copied contiguous view.
            BYTE* pixels = nullptr;
            BYTE* base = nullptr;
            DWORD length = 0;
            LONG pitch = 0;
            hr = surface->Lock2DSize(MF2DBuffer_LockFlags_Read, &pixels, &pitch, &base, &length);
            if (FAILED(hr)) return hr;
            struct Unlock { IMF2DBuffer2* buffer; ~Unlock() { buffer->Unlock2D(); } } locked{surface.Get()};
            if (!pixels || !base || pixels < base || pitch <= 0 ||
                static_cast<std::size_t>(pixels - base) > length) return MF_E_INVALIDMEDIATYPE;
            return process(pixels, length - static_cast<std::size_t>(pixels - base), pitch);
        }
        BufferLock locked(buffer.Get());
        if (FAILED(locked.hr)) return locked.hr;
        return process(locked.data, locked.length, stride);
    }

    // Each visitor enumerates NAL views without allocating or copying. We first
    // count the exact Annex B size, then fill the reusable MFT input directly.
    template <typename Visit>
    HRESULT Decode(Visit visit, std::int64_t pts_us, std::vector<media::VideoFrame>* frames,
                   media::FramePool<media::VideoFrame>* pool, const DecodedVideoSink* sink) {
        std::size_t size = 0;
        bool include_sps = !sent_sps_pps;
        bool include_pps = !sent_sps_pps;
        bool has_picture = false;
        const bool fit = visit([&](Bytes nalu) {
            if (nalu.empty() || nalu.size() > kCompressedVideoCapacity - size ||
                kAnnexBStartCode.size() > kCompressedVideoCapacity - size - nalu.size()) return false;
            const auto type = NaluType(nalu);
            include_sps &= type != 7;
            include_pps &= type != 8;
            has_picture |= type >= 1 && type <= 5;
            size += kAnnexBStartCode.size() + nalu.size();
            return true;
        });
        if (!fit) return MF_E_INVALIDMEDIATYPE;
        if (size == 0) return S_OK;
        if (include_sps) size += sps.size() + kAnnexBStartCode.size();
        if (include_pps) size += pps.size() + kAnnexBStartCode.size();
        if (size > kCompressedVideoCapacity) return MF_E_BUFFERTOOSMALL;

        if (pool && has_picture && rtc_times.full()) return MF_E_NOTACCEPTING;
        return io.Submit(mft, size, pts_us, k100nsPerSecond / 30,
            [&](MutableBytes dst) {
                auto append = [&](Bytes nalu) {
                    std::memcpy(dst.data(), kAnnexBStartCode.data(), kAnnexBStartCode.size());
                    std::memcpy(dst.data() + kAnnexBStartCode.size(), nalu.data(), nalu.size());
                    dst = dst.subspan(kAnnexBStartCode.size() + nalu.size());
                    return true;
                };
                if (include_sps) append(sps);
                if (include_pps) append(pps);
                visit(append);
            },
            [&] {
                return io.Drain(mft, [&] { return SelectNv12(); }, [&](IMFSample* sample) {
                    return WithNv12(sample, [&](const BYTE* y, const BYTE* uv, std::uint32_t pitch) {
                        const auto pts = frames ? SampleTimeUs(sample, pts_us) : rtc_times.Pop(pts_us);
                        const auto frame_stride = width * 4;
                        const auto bytes = static_cast<std::size_t>(frame_stride) * height;
                        return DeliverDecoded(frames, pool, sink, &media::VideoFrame::data, bytes,
                            [&](media::VideoFrame& frame) {
                                frame.width = width;
                                frame.height = height;
                                frame.stride = frame_stride;
                                frame.format = media::PixelFormat::kBgra32;
                                frame.pts_us = frames ? AsMillisecondsInMicroseconds(pts) : pts;
                                frame.frame_seq = ++seq;
                                media::CopySourceTag(frame.source_tag, "stream:h264");
                                Nv12ToBgra32(y, uv, width, height, pitch, frame.data.data());
                            });
                    });
                });
            }, [] { return S_OK; }, [&] {
                sent_sps_pps = true;
                if (pool && has_picture) rtc_times.Push(pts_us);
            });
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

    // Request low-latency decoding so frames are emitted without 30+ frame buffering.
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

    hr = impl_->SelectNv12();
    if (SUCCEEDED(hr)) hr = impl_->io.Configure(impl_->mft, kCompressedVideoCapacity);
    if (FAILED(hr)) Close();
    return MftStatus("H.264 decoder stream setup", hr);
}

media::MediaStatus H264Decoder::DecodeAvcc(const std::uint8_t* avcc_data,
                                           std::size_t avcc_size,
                                           std::int64_t pts_ms,
                                           std::vector<media::VideoFrame>& out_frames) {
    out_frames.clear();
    if (!impl_->mft || !ScalesTo100ns(pts_ms, 10000)) {
        return MediaStatus::Error(MediaErrorCode::kInvalidArgument, "invalid H.264 decoder or timestamp");
    }
    if (!avcc_data || avcc_size == 0) return MediaStatus::Ok();
    const auto hr = impl_->Decode([&](auto consume) {
        Bytes remaining{avcc_data, avcc_size};
        while (remaining.size() >= 4) {
            const auto size = ReadNaluLength(remaining);
            remaining = remaining.subspan(4);
            if (size == 0 || size > remaining.size()) break;  // Preserve C3's valid-prefix handling.
            if (!consume(remaining.first(size))) return false;
            remaining = remaining.subspan(size);
        }
        return true;
    }, pts_ms * 1000, &out_frames, nullptr, nullptr);
    return MftStatus("H.264 decode", hr);
}

media::MediaStatus H264Decoder::DecodeNalusTo(std::span<const Bytes> nalus, std::int64_t pts_us,
                                              media::FramePool<media::VideoFrame>& pool,
                                              const DecodedVideoSink& sink) {
    if (!impl_->mft || !sink || !ScalesTo100ns(pts_us, 10)) {
        return MediaStatus::Error(MediaErrorCode::kInvalidArgument, "invalid H.264 decoder, sink or timestamp");
    }
    const auto hr = impl_->Decode([&](auto consume) {
        for (const auto nalu : nalus) {
            if (!consume(nalu)) return false;
        }
        return true;
    }, pts_us, nullptr, &pool, &sink);
    return MftStatus("H.264 decode", hr);
}

void H264Decoder::Close() {
    CloseTransform(impl_->mft, impl_->io);
    impl_->sent_sps_pps = false;
    impl_->rtc_times = {};
}

bool H264Decoder::is_open() const { return impl_->mft != nullptr; }

// ============================================================
// AacEncoder
// ============================================================
struct AacEncoder::Impl {
    ScopedCom com;
    ScopedMF mf;
    IMFTransform* mft = nullptr;
    TransformIo io;
    AacEncoderConfig cfg;
    std::vector<std::uint8_t> asc;
    bool native_config = false;

    void ReadNativeConfig() {
        ComPtr<IMFMediaType> type;
        if (FAILED(mft->GetOutputCurrentType(0, type.GetAddressOf()))) return;
        GUID subtype{};
        UINT32 rate = 0, channels = 0, payload = 0, blob_size = 0;
        if (FAILED(type->GetGUID(MF_MT_SUBTYPE, &subtype)) || subtype != MFAudioFormat_AAC ||
            FAILED(type->GetUINT32(MF_MT_AUDIO_SAMPLES_PER_SECOND, &rate)) || rate != cfg.sample_rate ||
            FAILED(type->GetUINT32(MF_MT_AUDIO_NUM_CHANNELS, &channels)) || channels != cfg.channels) return;
        // For this subtype a missing payload attribute means raw AAC. If present
        // it must agree with the WAVEINFO prefix in the *negotiated* user data.
        const auto payload_hr = type->GetUINT32(MF_MT_AAC_PAYLOAD_TYPE, &payload);
        if ((FAILED(payload_hr) && payload_hr != MF_E_ATTRIBUTENOTFOUND) || payload != 0 ||
            FAILED(type->GetBlobSize(MF_MT_USER_DATA, &blob_size)) ||
            blob_size < kAacWaveInfoBytes + 2 || blob_size > 64) return;
        std::array<std::uint8_t, 64> user_data{};
        if (FAILED(type->GetBlob(MF_MT_USER_DATA, user_data.data(), blob_size, nullptr)) ||
            user_data[0] != 0 || user_data[1] != 0) return;
        asc.assign(user_data.begin() + kAacWaveInfoBytes, user_data.begin() + blob_size);
        native_config = true;
    }

    MediaStatus Encode(const media::AudioBlock& block, const EncodedAudioSink& sink,
                       bool require_configured_pcm) {
        if (!mft || !sink) {
            return MediaStatus::Error(MediaErrorCode::kInvalidArgument, "AAC encoder or sink unavailable");
        }
        if (block.samples.empty()) return MediaStatus::Ok();
        // The MFT assembles complete access units, including for device-sized
        // C3 chunks. Only the RTC-facing callback entry checks input format
        // against the configured PCM type; preserve C3's existing contract.
        if (block.frame_count == 0 || block.channels == 0 || block.sample_rate == 0 ||
            block.sample_rate > k100nsPerSecond || !ScalesTo100ns(block.pts_us, 10) ||
            block.samples.size() > kPcm16Capacity / sizeof(std::int16_t) ||
            block.samples.size() % block.channels != 0 ||
            block.samples.size() / block.channels != block.frame_count ||
            (require_configured_pcm && (block.channels != cfg.channels || block.sample_rate != cfg.sample_rate))) {
            return MediaStatus::Error(MediaErrorCode::kInvalidArgument, "invalid AAC encoder PCM block");
        }
        return MftStatus("AAC encode", SubmitPcm(block, sink));
    }

    HRESULT SubmitPcm(const media::AudioBlock& block, const EncodedAudioSink& sink) {
        return io.Submit(mft, block.samples.size() * sizeof(std::int16_t), block.pts_us,
            static_cast<LONGLONG>(block.frame_count) * k100nsPerSecond / block.sample_rate,
            [&](MutableBytes dst) {
                // The MFT takes 16-bit PCM; convert straight into its reusable buffer.
                for (std::size_t i = 0; i < block.samples.size(); ++i) {
                    const float s = std::isfinite(block.samples[i]) ? block.samples[i] : 0.0f;
                    const auto pcm = static_cast<std::int16_t>(std::clamp(s, -1.0f, 1.0f) * 32767.0f);
                    std::memcpy(dst.data() + i * sizeof(pcm), &pcm, sizeof(pcm));
                }
            },
            [&] {
                // AAC input/output types are fixed for this instance. Do not
                // silently renegotiate the raw payload or AudioSpecificConfig.
                return io.Drain(mft, [] { return MF_E_INVALIDMEDIATYPE; }, [&](IMFSample* sample) {
                    return WithSampleBytes(sample, [&](Bytes raw) {
                        sink(raw, SampleTimeUs(sample, block.pts_us));
                        return S_OK;
                    });
                });
            }, [] { return S_OK; }, [] {});
    }
};

AacEncoder::AacEncoder() : impl_(std::make_unique<Impl>()) {}
AacEncoder::~AacEncoder() { Close(); }

media::MediaStatus AacEncoder::Open(const AacEncoderConfig& cfg) {
    Close();
    if (!impl_->mf.ok()) {
        return media::MediaStatus::Error(media::MediaErrorCode::kPlatformError, "MFStartup failed");
    }
    if (cfg.sample_rate == 0 || cfg.channels == 0 || cfg.bitrate_kbps == 0 ||
        cfg.bitrate_kbps > std::numeric_limits<UINT32>::max() / 1000) {
        return MediaStatus::Error(MediaErrorCode::kInvalidArgument, "invalid AAC encoder configuration");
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
    if (cfg.sample_rate == 48000 && cfg.channels == 2 && cfg.bitrate_kbps == 96) {
        out_type->SetUINT32(MF_MT_AAC_AUDIO_PROFILE_LEVEL_INDICATION, kAacLcProfileLevel2);
    }
    hr = impl_->mft->SetOutputType(0, out_type, 0);
    out_type->Release();
    if (FAILED(hr)) {
        Close();
        return media::MediaStatus::Error(media::MediaErrorCode::kPlatformError,
                                         HrMsg("AacEnc SetOutputType failed", hr));
    }

    hr = impl_->io.Configure(impl_->mft, kPcm16Capacity);
    if (FAILED(hr)) {
        Close();
        return MftStatus("AAC encoder stream setup", hr);
    }
    impl_->ReadNativeConfig();
    if (impl_->asc.empty()) {
        // Preserve the legacy FLV fallback without treating it as proof of the
        // RTC wire format. Check has_native_config() + the ASC for RTC.
        impl_->asc = {0x11, 0x90};
    }
    return MediaStatus::Ok();
}

media::MediaStatus AacEncoder::EncodeFloatPcm(const media::AudioBlock& block,
                                              std::vector<EncodedAudioPacket>& out_packets) {
    out_packets.clear();
    return impl_->Encode(block, [&](Bytes raw, std::int64_t pts_us) {
        out_packets.push_back({{raw.begin(), raw.end()}, pts_us / 1000});
    }, false);
}

media::MediaStatus AacEncoder::EncodeFloatPcmTo(const media::AudioBlock& block,
                                                const EncodedAudioSink& sink) {
    return impl_->Encode(block, sink, true);
}

void AacEncoder::Close() {
    CloseTransform(impl_->mft, impl_->io);
    impl_->asc.clear();
    impl_->native_config = false;
}

const std::vector<std::uint8_t>& AacEncoder::audio_specific_config() const { return impl_->asc; }
bool AacEncoder::has_config() const { return !impl_->asc.empty(); }
bool AacEncoder::has_native_config() const { return impl_->native_config; }

// ============================================================
// AacDecoder
// ============================================================
struct AacDecoder::Impl {
    ScopedCom com;
    ScopedMF mf;
    IMFTransform* mft = nullptr;
    TransformIo io;
    std::uint32_t core_rate = 48000;
    std::uint32_t sample_rate = 48000;
    std::uint32_t channels = 2;
    bool float_output = true;
    bool fixed_format = false;
    std::uint64_t seq = 0;

    HRESULT SelectPcm() {
        ComPtr<IMFMediaType> type;
        HRESULT hr = SelectOutputType(mft, MFAudioFormat_Float, type.GetAddressOf());
        float_output = SUCCEEDED(hr);
        if (!float_output) {
            hr = SelectOutputType(mft, MFAudioFormat_PCM, type.GetAddressOf());
        }
        if (FAILED(hr)) return hr;
        UINT32 rate = 0, channel_count = 0, bits = 0;
        if (FAILED(type->GetUINT32(MF_MT_AUDIO_SAMPLES_PER_SECOND, &rate)) || rate == 0 ||
            FAILED(type->GetUINT32(MF_MT_AUDIO_NUM_CHANNELS, &channel_count)) || channel_count == 0 ||
            FAILED(type->GetUINT32(MF_MT_AUDIO_BITS_PER_SAMPLE, &bits)) ||
            bits != (float_output ? 32u : 16u) ||
            (fixed_format && (rate != 48000 || channel_count != 2))) return MF_E_INVALIDMEDIATYPE;
        sample_rate = rate;
        channels = channel_count;
        return S_OK;
    }

    HRESULT Decode(Bytes bytes, std::int64_t pts_us, std::vector<media::AudioBlock>* blocks,
                   media::FramePool<media::AudioBlock>* pool, const DecodedAudioSink* sink) {
        if (bytes.empty()) return S_OK;
        return io.Submit(mft, bytes.size(), pts_us, 1024 * k100nsPerSecond / core_rate,
            [&](MutableBytes dst) { std::memcpy(dst.data(), bytes.data(), bytes.size()); },
            [&] {
                return io.Drain(mft, [&] { return SelectPcm(); }, [&](IMFSample* sample) {
                    const auto pts = SampleTimeUs(sample, pts_us);
                    return WithSampleBytes(sample, [&](Bytes pcm) {
                        const auto sample_bytes = float_output ? sizeof(float) : sizeof(std::int16_t);
                        const auto num_samples = pcm.size() / sample_bytes;
                        if (pcm.size() % sample_bytes != 0 || num_samples % channels != 0 ||
                            (pool && fixed_format && num_samples != 1024 * 2)) {
                            return MF_E_INVALIDMEDIATYPE;
                        }
                        return DeliverDecoded(blocks, pool, sink, &media::AudioBlock::samples, num_samples,
                            [&](media::AudioBlock& block) {
                                block.sample_rate = sample_rate;
                                block.channels = channels;
                                block.frame_count = static_cast<std::uint32_t>(num_samples / channels);
                                block.pts_us = blocks ? AsMillisecondsInMicroseconds(pts) : pts;
                                block.block_seq = ++seq;
                                block.muted = false;
                                media::CopySourceTag(block.source_tag, "stream:aac");
                                if (float_output) {
                                    std::memcpy(block.samples.data(), pcm.data(), pcm.size());
                                } else {
                                    for (std::size_t i = 0; i < num_samples; ++i) {
                                        std::int16_t value;
                                        std::memcpy(&value, pcm.data() + i * sizeof(value), sizeof(value));
                                        block.samples[i] = static_cast<float>(value) / 32768.0f;
                                    }
                                }
                                double energy = 0;
                                float peak = 0;
                                for (const float value : block.samples) {
                                    peak = std::max(peak, std::fabs(value));
                                    energy += static_cast<double>(value) * value;
                                }
                                block.rms = static_cast<float>(std::sqrt(energy / num_samples));
                                block.peak = peak;
                            });
                    });
                });
            }, [] { return S_OK; }, [] {});
    }
};

AacDecoder::AacDecoder() : impl_(std::make_unique<Impl>()) {}
AacDecoder::~AacDecoder() { Close(); }

media::MediaStatus AacDecoder::Open(const std::vector<std::uint8_t>& audio_specific_config) {
    Close();
    if (!impl_->mf.ok()) {
        return media::MediaStatus::Error(media::MediaErrorCode::kPlatformError, "MFStartup failed");
    }
    if (audio_specific_config.size() < 2 ||
        audio_specific_config.size() > std::numeric_limits<UINT32>::max() - kAacWaveInfoBytes ||
        (audio_specific_config[0] >> 3) != 2) {
        return MediaStatus::Error(MediaErrorCode::kInvalidArgument, "invalid AAC-LC AudioSpecificConfig");
    }

    // Parse sample rate index & channel configuration from ASC.
    static constexpr std::uint32_t kRates[13] = {96000, 88200, 64000, 48000, 44100, 32000, 24000,
                                                 22050, 16000, 12000, 11025, 8000,  7350};
    const std::uint8_t sr_idx = static_cast<std::uint8_t>(
        ((audio_specific_config[0] & 0x07) << 1) | ((audio_specific_config[1] >> 7) & 0x01));
    const std::uint8_t ch_cfg = static_cast<std::uint8_t>((audio_specific_config[1] >> 3) & 0x0F);
    if (sr_idx >= std::size(kRates) || ch_cfg == 0 || ch_cfg > 6) {
        return MediaStatus::Error(MediaErrorCode::kUnsupportedFormat, "unsupported AAC sampling or channel configuration");
    }
    impl_->core_rate = kRates[sr_idx];
    impl_->fixed_format = audio_specific_config.size() == 2 &&
                          audio_specific_config[0] == 0x11 && audio_specific_config[1] == 0x90;

    MFT_REGISTER_TYPE_INFO in_info{MFMediaType_Audio, MFAudioFormat_AAC};
    impl_->mft = ActivateFirstMft(MFT_CATEGORY_AUDIO_DECODER, &in_info, nullptr);
    if (!impl_->mft) {
        return media::MediaStatus::Error(media::MediaErrorCode::kPlatformError,
                                         "no AAC decoder MFT found");
    }

    // HEAACWAVEINFO extension with raw payload followed by the supplied ASC.
    std::vector<std::uint8_t> user_data(kAacWaveInfoBytes + audio_specific_config.size(), 0);
    if (impl_->fixed_format) user_data[2] = kAacLcProfileLevel2;
    std::memcpy(user_data.data() + kAacWaveInfoBytes, audio_specific_config.data(), audio_specific_config.size());

    IMFMediaType* in_type = nullptr;
    HRESULT hr = MFCreateMediaType(&in_type);
    if (FAILED(hr) || !in_type) {
        Close();
        return media::MediaStatus::Error(media::MediaErrorCode::kPlatformError,
                                         HrMsg("AacDec CreateMediaType failed", hr));
    }
    in_type->SetGUID(MF_MT_MAJOR_TYPE, MFMediaType_Audio);
    in_type->SetGUID(MF_MT_SUBTYPE, MFAudioFormat_AAC);
    in_type->SetUINT32(MF_MT_AUDIO_SAMPLES_PER_SECOND, impl_->core_rate);
    in_type->SetUINT32(MF_MT_AUDIO_NUM_CHANNELS, ch_cfg);
    in_type->SetUINT32(MF_MT_AAC_PAYLOAD_TYPE, 0);
    if (impl_->fixed_format) {
        in_type->SetUINT32(MF_MT_AAC_AUDIO_PROFILE_LEVEL_INDICATION, kAacLcProfileLevel2);
    }
    in_type->SetBlob(MF_MT_USER_DATA, user_data.data(), static_cast<UINT32>(user_data.size()));
    hr = impl_->mft->SetInputType(0, in_type, 0);
    in_type->Release();
    if (FAILED(hr)) {
        Close();
        return media::MediaStatus::Error(media::MediaErrorCode::kPlatformError,
                                         HrMsg("AacDec SetInputType failed", hr));
    }

    hr = impl_->SelectPcm();
    if (SUCCEEDED(hr)) hr = impl_->io.Configure(impl_->mft, kCompressedAudioCapacity);
    if (FAILED(hr)) Close();
    return MftStatus("AAC decoder stream setup", hr);
}

media::MediaStatus AacDecoder::DecodeRawAac(const std::uint8_t* data,
                                            std::size_t size,
                                            std::int64_t pts_ms,
                                            std::vector<media::AudioBlock>& out_blocks) {
    out_blocks.clear();
    if (!impl_->mft || !ScalesTo100ns(pts_ms, 10000)) {
        return MediaStatus::Error(MediaErrorCode::kInvalidArgument, "invalid AAC decoder or timestamp");
    }
    if (!data || size == 0) return MediaStatus::Ok();
    return MftStatus("AAC decode", impl_->Decode({data, size}, pts_ms * 1000, &out_blocks, nullptr, nullptr));
}

media::MediaStatus AacDecoder::DecodeRawAacTo(std::span<const std::uint8_t> bytes,
                                              std::int64_t pts_us,
                                              media::FramePool<media::AudioBlock>& pool,
                                              const DecodedAudioSink& sink) {
    if (!impl_->mft || !sink || !ScalesTo100ns(pts_us, 10)) {
        return MediaStatus::Error(MediaErrorCode::kInvalidArgument, "invalid AAC decoder, sink or timestamp");
    }
    return MftStatus("AAC decode", impl_->Decode(bytes, pts_us, nullptr, &pool, &sink));
}

void AacDecoder::Close() {
    CloseTransform(impl_->mft, impl_->io);
}

bool AacDecoder::is_open() const { return impl_->mft != nullptr; }

}  // namespace livemesh::streaming
