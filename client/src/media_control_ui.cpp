#include "media_control_ui.hpp"

#include "livemesh/rtc/pipeline.hpp"
#include "media_source_options.hpp"

#include <chrono>
#include <iostream>
#include <string>
#include <syncstream>
#include <utility>

namespace livemesh {
namespace {
void RunRtcTask(const PublishCliOptions& publish, const PlayCliOptions& play,
                RtcGrant grant, std::stop_token stop) {
    const auto role = grant.role == rtc::Role::Listen ? "listen" : "publish";
    const auto report = [role, gen = grant.generation](std::string_view status, const rtc::Stats& s) {
        const bool end = status != "READY" && status != "STATS";
        std::osyncstream out(std::cout);
        out << "RTC_" << (end ? "STOP" : status) << " role=" << role << " gen=" << gen;
        if (end) out << " reason=" << status;
        out << " vsent=" << s.sent_video << " asent=" << s.sent_audio
            << " vren=" << s.rendered_video << " pcm=" << s.decoded_pcm
            << " pcm_non_silent=" << s.non_silent_pcm << " fps=" << s.fps
            << " vpkt=" << s.video_packets << " apkt=" << s.audio_packets
            << " vgap=" << s.video_lost << " agap=" << s.audio_lost << " drop=" << s.local_drop
            << " vpool=" << s.video_pool_in_use << " apool=" << s.audio_pool_in_use
            << " auth_to_udp_ms=" << s.auth_to_udp_ms << " auth_to_frame_ms=" << s.auth_to_frame_ms
            << " auth_to_pcm_ms=" << s.auth_to_pcm_ms
            << " auth_to_non_silent_pcm_ms=" << s.auth_to_non_silent_pcm_ms << std::endl;
    };
    if (stop.stop_requested()) { report("CANCELLED", {}); return; }
    if (grant.role == rtc::Role::Listen) {
        rtc::RunRtcListen(std::move(grant.endpoint), {play.headless, play.monitor}, grant.received_at,
                          stop, report);
        return;
    }
    rtc::PublishOptions options;
    options.fps = publish.fps;
    options.bitrate_kbps = publish.bitrate_kbps;
    options.gop_sec = publish.gop_sec;
    options.muted = publish.muted;
    const auto video = MakeVideoSource(publish.video_spec,
                                       {publish.width, publish.height, publish.fps,
                                        rtc::kMaxVideoWidth, rtc::kMaxVideoHeight, true},
                                       options.video);
    if (!video.ok() || stop.stop_requested()) {
        report(stop.stop_requested() ? "CANCELLED" : "VIDEO_SOURCE_ERROR", {});
        return;
    }
    const auto audio = MakeAudioSource(publish.audio_spec,
                                       {rtc::kAudioSampleRate, rtc::kAudioChannels, 20, true}, options.audio);
    if (!audio.ok() || stop.stop_requested()) {
        report(stop.stop_requested() ? "CANCELLED" : "AUDIO_SOURCE_ERROR", {});
        return;
    }
    rtc::RunRtcPublish(std::move(grant.endpoint), std::move(options), grant.received_at, stop, report);
}
}  // namespace

LiveMediaController::LiveMediaController(AutoMediaOptions opts) : opts_(std::move(opts)) {}

LiveMediaController::~LiveMediaController() {
    StopPublish("shutdown");
    StopPlay("shutdown");
}

void LiveMediaController::OnAuthGranted(const std::string& live_id, std::uint64_t generation) {
    const auto now_ms = std::chrono::duration_cast<std::chrono::milliseconds>(
                            std::chrono::steady_clock::now().time_since_epoch())
                            .count();
    last_auth_steady_ms_.store(now_ms, std::memory_order_relaxed);
    std::osyncstream(std::cout) << "MEDIA_AUTH_GRANTED live=" << live_id << " gen=" << generation
              << " auth_ms=" << now_ms << std::endl;
}

void LiveMediaController::StartPublish(const std::string& live_id, const std::string& target_url) {
    StopPublish("restart");
    std::lock_guard<std::mutex> lock(mu_);
    pub_stop_.store(false, std::memory_order_release);
    PublishCliOptions run_opts = opts_.publish_defaults;
    run_opts.rtmp_url = target_url;
    // Background auto-publish runs until StopPublish sets pub_stop_ (never steal stdin).
    run_opts.duration_ms = 0;
    run_opts.ignore_stdin = true;
    std::osyncstream(std::cout) << "MEDIA_PUBLISH_START live=" << live_id << " url=" << RedactUrl(target_url) << std::endl;
    pub_thread_ = std::thread([this, run_opts]() {
        (void)RunPublishStream(run_opts, pub_stop_);
    });
}

void LiveMediaController::StopPublish(const std::string& reason) {
    std::thread to_join;
    {
        std::lock_guard<std::mutex> lock(mu_);
        if (!pub_thread_.joinable()) return;
        pub_stop_.store(true, std::memory_order_release);
        to_join = std::move(pub_thread_);
    }
    if (to_join.joinable()) {
        to_join.join();
        std::osyncstream(std::cout) << "MEDIA_PUBLISH_STOP reason=" << reason << std::endl;
    }
}

void LiveMediaController::StartPlay(const std::string& live_id, std::uint64_t generation,
                                    const std::string& target_url) {
    StopPlay("restart");
    std::lock_guard<std::mutex> lock(mu_);
    play_stop_.store(false, std::memory_order_release);
    PlayCliOptions run_opts = opts_.play_defaults;
    run_opts.http_flv_url = target_url;
    run_opts.duration_ms = 0;
    run_opts.ignore_stdin = true;
    run_opts.auth_granted_steady_ms = last_auth_steady_ms_.load(std::memory_order_relaxed);
    std::osyncstream(std::cout) << "MEDIA_PLAY_START live=" << live_id << " gen=" << generation
              << " url=" << RedactUrl(target_url) << std::endl;
    play_thread_ = std::thread([this, run_opts]() {
        (void)RunPlayStream(run_opts, play_stop_);
    });
}

void LiveMediaController::StopPlay(const std::string& reason) {
    std::thread to_join;
    {
        std::lock_guard<std::mutex> lock(mu_);
        if (!play_thread_.joinable()) return;
        play_stop_.store(true, std::memory_order_release);
        to_join = std::move(play_thread_);
    }
    if (to_join.joinable()) {
        to_join.join();
        std::osyncstream(std::cout) << "MEDIA_PLAY_STOP reason=" << reason << std::endl;
    }
}

MediaControlUi::MediaControlUi(session::Interface& inner, AutoMediaOptions opts)
    : inner_(inner), controller_(opts), bridge_(opts.bridge, controller_) {
    if (opts.auto_rtc) {
        rtc_worker_.emplace([publish = std::move(opts.publish_defaults), play = std::move(opts.play_defaults)]
                            (RtcGrant grant, std::stop_token stop) {
            RunRtcTask(publish, play, std::move(grant), stop);
        });
        rtc_bridge_.emplace(*rtc_worker_);
    }
}

MediaControlUi::~MediaControlUi() {
    if (rtc_bridge_) rtc_bridge_->Reset();
    bridge_.StopAll("shutdown");
}

std::optional<session::Command> MediaControlUi::ReadCommand() {
    auto cmd = inner_.ReadCommand();
    if (cmd.has_value()) {
        if (rtc_bridge_ && cmd->action == session::Action::Quit) rtc_bridge_->Reset();
        bridge_.OnCommand(*cmd);
    }
    return cmd;
}

void MediaControlUi::Present(const session::Event& event) {
    const auto received = rtc::Clock::now();
    inner_.Present(event);
    if (rtc_bridge_) rtc_bridge_->OnEvent(event, received);
    bridge_.OnEvent(event);
}

}  // namespace livemesh
