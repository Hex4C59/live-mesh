#include "livemesh/media/sources.hpp"

#include <windows.h>
#include <audioclient.h>
#include <functiondiscoverykeys_devpkey.h>
#include <mmdeviceapi.h>
#include <mmreg.h>
#include <objbase.h>

#include <algorithm>
#include <atomic>
#include <chrono>
#include <cmath>
#include <cstdint>
#include <cstring>
#include <limits>
#include <string>
#include <thread>
#include <vector>

namespace livemesh::media {
namespace {

std::string WideToUtf8(const wchar_t* wstr) {
    if (!wstr || !*wstr) return {};
    const int needed = WideCharToMultiByte(CP_UTF8, 0, wstr, -1, nullptr, 0, nullptr, nullptr);
    if (needed <= 1) return {};
    std::string out(static_cast<std::size_t>(needed - 1), '\0');
    WideCharToMultiByte(CP_UTF8, 0, wstr, -1, out.data(), needed, nullptr, nullptr);
    return out;
}

class ScopedCom {
public:
    ScopedCom() {
        const HRESULT hr = CoInitializeEx(nullptr, COINIT_MULTITHREADED);
        initialized_ = (hr == S_OK || hr == S_FALSE);
    }
    ~ScopedCom() {
        if (initialized_) {
            CoUninitialize();
        }
    }
    ScopedCom(const ScopedCom&) = delete;
    ScopedCom& operator=(const ScopedCom&) = delete;

private:
    bool initialized_ = false;
};

AudioBlock* AcquireAudioWithReclaim(FramePool<AudioBlock>& pool,
                                    BoundedFrameQueue<AudioBlock>& queue,
                                    std::atomic<std::uint64_t>& dropped_count) {
    if (AudioBlock* b = pool.Acquire()) return b;
    AudioBlock* evicted = nullptr;
    if (queue.TryPop(evicted) && evicted) {
        dropped_count.fetch_add(1, std::memory_order_relaxed);
        pool.Release(evicted);
        return pool.Acquire();
    }
    return nullptr;
}

constexpr GUID kSubFormatPcm = {
    0x00000001, 0x0000, 0x0010, {0x80, 0x00, 0x00, 0xaa, 0x00, 0x38, 0x9b, 0x71}};
constexpr GUID kSubFormatIeeeFloat = {
    0x00000003, 0x0000, 0x0010, {0x80, 0x00, 0x00, 0xaa, 0x00, 0x38, 0x9b, 0x71}};
constexpr DWORD kSharedPcmConversion =
    AUDCLNT_STREAMFLAGS_AUTOCONVERTPCM | AUDCLNT_STREAMFLAGS_SRC_DEFAULT_QUALITY;

bool IsValidRequestedFormat(std::uint32_t rate, std::uint32_t channels) {
    return rate != 0 && channels != 0 &&
           channels <= (std::numeric_limits<WORD>::max)() / sizeof(float) &&
           rate <= (std::numeric_limits<DWORD>::max)() / (channels * sizeof(float));
}

WAVEFORMATEXTENSIBLE FloatStreamFormat(std::uint32_t rate, std::uint32_t channels) {
    WAVEFORMATEXTENSIBLE fmt{};
    fmt.Format.wFormatTag = WAVE_FORMAT_EXTENSIBLE;
    fmt.Format.nChannels = static_cast<WORD>(channels);
    fmt.Format.nSamplesPerSec = rate;
    fmt.Format.nBlockAlign = static_cast<WORD>(channels * sizeof(float));
    fmt.Format.nAvgBytesPerSec = rate * fmt.Format.nBlockAlign;
    fmt.Format.wBitsPerSample = 32;
    fmt.Format.cbSize = sizeof(WAVEFORMATEXTENSIBLE) - sizeof(WAVEFORMATEX);
    fmt.Samples.wValidBitsPerSample = fmt.Format.wBitsPerSample;
    if (channels == 1) fmt.dwChannelMask = SPEAKER_FRONT_CENTER;
    if (channels == 2) fmt.dwChannelMask = SPEAKER_FRONT_LEFT | SPEAKER_FRONT_RIGHT;
    fmt.SubFormat = kSubFormatIeeeFloat;
    return fmt;
}

bool IsFloatFormat(const WAVEFORMATEX* fmt) {
    if (!fmt || fmt->wBitsPerSample != 32) return false;
    if (fmt->wFormatTag == WAVE_FORMAT_IEEE_FLOAT) return true;
    if (fmt->wFormatTag == WAVE_FORMAT_EXTENSIBLE &&
        fmt->cbSize >= (sizeof(WAVEFORMATEXTENSIBLE) - sizeof(WAVEFORMATEX))) {
        const auto* ext = reinterpret_cast<const WAVEFORMATEXTENSIBLE*>(fmt);
        return IsEqualGUID(ext->SubFormat, kSubFormatIeeeFloat) != 0;
    }
    return false;
}

bool IsPcm16Format(const WAVEFORMATEX* fmt) {
    if (!fmt || fmt->wBitsPerSample != 16) return false;
    if (fmt->wFormatTag == WAVE_FORMAT_PCM) return true;
    if (fmt->wFormatTag == WAVE_FORMAT_EXTENSIBLE &&
        fmt->cbSize >= (sizeof(WAVEFORMATEXTENSIBLE) - sizeof(WAVEFORMATEX))) {
        const auto* ext = reinterpret_cast<const WAVEFORMATEXTENSIBLE*>(fmt);
        return IsEqualGUID(ext->SubFormat, kSubFormatPcm) != 0;
    }
    return false;
}

std::string ReadDeviceName(IMMDevice* dev, std::size_t idx) {
    IPropertyStore* props = nullptr;
    std::string name;
    if (SUCCEEDED(dev->OpenPropertyStore(STGM_READ, &props)) && props) {
        PROPVARIANT var;
        PropVariantInit(&var);
        if (SUCCEEDED(props->GetValue(PKEY_Device_FriendlyName, &var)) && var.vt == VT_LPWSTR) {
            name = WideToUtf8(var.pwszVal);
        }
        PropVariantClear(&var);
        props->Release();
    }
    if (name.empty()) {
        name = "Microphone #" + std::to_string(idx);
    }
    return name;
}

class WasapiMicrophoneSource final : public IAudioSource {
public:
    WasapiMicrophoneSource(std::size_t device_index, std::string device_name, AudioSourceConfig cfg)
        : device_index_(device_index), source_tag_("mic:" + device_name), cfg_(cfg) {}

    ~WasapiMicrophoneSource() override { Stop(); }

    std::string Name() const override { return source_tag_; }

    MediaStatus Start(FramePool<AudioBlock>& pool,
                      BoundedFrameQueue<AudioBlock>& queue,
                      MonotonicClock& clock,
                      std::atomic<bool>& muted,
                      std::atomic<std::uint64_t>& captured_count,
                      std::atomic<std::uint64_t>& dropped_count) override {
        Stop();
        stop_.store(false, std::memory_order_release);

        std::atomic<bool> ready{false};
        MediaStatus start_status = MediaStatus::Ok();
        worker_ = std::thread([this, &pool, &queue, &clock, &muted, &captured_count,
                               &dropped_count, &ready, &start_status]() {
            RunLoop(pool, queue, clock, muted, captured_count, dropped_count, ready, start_status);
        });
        while (!ready.load(std::memory_order_acquire)) {
            std::this_thread::sleep_for(std::chrono::milliseconds(2));
        }
        if (!start_status.ok()) {
            Stop();
        }
        return start_status;
    }

    void Stop() override {
        stop_.store(true, std::memory_order_release);
        if (worker_.joinable()) {
            worker_.join();
        }
    }

private:
    void RunLoop(FramePool<AudioBlock>& pool,
                 BoundedFrameQueue<AudioBlock>& queue,
                 MonotonicClock& clock,
                 std::atomic<bool>& muted,
                 std::atomic<std::uint64_t>& captured_count,
                 std::atomic<std::uint64_t>& dropped_count,
                 std::atomic<bool>& ready,
                 MediaStatus& start_status) {
        ScopedCom com;

        IMMDeviceEnumerator* enumerator = nullptr;
        HRESULT hr = CoCreateInstance(__uuidof(MMDeviceEnumerator), nullptr, CLSCTX_ALL,
                                      __uuidof(IMMDeviceEnumerator),
                                      reinterpret_cast<void**>(&enumerator));
        if (FAILED(hr) || !enumerator) {
            start_status = MediaStatus::Error(MediaErrorCode::kPlatformError,
                                              "MMDeviceEnumerator creation failed");
            ready.store(true, std::memory_order_release);
            return;
        }

        IMMDeviceCollection* collection = nullptr;
        hr = enumerator->EnumAudioEndpoints(eCapture, DEVICE_STATE_ACTIVE, &collection);
        enumerator->Release();
        if (FAILED(hr) || !collection) {
            start_status =
                MediaStatus::Error(MediaErrorCode::kPlatformError, "EnumAudioEndpoints failed");
            ready.store(true, std::memory_order_release);
            return;
        }

        UINT count = 0;
        collection->GetCount(&count);
        if (device_index_ >= count) {
            collection->Release();
            start_status =
                MediaStatus::Error(MediaErrorCode::kDeviceNotFound, "microphone index out of range");
            ready.store(true, std::memory_order_release);
            return;
        }

        IMMDevice* device = nullptr;
        hr = collection->Item(static_cast<UINT>(device_index_), &device);
        collection->Release();
        if (FAILED(hr) || !device) {
            start_status =
                MediaStatus::Error(MediaErrorCode::kDeviceOpenFailed, "device Item() failed");
            ready.store(true, std::memory_order_release);
            return;
        }

        IAudioClient* client = nullptr;
        hr = device->Activate(__uuidof(IAudioClient), CLSCTX_ALL, nullptr,
                              reinterpret_cast<void**>(&client));
        device->Release();
        if (FAILED(hr) || !client) {
            start_status =
                MediaStatus::Error(MediaErrorCode::kDeviceOpenFailed, "IAudioClient Activate failed");
            ready.store(true, std::memory_order_release);
            return;
        }

        WAVEFORMATEXTENSIBLE requested{};
        WAVEFORMATEX* mix_fmt = nullptr;
        DWORD stream_flags = 0;
        if (cfg_.use_requested_format) {
            requested = FloatStreamFormat(cfg_.sample_rate, cfg_.channels);
            stream_flags = kSharedPcmConversion;
        } else {
            hr = client->GetMixFormat(&mix_fmt);
            if (FAILED(hr) || !mix_fmt) {
                client->Release();
                start_status =
                    MediaStatus::Error(MediaErrorCode::kUnsupportedFormat, "GetMixFormat failed");
                ready.store(true, std::memory_order_release);
                return;
            }
        }
        const auto* stream_format = cfg_.use_requested_format ? &requested.Format : mix_fmt;
        const bool is_float = IsFloatFormat(stream_format);
        if (!is_float && !IsPcm16Format(stream_format)) {
            CoTaskMemFree(mix_fmt);
            client->Release();
            start_status = MediaStatus::Error(MediaErrorCode::kUnsupportedFormat,
                                              "unsupported WASAPI capture format");
            ready.store(true, std::memory_order_release);
            return;
        }

        const REFERENCE_TIME buffer_duration = 1000000;  // 100ms in 100ns units
        hr = client->Initialize(AUDCLNT_SHAREMODE_SHARED, stream_flags, buffer_duration, 0,
                                stream_format, nullptr);
        if (FAILED(hr)) {
            CoTaskMemFree(mix_fmt);
            client->Release();
            start_status = MediaStatus::Error(
                hr == AUDCLNT_E_UNSUPPORTED_FORMAT ? MediaErrorCode::kUnsupportedFormat
                                                   : MediaErrorCode::kDeviceOpenFailed,
                "WASAPI capture Initialize failed");
            ready.store(true, std::memory_order_release);
            return;
        }

        IAudioCaptureClient* capture = nullptr;
        hr = client->GetService(__uuidof(IAudioCaptureClient),
                                reinterpret_cast<void**>(&capture));
        if (FAILED(hr) || !capture) {
            CoTaskMemFree(mix_fmt);
            client->Release();
            start_status = MediaStatus::Error(MediaErrorCode::kDeviceOpenFailed,
                                              "IAudioCaptureClient GetService failed");
            ready.store(true, std::memory_order_release);
            return;
        }

        hr = client->Start();
        if (FAILED(hr)) {
            capture->Release();
            CoTaskMemFree(mix_fmt);
            client->Release();
            start_status =
                MediaStatus::Error(MediaErrorCode::kDeviceOpenFailed, "IAudioClient Start failed");
            ready.store(true, std::memory_order_release);
            return;
        }

        const std::uint32_t sample_rate = stream_format->nSamplesPerSec;
        const std::uint32_t channels = stream_format->nChannels;
        CoTaskMemFree(mix_fmt);
        ready.store(true, std::memory_order_release);

        std::uint64_t seq = 0;
        while (!stop_.load(std::memory_order_acquire)) {
            UINT32 packet_frames = 0;
            hr = capture->GetNextPacketSize(&packet_frames);
            if (FAILED(hr) || packet_frames == 0) {
                std::this_thread::sleep_for(std::chrono::milliseconds(5));
                continue;
            }

            while (packet_frames > 0 && !stop_.load(std::memory_order_acquire)) {
                BYTE* data = nullptr;
                UINT32 num_frames = 0;
                DWORD flags = 0;
                hr = capture->GetBuffer(&data, &num_frames, &flags, nullptr, nullptr);
                if (FAILED(hr)) {
                    break;
                }

                AudioBlock* block = AcquireAudioWithReclaim(pool, queue, dropped_count);
                if (block && num_frames > 0) {
                    const std::size_t max_frames = block->samples.capacity() / std::max<std::uint32_t>(1, channels);
                    const std::uint32_t copy_frames =
                        static_cast<std::uint32_t>(std::min<std::size_t>(num_frames, max_frames));
                    const std::size_t total_samples = static_cast<std::size_t>(copy_frames) * channels;
                    block->samples.resize(total_samples);
                    block->sample_rate = sample_rate;
                    block->channels = channels;
                    block->frame_count = copy_frames;
                    block->pts_us = clock.NextAudioPtsUs();
                    block->block_seq = ++seq;
                    CopySourceTag(block->source_tag, source_tag_);

                    const bool is_muted = muted.load(std::memory_order_acquire);
                    block->muted = is_muted;
                    if (is_muted || (flags & AUDCLNT_BUFFERFLAGS_SILENT) || !data) {
                        std::fill(block->samples.begin(), block->samples.end(), 0.0f);
                        block->rms = 0.0f;
                        block->peak = 0.0f;
                    } else {
                        double sum_sq = 0.0;
                        float peak = 0.0f;
                        if (is_float) {
                            const auto* src = reinterpret_cast<const float*>(data);
                            for (std::size_t i = 0; i < total_samples; ++i) {
                                const float s = src[i];
                                block->samples[i] = s;
                                const float a = std::fabs(s);
                                if (a > peak) peak = a;
                                sum_sq += static_cast<double>(s) * static_cast<double>(s);
                            }
                        } else {
                            const auto* src = reinterpret_cast<const std::int16_t*>(data);
                            for (std::size_t i = 0; i < total_samples; ++i) {
                                const float s = static_cast<float>(src[i]) / 32768.0f;
                                block->samples[i] = s;
                                const float a = std::fabs(s);
                                if (a > peak) peak = a;
                                sum_sq += static_cast<double>(s) * static_cast<double>(s);
                            }
                        }
                        block->rms = static_cast<float>(
                            std::sqrt(sum_sq / std::max<std::size_t>(1, total_samples)));
                        block->peak = peak;
                    }

                    captured_count.fetch_add(1, std::memory_order_relaxed);
                    AudioBlock* dropped = nullptr;
                    if (!queue.PushDropOldest(block, dropped)) {
                        dropped_count.fetch_add(1, std::memory_order_relaxed);
                        pool.Release(block);
                    }
                    if (dropped) {
                        dropped_count.fetch_add(1, std::memory_order_relaxed);
                        pool.Release(dropped);
                    }
                } else if (block) {
                    pool.Release(block);
                }

                capture->ReleaseBuffer(num_frames);
                if (FAILED(capture->GetNextPacketSize(&packet_frames))) {
                    break;
                }
            }
        }

        client->Stop();
        capture->Release();
        client->Release();
    }

    std::size_t device_index_ = 0;
    std::string source_tag_;
    AudioSourceConfig cfg_;
    std::atomic<bool> stop_{true};
    std::thread worker_;
};

class WasapiAudioMonitor final : public IAudioMonitor {
public:
    explicit WasapiAudioMonitor(bool use_input_format) : use_input_format_(use_input_format) {}
    ~WasapiAudioMonitor() override { Stop(); }

    MediaStatus Start(std::uint32_t sample_rate, std::uint32_t channels) override {
        Stop();
        if (use_input_format_ && !IsValidRequestedFormat(sample_rate, channels)) {
            return MediaStatus::Error(MediaErrorCode::kInvalidArgument,
                                      "invalid requested WASAPI render format");
        }
        const HRESULT hr_com = CoInitializeEx(nullptr, COINIT_MULTITHREADED);
        com_init_ = (hr_com == S_OK || hr_com == S_FALSE);

        IMMDeviceEnumerator* enumerator = nullptr;
        HRESULT hr = CoCreateInstance(__uuidof(MMDeviceEnumerator), nullptr, CLSCTX_ALL,
                                      __uuidof(IMMDeviceEnumerator),
                                      reinterpret_cast<void**>(&enumerator));
        if (FAILED(hr) || !enumerator) {
            Stop();
            return MediaStatus::Error(MediaErrorCode::kPlatformError, "monitor enumerator failed");
        }

        IMMDevice* device = nullptr;
        hr = enumerator->GetDefaultAudioEndpoint(eRender, eConsole, &device);
        enumerator->Release();
        if (FAILED(hr) || !device) {
            Stop();
            return MediaStatus::Error(MediaErrorCode::kDeviceNotFound, "default render device not found");
        }

        hr = device->Activate(__uuidof(IAudioClient), CLSCTX_ALL, nullptr,
                              reinterpret_cast<void**>(&client_));
        device->Release();
        if (FAILED(hr) || !client_) {
            Stop();
            return MediaStatus::Error(MediaErrorCode::kDeviceOpenFailed, "render IAudioClient failed");
        }

        const auto free_mix_format = [](WAVEFORMATEX* fmt) { CoTaskMemFree(fmt); };
        std::unique_ptr<WAVEFORMATEX, decltype(free_mix_format)> mix_fmt(nullptr, free_mix_format);
        WAVEFORMATEXTENSIBLE requested{};
        DWORD stream_flags = 0;
        if (use_input_format_) {
            requested = FloatStreamFormat(sample_rate, channels);
            stream_flags = kSharedPcmConversion;
        } else {
            WAVEFORMATEX* mix = nullptr;
            hr = client_->GetMixFormat(&mix);
            mix_fmt.reset(mix);
            if (FAILED(hr) || !IsFloatFormat(mix_fmt.get())) {
                Stop();
                return MediaStatus::Error(MediaErrorCode::kUnsupportedFormat,
                                          "unsupported render mix format");
            }
        }
        const auto* stream_format = use_input_format_ ? &requested.Format : mix_fmt.get();
        const REFERENCE_TIME duration = 1000000;  // 100ms
        hr = client_->Initialize(AUDCLNT_SHAREMODE_SHARED, stream_flags, duration, 0,
                                 stream_format, nullptr);
        if (FAILED(hr)) {
            Stop();
            return MediaStatus::Error(
                hr == AUDCLNT_E_UNSUPPORTED_FORMAT ? MediaErrorCode::kUnsupportedFormat
                                                   : MediaErrorCode::kDeviceOpenFailed,
                "WASAPI render Initialize failed");
        }
        if (FAILED(client_->GetBufferSize(&buffer_frames_)) || buffer_frames_ == 0) {
            Stop();
            return MediaStatus::Error(MediaErrorCode::kDeviceOpenFailed,
                                      "WASAPI render buffer unavailable");
        }
        stream_rate_ = stream_format->nSamplesPerSec;
        stream_channels_ = stream_format->nChannels;

        hr = client_->GetService(__uuidof(IAudioRenderClient),
                                 reinterpret_cast<void**>(&render_));
        if (FAILED(hr) || !render_) {
            Stop();
            return MediaStatus::Error(MediaErrorCode::kDeviceOpenFailed, "IAudioRenderClient failed");
        }

        hr = client_->Start();
        if (FAILED(hr)) {
            Stop();
            return MediaStatus::Error(MediaErrorCode::kDeviceOpenFailed, "render Start failed");
        }
        started_ = true;
        return MediaStatus::Ok();
    }

    MediaStatus GetPaddingFrames(std::uint32_t& frames) override {
        frames = 0;
        if (!started_) {
            return MediaStatus::Error(MediaErrorCode::kDeviceOpenFailed, "WASAPI monitor not started");
        }
        UINT32 padding = 0;
        if (FAILED(client_->GetCurrentPadding(&padding)) || padding > buffer_frames_) {
            return MediaStatus::Error(MediaErrorCode::kPlatformError, "WASAPI render padding unavailable");
        }
        frames = padding;
        return MediaStatus::Ok();
    }

    std::uint32_t buffer_capacity_frames() const override { return buffer_frames_; }

    MediaStatus WriteFrames(const AudioBlock& block, std::uint32_t frame_offset,
                            std::uint32_t& written) override {
        written = 0;
        if (frame_offset > block.frame_count) {
            return MediaStatus::Error(MediaErrorCode::kInvalidArgument, "invalid audio frame offset");
        }
        std::uint32_t padding = 0;
        auto status = GetPaddingFrames(padding);
        if (!status.ok() || frame_offset == block.frame_count) return status;
        if (use_input_format_ &&
            (block.sample_rate != stream_rate_ || block.channels != stream_channels_ ||
             (!block.muted && block.samples.size() / stream_channels_ < block.frame_count))) {
            return MediaStatus::Error(MediaErrorCode::kUnsupportedFormat, "invalid audio render block format");
        }
        const auto frames_to_write = std::min(buffer_frames_ - padding, block.frame_count - frame_offset);
        if (frames_to_write == 0) return MediaStatus::Ok();

        BYTE* out_buf = nullptr;
        if (FAILED(render_->GetBuffer(frames_to_write, &out_buf))) {
            return MediaStatus::Error(MediaErrorCode::kPlatformError, "WASAPI render GetBuffer failed");
        }
        if (block.muted) {
            status = CommitFrames(frames_to_write, AUDCLNT_BUFFERFLAGS_SILENT);
        } else if (!out_buf) {
            render_->ReleaseBuffer(0, 0);
            return MediaStatus::Error(MediaErrorCode::kPlatformError, "WASAPI render buffer missing");
        } else {
            CopyFrames(block, frame_offset, frames_to_write, out_buf);
            status = CommitFrames(frames_to_write, 0);
        }
        if (status.ok()) written = frames_to_write;
        return status;
    }

    void Stop() override {
        if (started_ && client_) {
            client_->Stop();
        }
        started_ = false;
        if (render_) {
            render_->Release();
            render_ = nullptr;
        }
        if (client_) {
            client_->Release();
            client_ = nullptr;
        }
        buffer_frames_ = 0;
        stream_rate_ = 0;
        stream_channels_ = 0;
        if (com_init_) {
            CoUninitialize();
            com_init_ = false;
        }
    }

private:
    MediaStatus CommitFrames(UINT32 frames, DWORD flags) {
        if (FAILED(render_->ReleaseBuffer(frames, flags))) {
            return MediaStatus::Error(MediaErrorCode::kPlatformError, "WASAPI render ReleaseBuffer failed");
        }
        return MediaStatus::Ok();
    }

    void CopyFrames(const AudioBlock& block, std::uint32_t offset, std::uint32_t count,
                    BYTE* out_buf) const {
        if (use_input_format_) {
            const auto bytes = static_cast<std::size_t>(count) * stream_channels_ * sizeof(float);
            const auto sample_offset = static_cast<std::size_t>(offset) * stream_channels_;
            std::memcpy(out_buf, block.samples.data() + sample_offset, bytes);
            return;
        }
        // Legacy preview maps channels to the endpoint mix, padding a short block.
        const auto in_ch = std::max<std::uint32_t>(1, block.channels);
        auto* dst = reinterpret_cast<float*>(out_buf);
        for (std::uint32_t f = 0; f < count; ++f) {
            for (std::uint32_t c = 0; c < stream_channels_; ++c) {
                const auto src_c = c < in_ch ? c : 0;
                const auto idx = static_cast<std::size_t>(offset + f) * in_ch + src_c;
                dst[static_cast<std::size_t>(f) * stream_channels_ + c] =
                    idx < block.samples.size() ? block.samples[idx] : 0.0f;
            }
        }
    }

    const bool use_input_format_;
    bool com_init_ = false;
    bool started_ = false;
    IAudioClient* client_ = nullptr;
    IAudioRenderClient* render_ = nullptr;
    UINT32 buffer_frames_ = 0;
    std::uint32_t stream_rate_ = 0;
    std::uint32_t stream_channels_ = 0;
};

}  // namespace

std::vector<DeviceInfo> EnumerateAudioCaptureDevices() {
    std::vector<DeviceInfo> result;
    ScopedCom com;

    IMMDeviceEnumerator* enumerator = nullptr;
    HRESULT hr = CoCreateInstance(__uuidof(MMDeviceEnumerator), nullptr, CLSCTX_ALL,
                                  __uuidof(IMMDeviceEnumerator),
                                  reinterpret_cast<void**>(&enumerator));
    if (FAILED(hr) || !enumerator) return result;

    IMMDeviceCollection* collection = nullptr;
    if (SUCCEEDED(enumerator->EnumAudioEndpoints(eCapture, DEVICE_STATE_ACTIVE, &collection)) &&
        collection) {
        UINT count = 0;
        collection->GetCount(&count);
        for (UINT i = 0; i < count; ++i) {
            IMMDevice* dev = nullptr;
            if (SUCCEEDED(collection->Item(i, &dev)) && dev) {
                DeviceInfo info;
                info.kind = DeviceKind::kAudioCapture;
                LPWSTR id_w = nullptr;
                if (SUCCEEDED(dev->GetId(&id_w)) && id_w) {
                    info.id = WideToUtf8(id_w);
                    CoTaskMemFree(id_w);
                } else {
                    info.id = "audio:" + std::to_string(i);
                }
                info.name = ReadDeviceName(dev, i);

                IAudioClient* ac = nullptr;
                if (SUCCEEDED(dev->Activate(__uuidof(IAudioClient), CLSCTX_ALL, nullptr,
                                            reinterpret_cast<void**>(&ac))) &&
                    ac) {
                    WAVEFORMATEX* fmt = nullptr;
                    if (SUCCEEDED(ac->GetMixFormat(&fmt)) && fmt) {
                        info.default_sample_rate = fmt->nSamplesPerSec;
                        info.default_channels = fmt->nChannels;
                        CoTaskMemFree(fmt);
                    }
                    ac->Release();
                }

                result.push_back(std::move(info));
                dev->Release();
            }
        }
        collection->Release();
    }
    enumerator->Release();
    return result;
}

MediaStatus CreateMicrophoneAudioSource(std::size_t device_index,
                                        AudioSourceConfig cfg,
                                        std::unique_ptr<IAudioSource>& out) {
    out.reset();
    if (cfg.use_requested_format && !IsValidRequestedFormat(cfg.sample_rate, cfg.channels)) {
        return MediaStatus::Error(MediaErrorCode::kInvalidArgument,
                                  "invalid requested WASAPI capture format");
    }
    const auto devices = EnumerateAudioCaptureDevices();
    if (device_index >= devices.size()) {
        return MediaStatus::Error(
            MediaErrorCode::kDeviceNotFound,
            "audio device index " + std::to_string(device_index) + " not found (available: " +
                std::to_string(devices.size()) + ")");
    }
    out = std::make_unique<WasapiMicrophoneSource>(device_index, devices[device_index].name, cfg);
    return MediaStatus::Ok();
}

std::unique_ptr<IAudioMonitor> CreateWasapiAudioMonitor(bool use_input_format) {
    return std::make_unique<WasapiAudioMonitor>(use_input_format);
}

}  // namespace livemesh::media
