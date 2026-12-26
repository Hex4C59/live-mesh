#include "livemesh/rtc/playout.hpp"

#include "livemesh/protocol/aac_rtp.hpp"

#include <algorithm>
#include <chrono>

namespace livemesh::rtc {
namespace {
using namespace std::chrono_literals;
constexpr std::uint32_t kFrames = protocol::kAacSamplesPerFrame;
constexpr std::int64_t kRate = protocol::kAudioRtpClockRate;
constexpr std::int64_t kBlockUs = kFrames * 1'000'000LL / kRate;
}  // namespace

void QualityWindow::Tick(Clock::time_point now) {
    // Also count outstanding stalls, not just intervals ending at a new frame.
    if (last_audio) max_audio_ms = std::max(max_audio_ms,
        std::chrono::duration_cast<std::chrono::milliseconds>(now - *last_audio).count());
    if (last_video) max_video_ms = std::max(max_video_ms,
        std::chrono::duration_cast<std::chrono::milliseconds>(now - *last_video).count());
    if (!last_audio || !last_video || now - *last_audio > 150ms || now - *last_video > 150ms)
        continuous.reset();
    else if (!continuous)
        continuous = std::max(*last_audio, *last_video);
}

void QualityWindow::Audio(Clock::time_point now) {
    Tick(now);
    last_audio = now;
    Tick(now);
}

void QualityWindow::Video(Clock::time_point now, std::int64_t pts_us,
                          std::optional<std::int64_t> playhead_us) {
    Tick(now);
    last_video = now;
    Tick(now);
    if (!playhead_us) return;
    const auto error = std::abs(pts_us - *playhead_us);
    ++histogram[std::min<std::size_t>((error + 500) / 1000, histogram.size() - 1)];
}

void QualityWindow::NextWindow() {
    histogram.fill(0);
    max_video_ms = max_audio_ms = 0;
}

AudioPlayout::AudioPlayout(media::FramePool<media::AudioBlock>& pool, media::IAudioMonitor* device)
    : pool_(pool), device_(device) {
    silence_.samples.resize(kFrames * 2);
    silence_.frame_count = kFrames;
}

void AudioPlayout::Reset() {
    if (current_ != &silence_) pool_.Release(current_);
    while (pending_.TryPop(current_)) {
        if (current_ != &silence_) pool_.Release(current_);
    }
    current_ = nullptr;
    offset_ = 0;
    filling_ = false;
    consecutive_gaps_ = 0;
    submitted_ = consumed_ = 0;
    cursor_.reset();
    next_pts_.reset();
    fraction_ = 0;
}

void AudioPlayout::Gap() {
    // Ordered gap markers share one preallocated zero block. Never guess at
    // missing audio before the first valid timestamp or fill a long outage.
    if (consecutive_gaps_ < 9 && (next_pts_ || current_ || pending_.size_approx())) {
        ++consecutive_gaps_;
        pending_.TryPush(&silence_);
    }
}

void AudioPlayout::Queue(media::AudioBlock* block) {
    consecutive_gaps_ = 0;
    if (block->frame_count != kFrames || !pending_.TryPush(block)) {
        pool_.Release(block);
        ++dropped_;
    }
}

void AudioPlayout::Advance(std::uint64_t frames, Clock::time_point now) {
    if (frames <= consumed_) return;
    while ((consumed_ / kFrames) < (frames / kFrames)) {
        const auto& stamp = stamps_[(consumed_ / kFrames) % stamps_.size()];
        cursor_ = stamp.pts + kBlockUs;
        if (!stamp.silence) ++played_;
        consumed_ += kFrames - consumed_ % kFrames;
    }
    consumed_ = frames;
    if (const auto partial = frames % kFrames) {
        const auto& stamp = stamps_[(frames / kFrames) % stamps_.size()];
        cursor_ = stamp.pts + static_cast<std::int64_t>(partial) * 1'000'000 / kRate;
    }
    last_audio_ = now;
}

bool AudioPlayout::Tick(Clock::time_point now) {
    if (device_) {
        std::uint32_t padding = 0;
        if (!device_->GetPaddingFrames(padding).ok()) return false;
        if (submitted_ >= padding) Advance(submitted_ - padding, now);
    } else if (cursor_) {
        // A virtual device drains at the sample rate, never past submitted data.
        const auto us = std::chrono::duration_cast<std::chrono::microseconds>(now - tick_).count();
        const auto scaled = std::clamp<std::int64_t>(us, 0, 500'000) * kRate + fraction_;
        Advance(std::min(submitted_, consumed_ + scaled / 1'000'000), now);
        fraction_ = scaled % 1'000'000;
    }
    tick_ = now;
    if (cursor_ && consumed_ == submitted_ && now - last_audio_ > 150ms) {
        cursor_.reset();
        next_pts_.reset();
    }
    // The compressed queue already waited for the playout deadline. Do not
    // accumulate a second delay behind slow devices or a burst of overdue AUs.
    bool skipped = false;
    while (pending_.size_approx() > 3) {
        media::AudioBlock* old = nullptr;
        if (!pending_.TryPop(old)) break;
        if (old != &silence_) pool_.Release(old);
        ++dropped_;
        skipped = true;
    }
    for (unsigned i = 0; i < stamps_.size(); ++i) {
        if (!current_ && !pending_.TryPop(current_)) break;
        if (!offset_) {
            if (submitted_ / kFrames - consumed_ / kFrames == stamps_.size()) break;
            if (current_ == &silence_ && !next_pts_) { current_ = nullptr; continue; }
            const auto gap = next_pts_ ? current_->pts_us - *next_pts_ : 0;
            if (current_ != &silence_ && gap < -kBlockUs / 2) {
                pool_.Release(current_);
                current_ = nullptr;
                ++dropped_;
                continue;
            }
            filling_ = current_ == &silence_ || (!skipped && gap > kBlockUs / 2 && gap <= 200'000);
            const auto pts = filling_ ? *next_pts_ : current_->pts_us;
            // A slowly falling RTP target never builds up pending_ in a fast
            // sink, but it can leave an entire jitter window already submitted.
            // Keep at most ~32 ms ahead before starting a block. Skip whole
            // blocks only, never a short write, and don't conceal this skip.
            if (submitted_ - consumed_ >= kFrames * 3 / 2) {
                next_pts_ = pts + kBlockUs;
                if (current_ != &silence_) { pool_.Release(current_); ++dropped_; }
                current_ = nullptr;
                continue;
            }
            stamps_[(submitted_ / kFrames) % stamps_.size()] = {pts, filling_};
            silence_.pts_us = pts;
        }
        const auto& block = filling_ ? silence_ : *current_;
        std::uint32_t written = kFrames - offset_;
        if (device_ && !device_->WriteFrames(block, offset_, written).ok()) return false;
        if (!written) break;
        if (!cursor_) {
            cursor_ = block.pts_us;
            last_audio_ = now;
        }
        offset_ += written;
        submitted_ += written;
        if (offset_ != kFrames) break;
        next_pts_ = block.pts_us + kBlockUs;
        if (filling_) {
            ++concealed_;
            if (current_ == &silence_) current_ = nullptr;
        } else {
            pool_.Release(current_);
            current_ = nullptr;
        }
        offset_ = 0;
    }
    return true;
}

}  // namespace livemesh::rtc
