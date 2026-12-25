#include "media_bridge.hpp"

#include <string>
#include <string_view>

namespace livemesh {
namespace {

std::string ToUpper(std::string_view s) {
    std::string out(s);
    for (char& c : out) {
        if (c >= 'a' && c <= 'z') c = static_cast<char>(c - 'a' + 'A');
    }
    return out;
}

std::string TrimTrailingSlashes(std::string_view s) {
    while (!s.empty() && s.back() == '/') {
        s.remove_suffix(1);
    }
    return std::string(s);
}

std::string TrimLeadingSlashes(std::string_view s) {
    while (!s.empty() && s.front() == '/') {
        s.remove_prefix(1);
    }
    return std::string(s);
}

bool EndsWith(std::string_view s, std::string_view suffix) {
    return s.size() >= suffix.size() && s.substr(s.size() - suffix.size()) == suffix;
}

}  // namespace

std::string BuildPublishUrl(std::string_view base, std::string_view live_id) {
    if (base.empty() || live_id.empty()) return {};
    return TrimTrailingSlashes(base) + "/" + TrimLeadingSlashes(live_id);
}

std::string BuildPlayUrl(std::string_view base, std::string_view live_id) {
    if (base.empty() || live_id.empty()) return {};
    std::string key = TrimLeadingSlashes(live_id);
    if (!EndsWith(key, ".flv")) {
        key += ".flv";
    }
    return TrimTrailingSlashes(base) + "/" + key;
}

std::string RedactUrl(std::string_view url) {
    const std::size_t qpos = url.find('?');
    const std::size_t hpos = url.find('#');
    std::size_t end = url.size();
    if (qpos != std::string_view::npos && qpos < end) end = qpos;
    if (hpos != std::string_view::npos && hpos < end) end = hpos;
    return std::string(url.substr(0, end));
}

MediaControlBridge::MediaControlBridge(MediaBridgeConfig config, MediaController& controller)
    : config_(std::move(config)), controller_(controller) {}

bool MediaControlBridge::IsHost(const session::View& view) const {
    if (!view.self.empty()) {
        for (const auto& m : view.members) {
            if (m.id == view.self) {
                return m.host;
            }
        }
    }
    return cached_is_host_ || local_started_live_;
}

bool MediaControlBridge::IsActivePhase(std::string_view phase) const {
    const std::string p = ToUpper(phase);
    return p == "PREPARING" || p == "LIVE" || p == "LIVE_PHASE_PREPARING" || p == "LIVE_PHASE_LIVE";
}

bool MediaControlBridge::IsStoppedPhase(std::string_view phase) const {
    const std::string p = ToUpper(phase);
    return p.empty() || p == "CLOSING" || p == "ENDED" || p == "IDLE" ||
           p == "LIVE_PHASE_CLOSING" || p == "LIVE_PHASE_ENDED" || p == "LIVE_PHASE_IDLE";
}

void MediaControlBridge::OnCommand(const session::Command& cmd) {
    if (cmd.action == session::Action::Start) {
        local_started_live_ = true;
    } else if (cmd.action == session::Action::Stop || cmd.action == session::Action::Leave) {
        local_started_live_ = false;
    } else if (cmd.action == session::Action::Quit) {
        StopAll("quit");
    }
}

void MediaControlBridge::StopPublishIfActive(const std::string& reason) {
    if (!active_publish_live_.empty()) {
        active_publish_live_.clear();
        controller_.StopPublish(reason);
    }
}

void MediaControlBridge::StopPlayIfActive(const std::string& reason) {
    if (!active_play_live_.empty()) {
        active_play_live_.clear();
        active_play_generation_ = 0;
        controller_.StopPlay(reason);
    }
}

void MediaControlBridge::StopAll(const std::string& reason) {
    StopPublishIfActive(reason);
    StopPlayIfActive(reason);
    local_started_live_ = false;
}

void MediaControlBridge::StartPublishFor(const std::string& live_id) {
    std::string url;
    if (config_.use_access_urls) {
        if (publish_access_.empty() || publish_access_live_ != live_id) return;
        url = publish_access_;
    } else {
        if (config_.publish_base.empty()) return;
        url = BuildPublishUrl(config_.publish_base, live_id);
    }
    active_publish_live_ = live_id;
    controller_.OnAuthGranted(live_id, 0);
    controller_.StartPublish(live_id, url);
}

void MediaControlBridge::ReconcilePublish(const session::View& view) {
    const auto& live = view.live;
    if (!view.self.empty()) {
        for (const auto& m : view.members) {
            if (m.id == view.self) {
                cached_is_host_ = m.host;
                break;
            }
        }
    }
    if (live.id.empty() || IsStoppedPhase(live.phase)) {
        StopPublishIfActive("live_stopped");
        return;
    }
    if (!IsHost(view)) {
        StopPublishIfActive("not_host");
        return;
    }
    if (!IsActivePhase(live.phase)) return;

    if (active_publish_live_ == live.id) {
        return;
    }
    if (config_.use_access_urls) {
        StartPublishFor(live.id);
        return;
    }
    if (!active_publish_live_.empty()) {
        StopPublishIfActive("live_switched");
    }
    StartPublishFor(live.id);
}

void MediaControlBridge::ReconcilePlayOnLive(const session::View& view) {
    if (config_.play_base.empty()) return;

    const auto& live = view.live;
    if (live.id.empty() || IsStoppedPhase(live.phase)) {
        StopPlayIfActive("live_stopped");
        return;
    }
    if (!active_play_live_.empty() && active_play_live_ != live.id) {
        StopPlayIfActive("live_switched");
    }
    if (!highest_play_live_.empty() && highest_play_live_ != live.id) {
        highest_play_live_.clear();
        highest_play_generation_ = 0;
    }
}

void MediaControlBridge::HandleWatchUpdate(const session::Watch& watch, bool deliver_access) {
    if (watch.live.empty()) return;

    const bool same_live = (!active_play_live_.empty() && active_play_live_ == watch.live);
    const bool same_highest_live = (!highest_play_live_.empty() && highest_play_live_ == watch.live);
    const std::string state = ToUpper(watch.state);
    const std::string revoke = ToUpper(watch.revoke);
    const bool has_revoke = !revoke.empty() && revoke != "NONE" && revoke != "FAILED" &&
                            revoke != "CANCELLED";
    if (same_highest_live && watch.generation > 0 && watch.generation < highest_play_generation_) {
        return;
    }

    const bool revoked = has_revoke || state == "REVOKED" || state == "DENIED" ||
                         state == "EXPIRED" || state == "FAILED" || state == "CANCELLED";
    if (revoked) {
        if (!same_live && !same_highest_live) return;
        if (watch.generation == 0 || watch.generation >= highest_play_generation_) {
            highest_play_live_ = watch.live;
            highest_play_generation_ = watch.generation;
            StopPlayIfActive(has_revoke ? watch.revoke : watch.state);
        }
        return;
    }

    const bool authorized = (state == "GRANTED" || state == "READY");
    if (!authorized) return;

    std::string target;
    if (config_.use_access_urls) {
        if (!deliver_access || watch.access.empty()) return;
        target = watch.access;
    } else {
        if (config_.play_base.empty()) return;
        target = BuildPlayUrl(config_.play_base, watch.live);
    }

    if (same_live && watch.generation == active_play_generation_ &&
        (!config_.use_access_urls || active_play_url_ == target)) {
        return;
    }
    if (!active_play_live_.empty()) {
        StopPlayIfActive(same_live ? "generation_renewed" : "live_switched");
    }

    active_play_live_ = watch.live;
    active_play_generation_ = watch.generation;
    active_play_url_ = target;
    highest_play_live_ = watch.live;
    highest_play_generation_ = watch.generation;
    controller_.OnAuthGranted(watch.live, watch.generation);
    controller_.StartPlay(watch.live, watch.generation, target);
}

void MediaControlBridge::OnEvent(const session::Event& event) {
    switch (event.kind) {
        case session::Kind::Live:
        case session::Kind::Snapshot:
        case session::Kind::Joined:
            ReconcilePublish(event.view);
            ReconcilePlayOnLive(event.view);
            break;
        case session::Kind::Access:
            if (config_.use_access_urls && !event.access.empty() && !event.view.live.id.empty()) {
                publish_access_ = event.access;
                publish_access_live_ = event.view.live.id;
                StartPublishFor(publish_access_live_);
            }
            break;
        case session::Kind::WatchUpdate:
            HandleWatchUpdate(event.watch);
            break;
        case session::Kind::Left:
            StopAll("left_room");
            break;
        case session::Kind::Reconnecting:
            // Preserve current media state during brief control reconnects.
            break;
        default:
            break;
    }
}

}  // namespace livemesh
