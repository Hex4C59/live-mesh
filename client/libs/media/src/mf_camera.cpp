#include "livemesh/media/sources.hpp"

#include <windows.h>
#include <mfapi.h>
#include <mfidl.h>
#include <mfreadwrite.h>
#include <objbase.h>

#include <atomic>
#include <condition_variable>
#include <cstdint>
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <future>
#include <limits>
#include <mutex>
#include <new>
#include <string>
#include <system_error>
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

class ScopedMF {
public:
    ScopedMF() { ok_ = SUCCEEDED(MFStartup(MF_VERSION, MFSTARTUP_NOSOCKET)); }
    ~ScopedMF() {
        if (ok_) {
            MFShutdown();
        }
    }
    bool ok() const { return ok_; }

private:
    bool ok_ = false;
};

std::string GetAttributeUtf8(IMFAttributes* attrs, const GUID& key) {
    LPWSTR raw = nullptr;
    UINT32 len = 0;
    if (FAILED(attrs->GetAllocatedString(key, &raw, &len)) || !raw) {
        return {};
    }
    std::string out = WideToUtf8(raw);
    CoTaskMemFree(raw);
    return out;
}

VideoFrame* AcquireVideoWithReclaim(FramePool<VideoFrame>& pool,
                                    BoundedFrameQueue<VideoFrame>& queue,
                                    std::atomic<std::uint64_t>& dropped_count) {
    if (VideoFrame* f = pool.Acquire()) return f;
    VideoFrame* evicted = nullptr;
    if (queue.TryPop(evicted) && evicted) {
        dropped_count.fetch_add(1, std::memory_order_relaxed);
        pool.Release(evicted);
        return pool.Acquire();
    }
    return nullptr;
}

struct ReleaseCom {
    void operator()(IUnknown* object) const { object->Release(); }
};

template <typename T>
using ComPtr = std::unique_ptr<T, ReleaseCom>;

struct CameraRead {
    HRESULT status = E_FAIL;
    DWORD flags = 0;
    ComPtr<IMFSample> sample;
};

// The reader holds a COM reference for queued callbacks. They own only this
// one-sample mailbox, never the capture worker or its caller's pools/queues.
class CameraReadCallback final : public IMFSourceReaderCallback {
public:
    HRESULT STDMETHODCALLTYPE QueryInterface(REFIID iid, void** out) override {
        if (!out) return E_POINTER;
        *out = nullptr;
        if (iid != __uuidof(IUnknown) && iid != __uuidof(IMFSourceReaderCallback))
            return E_NOINTERFACE;
        *out = static_cast<IMFSourceReaderCallback*>(this);
        AddRef();
        return S_OK;
    }

    ULONG STDMETHODCALLTYPE AddRef() override { return refs_.fetch_add(1, std::memory_order_relaxed) + 1; }

    ULONG STDMETHODCALLTYPE Release() override {
        const ULONG remaining = refs_.fetch_sub(1, std::memory_order_acq_rel) - 1;
        if (remaining == 0) delete this;
        return remaining;
    }

    HRESULT STDMETHODCALLTYPE OnReadSample(HRESULT status, DWORD, DWORD flags, LONGLONG,
                                           IMFSample* sample) override {
        {
            std::lock_guard<std::mutex> lock(mu_);
            if (cancelled_) return S_OK;
            IMFSample* retained = SUCCEEDED(status) ? sample : nullptr;
            if (retained) retained->AddRef();
            read_ = CameraRead{status, flags, ComPtr<IMFSample>(retained)};
            ready_ = true;
        }
        cv_.notify_one();
        return S_OK;
    }

    HRESULT STDMETHODCALLTYPE OnFlush(DWORD) override { return S_OK; }
    HRESULT STDMETHODCALLTYPE OnEvent(DWORD, IMFMediaEvent*) override { return S_OK; }

    bool Wait(std::stop_token stop, CameraRead& read) {
        std::unique_lock<std::mutex> lock(mu_);
        if (!cv_.wait(lock, stop, [this] { return ready_; }) || stop.stop_requested())
            return false;
        read = std::move(read_);
        ready_ = false;
        return true;
    }

    void CancelDelivery() {
        ComPtr<IMFSample> sample;
        {
            std::lock_guard<std::mutex> lock(mu_);
            cancelled_ = true;
            sample = std::move(read_.sample);
        }
    }

private:
    ~CameraReadCallback() = default;
    std::atomic<ULONG> refs_{1};
    std::mutex mu_;
    std::condition_variable_any cv_;
    CameraRead read_;
    bool ready_ = false;
    bool cancelled_ = false;
};

constexpr DWORD kVideoStream = static_cast<DWORD>(MF_SOURCE_READER_FIRST_VIDEO_STREAM);

struct CameraFormat {
    UINT32 width = 0;
    UINT32 height = 0;
    LONG stride = 0;
};

bool ReadCameraFormat(IMFSourceReader& reader, const VideoSourceConfig& cfg,
                      std::size_t slot_capacity, CameraFormat& format) {
    IMFMediaType* current_raw = nullptr;
    const HRESULT hr = reader.GetCurrentMediaType(kVideoStream, &current_raw);
    ComPtr<IMFMediaType> current(current_raw);
    GUID subtype{};
    if (FAILED(hr) || !current || FAILED(current->GetGUID(MF_MT_SUBTYPE, &subtype)) ||
        subtype != MFVideoFormat_RGB32 ||
        FAILED(MFGetAttributeSize(current.get(), MF_MT_FRAME_SIZE, &format.width, &format.height)) ||
        !cfg.AcceptsCameraDimensions(format.width, format.height) ||
        format.width > static_cast<UINT32>((std::numeric_limits<LONG>::max)()) / 4 ||
        slot_capacity / (static_cast<std::size_t>(format.width) * 4) < format.height) {
        return false;
    }
    UINT32 stride = 0;
    if (SUCCEEDED(current->GetUINT32(MF_MT_DEFAULT_STRIDE, &stride))) {
        format.stride = static_cast<LONG>(stride);
    } else if (FAILED(MFGetStrideForBitmapInfoHeader(subtype.Data1, format.width, &format.stride))) {
        return false;
    }
    return std::abs(static_cast<std::int64_t>(format.stride)) >= static_cast<std::int64_t>(format.width) * 4;
}

class MFCameraVideoSource final : public IVideoSource {
public:
    MFCameraVideoSource(std::size_t device_index, std::string device_name, VideoSourceConfig cfg)
        : device_index_(device_index), source_tag_("camera:" + device_name), cfg_(cfg) {}

    ~MFCameraVideoSource() override { Stop(); }

    std::string Name() const override { return source_tag_; }

    MediaStatus Start(FramePool<VideoFrame>& pool,
                      BoundedFrameQueue<VideoFrame>& queue,
                      MonotonicClock& clock,
                      std::atomic<std::uint64_t>& captured_count,
                      std::atomic<std::uint64_t>& dropped_count) override {
        Stop();
        auto* slot = pool.Acquire();
        if (!slot) {
            return MediaStatus::Error(MediaErrorCode::kInvalidArgument, "no free camera frame slot");
        }
        const auto slot_capacity = slot->data.capacity();
        pool.Release(slot);

        // Verify the device and negotiated format before returning OK.
        std::promise<MediaStatus> ready;
        auto started = ready.get_future();
        try {
            worker_ = std::jthread([this, &pool, &queue, &clock, &captured_count, &dropped_count,
                                    slot_capacity, ready = std::move(ready)](std::stop_token stop) mutable {
                RunLoop(pool, queue, clock, captured_count, dropped_count, slot_capacity, stop, ready);
            });
        } catch (const std::system_error&) {
            return MediaStatus::Error(MediaErrorCode::kPlatformError, "camera thread creation failed");
        }
        auto status = started.get();
        if (!status.ok()) Stop();
        return status;
    }

    void Stop() override {
        worker_.request_stop();
        if (worker_.joinable()) worker_.join();
    }

private:
    void RunLoop(FramePool<VideoFrame>& pool,
                 BoundedFrameQueue<VideoFrame>& queue,
                 MonotonicClock& clock,
                 std::atomic<std::uint64_t>& captured_count,
                 std::atomic<std::uint64_t>& dropped_count,
                 std::size_t slot_capacity,
                 std::stop_token stop,
                 std::promise<MediaStatus>& ready) {
        const auto fail = [&ready](MediaErrorCode code, const char* message) {
            ready.set_value(MediaStatus::Error(code, message));
        };
        ScopedCom com;
        ScopedMF mf;
        if (!mf.ok()) {
            fail(MediaErrorCode::kPlatformError, "MFStartup failed");
            return;
        }

        IMFAttributes* enum_attrs = nullptr;
        IMFActivate** devices = nullptr;
        UINT32 count = 0;
        if (FAILED(MFCreateAttributes(&enum_attrs, 1)) ||
            FAILED(enum_attrs->SetGUID(MF_DEVSOURCE_ATTRIBUTE_SOURCE_TYPE,
                                       MF_DEVSOURCE_ATTRIBUTE_SOURCE_TYPE_VIDCAP_GUID)) ||
            FAILED(MFEnumDeviceSources(enum_attrs, &devices, &count))) {
            if (enum_attrs) enum_attrs->Release();
            fail(MediaErrorCode::kPlatformError, "MFEnumDeviceSources failed");
            return;
        }
        enum_attrs->Release();

        if (device_index_ >= count) {
            for (UINT32 i = 0; i < count; ++i) devices[i]->Release();
            CoTaskMemFree(devices);
            fail(MediaErrorCode::kDeviceNotFound, "camera index out of range");
            return;
        }

        IMFMediaSource* media_source = nullptr;
        HRESULT hr = devices[device_index_]->ActivateObject(IID_PPV_ARGS(&media_source));
        for (UINT32 i = 0; i < count; ++i) devices[i]->Release();
        CoTaskMemFree(devices);

        if (FAILED(hr) || !media_source) {
            char hbuf[64];
            std::snprintf(hbuf, sizeof(hbuf), "ActivateObject failed (hr=0x%08lX)",
                          static_cast<unsigned long>(hr));
            fail(MediaErrorCode::kDeviceOpenFailed, hbuf);
            return;
        }
        ComPtr<IMFMediaSource> source(media_source);
        ComPtr<CameraReadCallback> callback(new (std::nothrow) CameraReadCallback);
        IMFAttributes* raw_attrs = nullptr;
        hr = MFCreateAttributes(&raw_attrs, 2);
        ComPtr<IMFAttributes> reader_attrs(raw_attrs);
        if (FAILED(hr) || !callback ||
            FAILED(reader_attrs->SetUINT32(MF_SOURCE_READER_ENABLE_VIDEO_PROCESSING, TRUE)) ||
            FAILED(reader_attrs->SetUnknown(MF_SOURCE_READER_ASYNC_CALLBACK, callback.get()))) {
            source->Shutdown();
            fail(MediaErrorCode::kPlatformError, "camera async reader setup failed");
            return;
        }

        IMFSourceReader* raw_reader = nullptr;
        hr = MFCreateSourceReaderFromMediaSource(source.get(), reader_attrs.get(), &raw_reader);
        ComPtr<IMFSourceReader> reader(raw_reader);
        reader_attrs.reset();
        if (FAILED(hr) || !reader) {
            source->Shutdown();
            fail(MediaErrorCode::kDeviceOpenFailed, "MFCreateSourceReaderFromMediaSource failed");
            return;
        }
        source.reset();  // The reader now owns the source and shuts it down on release.

        // Request RGB32 at the preferred dimensions. Some devices only support
        // their native size; retry RGB32 without a size constraint.
        IMFMediaType* raw_desired = nullptr;
        hr = MFCreateMediaType(&raw_desired);
        ComPtr<IMFMediaType> desired(raw_desired);
        if (FAILED(hr) || FAILED(desired->SetGUID(MF_MT_MAJOR_TYPE, MFMediaType_Video)) ||
            FAILED(desired->SetGUID(MF_MT_SUBTYPE, MFVideoFormat_RGB32))) {
            fail(MediaErrorCode::kPlatformError, "camera RGB32 media type setup failed");
            return;
        }
        if (cfg_.width > 0 && cfg_.height > 0) {
            MFSetAttributeSize(desired.get(), MF_MT_FRAME_SIZE, cfg_.width, cfg_.height);
        }
        hr = reader->SetCurrentMediaType(kVideoStream, nullptr, desired.get());
        if (FAILED(hr) && cfg_.width > 0 && cfg_.height > 0) {
            desired->DeleteItem(MF_MT_FRAME_SIZE);
            reader->SetCurrentMediaType(kVideoStream, nullptr, desired.get());
        }
        desired.reset();

        CameraFormat format;
        if (!ReadCameraFormat(*reader, cfg_, slot_capacity, format)) {
            fail(MediaErrorCode::kUnsupportedFormat,
                 "camera did not negotiate supported RGB32 dimensions within the frame pool");
            return;
        }
        ready.set_value(MediaStatus::Ok());

        std::uint64_t seq = 0;
        bool pending = false;
        while (!stop.stop_requested()) {
            hr = reader->ReadSample(kVideoStream, 0, nullptr, nullptr, nullptr, nullptr);
            if (FAILED(hr)) break;
            CameraRead read;
            if (!callback->Wait(stop, read)) {
                pending = true;
                break;
            }
            if (FAILED(read.status) || (read.flags & (MF_SOURCE_READERF_ERROR | MF_SOURCE_READERF_ENDOFSTREAM)))
                break;
            if ((read.flags & MF_SOURCE_READERF_CURRENTMEDIATYPECHANGED) &&
                !ReadCameraFormat(*reader, cfg_, slot_capacity, format))
                break;
            if (!read.sample) continue;
            QueueFrame(*read.sample, format, pool, queue, clock, captured_count, dropped_count, seq);
        }

        // Stop never waits for the stalled sample or for a flush callback. The
        // reader cancels/shuts down its source, and late callbacks cannot touch
        // caller-owned state. COM resources still release on this worker.
        callback->CancelDelivery();
        if (pending) reader->Flush(kVideoStream);
        reader.reset();
    }

    void QueueFrame(IMFSample& sample, const CameraFormat& format,
                    FramePool<VideoFrame>& pool, BoundedFrameQueue<VideoFrame>& queue,
                    MonotonicClock& clock, std::atomic<std::uint64_t>& captured_count,
                    std::atomic<std::uint64_t>& dropped_count, std::uint64_t& seq) const {
        IMFMediaBuffer* raw_buffer = nullptr;
        const auto hr = sample.ConvertToContiguousBuffer(&raw_buffer);
        ComPtr<IMFMediaBuffer> buffer(raw_buffer);
        if (FAILED(hr) || !buffer) return;

        BYTE* pixels = nullptr;
        DWORD bytes = 0;
        if (FAILED(buffer->Lock(&pixels, nullptr, &bytes))) return;
        const std::size_t dst_stride = static_cast<std::size_t>(format.width) * 4;
        const std::size_t src_stride = static_cast<std::size_t>(std::abs(static_cast<std::int64_t>(format.stride)));
        const std::size_t needed = dst_stride * format.height;
        const std::uint64_t source_bytes = static_cast<std::uint64_t>(src_stride) * (format.height - 1) + dst_stride;
        VideoFrame* frame = nullptr;
        if (pixels && source_bytes <= bytes) {
            frame = AcquireVideoWithReclaim(pool, queue, dropped_count);
            if (frame && frame->data.capacity() < needed) {
                pool.Release(frame);
                frame = nullptr;
            }
            if (frame) {
                frame->data.resize(needed);
                for (UINT32 y = 0; y < format.height; ++y) {
                    const auto row = format.stride < 0 ? format.height - 1 - y : y;
                    std::memcpy(frame->data.data() + y * dst_stride, pixels + row * src_stride, dst_stride);
                }
            }
        }
        buffer->Unlock();
        if (!frame) {
            dropped_count.fetch_add(1, std::memory_order_relaxed);
            return;
        }

        frame->width = format.width;
        frame->height = format.height;
        frame->stride = static_cast<std::uint32_t>(dst_stride);
        frame->format = PixelFormat::kBgra32;
        frame->pts_us = clock.NextVideoPtsUs();
        frame->frame_seq = ++seq;
        CopySourceTag(frame->source_tag, source_tag_);
        captured_count.fetch_add(1, std::memory_order_relaxed);

        VideoFrame* dropped = nullptr;
        if (!queue.PushDropOldest(frame, dropped)) {
            dropped_count.fetch_add(1, std::memory_order_relaxed);
            pool.Release(frame);
        }
        if (dropped) {
            dropped_count.fetch_add(1, std::memory_order_relaxed);
            pool.Release(dropped);
        }
    }

    std::size_t device_index_ = 0;
    std::string source_tag_;
    VideoSourceConfig cfg_;
    std::jthread worker_;
};

}  // namespace

std::vector<DeviceInfo> EnumerateVideoDevices() {
    std::vector<DeviceInfo> result;
    ScopedCom com;
    ScopedMF mf;
    if (!mf.ok()) return result;

    IMFAttributes* attrs = nullptr;
    if (FAILED(MFCreateAttributes(&attrs, 1))) return result;
    if (FAILED(attrs->SetGUID(MF_DEVSOURCE_ATTRIBUTE_SOURCE_TYPE,
                              MF_DEVSOURCE_ATTRIBUTE_SOURCE_TYPE_VIDCAP_GUID))) {
        attrs->Release();
        return result;
    }

    IMFActivate** devices = nullptr;
    UINT32 count = 0;
    if (SUCCEEDED(MFEnumDeviceSources(attrs, &devices, &count))) {
        for (UINT32 i = 0; i < count; ++i) {
            DeviceInfo info;
            info.kind = DeviceKind::kVideo;
            info.name = GetAttributeUtf8(devices[i], MF_DEVSOURCE_ATTRIBUTE_FRIENDLY_NAME);
            info.id = GetAttributeUtf8(devices[i],
                                       MF_DEVSOURCE_ATTRIBUTE_SOURCE_TYPE_VIDCAP_SYMBOLIC_LINK);
            if (info.name.empty()) {
                info.name = "Camera #" + std::to_string(i);
            }
            if (info.id.empty()) {
                info.id = "video:" + std::to_string(i);
            }
            result.push_back(std::move(info));
            devices[i]->Release();
        }
        CoTaskMemFree(devices);
    }
    attrs->Release();
    return result;
}

MediaStatus CreateCameraVideoSource(std::size_t device_index,
                                    VideoSourceConfig cfg,
                                    std::unique_ptr<IVideoSource>& out) {
    out.reset();
    const auto devices = EnumerateVideoDevices();
    if (device_index >= devices.size()) {
        return MediaStatus::Error(
            MediaErrorCode::kDeviceNotFound,
            "video device index " + std::to_string(device_index) + " not found (available: " +
                std::to_string(devices.size()) + ")");
    }
    out = std::make_unique<MFCameraVideoSource>(device_index, devices[device_index].name, cfg);
    return MediaStatus::Ok();
}

}  // namespace livemesh::media
