#include "livemesh/media/sources.hpp"

#include <windows.h>
#include <mfapi.h>
#include <mfidl.h>
#include <mfreadwrite.h>
#include <objbase.h>

#include <algorithm>
#include <atomic>
#include <chrono>
#include <cstdint>
#include <cstdio>
#include <cstring>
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

class MFCameraVideoSource final : public IVideoSource {
public:
    MFCameraVideoSource(std::size_t device_index, std::string device_name, VideoSourceConfig cfg)
        : device_index_(device_index),
          device_name_(std::move(device_name)),
          cfg_(cfg) {}

    ~MFCameraVideoSource() override { Stop(); }

    std::string Name() const override { return "camera:" + device_name_; }

    MediaStatus Start(FramePool<VideoFrame>& pool,
                      BoundedFrameQueue<VideoFrame>& queue,
                      MonotonicClock& clock,
                      std::atomic<std::uint64_t>& captured_count,
                      std::atomic<std::uint64_t>& dropped_count) override {
        Stop();
        stop_.store(false, std::memory_order_release);

        // Verify device can be opened synchronously before returning OK.
        std::atomic<bool> ready{false};
        MediaStatus start_status = MediaStatus::Ok();

        worker_ = std::thread([this, &pool, &queue, &clock, &captured_count, &dropped_count,
                               &ready, &start_status]() {
            RunLoop(pool, queue, clock, captured_count, dropped_count, ready, start_status);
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
    void RunLoop(FramePool<VideoFrame>& pool,
                 BoundedFrameQueue<VideoFrame>& queue,
                 MonotonicClock& clock,
                 std::atomic<std::uint64_t>& captured_count,
                 std::atomic<std::uint64_t>& dropped_count,
                 std::atomic<bool>& ready,
                 MediaStatus& start_status) {
        ScopedCom com;
        ScopedMF mf;
        if (!mf.ok()) {
            start_status = MediaStatus::Error(MediaErrorCode::kPlatformError, "MFStartup failed");
            ready.store(true, std::memory_order_release);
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
            start_status =
                MediaStatus::Error(MediaErrorCode::kPlatformError, "MFEnumDeviceSources failed");
            ready.store(true, std::memory_order_release);
            return;
        }
        enum_attrs->Release();

        if (device_index_ >= count) {
            for (UINT32 i = 0; i < count; ++i) devices[i]->Release();
            CoTaskMemFree(devices);
            start_status =
                MediaStatus::Error(MediaErrorCode::kDeviceNotFound, "camera index out of range");
            ready.store(true, std::memory_order_release);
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
            start_status = MediaStatus::Error(MediaErrorCode::kDeviceOpenFailed, hbuf);
            ready.store(true, std::memory_order_release);
            return;
        }

        IMFAttributes* reader_attrs = nullptr;
        if (SUCCEEDED(MFCreateAttributes(&reader_attrs, 1))) {
            reader_attrs->SetUINT32(MF_SOURCE_READER_ENABLE_VIDEO_PROCESSING, TRUE);
        }

        IMFSourceReader* reader = nullptr;
        hr = MFCreateSourceReaderFromMediaSource(media_source, reader_attrs, &reader);
        if (reader_attrs) reader_attrs->Release();
        media_source->Release();

        if (FAILED(hr) || !reader) {
            start_status = MediaStatus::Error(MediaErrorCode::kDeviceOpenFailed,
                                              "MFCreateSourceReaderFromMediaSource failed");
            ready.store(true, std::memory_order_release);
            return;
        }

        // Request RGB32 output via Media Foundation video processing pipeline.
        IMFMediaType* desired = nullptr;
        if (SUCCEEDED(MFCreateMediaType(&desired))) {
            desired->SetGUID(MF_MT_MAJOR_TYPE, MFMediaType_Video);
            desired->SetGUID(MF_MT_SUBTYPE, MFVideoFormat_RGB32);
            if (cfg_.width > 0 && cfg_.height > 0) {
                MFSetAttributeSize(desired, MF_MT_FRAME_SIZE, cfg_.width, cfg_.height);
            }
            reader->SetCurrentMediaType(
                static_cast<DWORD>(MF_SOURCE_READER_FIRST_VIDEO_STREAM), nullptr, desired);
            desired->Release();
        }

        IMFMediaType* current = nullptr;
        UINT32 actual_w = cfg_.width > 0 ? cfg_.width : 640;
        UINT32 actual_h = cfg_.height > 0 ? cfg_.height : 360;
        LONG default_stride = static_cast<LONG>(actual_w * 4);
        if (SUCCEEDED(reader->GetCurrentMediaType(
                static_cast<DWORD>(MF_SOURCE_READER_FIRST_VIDEO_STREAM), &current)) &&
            current) {
            MFGetAttributeSize(current, MF_MT_FRAME_SIZE, &actual_w, &actual_h);
            UINT32 stride_u32 = 0;
            if (SUCCEEDED(current->GetUINT32(MF_MT_DEFAULT_STRIDE, &stride_u32))) {
                default_stride = static_cast<LONG>(stride_u32);
            } else {
                default_stride = static_cast<LONG>(actual_w * 4);
            }
            current->Release();
        }

        ready.store(true, std::memory_order_release);

        std::uint64_t seq = 0;
        while (!stop_.load(std::memory_order_acquire)) {
            DWORD stream_index = 0;
            DWORD flags = 0;
            LONGLONG timestamp = 0;
            IMFSample* sample = nullptr;
            hr = reader->ReadSample(static_cast<DWORD>(MF_SOURCE_READER_FIRST_VIDEO_STREAM), 0,
                                    &stream_index, &flags, &timestamp, &sample);
            if (FAILED(hr) || (flags & MF_SOURCE_READERF_ENDOFSTREAM)) {
                if (sample) sample->Release();
                std::this_thread::sleep_for(std::chrono::milliseconds(5));
                continue;
            }
            if (!sample) {
                continue;
            }

            IMFMediaBuffer* buffer = nullptr;
            if (SUCCEEDED(sample->ConvertToContiguousBuffer(&buffer)) && buffer) {
                BYTE* raw = nullptr;
                DWORD max_len = 0;
                DWORD cur_len = 0;
                if (SUCCEEDED(buffer->Lock(&raw, &max_len, &cur_len)) && raw) {
                    const std::size_t dst_stride = static_cast<std::size_t>(actual_w) * 4;
                    const std::size_t needed = dst_stride * actual_h;
                    VideoFrame* frame = AcquireVideoWithReclaim(pool, queue, dropped_count);
                    if (frame) {
                        if (frame->data.capacity() >= needed && cur_len >= needed) {
                            frame->data.resize(needed);
                            frame->width = actual_w;
                            frame->height = actual_h;
                            frame->stride = static_cast<std::uint32_t>(dst_stride);
                            frame->format = PixelFormat::kBgra32;
                            frame->pts_us = clock.NextVideoPtsUs();
                            frame->frame_seq = ++seq;
                            CopySourceTag(frame->source_tag, Name());

                            if (default_stride >= 0) {
                                const auto src_stride = static_cast<std::size_t>(default_stride);
                                for (UINT32 y = 0; y < actual_h; ++y) {
                                    const std::size_t src_off = static_cast<std::size_t>(y) * src_stride;
                                    if (src_off + dst_stride <= cur_len) {
                                        std::memcpy(frame->data.data() + static_cast<std::size_t>(y) * dst_stride,
                                                    raw + src_off, dst_stride);
                                    }
                                }
                            } else {
                                // Bottom-up DIB stride: flip vertically to top-down BGRA32.
                                const auto src_stride = static_cast<std::size_t>(-default_stride);
                                for (UINT32 y = 0; y < actual_h; ++y) {
                                    const std::size_t src_off =
                                        static_cast<std::size_t>(actual_h - 1 - y) * src_stride;
                                    if (src_off + dst_stride <= cur_len) {
                                        std::memcpy(frame->data.data() + static_cast<std::size_t>(y) * dst_stride,
                                                    raw + src_off, dst_stride);
                                    }
                                }
                            }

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
                        } else {
                            pool.Release(frame);
                        }
                    } else {
                        dropped_count.fetch_add(1, std::memory_order_relaxed);
                    }
                    buffer->Unlock();
                }
                buffer->Release();
            }
            sample->Release();
        }

        reader->Release();
    }

    std::size_t device_index_ = 0;
    std::string device_name_;
    VideoSourceConfig cfg_;
    std::atomic<bool> stop_{true};
    std::thread worker_;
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
