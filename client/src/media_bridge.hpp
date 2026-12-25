#pragma once

#include "livemesh/session/session.hpp"

#include <cstdint>
#include <string>
#include <string_view>

namespace livemesh {

// Abstract sink for single-stream media lifecycle actions triggered by C1 control events.
// Implementations MUST be idempotent and safe to call repeatedly during shutdown.
class MediaController {
public:
    virtual ~MediaController() = default;
    virtual void StartPublish(const std::string& live_id, const std::string& target_url) = 0;
    virtual void StopPublish(const std::string& reason) = 0;
    virtual void StartPlay(const std::string& live_id, std::uint64_t generation,
                           const std::string& target_url) = 0;
    virtual void StopPlay(const std::string& reason) = 0;
    virtual void OnAuthGranted(const std::string&, std::uint64_t) {}
};

struct MediaBridgeConfig {
    std::string publish_base{};
    std::string play_base{};
    // When true, start media only from server-delivered access URLs (never derive).
    bool use_access_urls = false;

    bool enabled() const { return !publish_base.empty() || !play_base.empty() || use_access_urls; }
};

std::string BuildPublishUrl(std::string_view base, std::string_view live_id);
std::string BuildPlayUrl(std::string_view base, std::string_view live_id);
std::string RedactUrl(std::string_view url);

// Pure state machine translating C1 session::Event updates into idempotent C3 media actions.
// Keeps livemesh_session completely decoupled from media/streaming libraries.
class MediaControlBridge {
public:
    MediaControlBridge(MediaBridgeConfig config, MediaController& controller);

    void OnCommand(const session::Command& cmd);
    void OnEvent(const session::Event& event);
    void StopAll(const std::string& reason);

    bool publishing() const { return !active_publish_live_.empty(); }
    const std::string& active_publish_live() const { return active_publish_live_; }
    bool playing() const { return !active_play_live_.empty(); }
    const std::string& active_play_live() const { return active_play_live_; }
    std::uint64_t active_play_generation() const { return active_play_generation_; }

private:
    bool IsHost(const session::View& view) const;
    bool IsActivePhase(std::string_view phase) const;
    bool IsStoppedPhase(std::string_view phase) const;
    void ReconcilePublish(const session::View& view);
    void ReconcilePlayOnLive(const session::View& view);
    void HandleWatchUpdate(const session::Watch& watch, bool deliver_access = true);
    void StopPublishIfActive(const std::string& reason);
    void StopPlayIfActive(const std::string& reason);
    void StartPublishFor(const std::string& live_id);

    MediaBridgeConfig config_;
    MediaController& controller_;
    bool local_started_live_ = false;
    bool cached_is_host_ = false;
    std::string active_publish_live_{};
    std::string active_play_live_{};
    std::uint64_t active_play_generation_ = 0;
    std::string active_play_url_{};
    std::string highest_play_live_{};
    std::uint64_t highest_play_generation_ = 0;
    std::string publish_access_{};
    std::string publish_access_live_{};
};

}  // namespace livemesh
