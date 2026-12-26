#include "livemesh/media/sources.hpp"

#include <algorithm>
#include <atomic>
#include <chrono>
#include <cmath>
#include <cstdint>
#include <cstring>
#include <numbers>
#include <thread>

namespace livemesh::media {
namespace {

template <typename T>
T* AcquireWithReclaim(FramePool<T>& pool,
                      BoundedFrameQueue<T>& queue,
                      std::atomic<std::uint64_t>& dropped_count) {
    if (T* item = pool.Acquire()) {
        return item;
    }
    T* evicted = nullptr;
    if (queue.TryPop(evicted) && evicted) {
        dropped_count.fetch_add(1, std::memory_order_relaxed);
        pool.Release(evicted);
        return pool.Acquire();
    }
    return nullptr;
}

class SyntheticVideoSource final : public IVideoSource {
public:
    explicit SyntheticVideoSource(VideoSourceConfig cfg) : cfg_(cfg) {
        if (cfg_.width == 0) cfg_.width = 640;
        if (cfg_.height == 0) cfg_.height = 360;
        if (cfg_.fps == 0) cfg_.fps = 30;
    }

    ~SyntheticVideoSource() override { Stop(); }

    std::string Name() const override { return cfg_.motion_pattern ? "synthetic:motion" : "synthetic:colorbars"; }

    MediaStatus Start(FramePool<VideoFrame>& pool,
                      BoundedFrameQueue<VideoFrame>& queue,
                      MonotonicClock& clock,
                      std::atomic<std::uint64_t>& captured_count,
                      std::atomic<std::uint64_t>& dropped_count) override {
        Stop();
        stop_.store(false, std::memory_order_release);
        worker_ = std::thread([this, &pool, &queue, &clock, &captured_count, &dropped_count]() {
            RunLoop(pool, queue, clock, captured_count, dropped_count);
        });
        return MediaStatus::Ok();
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
                 std::atomic<std::uint64_t>& dropped_count) {
        constexpr std::uint32_t kBars[8] = {
            0xFFFFFFFFU,  // White
            0xFFFFFF00U,  // Yellow
            0xFF00FFFFU,  // Cyan
            0xFF00FF00U,  // Green
            0xFFFF00FFU,  // Magenta
            0xFFFF0000U,  // Red
            0xFF0000FFU,  // Blue
            0xFF181818U,  // Dark Gray
        };
        const auto interval = std::chrono::microseconds(1000000 / cfg_.fps);
        auto next_tick = std::chrono::steady_clock::now();
        std::uint64_t seq = 0;

        while (!stop_.load(std::memory_order_acquire)) {
            VideoFrame* frame = AcquireWithReclaim(pool, queue, dropped_count);
            if (frame) {
                const std::uint32_t w = cfg_.width;
                const std::uint32_t h = cfg_.height;
                const std::size_t bytes = static_cast<std::size_t>(w) * h * 4;
                if (frame->data.capacity() >= bytes) {
                    frame->data.resize(bytes);
                    frame->width = w;
                    frame->height = h;
                    frame->stride = w * 4;
                    frame->format = PixelFormat::kBgra32;
                    frame->pts_us = clock.NextVideoPtsUs();
                    frame->frame_seq = ++seq;
                    CopySourceTag(frame->source_tag, Name());

                    const std::uint32_t bar_w = std::max<std::uint32_t>(1, w / 8);
                    const std::uint32_t scan_x = static_cast<std::uint32_t>((seq * 8) % w);
                    const std::uint32_t scan_y = static_cast<std::uint32_t>((seq * 4) % h);

                    auto* pixels = reinterpret_cast<std::uint32_t*>(frame->data.data());
                    // The optional tiled texture changes every frame. Constant bars alone
                    // compress far below even the RTC minimum rate, hiding rate changes.
                    std::uint32_t pattern = 43u + static_cast<std::uint32_t>(seq);
                    for (std::uint32_t y = 0; y < h; ++y) {
                        std::uint32_t* row = pixels + static_cast<std::size_t>(y) * w;
                        if (cfg_.motion_pattern) {
                            if (y % 8 == 0) {
                                for (std::uint32_t x = 0; x < w; x += 8) {
                                    pattern = pattern * 1664525u + 1013904223u;
                                    const auto gray = 32u + (pattern >> 25);
                                    std::fill_n(row + x, std::min(8u, w - x), 0xff000000u | gray * 0x010101u);
                                }
                            } else {
                                std::copy_n(row - w, w, row);
                            }
                            continue;
                        }
                        for (std::uint32_t x = 0; x < w; ++x) {
                            const std::uint32_t idx = std::min<std::uint32_t>(7, x / bar_w);
                            row[x] = kBars[idx];
                        }
                        // Animated horizontal moving block for visual motion check.
                        if (y >= scan_y && y < std::min(h, scan_y + 24)) {
                            const std::uint32_t x_end = std::min(w, scan_x + 48);
                            for (std::uint32_t x = scan_x; x < x_end; ++x) {
                                row[x] = 0xFF102030U;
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

            next_tick += interval;
            const auto now = std::chrono::steady_clock::now();
            if (next_tick > now) {
                std::this_thread::sleep_until(next_tick);
            } else {
                next_tick = now;
            }
        }
    }

    VideoSourceConfig cfg_;
    std::atomic<bool> stop_{true};
    std::thread worker_;
};

class SyntheticAudioSource final : public IAudioSource {
public:
    explicit SyntheticAudioSource(AudioSourceConfig cfg) : cfg_(cfg) {
        if (cfg_.sample_rate == 0) cfg_.sample_rate = 48000;
        if (cfg_.channels == 0) cfg_.channels = 2;
        if (cfg_.block_ms == 0) cfg_.block_ms = 20;
    }

    ~SyntheticAudioSource() override { Stop(); }

    std::string Name() const override { return "synthetic:sine440"; }

    MediaStatus Start(FramePool<AudioBlock>& pool,
                      BoundedFrameQueue<AudioBlock>& queue,
                      MonotonicClock& clock,
                      std::atomic<bool>& muted,
                      std::atomic<std::uint64_t>& captured_count,
                      std::atomic<std::uint64_t>& dropped_count) override {
        Stop();
        stop_.store(false, std::memory_order_release);
        worker_ = std::thread([this, &pool, &queue, &clock, &muted, &captured_count,
                               &dropped_count]() {
            RunLoop(pool, queue, clock, muted, captured_count, dropped_count);
        });
        return MediaStatus::Ok();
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
                 std::atomic<std::uint64_t>& dropped_count) {
        const std::uint32_t frames_per_block = (cfg_.sample_rate * cfg_.block_ms) / 1000;
        const std::size_t total_samples = static_cast<std::size_t>(frames_per_block) * cfg_.channels;
        const auto interval = std::chrono::milliseconds(cfg_.block_ms);
        auto next_tick = std::chrono::steady_clock::now();

        constexpr double kFreqHz = 440.0;
        constexpr double kAmp = 0.25;
        const double phase_step = 2.0 * std::numbers::pi * kFreqHz / static_cast<double>(cfg_.sample_rate);
        double phase = 0.0;
        std::uint64_t seq = 0;

        while (!stop_.load(std::memory_order_acquire)) {
            AudioBlock* block = AcquireWithReclaim(pool, queue, dropped_count);
            if (block) {
                if (block->samples.capacity() >= total_samples) {
                    block->samples.resize(total_samples);
                    block->sample_rate = cfg_.sample_rate;
                    block->channels = cfg_.channels;
                    block->frame_count = frames_per_block;
                    block->pts_us = clock.NextAudioPtsUs();
                    block->block_seq = ++seq;
                    CopySourceTag(block->source_tag, Name());

                    const bool is_muted = muted.load(std::memory_order_acquire);
                    block->muted = is_muted;
                    if (is_muted) {
                        std::fill(block->samples.begin(), block->samples.end(), 0.0f);
                        block->rms = 0.0f;
                        block->peak = 0.0f;
                        phase += phase_step * static_cast<double>(frames_per_block);
                    } else {
                        double sum_sq = 0.0;
                        float peak = 0.0f;
                        for (std::uint32_t i = 0; i < frames_per_block; ++i) {
                            const float s = static_cast<float>(kAmp * std::sin(phase));
                            phase += phase_step;
                            for (std::uint32_t c = 0; c < cfg_.channels; ++c) {
                                block->samples[static_cast<std::size_t>(i) * cfg_.channels + c] = s;
                            }
                            const float abs_s = std::fabs(s);
                            if (abs_s > peak) peak = abs_s;
                            sum_sq += static_cast<double>(s) * static_cast<double>(s);
                        }
                        block->rms = static_cast<float>(
                            std::sqrt(sum_sq / std::max<std::uint32_t>(1, frames_per_block)));
                        block->peak = peak;
                    }
                    if (phase > 2.0 * std::numbers::pi * 1000.0) {
                        phase = std::fmod(phase, 2.0 * std::numbers::pi);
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
                } else {
                    pool.Release(block);
                }
            } else {
                dropped_count.fetch_add(1, std::memory_order_relaxed);
            }

            next_tick += interval;
            const auto now = std::chrono::steady_clock::now();
            if (next_tick > now) {
                std::this_thread::sleep_until(next_tick);
            } else {
                next_tick = now;
            }
        }
    }

    AudioSourceConfig cfg_;
    std::atomic<bool> stop_{true};
    std::thread worker_;
};

}  // namespace

std::unique_ptr<IVideoSource> CreateSyntheticVideoSource(VideoSourceConfig cfg) {
    return std::make_unique<SyntheticVideoSource>(cfg);
}

std::unique_ptr<IAudioSource> CreateSyntheticAudioSource(AudioSourceConfig cfg) {
    return std::make_unique<SyntheticAudioSource>(cfg);
}

}  // namespace livemesh::media
