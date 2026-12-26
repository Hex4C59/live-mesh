#pragma once

#include "livemesh/session/client.hpp"
#include "media_bridge.hpp"
#include "rtc_task_controller.hpp"
#include "streaming_cli.hpp"

#include <atomic>
#include <cstdint>
#include <memory>
#include <mutex>
#include <string>
#include <thread>

namespace livemesh {

struct AutoMediaOptions {
    MediaBridgeConfig bridge{};
    PublishCliOptions publish_defaults{};
    PlayCliOptions play_defaults{};
    bool auto_rtc = false;
};

// Concrete MediaController launching/stopping C3 single-stream publish/play sessions on background
// worker threads without blocking the C1 WebSocket control loop.
class LiveMediaController final : public MediaController {
public:
    explicit LiveMediaController(AutoMediaOptions opts);
    ~LiveMediaController() override;

    LiveMediaController(const LiveMediaController&) = delete;
    LiveMediaController& operator=(const LiveMediaController&) = delete;

    void StartPublish(const std::string& live_id, const std::string& target_url) override;
    void StopPublish(const std::string& reason) override;
    void StartPlay(const std::string& live_id, std::uint64_t generation,
                   const std::string& target_url) override;
    void StopPlay(const std::string& reason) override;
    void OnAuthGranted(const std::string& live_id, std::uint64_t generation) override;

private:
    AutoMediaOptions opts_;
    std::mutex mu_;

    std::atomic_bool pub_stop_{false};
    std::thread pub_thread_{};

    std::atomic_bool play_stop_{false};
    std::thread play_thread_{};

    std::atomic<std::int64_t> last_auth_steady_ms_{-1};
};

// Decorator wrapping any session::Interface (typically Console) to drive MediaControlBridge.
class MediaControlUi final : public session::Interface {
public:
    MediaControlUi(session::Interface& inner, AutoMediaOptions opts);
    ~MediaControlUi() override;

    std::optional<session::Command> ReadCommand() override;
    void Present(const session::Event& event) override;

private:
    session::Interface& inner_;
    LiveMediaController controller_;
    MediaControlBridge bridge_;
    std::optional<RtcTaskController> rtc_worker_;
    std::optional<RtcMediaBridge> rtc_bridge_;
};

}  // namespace livemesh
