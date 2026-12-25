#include "media_control_ui.hpp"

#include <chrono>
#include <iostream>
#include <string>

namespace livemesh {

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
    std::cout << "MEDIA_AUTH_GRANTED live=" << live_id << " gen=" << generation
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
    std::cout << "MEDIA_PUBLISH_START live=" << live_id << " url=" << RedactUrl(target_url) << std::endl;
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
        std::cout << "MEDIA_PUBLISH_STOP reason=" << reason << std::endl;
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
    std::cout << "MEDIA_PLAY_START live=" << live_id << " gen=" << generation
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
        std::cout << "MEDIA_PLAY_STOP reason=" << reason << std::endl;
    }
}

MediaControlUi::MediaControlUi(session::Interface& inner, AutoMediaOptions opts)
    : inner_(inner), controller_(opts), bridge_(opts.bridge, controller_) {}

MediaControlUi::~MediaControlUi() { bridge_.StopAll("shutdown"); }

std::optional<session::Command> MediaControlUi::ReadCommand() {
    auto cmd = inner_.ReadCommand();
    if (cmd.has_value()) {
        bridge_.OnCommand(*cmd);
    }
    return cmd;
}

void MediaControlUi::Present(const session::Event& event) {
    inner_.Present(event);
    bridge_.OnEvent(event);
}

}  // namespace livemesh
