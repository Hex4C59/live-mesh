#include "livemesh/media/frame_pool.hpp"
#include "livemesh/media/preview_controller.hpp"
#include "livemesh/media/renderer.hpp"
#include "livemesh/media/sources.hpp"

#include <gtest/gtest.h>
#include <windows.h>

#include <atomic>
#include <chrono>
#include <cmath>
#include <cstdint>
#include <memory>
#include <stdexcept>
#include <string>
#include <thread>
#include <vector>

namespace livemesh::media {
namespace {

class CustomTagVideoSource final : public IVideoSource {
public:
    explicit CustomTagVideoSource(std::string tag, std::uint32_t fps = 60)
        : tag_(std::move(tag)), fps_(fps) {}
    ~CustomTagVideoSource() override { Stop(); }

    std::string Name() const override { return tag_; }

    MediaStatus Start(FramePool<VideoFrame>& pool,
                      BoundedFrameQueue<VideoFrame>& queue,
                      MonotonicClock& clock,
                      std::atomic<std::uint64_t>& captured_count,
                      std::atomic<std::uint64_t>& dropped_count) override {
        Stop();
        stop_.store(false, std::memory_order_release);
        worker_ = std::thread([this, &pool, &queue, &clock, &captured_count, &dropped_count]() {
            const auto interval = std::chrono::microseconds(1000000 / fps_);
            std::uint64_t seq = 0;
            while (!stop_.load(std::memory_order_acquire)) {
                VideoFrame* f = pool.Acquire();
                if (!f) {
                    VideoFrame* ev = nullptr;
                    if (queue.TryPop(ev) && ev) {
                        dropped_count.fetch_add(1, std::memory_order_relaxed);
                        pool.Release(ev);
                        f = pool.Acquire();
                    }
                }
                if (f) {
                    const std::size_t bytes = 160 * 90 * 4;
                    f->data.resize(bytes);
                    std::fill(f->data.begin(), f->data.end(), static_cast<std::uint8_t>(0x5A));
                    f->width = 160;
                    f->height = 90;
                    f->stride = 160 * 4;
                    f->pts_us = clock.NextVideoPtsUs();
                    f->frame_seq = ++seq;
                    CopySourceTag(f->source_tag, tag_);
                    captured_count.fetch_add(1, std::memory_order_relaxed);

                    VideoFrame* dropped = nullptr;
                    if (!queue.PushDropOldest(f, dropped)) {
                        dropped_count.fetch_add(1, std::memory_order_relaxed);
                        pool.Release(f);
                    }
                    if (dropped) {
                        dropped_count.fetch_add(1, std::memory_order_relaxed);
                        pool.Release(dropped);
                    }
                }
                std::this_thread::sleep_for(interval);
            }
        });
        return MediaStatus::Ok();
    }

    void Stop() override {
        stop_.store(true, std::memory_order_release);
        if (worker_.joinable()) worker_.join();
    }

private:
    std::string tag_;
    std::uint32_t fps_;
    std::atomic<bool> stop_{true};
    std::thread worker_;
};

TEST(ClientRtcMediaDeviceTest, FramePoolRecyclesAcrossConcurrentAcquires) {
    constexpr std::size_t capacity = 4;
    FramePool<std::atomic<bool>> pool(capacity);
    std::atomic<bool> double_acquire{false};
    std::vector<std::jthread> workers;
    for (int i = 0; i < 8; ++i) {
        workers.emplace_back([&] {
            for (int n = 0; n < 10000; ++n) {
                auto* slot = pool.Acquire();
                if (!slot) {
                    std::this_thread::yield();
                    continue;
                }
                if (slot->exchange(true, std::memory_order_relaxed)) {
                    double_acquire.store(true, std::memory_order_relaxed);
                    return;
                }
                slot->store(false, std::memory_order_relaxed);
                pool.Release(slot);
            }
        });
    }
    workers.clear();  // Join each worker before inspecting the pool.
    EXPECT_FALSE(double_acquire.load());
    EXPECT_EQ(pool.in_use(), 0U);
    std::vector<std::atomic<bool>*> slots;
    for (std::size_t n = 0; n < capacity; ++n) {
        auto* slot = pool.Acquire();
        ASSERT_NE(slot, nullptr);
        EXPECT_FALSE(slot->exchange(true));
        slots.push_back(slot);
    }
    EXPECT_EQ(pool.Acquire(), nullptr);
    for (auto* slot : slots) pool.Release(slot);
    EXPECT_EQ(pool.in_use(), 0U);
}

TEST(ClientRtcMediaDeviceTest, HeadlessRenderPooledConsumesFrame) {
    FramePool<VideoFrame> pool(1);
    HeadlessVideoRenderer renderer;
    ASSERT_TRUE(renderer.Start().ok());

    auto* frame = pool.Acquire();
    ASSERT_NE(frame, nullptr);
    frame->data = {1};
    frame->pts_us = 123;
    CopySourceTag(frame->source_tag, "rtc:test");
    EXPECT_TRUE(renderer.RenderPooled(frame, pool, {}));

    const auto counters = renderer.GetRenderCounters();
    EXPECT_EQ(counters.presented, 1U);
    EXPECT_EQ(counters.discarded, 0U);
    EXPECT_NE(counters.first_presentation, std::chrono::steady_clock::time_point{});
    EXPECT_EQ(counters.last_pts_us, 123);
    EXPECT_EQ(counters.last_presentation, counters.first_presentation);
    EXPECT_EQ(renderer.last_pts_us(), 123);
    EXPECT_EQ(renderer.last_source_tag(), "rtc:test");
    EXPECT_TRUE(renderer.last_non_zero());
    EXPECT_EQ(pool.in_use(), 0U);
}

TEST(ClientRtcMediaDeviceTest, DefaultRenderPooledReleasesOnError) {
    class FailingRenderer final : public IVideoRenderer {
    public:
        MediaStatus Start() override { return MediaStatus::Ok(); }
        void Render(const VideoFrame&, const PreviewStats&) override {
            throw std::runtime_error("render failed");
        }
        void Stop() override {}
    };
    FramePool<VideoFrame> pool(1);
    FailingRenderer renderer;
    auto* frame = pool.Acquire();
    ASSERT_NE(frame, nullptr);
    EXPECT_THROW(renderer.RenderPooled(frame, pool, {}), std::runtime_error);
    EXPECT_EQ(pool.in_use(), 0U);
}

TEST(ClientRtcMediaDeviceTest, Win32RenderPooledKeepsLatestAndReleasesOnStopAndRestart) {
    FramePool<VideoFrame> pool(4, [](VideoFrame& frame) {
        frame.width = 2;
        frame.height = 2;
        frame.stride = 8;
        frame.data.resize(16, 0xFF);
    });
    auto renderer = CreateWin32PreviewRenderer("LiveMesh pooled render test");

    auto* before_start = pool.Acquire();
    ASSERT_NE(before_start, nullptr);
    EXPECT_FALSE(renderer->RenderPooled(before_start, pool, {}));
    EXPECT_EQ(pool.in_use(), 0U);

    for (int cycle = 0; cycle < 2; ++cycle) {
        const auto status = renderer->Start();
        ASSERT_TRUE(status.ok()) << status.message;
        EXPECT_FALSE(renderer->IsClosed());
        auto* truncated = pool.Acquire();
        ASSERT_NE(truncated, nullptr);
        truncated->data.pop_back();
        EXPECT_FALSE(renderer->RenderPooled(truncated, pool, {}));
        EXPECT_EQ(pool.in_use(), 0U);
        for (int i = 0; i < 256; ++i) {
            auto* frame = pool.Acquire();
            ASSERT_NE(frame, nullptr);
            frame->data.resize(16, 0xFF);
            EXPECT_TRUE(renderer->RenderPooled(frame, pool, {}));
            EXPECT_GE(pool.in_use(), 1U);
            EXPECT_LE(pool.in_use(), 2U);
        }
        renderer->Stop();
        EXPECT_TRUE(renderer->IsClosed());
        EXPECT_EQ(pool.in_use(), 0U);
        const auto counters = renderer->GetRenderCounters();
        EXPECT_EQ(counters.presented + counters.discarded, 256U);
        EXPECT_EQ(counters.presented == 0, counters.first_presentation == std::chrono::steady_clock::time_point{});
    }
}

TEST(ClientRtcMediaDeviceTest, Win32ReportsPaintedFrameNotPendingOrRepaintAC166) {
    using Clock = std::chrono::steady_clock;
    FramePool<VideoFrame> pool(2, [](VideoFrame& frame) {
        frame.width = 1;
        frame.height = 1;
        frame.stride = 4;
        frame.data.resize(4, 0xFF);
    });
    const auto title = "LiveMesh presentation test " + std::to_string(GetCurrentProcessId());
    auto renderer = CreateWin32PreviewRenderer(title);
    const auto started = renderer->Start();
    ASSERT_TRUE(started.ok()) << started.message;
    const HWND window = FindWindowA(nullptr, title.c_str());
    ASSERT_NE(window, nullptr);
    EXPECT_EQ(renderer->GetRenderCounters().last_presentation, Clock::time_point{});

    auto render = [&](std::int64_t pts) {
        auto* frame = pool.Acquire();
        ASSERT_NE(frame, nullptr);
        frame->pts_us = pts;
        EXPECT_TRUE(renderer->RenderPooled(frame, pool, {}));
        // Force a real paint and wait for that window-thread call to complete.
        ASSERT_TRUE(InvalidateRect(window, nullptr, FALSE));
        ASSERT_NE(SendMessageTimeoutW(window, WM_PAINT, 0, 0, SMTO_ABORTIFHUNG, 3000, nullptr), 0);
    };
    const auto before = Clock::now();
    render(123);
    const auto first = renderer->GetRenderCounters();
    EXPECT_EQ(first.presented, 1U);
    EXPECT_EQ(first.last_pts_us, 123);
    EXPECT_EQ(first.first_presentation, first.last_presentation);
    EXPECT_GE(first.last_presentation, before);
    EXPECT_LE(first.last_presentation, Clock::now());

    render(456);
    const auto second = renderer->GetRenderCounters();
    EXPECT_EQ(second.presented, 2U);
    EXPECT_EQ(second.last_pts_us, 456);
    EXPECT_GE(second.last_presentation, first.last_presentation);
    ASSERT_TRUE(InvalidateRect(window, nullptr, FALSE));
    ASSERT_NE(SendMessageTimeoutW(window, WM_PAINT, 0, 0, SMTO_ABORTIFHUNG, 3000, nullptr), 0);
    EXPECT_EQ(renderer->GetRenderCounters().last_presentation, second.last_presentation);
    renderer->Stop();
    EXPECT_EQ(pool.in_use(), 0U);
    ASSERT_TRUE(renderer->Start().ok());
    EXPECT_EQ(renderer->GetRenderCounters().last_presentation, Clock::time_point{});
}

TEST(ClientRtcMediaDeviceTest, Win32WindowCloseReturnsFrameAndRejectsLateFrames) {
    FramePool<VideoFrame> pool(2, [](VideoFrame& frame) {
        frame.width = 1;
        frame.height = 1;
        frame.stride = 4;
        frame.data.resize(4, 0xFF);
    });
    const auto title = "LiveMesh pooled close test " + std::to_string(GetCurrentProcessId());
    auto renderer = CreateWin32PreviewRenderer(title);
    const auto status = renderer->Start();
    ASSERT_TRUE(status.ok()) << status.message;
    const HWND window = FindWindowA(nullptr, title.c_str());
    ASSERT_NE(window, nullptr);
    DWORD owner = 0;
    ASSERT_NE(GetWindowThreadProcessId(window, &owner), 0U);
    ASSERT_EQ(owner, GetCurrentProcessId());

    auto* frame = pool.Acquire();
    ASSERT_NE(frame, nullptr);
    EXPECT_TRUE(renderer->RenderPooled(frame, pool, {}));
    ASSERT_EQ(pool.in_use(), 1U);
    const LRESULT closed = SendMessageTimeoutW(window, WM_CLOSE, 0, 0, SMTO_ABORTIFHUNG, 3000, nullptr);
    // DestroyWindow can invalidate the HWND before SendMessageTimeoutW returns.
    ASSERT_TRUE(closed != 0 || !IsWindow(window));
    EXPECT_TRUE(renderer->IsClosed());
    EXPECT_EQ(pool.in_use(), 0U);

    frame = pool.Acquire();
    ASSERT_NE(frame, nullptr);
    EXPECT_FALSE(renderer->RenderPooled(frame, pool, {}));
    EXPECT_EQ(pool.in_use(), 0U);
    renderer.reset();  // Joins even after the window closes itself.
}

TEST(ClientRtcMediaDeviceTest, CameraLimitsApplyToNegotiatedDimensionsOnlyWhenRequested) {
    const VideoSourceConfig legacy;
    EXPECT_TRUE(legacy.AcceptsCameraDimensions(2049, 1081));
    EXPECT_FALSE(legacy.AcceptsCameraDimensions(0, 480));

    const VideoSourceConfig rtc{640, 360, 30, 1920, 1080, true};
    EXPECT_TRUE(rtc.AcceptsCameraDimensions(1280, 720));
    EXPECT_TRUE(rtc.AcceptsCameraDimensions(1920, 1080));
    EXPECT_FALSE(rtc.AcceptsCameraDimensions(1922, 720));
    EXPECT_FALSE(rtc.AcceptsCameraDimensions(1280, 1082));
    EXPECT_FALSE(rtc.AcceptsCameraDimensions(641, 480));
    EXPECT_FALSE(rtc.AcceptsCameraDimensions(640, 481));
}

TEST(ClientRtcMediaDeviceTest, WasapiRequestedFormatIsOptInAndRejectsInvalidInput) {
    EXPECT_FALSE(AudioSourceConfig{}.use_requested_format);
    std::unique_ptr<IAudioSource> source;
    EXPECT_EQ(CreateMicrophoneAudioSource(0, {0, 2, 20, true}, source).code,
              MediaErrorCode::kInvalidArgument);
    EXPECT_EQ(CreateMicrophoneAudioSource(0, {48000, 0, 20, true}, source).code,
              MediaErrorCode::kInvalidArgument);
    EXPECT_EQ(source, nullptr);

    auto monitor = CreateWasapiAudioMonitor(true);
    EXPECT_EQ(monitor->Start(0, 2).code, MediaErrorCode::kInvalidArgument);
    EXPECT_EQ(monitor->Start(48000, 0).code, MediaErrorCode::kInvalidArgument);
    EXPECT_EQ(monitor->Start(48000, 65536).code, MediaErrorCode::kInvalidArgument);
    monitor->Stop();
}

TEST(ClientRtcMediaDeviceTest, AudioMonitorReportsUnavailableInsteadOfZeroSpaceAC164) {
    auto monitor = CreateWasapiAudioMonitor(true);
    AudioBlock block;
    block.frame_count = 1024;
    block.muted = true;
    std::uint32_t written = 99;
    EXPECT_FALSE(monitor->WriteFrames(block, 123, written).ok());
    EXPECT_EQ(written, 0U);
    std::uint32_t padding = 99;
    EXPECT_FALSE(monitor->GetPaddingFrames(padding).ok());
    EXPECT_EQ(padding, 0U);
    EXPECT_EQ(monitor->buffer_capacity_frames(), 0U);
    // The original C2/C3 call remains best effort and safe on a stopped endpoint.
    monitor->Write(block);
}

TEST(ClientRtcMediaDeviceTest, OptInMotionSourceContainsChangingDetailAC167) {
    VideoSourceConfig cfg{160, 90, 30};
    EXPECT_EQ(CreateSyntheticVideoSource(cfg)->Name(), "synthetic:colorbars");
    cfg.motion_pattern = true;
    auto source = CreateSyntheticVideoSource(cfg);
    EXPECT_EQ(source->Name(), "synthetic:motion");
    FramePool<VideoFrame> pool(4, [](auto& frame) { frame.data.reserve(160 * 90 * 4); });
    BoundedFrameQueue<VideoFrame> queue(4);
    MonotonicClock clock;
    std::atomic<std::uint64_t> frames{0}, drops{0};
    ASSERT_TRUE(source->Start(pool, queue, clock, frames, drops).ok());
    const auto deadline = std::chrono::steady_clock::now() + std::chrono::seconds(2);
    while (frames.load() < 2 && std::chrono::steady_clock::now() < deadline)
        std::this_thread::yield();
    source->Stop();
    VideoFrame *a = nullptr, *b = nullptr;
    ASSERT_TRUE(queue.TryPop(a));
    ASSERT_TRUE(queue.TryPop(b));
    std::size_t changed = 0;
    for (std::size_t i = 0; i < a->data.size(); i += 4)
        if (a->data[i] != b->data[i]) ++changed;
    EXPECT_GT(changed, 160u * 90 / 3);
    pool.Release(a);
    pool.Release(b);
    while (queue.TryPop(a)) pool.Release(a);
    EXPECT_EQ(pool.in_use(), 0u);
}

// AC-97: Synthetic video & audio generation + monotonic shared clock PTS.
TEST(ClientLocalPreviewTest, SyntheticSourcesAndMonotonicPtsAC97) {
    auto renderer_ptr = std::make_unique<HeadlessVideoRenderer>();
    auto* renderer = renderer_ptr.get();

    PreviewConfig cfg;
    cfg.max_video_width = 640;
    cfg.max_video_height = 360;
    PreviewController ctrl(cfg, std::move(renderer_ptr));

    auto st = ctrl.Start(CreateSyntheticVideoSource({320, 180, 60}),
                         CreateSyntheticAudioSource({48000, 2, 10}));
    ASSERT_TRUE(st.ok()) << st.message;

    std::int64_t prev_vpts = 0;
    std::int64_t prev_apts = 0;
    for (int i = 0; i < 6; ++i) {
        std::this_thread::sleep_for(std::chrono::milliseconds(40));
        const auto s = ctrl.GetStats();
        EXPECT_GE(s.last_video_pts_us, prev_vpts);
        EXPECT_GE(s.last_audio_pts_us, prev_apts);
        prev_vpts = s.last_video_pts_us;
        prev_apts = s.last_audio_pts_us;
    }

    const auto stats = ctrl.GetStats();
    EXPECT_GT(stats.video_captured, 5U);
    EXPECT_GT(stats.video_rendered, 5U);
    EXPECT_GT(stats.audio_captured, 5U);
    EXPECT_GT(stats.audio_consumed, 5U);
    EXPECT_GT(stats.audio_rms, 0.05f);
    EXPECT_TRUE(renderer->last_non_zero());
    EXPECT_EQ(renderer->last_source_tag(), "synthetic:colorbars");

    ctrl.Stop();
    const auto after = ctrl.GetStats();
    EXPECT_EQ(after.video_pool_in_use, 0U);
    EXPECT_EQ(after.audio_pool_in_use, 0U);
}

// AC-98: Bounded FramePool reuse + Drop-Oldest backpressure when consumer lags.
TEST(ClientLocalPreviewTest, BoundedPoolAndDropOldestBackpressureAC98) {
    FramePool<VideoFrame> pool(4, [](VideoFrame& f) { f.data.reserve(64); });
    BoundedFrameQueue<VideoFrame> queue(2);  // capacity 2

    std::uint64_t dropped_count = 0;
    for (int i = 0; i < 20; ++i) {
        VideoFrame* f = pool.Acquire();
        if (!f) {
            VideoFrame* ev = nullptr;
            ASSERT_TRUE(queue.TryPop(ev));
            ++dropped_count;
            pool.Release(ev);
            f = pool.Acquire();
        }
        ASSERT_NE(f, nullptr);
        f->frame_seq = static_cast<std::uint64_t>(i + 1);
        VideoFrame* dropped = nullptr;
        ASSERT_TRUE(queue.PushDropOldest(f, dropped));
        if (dropped) {
            ++dropped_count;
            pool.Release(dropped);
        }
    }
    EXPECT_EQ(dropped_count, 18U);

    // Pop remaining 2 newest frames and verify they are frames 19 and 20.
    VideoFrame* f1 = nullptr;
    VideoFrame* f2 = nullptr;
    ASSERT_TRUE(queue.TryPop(f1));
    ASSERT_TRUE(queue.TryPop(f2));
    EXPECT_EQ(f1->frame_seq, 19U);
    EXPECT_EQ(f2->frame_seq, 20U);
    pool.Release(f1);
    pool.Release(f2);
    EXPECT_EQ(pool.in_use(), 0U);

    // Also verify end-to-end backpressure with a slow renderer.
    auto renderer_ptr = std::make_unique<HeadlessVideoRenderer>();
    renderer_ptr->SetArtificialDelayMs(45);
    PreviewConfig cfg;
    cfg.video_pool_capacity = 4;
    cfg.video_queue_capacity = 2;
    cfg.max_video_width = 320;
    cfg.max_video_height = 180;

    PreviewController ctrl(cfg, std::move(renderer_ptr));
    ASSERT_TRUE(ctrl.Start(CreateSyntheticVideoSource({160, 90, 100}), nullptr).ok());
    std::this_thread::sleep_for(std::chrono::milliseconds(250));
    const auto s = ctrl.GetStats();
    EXPECT_GT(s.video_dropped, 0U);
    ctrl.Stop();
    EXPECT_EQ(ctrl.GetStats().video_pool_in_use, 0U);
}

// AC-99: Device enumeration + readable error on missing/invalid device.
TEST(ClientLocalPreviewTest, DeviceEnumerationAndMissingDeviceErrorAC99) {
    const auto videos = EnumerateVideoDevices();
    const auto audios = EnumerateAudioCaptureDevices();
    for (const auto& d : videos) {
        EXPECT_FALSE(d.id.empty());
        EXPECT_FALSE(d.name.empty());
        EXPECT_EQ(d.kind, DeviceKind::kVideo);
    }
    for (const auto& d : audios) {
        EXPECT_FALSE(d.id.empty());
        EXPECT_FALSE(d.name.empty());
        EXPECT_EQ(d.kind, DeviceKind::kAudioCapture);
    }

    std::unique_ptr<IVideoSource> vsrc;
    const auto vst = CreateCameraVideoSource(9999, {}, vsrc);
    EXPECT_FALSE(vst.ok());
    EXPECT_EQ(vst.code, MediaErrorCode::kDeviceNotFound);
    EXPECT_EQ(vsrc, nullptr);

    std::unique_ptr<IAudioSource> asrc;
    const auto ast = CreateMicrophoneAudioSource(9999, {}, asrc);
    EXPECT_FALSE(ast.ok());
    EXPECT_EQ(ast.code, MediaErrorCode::kDeviceNotFound);
    EXPECT_EQ(asrc, nullptr);
}

// AC-100: Rendering and mute semantics (muted => zero RMS, PTS still advances; unmute recovers).
TEST(ClientLocalPreviewTest, RenderAndMuteSemanticsAC100) {
    auto renderer_ptr = std::make_unique<HeadlessVideoRenderer>();
    PreviewConfig cfg;
    cfg.max_video_width = 320;
    cfg.max_video_height = 180;
    PreviewController ctrl(cfg, std::move(renderer_ptr));

    ASSERT_TRUE(ctrl.Start(CreateSyntheticVideoSource({160, 90, 60}),
                           CreateSyntheticAudioSource({48000, 2, 10}))
                    .ok());
    std::this_thread::sleep_for(std::chrono::milliseconds(100));
    const auto unmuted_before = ctrl.GetStats();
    EXPECT_GT(unmuted_before.audio_rms, 0.05f);
    EXPECT_FALSE(unmuted_before.muted);

    ctrl.SetMuted(true);
    std::this_thread::sleep_for(std::chrono::milliseconds(100));
    const auto muted_mid = ctrl.GetStats();
    EXPECT_TRUE(muted_mid.muted);
    EXPECT_FLOAT_EQ(muted_mid.audio_rms, 0.0f);
    EXPECT_FLOAT_EQ(muted_mid.audio_peak, 0.0f);
    EXPECT_GT(muted_mid.audio_consumed, unmuted_before.audio_consumed);
    EXPECT_GT(muted_mid.last_audio_pts_us, unmuted_before.last_audio_pts_us);

    ctrl.SetMuted(false);
    std::this_thread::sleep_for(std::chrono::milliseconds(100));
    const auto unmuted_after = ctrl.GetStats();
    EXPECT_FALSE(unmuted_after.muted);
    EXPECT_GT(unmuted_after.audio_rms, 0.05f);

    ctrl.Stop();
    EXPECT_EQ(ctrl.GetStats().video_pool_in_use, 0U);
    EXPECT_EQ(ctrl.GetStats().audio_pool_in_use, 0U);
}

// AC-101: Dynamic source switch keeps PTS strictly monotonic and updates active source tag.
TEST(ClientLocalPreviewTest, DynamicSourceSwitchMonotonicPtsAC101) {
    auto renderer_ptr = std::make_unique<HeadlessVideoRenderer>();
    auto* renderer = renderer_ptr.get();
    PreviewConfig cfg;
    cfg.max_video_width = 320;
    cfg.max_video_height = 180;
    PreviewController ctrl(cfg, std::move(renderer_ptr));

    ASSERT_TRUE(ctrl.Start(std::make_unique<CustomTagVideoSource>("source:A", 60),
                           CreateSyntheticAudioSource({48000, 2, 10}))
                    .ok());
    std::this_thread::sleep_for(std::chrono::milliseconds(80));
    EXPECT_EQ(renderer->last_source_tag(), "source:A");
    const std::int64_t pts_before = ctrl.GetStats().last_video_pts_us;

    ASSERT_TRUE(ctrl.SwitchVideoSource(std::make_unique<CustomTagVideoSource>("source:B", 60)).ok());
    std::this_thread::sleep_for(std::chrono::milliseconds(80));
    EXPECT_EQ(renderer->last_source_tag(), "source:B");
    const std::int64_t pts_after = ctrl.GetStats().last_video_pts_us;
    EXPECT_GT(pts_after, pts_before);

    ctrl.Stop();
    EXPECT_EQ(ctrl.GetStats().video_pool_in_use, 0U);
    EXPECT_EQ(ctrl.GetStats().audio_pool_in_use, 0U);
}

// AC-102: Repeated start/stop cycles (>= 10) release all threads and pool slots cleanly.
TEST(ClientLocalPreviewTest, RepeatedStartStopLeakFreeAC102) {
    PreviewConfig cfg;
    cfg.max_video_width = 320;
    cfg.max_video_height = 180;
    PreviewController ctrl(cfg, std::make_unique<HeadlessVideoRenderer>());

    for (int i = 0; i < 12; ++i) {
        ASSERT_TRUE(ctrl.Start(CreateSyntheticVideoSource({160, 90, 60}),
                               CreateSyntheticAudioSource({48000, 2, 10}))
                        .ok())
            << "iteration " << i;
        std::this_thread::sleep_for(std::chrono::milliseconds(30));
        ctrl.Stop();
        const auto s = ctrl.GetStats();
        EXPECT_EQ(s.video_pool_in_use, 0U) << "iteration " << i;
        EXPECT_EQ(s.audio_pool_in_use, 0U) << "iteration " << i;
    }
}

}  // namespace
}  // namespace livemesh::media
