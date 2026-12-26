#include "livemesh/rtc/pipeline.hpp"

#include "livemesh/media/renderer.hpp"
#include "livemesh/protocol/aac_rtp.hpp"
#include "livemesh/rtc/media_framing.hpp"
#include "livemesh/streaming/flv.hpp"
#include "livemesh/streaming/mf_codec.hpp"

#include <algorithm>
#include <array>
#include <random>
#include <thread>
#include <utility>

namespace livemesh::rtc {
namespace {
using namespace protocol;
using namespace std::chrono_literals;
static_assert(kAudioSampleRate == kAudioRtpClockRate);
constexpr std::size_t kPcmSamples = kAudioChannels * kAacSamplesPerFrame;
constexpr std::size_t kMaxVideoBytes = kMaxVideoWidth * kMaxVideoHeight * 4;
const std::vector<std::uint8_t> kAsc{0x11, 0x90};

std::string_view Status(EndReason reason) {
    switch (reason) {
        case EndReason::Denied: return "HELLO_DENIED";
        case EndReason::HelloTimeout: return "HELLO_TIMEOUT";
        case EndReason::IdleTimeout: return "PEER_IDLE";
        case EndReason::PeerSilent: return "PEER_SILENT";
        case EndReason::SocketError: return "SOCKET_ERROR";
        case EndReason::Cancelled:
        case EndReason::None: return "CANCELLED";
    }
    return "SOCKET_ERROR";
}

struct Telemetry {
    Clock::time_point authorized;
    Clock::time_point last_report = Clock::now();
    std::uint64_t last_frames = 0;
    Stats stats;

    std::int64_t SinceAuth() const {
        return std::chrono::duration_cast<std::chrono::milliseconds>(Clock::now() - authorized).count();
    }
    bool ReportDue() const { return Clock::now() - last_report >= 1s; }
    void Update(const Report& report) {
        const auto now = Clock::now();
        const auto duration = std::chrono::duration<double>(now - last_report).count();
        if (duration < 1.0) return;
        stats.fps = static_cast<double>(stats.rendered_video - last_frames) / duration;
        last_frames = stats.rendered_video;
        last_report = now;
        report("STATS", stats);
    }
};

class Link {
public:
    Link(Role role, Endpoint endpoint, std::stop_token stop)
        : stop_(stop), endpoint_(std::move(endpoint)), role_(role) {}

    bool Open() {
        if (!socket_.Open(endpoint_, stop_)) return false;
        association_.emplace(role_, endpoint_, Clock::now());
        endpoint_ = {};
        while (Active() && association_->state() == State::Handshaking) {
            Poll([](Bytes) {}, true);
            if (association_->state() == State::Handshaking) std::this_thread::sleep_for(2ms);
        }
        return Active() && association_->state() == State::Ready;
    }

    bool Active() const {
        return !stop_.stop_requested() && association_ && association_->state() != State::Stopped;
    }
    std::string_view Result() const {
        if (stop_.stop_requested()) return "CANCELLED";
        return association_ ? Status(association_->reason()) : "SOCKET_ERROR";
    }
    template <typename Receive>
    bool Poll(Receive receive, bool stop_on_ready = false) {
        if (!Active()) return false;
        if (const auto text = association_->Tick(Clock::now()); !text.empty()) {
            auto bytes = Bytes(reinterpret_cast<const std::uint8_t*>(text.data()), text.size());
            Send(bytes);
        }
        bool activity = false;
        // Yield back to media/control timers even under a continuous inbound burst.
        for (unsigned i = 0; i < 128 && Active(); ++i) {
            std::size_t size = 0;
            const auto io = socket_.Receive(buffer_, size);
            if (io != IoResult::Ok) {
                if (io == IoResult::Closed) association_->Stop(EndReason::SocketError);
                break;
            }
            activity = true;
            const auto packet = Bytes(buffer_.data(), size);
            if (association_->Receive(packet, Clock::now()) == Incoming::Media && Active())
                receive(packet);
            // Leave any media queued behind HELLO_OK for the listener, not the handshake.
            if (stop_on_ready && association_->state() == State::Ready) break;
        }
        return activity;
    }
    bool SendMedia(Bytes packet) {
        return Active() && association_->CanSend(packet) && Send(packet);
    }
    void Close() { socket_.Close(); }

private:
    bool Send(Bytes packet) {
        if (!Active()) return false;
        const auto io = socket_.Send(packet);
        if (io == IoResult::Closed) association_->Stop(EndReason::SocketError);
        return io == IoResult::Ok;
    }
    std::stop_token stop_;
    Endpoint endpoint_;
    Role role_;
    UdpSocket socket_;
    std::optional<Association> association_;
    std::array<std::uint8_t, kDatagramLimit> buffer_{};
};

template <typename T>
void Drain(media::FramePool<T>& pool, media::BoundedFrameQueue<T>& queue) {
    T* item = nullptr;
    while (queue.TryPop(item)) pool.Release(item);
}

template <typename T>
auto PoolRelease(media::FramePool<T>& pool) {
    return [&pool](T* item) { pool.Release(item); };
}

class PcmFrames {
public:
    PcmFrames() { frame_.samples.resize(kPcmSamples); }
    template <typename Submit>
    bool Push(const media::AudioBlock& input, Submit submit) {
        if (input.sample_rate != kAudioRtpClockRate || input.channels != kAudioChannels ||
            input.samples.size() != static_cast<std::size_t>(input.frame_count) * kAudioChannels)
            return false;
        if (!started_) {
            started_ = true;
            first_pts_us_ = input.pts_us;
            frame_.frame_count = kAacSamplesPerFrame;
            frame_.channels = kAudioChannels;
            frame_.sample_rate = kAudioRtpClockRate;
        }
        auto samples = std::span<const float>(input.samples);
        while (!samples.empty()) {
            const auto n = std::min(kPcmSamples - used_, samples.size());
            std::copy_n(samples.begin(), n, frame_.samples.begin() + used_);
            used_ += n;
            samples = samples.subspan(n);
            if (used_ == kPcmSamples) {
                frame_.pts_us = first_pts_us_ + next_sample_ * 1'000'000 / kAudioRtpClockRate;
                if (!submit(frame_)) return false;
                next_sample_ += kAacSamplesPerFrame;
                used_ = 0;
            }
        }
        return true;
    }

private:
    media::AudioBlock frame_;
    bool started_ = false;
    std::size_t used_ = 0;
    std::int64_t first_pts_us_ = 0, next_sample_ = 0;
};

struct Capture {
    media::FramePool<media::VideoFrame> video_pool{6, [](auto& f) { f.data.reserve(kMaxVideoBytes); }};
    media::BoundedFrameQueue<media::VideoFrame> video_queue{4};
    media::FramePool<media::AudioBlock> audio_pool{16, [](auto& a) { a.samples.reserve(9600); }};
    media::BoundedFrameQueue<media::AudioBlock> audio_queue{8};
    media::MonotonicClock clock;
    std::atomic<bool> muted;
    std::atomic<std::uint64_t> video_count{0}, video_dropped{0}, audio_count{0}, audio_dropped{0};
    PublishOptions options;

    explicit Capture(PublishOptions opts) : muted(opts.muted), options(std::move(opts)) {}
    ~Capture() { Stop(); }
    std::string_view Start(std::stop_token stop) {
        if (stop.stop_requested()) return "CANCELLED";
        if (!options.video && !options.audio) return "NO_MEDIA_SOURCE";
        if (options.video && !options.video->Start(video_pool, video_queue, clock, video_count, video_dropped).ok())
            return "VIDEO_SOURCE_ERROR";
        if (stop.stop_requested()) return "CANCELLED";
        if (options.audio && !options.audio->Start(audio_pool, audio_queue, clock, muted, audio_count, audio_dropped).ok())
            return "AUDIO_SOURCE_ERROR";
        return {};
    }
    void Stop() {
        if (options.video) { options.video->Stop(); options.video.reset(); }
        if (options.audio) { options.audio->Stop(); options.audio.reset(); }
        Drain(video_pool, video_queue);
        Drain(audio_pool, audio_queue);
    }
};

bool GoodVideoDimensions(const media::VideoFrame& f) {
    return f.width > 0 && f.height > 0 && !(f.width & 1) && !(f.height & 1) &&
           f.width <= kMaxVideoWidth && f.height <= kMaxVideoHeight;
}

std::string_view Publish(Link& link, Capture& capture, Telemetry& metrics, const Report& report,
                         std::stop_token stop) {
    streaming::H264Encoder video;
    streaming::AacEncoder audio;
    if (capture.options.audio &&
        (!audio.Open({kAudioRtpClockRate, kAudioChannels, 96}).ok() || !audio.has_native_config() ||
         audio.audio_specific_config() != kAsc)) return "AAC_FORMAT_UNSUPPORTED";
    if (const auto error = capture.Start(stop); !error.empty()) return error;

    std::random_device random;
    const std::uint32_t ssrc = random();
    VideoRtpOutput video_rtp(ssrc, static_cast<std::uint16_t>(random()));
    AacPacketizer audio_rtp({ssrc ^ 0x80000000u, static_cast<std::uint16_t>(random()), kRtpSendLimit});
    AacRtpTime audio_time;
    PcmFrames pcm;
    std::vector<std::uint8_t> audio_packet;
    audio_packet.reserve(kRtpSendLimit);
    std::uint32_t width = 0, height = 0;
    std::uint64_t queue_drops = 0;
    auto& stats = metrics.stats;

    const auto send_audio = [&](Bytes bytes, std::int64_t pts_us) {
        if (!link.Active()) return;
        const auto ts = audio_time.Next(pts_us);
        if (audio_rtp.Packetize(bytes, ts, audio_packet) == AacPacketizeStatus::Ok && link.SendMedia(audio_packet)) {
            ++stats.sent_audio;
            ++stats.audio_packets;
        } else {
            ++queue_drops;
        }
    };
    const auto send_video = [&](Bytes avcc, std::int64_t pts_us, bool) {
        if (!link.Active()) return;
        const auto packets = video_rtp.Packetize(avcc, video.avc_config_record(), pts_us);
        bool complete = !packets.empty();
        for (const auto& packet : packets) {
            if (!link.SendMedia(packet)) { complete = false; break; }
            ++stats.video_packets;
        }
        if (complete) ++stats.sent_video;
        else ++queue_drops;
    };
    const std::function<void(Bytes, std::int64_t)> a_sink = send_audio;
    const std::function<void(Bytes, std::int64_t, bool)> v_sink = send_video;

    while (link.Active()) {
        bool busy = link.Poll([](Bytes) {});
        if (!link.Active()) break;
        media::AudioBlock* block = nullptr;
        if (capture.audio_queue.TryPop(block)) {
            std::unique_ptr<media::AudioBlock, decltype(PoolRelease(capture.audio_pool))>
                lease(block, PoolRelease(capture.audio_pool));
            busy = true;
            if (!pcm.Push(*block, [&](const auto& frame) {
                    return !link.Active() || audio.EncodeFloatPcmTo(frame, a_sink).ok();
                })) return "AAC_INPUT_ERROR";
        }
        if (!link.Active()) break;
        media::VideoFrame* frame = nullptr;
        if (capture.video_queue.TryPop(frame)) {
            std::unique_ptr<media::VideoFrame, decltype(PoolRelease(capture.video_pool))>
                lease(frame, PoolRelease(capture.video_pool));
            busy = true;
            if (width != frame->width || height != frame->height) {
                if (!GoodVideoDimensions(*frame) ||
                    !video.Open({frame->width, frame->height, capture.options.fps,
                                 capture.options.bitrate_kbps, capture.options.gop_sec}).ok())
                    return "H264_ENCODER_ERROR";
                width = frame->width;
                height = frame->height;
            }
            if (!video.EncodeBgra32To(*frame, v_sink).ok()) return "H264_INPUT_ERROR";
        }
        stats.local_drop = queue_drops + capture.video_dropped.load() + capture.audio_dropped.load();
        metrics.Update(report);
        if (!busy) std::this_thread::sleep_for(2ms);
    }
    return link.Result();
}

class Playback {
public:
    Playback(const ListenOptions& opts, Telemetry& metrics, const Report& report, std::stop_token stop)
        : metrics_(metrics), report_(report), stop_(stop),
          renderer_(opts.headless ? std::unique_ptr<media::IVideoRenderer>(std::make_unique<media::HeadlessVideoRenderer>())
                                  : media::CreateWin32PreviewRenderer("LiveMesh RTC Guest")),
          monitor_(opts.monitor ? media::CreateWasapiAudioMonitor(true) : nullptr) {
        views_.reserve(kMaxPacketsPerAccessUnit);
        preview_.video_source = "rtc:h264";
        preview_.audio_source = "rtc:aac";
    }
    ~Playback() { Stop(); }

    bool Start() {
        if (!renderer_->Start().ok()) { error = "VIDEO_RENDER_ERROR"; return false; }
        if (monitor_ && !monitor_->Start(kAudioRtpClockRate, kAudioChannels).ok()) {
            error = "AUDIO_OUTPUT_ERROR";
            return false;
        }
        return true;
    }
    bool Closed() const { return renderer_->IsClosed(); }
    void Stop() {
        if (monitor_) monitor_->Stop();
        renderer_->Stop();
        audio_.Close();
        video_.Close();
        CollectStats();
        metrics_.stats.video_pool_in_use = video_pool_.in_use();
        metrics_.stats.audio_pool_in_use = audio_pool_.in_use();
    }

    void Receive(Bytes packet) {
        if (stop_.stop_requested() || !error.empty()) return;
        switch (packet[1] & 0x7f) {
            case kH264RtpPayloadType: Video(packet); break;
            case kAacRtpPayloadType: Audio(packet); break;
            default: break;
        }
    }
    void ReportStats() {
        if (!metrics_.ReportDue()) return;
        CollectStats();
        metrics_.Update(report_);
    }
    std::string_view error;

private:
    void CollectStats() {
        auto& s = metrics_.stats;
        const auto rendered = renderer_->GetRenderCounters();
        s.rendered_video = rendered.presented;
        if (s.auth_to_frame_ms == -1 && rendered.presented != 0)
            s.auth_to_frame_ms = std::chrono::duration_cast<std::chrono::milliseconds>(
                rendered.first_presentation - metrics_.authorized).count();
        s.video_packets = v_rtp_.Stats().packets_accepted;
        s.audio_packets = a_rtp_.Stats().packets_accepted;
        s.video_lost = v_rtp_.Stats().packets_lost;
        s.audio_lost = a_rtp_.Stats().packets_lost;
        s.local_drop = video_pool_.alloc_misses() + audio_pool_.alloc_misses() +
                       rendered.discarded + rejected_frames_;
    }

    void Video(Bytes packet) {
        const auto prior_sources = v_rtp_.Stats().ssrc_changes;
        const auto prior_incomplete = v_rtp_.Stats().access_units_dropped_incomplete;
        std::size_t count = 0;
        const auto result = v_rtp_.Feed(packet, video_au_, count);
        if (v_rtp_.Stats().ssrc_changes != prior_sources ||
            v_rtp_.Stats().access_units_dropped_incomplete != prior_incomplete) video_.Close();
        if (result != H264FeedStatus::AccessUnitReady) return;
        views_.clear();
        Bytes sps, pps;
        for (const auto& nalu : std::span(video_au_.nalus).first(count)) {
            const auto type = nalu[0] & 0x1f;
            if (type == kNaluTypeSps) sps = nalu;
            if (type == kNaluTypePps) pps = nalu;
            views_.emplace_back(nalu);
        }
        if (video_au_.keyframe) {
            if (sps.size() < 4 || sps.size() > 65535 || pps.empty() || pps.size() > 65535 ||
                (views_.front()[0] & 0x1f) != kNaluTypeSps) {
                video_.Close();  // Following deltas could depend on the skipped IDR.
                return;
            }
            if (!video_.is_open() || !std::ranges::equal(sps, last_sps_) || !std::ranges::equal(pps, last_pps_)) {
                last_sps_.assign(sps.begin(), sps.end());
                last_pps_.assign(pps.begin(), pps.end());
                if (!video_.Open(streaming::BuildAvcDecoderConfigRecord(last_sps_, last_pps_)).ok()) {
                    error = "H264_DECODER_ERROR";
                    return;
                }
            }
        }
        if (!video_.is_open()) return;
        const auto pts = video_clock_.Update(video_au_.timestamp, video_au_.ssrc);
        if (!video_.DecodeNalusTo(views_, pts, video_pool_, video_sink_).ok()) {
            // Never hand damaged state to following delta frames; reacquire a complete IDR.
            video_.Close();
        }
    }

    void Audio(Bytes packet) {
        const auto prior_sources = a_rtp_.Stats().ssrc_changes;
        if (a_rtp_.Feed(packet, audio_au_) != AacFeedStatus::AccessUnitReady) return;
        if (a_rtp_.Stats().ssrc_changes != prior_sources) audio_.Close();
        if (!audio_.is_open() && !audio_.Open(kAsc).ok()) { error = "AAC_DECODER_ERROR"; return; }
        const auto pts = audio_clock_.Update(audio_au_.timestamp, audio_au_.ssrc);
        if (!audio_.DecodeRawAacTo(audio_au_.payload, pts, audio_pool_, audio_sink_).ok())
            audio_.Close();
    }

    void Render(media::VideoFrame* frame) {
        if (stop_.stop_requested() || Closed()) { video_pool_.Release(frame); return; }
        preview_.width = frame->width;
        preview_.height = frame->height;
        preview_.video_render_fps = metrics_.stats.fps;
        if (!renderer_->RenderPooled(frame, video_pool_, preview_)) ++rejected_frames_;
    }

    void Play(media::AudioBlock* block) {
        std::unique_ptr<media::AudioBlock, decltype(PoolRelease(audio_pool_))>
            lease(block, PoolRelease(audio_pool_));
        if (stop_.stop_requested() || Closed()) return;
        if (block->sample_rate != kAudioRtpClockRate || block->channels != kAudioChannels) {
            error = "AAC_FORMAT_UNSUPPORTED";
            return;
        }
        auto& s = metrics_.stats;
        ++s.decoded_pcm;
        if (s.auth_to_pcm_ms == -1) s.auth_to_pcm_ms = metrics_.SinceAuth();
        if (block->rms > 0.001f) {
            ++s.non_silent_pcm;
            if (s.auth_to_non_silent_pcm_ms == -1) s.auth_to_non_silent_pcm_ms = metrics_.SinceAuth();
        }
        preview_.audio_rms = block->rms;
        if (monitor_) monitor_->Write(*block);
    }

    Telemetry& metrics_;
    const Report& report_;
    std::stop_token stop_;
    media::FramePool<media::VideoFrame> video_pool_{6, [](auto& f) { f.data.reserve(kMaxVideoBytes); }};
    media::FramePool<media::AudioBlock> audio_pool_{8, [](auto& a) { a.samples.reserve(4 * kPcmSamples); }};
    std::unique_ptr<media::IVideoRenderer> renderer_;
    std::unique_ptr<media::IAudioMonitor> monitor_;
    media::PreviewStats preview_;
    std::uint64_t rejected_frames_ = 0;
    streaming::H264Decoder video_;
    streaming::AacDecoder audio_;
    H264Depacketizer v_rtp_;
    AacDepacketizer a_rtp_;
    H264AccessUnit video_au_;
    AacAccessUnit audio_au_;
    RtpTime video_clock_{kVideoRtpClockRate}, audio_clock_{kAudioRtpClockRate};
    std::vector<Bytes> views_;
    std::vector<std::uint8_t> last_sps_, last_pps_;
    const std::function<void(media::VideoFrame*)> video_sink_{[this](auto* frame) { Render(frame); }};
    const std::function<void(media::AudioBlock*)> audio_sink_{[this](auto* block) { Play(block); }};
};
}  // namespace

void RunRtcPublish(Endpoint endpoint, PublishOptions options, Clock::time_point authorized,
                   std::stop_token stop, const Report& report) {
    Telemetry metrics{authorized, Clock::now(), 0, {}};
    Link link(Role::Publish, std::move(endpoint), stop);
    if (!link.Open()) {
        link.Close();
        report(link.Result(), metrics.stats);
        return;
    }
    metrics.stats.auth_to_udp_ms = metrics.SinceAuth();
    report("READY", metrics.stats);
    Capture capture(std::move(options));
    const auto result = Publish(link, capture, metrics, report, stop);
    link.Close();
    capture.Stop();
    metrics.stats.video_pool_in_use = capture.video_pool.in_use();
    metrics.stats.audio_pool_in_use = capture.audio_pool.in_use();
    report(result, metrics.stats);
}

void RunRtcListen(Endpoint endpoint, ListenOptions options, Clock::time_point authorized,
                  std::stop_token stop, const Report& report) {
    Telemetry metrics{authorized, Clock::now(), 0, {}};
    Link link(Role::Listen, std::move(endpoint), stop);
    if (!link.Open()) {
        link.Close();
        report(link.Result(), metrics.stats);
        return;
    }
    metrics.stats.auth_to_udp_ms = metrics.SinceAuth();
    report("READY", metrics.stats);
    Playback playback(options, metrics, report, stop);
    if (playback.Start()) {
        while (link.Active() && !playback.Closed() && playback.error.empty()) {
            const bool busy = link.Poll([&](Bytes packet) { playback.Receive(packet); });
            playback.ReportStats();
            if (!busy) std::this_thread::sleep_for(2ms);
        }
    }
    const auto result = !playback.error.empty() ? playback.error :
                        playback.Closed() ? "WINDOW_CLOSED" : link.Result();
    link.Close();
    playback.Stop();
    report(result, metrics.stats);
}
}  // namespace livemesh::rtc
