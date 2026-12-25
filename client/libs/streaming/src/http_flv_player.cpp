#include "livemesh/streaming/http_flv_player.hpp"

#include <winsock2.h>
#include <ws2tcpip.h>

#include <algorithm>
#include <atomic>
#include <cctype>
#include <charconv>
#include <chrono>
#include <cstdint>
#include <cstring>
#include <mutex>
#include <string>
#include <thread>

namespace livemesh::streaming {
namespace {

class ScopedWsa {
public:
    ScopedWsa() {
        WSADATA data{};
        ok_ = (WSAStartup(MAKEWORD(2, 2), &data) == 0);
    }
    ~ScopedWsa() {
        if (ok_) WSACleanup();
    }
    bool ok() const { return ok_; }

private:
    bool ok_ = false;
};

std::string ToLower(std::string s) {
    for (char& c : s) c = static_cast<char>(std::tolower(static_cast<unsigned char>(c)));
    return s;
}

SOCKET ConnectTcp(const HttpUrl& url) {
    addrinfo hints{};
    hints.ai_family = AF_UNSPEC;
    hints.ai_socktype = SOCK_STREAM;
    hints.ai_protocol = IPPROTO_TCP;

    addrinfo* addrs = nullptr;
    const std::string port_str = std::to_string(url.port);
    if (getaddrinfo(url.host.c_str(), port_str.c_str(), &hints, &addrs) != 0 || !addrs) {
        return INVALID_SOCKET;
    }

    SOCKET s = INVALID_SOCKET;
    for (addrinfo* p = addrs; p != nullptr; p = p->ai_next) {
        s = socket(p->ai_family, p->ai_socktype, p->ai_protocol);
        if (s == INVALID_SOCKET) continue;
        if (connect(s, p->ai_addr, static_cast<int>(p->ai_addrlen)) == 0) {
            break;
        }
        closesocket(s);
        s = INVALID_SOCKET;
    }
    freeaddrinfo(addrs);
    return s;
}

class ChunkedDecoder {
public:
    bool Feed(const std::uint8_t* data,
              std::size_t size,
              const std::function<bool(const std::uint8_t*, std::size_t)>& on_bytes,
              bool& eof) {
        eof = false;
        buf_.append(reinterpret_cast<const char*>(data), size);

        while (true) {
            if (state_ == State::kChunkSize) {
                const auto pos = buf_.find("\r\n");
                if (pos == std::string::npos) {
                    if (buf_.size() > 1024) return false;
                    return true;
                }
                std::string size_line = buf_.substr(0, pos);
                buf_.erase(0, pos + 2);
                const auto semi = size_line.find(';');
                if (semi != std::string::npos) size_line.resize(semi);
                while (!size_line.empty() && std::isspace(static_cast<unsigned char>(size_line.back()))) {
                    size_line.pop_back();
                }
                std::size_t chunk_len = 0;
                auto [ptr, ec] = std::from_chars(size_line.data(), size_line.data() + size_line.size(),
                                                 chunk_len, 16);
                if (ec != std::errc{} || ptr != size_line.data() + size_line.size()) {
                    return false;
                }
                if (chunk_len == 0) {
                    eof = true;
                    return true;
                }
                remaining_ = chunk_len;
                state_ = State::kChunkData;
            } else if (state_ == State::kChunkData) {
                if (buf_.empty()) return true;
                const std::size_t take = std::min(remaining_, buf_.size());
                if (!on_bytes(reinterpret_cast<const std::uint8_t*>(buf_.data()), take)) {
                    return false;
                }
                buf_.erase(0, take);
                remaining_ -= take;
                if (remaining_ == 0) {
                    state_ = State::kChunkCrlf;
                }
            } else if (state_ == State::kChunkCrlf) {
                if (buf_.size() < 2) return true;
                if (buf_[0] != '\r' || buf_[1] != '\n') return false;
                buf_.erase(0, 2);
                state_ = State::kChunkSize;
            }
        }
    }

private:
    enum class State { kChunkSize, kChunkData, kChunkCrlf };
    State state_ = State::kChunkSize;
    std::string buf_;
    std::size_t remaining_ = 0;
};

}  // namespace

bool ParseHttpUrl(std::string_view url, HttpUrl& out, std::string& error) {
    out = {};
    constexpr std::string_view kPrefix = "http://";
    if (url.rfind(kPrefix, 0) != 0) {
        error = "url must start with http://";
        return false;
    }
    std::string_view rest = url.substr(kPrefix.size());
    const std::size_t slash = rest.find('/');
    std::string_view authority = (slash == std::string_view::npos) ? rest : rest.substr(0, slash);
    out.path = (slash == std::string_view::npos) ? "/" : std::string(rest.substr(slash));

    const std::size_t colon = authority.rfind(':');
    if (colon != std::string_view::npos) {
        out.host = std::string(authority.substr(0, colon));
        std::string_view port_str = authority.substr(colon + 1);
        std::uint16_t port = 0;
        auto [ptr, ec] = std::from_chars(port_str.data(), port_str.data() + port_str.size(), port);
        if (ec != std::errc{} || ptr != port_str.data() + port_str.size() || port == 0) {
            error = "invalid port in http url";
            return false;
        }
        out.port = port;
    } else {
        out.host = std::string(authority);
        out.port = 80;
    }
    if (out.host.empty()) {
        error = "empty host in http url";
        return false;
    }
    return true;
}

struct HttpFlvPlayer::Impl {
    ScopedWsa wsa;
    HttpUrl url;
    TagCallback on_tag;
    DisconnectedCallback on_disconnected;

    std::atomic<bool> stop{true};
    std::thread worker;

    mutable std::mutex sock_mu;
    SOCKET active_sock = INVALID_SOCKET;

    std::atomic<bool> connected{false};
    std::atomic<std::uint64_t> reconnect_count{0};
    std::atomic<std::uint64_t> bytes_received{0};
    std::atomic<std::uint64_t> video_tags{0};
    std::atomic<std::uint64_t> audio_tags{0};
    std::atomic<bool> auth_failed{false};
    std::atomic<int> http_status{0};

    void SetSocket(SOCKET s) {
        std::lock_guard<std::mutex> lock(sock_mu);
        active_sock = s;
    }

    void CloseActiveSocket() {
        std::lock_guard<std::mutex> lock(sock_mu);
        if (active_sock != INVALID_SOCKET) {
            closesocket(active_sock);
            active_sock = INVALID_SOCKET;
        }
    }

    void SleepBackoff(std::uint32_t ms) {
        const auto end = std::chrono::steady_clock::now() + std::chrono::milliseconds(ms);
        while (!stop.load(std::memory_order_acquire) && std::chrono::steady_clock::now() < end) {
            std::this_thread::sleep_for(std::chrono::milliseconds(20));
        }
    }

    void RunLoop() {
        std::uint32_t backoff_ms = 200;
        bool first_attempt = true;

        while (!stop.load(std::memory_order_acquire)) {
            if (!first_attempt) {
                reconnect_count.fetch_add(1, std::memory_order_relaxed);
                SleepBackoff(backoff_ms);
                backoff_ms = std::min<std::uint32_t>(backoff_ms * 2, 3000);
                if (stop.load(std::memory_order_acquire)) break;
            }
            first_attempt = false;

            SOCKET s = ConnectTcp(url);
            if (s == INVALID_SOCKET) {
                connected.store(false, std::memory_order_release);
                continue;
            }

            DWORD rcv_timeout_ms = 3000;
            setsockopt(s, SOL_SOCKET, SO_RCVTIMEO, reinterpret_cast<const char*>(&rcv_timeout_ms),
                       sizeof(rcv_timeout_ms));
            SetSocket(s);

            const std::string req = "GET " + url.path + " HTTP/1.1\r\nHost: " + url.host + ":" +
                                    std::to_string(url.port) +
                                    "\r\nConnection: close\r\nAccept: */*\r\n\r\n";
            if (send(s, req.data(), static_cast<int>(req.size()), 0) <= 0) {
                CloseActiveSocket();
                connected.store(false, std::memory_order_release);
                continue;
            }

            // Read HTTP response headers.
            std::string header_buf;
            std::size_t header_end = std::string::npos;
            std::uint8_t recv_buf[8192];
            while (!stop.load(std::memory_order_acquire)) {
                const int n = recv(s, reinterpret_cast<char*>(recv_buf), sizeof(recv_buf), 0);
                if (n <= 0) break;
                header_buf.append(reinterpret_cast<const char*>(recv_buf),
                                  static_cast<std::size_t>(n));
                header_end = header_buf.find("\r\n\r\n");
                if (header_end != std::string::npos) break;
                if (header_buf.size() > 16384) break;
            }
            if (header_end == std::string::npos) {
                CloseActiveSocket();
                connected.store(false, std::memory_order_release);
                continue;
            }

            const std::string headers = header_buf.substr(0, header_end);
            const std::string first_line = headers.substr(0, headers.find("\r\n"));
            std::uint64_t status_code = 0;
            const std::size_t sp = first_line.find(' ');
            if (sp != std::string::npos) {
                std::string_view code_sv(first_line.data() + sp + 1,
                                         std::min<std::size_t>(3, first_line.size() - sp - 1));
                std::from_chars(code_sv.data(), code_sv.data() + code_sv.size(), status_code);
            }
            http_status.store(static_cast<int>(status_code), std::memory_order_relaxed);
            if (status_code == 401 || status_code == 403) {
                auth_failed.store(true, std::memory_order_release);
                stop.store(true, std::memory_order_release);
                CloseActiveSocket();
                connected.store(false, std::memory_order_release);
                break;
            }
            if (first_line.find(" 200") == std::string::npos) {
                CloseActiveSocket();
                connected.store(false, std::memory_order_release);
                continue;
            }

            const bool is_chunked =
                ToLower(headers).find("transfer-encoding: chunked") != std::string::npos;
            connected.store(true, std::memory_order_release);
            backoff_ms = 200;

            FlvDemuxer demuxer;
            ChunkedDecoder chunked;
            auto handle_flv_bytes = [&](const std::uint8_t* p, std::size_t len) -> bool {
                bytes_received.fetch_add(len, std::memory_order_relaxed);
                return demuxer.Feed(p, len, [&](const FlvTag& tag) {
                    if (tag.type == FlvTagType::kVideo) {
                        video_tags.fetch_add(1, std::memory_order_relaxed);
                    } else if (tag.type == FlvTagType::kAudio) {
                        audio_tags.fetch_add(1, std::memory_order_relaxed);
                    }
                    if (on_tag) on_tag(tag);
                });
            };

            bool ok = true;
            bool eof = false;
            const std::string leftover = header_buf.substr(header_end + 4);
            if (!leftover.empty()) {
                const auto* lp = reinterpret_cast<const std::uint8_t*>(leftover.data());
                if (is_chunked) {
                    ok = chunked.Feed(lp, leftover.size(), handle_flv_bytes, eof);
                } else {
                    ok = handle_flv_bytes(lp, leftover.size());
                }
            }

            while (ok && !eof && !stop.load(std::memory_order_acquire)) {
                const int n = recv(s, reinterpret_cast<char*>(recv_buf), sizeof(recv_buf), 0);
                if (n <= 0) break;
                if (is_chunked) {
                    ok = chunked.Feed(recv_buf, static_cast<std::size_t>(n), handle_flv_bytes, eof);
                } else {
                    ok = handle_flv_bytes(recv_buf, static_cast<std::size_t>(n));
                }
            }

            CloseActiveSocket();
            connected.store(false, std::memory_order_release);
            if (!stop.load(std::memory_order_acquire) && on_disconnected) {
                on_disconnected();
            }
        }
    }
};

HttpFlvPlayer::HttpFlvPlayer() : impl_(std::make_unique<Impl>()) {}
HttpFlvPlayer::~HttpFlvPlayer() { Stop(); }

media::MediaStatus HttpFlvPlayer::Start(const std::string& url,
                                        TagCallback on_tag,
                                        DisconnectedCallback on_disconnected) {
    Stop();
    if (!impl_->wsa.ok()) {
        return media::MediaStatus::Error(media::MediaErrorCode::kPlatformError, "WSAStartup failed");
    }
    std::string err;
    if (!ParseHttpUrl(url, impl_->url, err)) {
        return media::MediaStatus::Error(media::MediaErrorCode::kInvalidArgument, err);
    }
    impl_->on_tag = std::move(on_tag);
    impl_->on_disconnected = std::move(on_disconnected);
    impl_->bytes_received.store(0, std::memory_order_relaxed);
    impl_->video_tags.store(0, std::memory_order_relaxed);
    impl_->audio_tags.store(0, std::memory_order_relaxed);
    impl_->reconnect_count.store(0, std::memory_order_relaxed);
    impl_->auth_failed.store(false, std::memory_order_release);
    impl_->http_status.store(0, std::memory_order_relaxed);
    impl_->stop.store(false, std::memory_order_release);
    impl_->worker = std::thread([this]() { impl_->RunLoop(); });
    return media::MediaStatus::Ok();
}

void HttpFlvPlayer::Stop() {
    impl_->stop.store(true, std::memory_order_release);
    impl_->CloseActiveSocket();
    if (impl_->worker.joinable()) {
        impl_->worker.join();
    }
}

HttpFlvPlayerStats HttpFlvPlayer::GetStats() const {
    return HttpFlvPlayerStats{
        impl_->connected.load(std::memory_order_acquire),
        impl_->reconnect_count.load(std::memory_order_relaxed),
        impl_->bytes_received.load(std::memory_order_relaxed),
        impl_->video_tags.load(std::memory_order_relaxed),
        impl_->audio_tags.load(std::memory_order_relaxed),
        impl_->auth_failed.load(std::memory_order_acquire),
        impl_->http_status.load(std::memory_order_relaxed),
    };
}

bool HttpFlvPlayer::AuthFailed() const {
    return impl_->auth_failed.load(std::memory_order_acquire);
}

}  // namespace livemesh::streaming
