#pragma once

#include "livemesh/media/types.hpp"
#include "livemesh/streaming/flv.hpp"

#include <atomic>
#include <cstdint>
#include <functional>
#include <memory>
#include <string>
#include <string_view>

namespace livemesh::streaming {

struct HttpUrl {
    std::string host;
    std::uint16_t port = 80;
    std::string path = "/";
};

bool ParseHttpUrl(std::string_view url, HttpUrl& out, std::string& error);

struct HttpFlvPlayerStats {
    bool connected = false;
    std::uint64_t reconnect_count = 0;
    std::uint64_t bytes_received = 0;
    std::uint64_t video_tags = 0;
    std::uint64_t audio_tags = 0;
    bool auth_failed = false;
    int http_status = 0;
};

// Minimal Winsock2 HTTP-FLV client supporting Chunked transfer decoding,
// streaming FLV demuxing, and exponential backoff reconnect.
class HttpFlvPlayer {
public:
    using TagCallback = std::function<void(const FlvTag&)>;
    using DisconnectedCallback = std::function<void()>;

    HttpFlvPlayer();
    ~HttpFlvPlayer();

    HttpFlvPlayer(const HttpFlvPlayer&) = delete;
    HttpFlvPlayer& operator=(const HttpFlvPlayer&) = delete;

    media::MediaStatus Start(const std::string& url,
                             TagCallback on_tag,
                             DisconnectedCallback on_disconnected = nullptr);
    void Stop();

    HttpFlvPlayerStats GetStats() const;
    bool AuthFailed() const;

private:
    struct Impl;
    std::unique_ptr<Impl> impl_;
};

}  // namespace livemesh::streaming
