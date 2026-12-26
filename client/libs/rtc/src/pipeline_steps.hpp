#pragma once

#include "livemesh/media/frame_pool.hpp"
#include "livemesh/media/types.hpp"
#include "livemesh/rtc/jitter_buffer.hpp"
#include "livemesh/rtc/publish_feedback.hpp"
#include "livemesh/streaming/av_sync.hpp"

#include <algorithm>
#include <cstdint>

namespace livemesh::rtc::detail {

// A slice of the production worker, with I/O left to its caller. The codec
// callback must submit the entire AU and account for successful sends only.
template <typename Encode>
bool SubmitVideo(PublishFeedback& feedback, Clock::time_point now, std::uint64_t& dropped,
                 Encode encode) {
    if (!feedback.CanEncodeVideo(now)) {
        ++dropped;  // Skip only raw input, never a coded reference picture.
        return true;
    }
    return encode(feedback.TakeIdr());
}

inline std::chrono::milliseconds AdvanceReceive(JitterBuffer& audio, JitterBuffer& video,
                                                Clock::time_point now,
                                                const JitterBuffer::Deliver& deliver_audio,
                                                const JitterBuffer::Deliver& deliver_video,
                                                const JitterBuffer::Feedback& feedback,
                                                const JitterBuffer::Gap& lost_audio,
                                                const JitterBuffer::Gap& lost_video) {
    const auto target = std::max(audio.target(), video.target());
    audio.Tick(now, target, deliver_audio, feedback, lost_audio);
    video.Tick(now, target, deliver_video, feedback, lost_video);
    return target;
}

// Stage shared by the RTC worker and simulated transport. Only a successful
// original send enters the history, SR counts and encoder budget.
template <typename Send, typename Now>
bool SendOriginal(PublishFeedback& feedback, Bytes packet, Send send, Now now) {
    if (!send(packet)) return false;
    feedback.OnSent(packet, now());
    return true;
}

// Take ownership only when a decision has been made. In particular, waiting
// does not release, consume, or block on the frame; the next tick can run I/O.
template <typename Playhead, typename Ready, typename Consume>
void PresentAvailable(media::BoundedFrameQueue<media::VideoFrame>& decoded,
                      media::VideoFrame*& waiting, Playhead playhead, Ready ready, Consume consume) {
    while (ready()) {
        if (!waiting && !decoded.TryPop(waiting)) return;
        const auto decision = streaming::AvSyncEngine::DecideVideo(
            waiting->pts_us / 1000, playhead(waiting->pts_us) / 1000);
        if (decision.action == streaming::SyncAction::kWait) return;
        auto* frame = waiting;
        waiting = nullptr;
        consume(frame, decision.action);
    }
}

}  // namespace livemesh::rtc::detail
