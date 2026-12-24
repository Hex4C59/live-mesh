#include "livemesh/streaming/rtmp_publisher.hpp"
#include "livemesh/streaming/flv.hpp"

#include <winsock2.h>
#include <ws2tcpip.h>

#include <algorithm>
#include <atomic>
#include <charconv>
#include <cstdint>
#include <cstring>
#include <mutex>
#include <random>
#include <string>
#include <vector>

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

bool SendAll(SOCKET sock, const std::uint8_t* data, std::size_t size) {
    std::size_t sent = 0;
    while (sent < size) {
        const int n = send(sock, reinterpret_cast<const char*>(data + sent),
                           static_cast<int>(std::min<std::size_t>(size - sent, 65536)), 0);
        if (n <= 0) return false;
        sent += static_cast<std::size_t>(n);
    }
    return true;
}

bool RecvExact(SOCKET sock, std::uint8_t* buf, std::size_t size) {
    std::size_t got = 0;
    while (got < size) {
        const int n = recv(sock, reinterpret_cast<char*>(buf + got),
                           static_cast<int>(std::min<std::size_t>(size - got, 65536)), 0);
        if (n <= 0) return false;
        got += static_cast<std::size_t>(n);
    }
    return true;
}

bool SendRtmpChunk(SOCKET sock,
                   std::uint8_t csid,
                   std::uint8_t msg_type,
                   std::uint32_t msg_stream_id,
                   std::uint32_t timestamp_ms,
                   const std::uint8_t* payload,
                   std::size_t size,
                   std::size_t chunk_size,
                   std::uint64_t& bytes_sent) {
    std::vector<std::uint8_t> packet;
    packet.reserve(size + 64);

    // Format 0 basic header + 11-byte message header
    packet.push_back(static_cast<std::uint8_t>(csid & 0x3F));
    const std::uint32_t ts24 = (timestamp_ms >= 0x00FFFFFFU) ? 0x00FFFFFFU : timestamp_ms;
    packet.push_back(static_cast<std::uint8_t>((ts24 >> 16) & 0xFF));
    packet.push_back(static_cast<std::uint8_t>((ts24 >> 8) & 0xFF));
    packet.push_back(static_cast<std::uint8_t>(ts24 & 0xFF));

    packet.push_back(static_cast<std::uint8_t>((size >> 16) & 0xFF));
    packet.push_back(static_cast<std::uint8_t>((size >> 8) & 0xFF));
    packet.push_back(static_cast<std::uint8_t>(size & 0xFF));
    packet.push_back(msg_type);

    // Message Stream ID is little-endian in RTMP.
    packet.push_back(static_cast<std::uint8_t>(msg_stream_id & 0xFF));
    packet.push_back(static_cast<std::uint8_t>((msg_stream_id >> 8) & 0xFF));
    packet.push_back(static_cast<std::uint8_t>((msg_stream_id >> 16) & 0xFF));
    packet.push_back(static_cast<std::uint8_t>((msg_stream_id >> 24) & 0xFF));

    if (timestamp_ms >= 0x00FFFFFFU) {
        packet.push_back(static_cast<std::uint8_t>((timestamp_ms >> 24) & 0xFF));
        packet.push_back(static_cast<std::uint8_t>((timestamp_ms >> 16) & 0xFF));
        packet.push_back(static_cast<std::uint8_t>((timestamp_ms >> 8) & 0xFF));
        packet.push_back(static_cast<std::uint8_t>(timestamp_ms & 0xFF));
    }

    std::size_t off = 0;
    while (off < size || (size == 0 && off == 0)) {
        if (off > 0) {
            packet.push_back(static_cast<std::uint8_t>(0xC0 | (csid & 0x3F)));  // fmt=3
            if (timestamp_ms >= 0x00FFFFFFU) {
                packet.push_back(static_cast<std::uint8_t>((timestamp_ms >> 24) & 0xFF));
                packet.push_back(static_cast<std::uint8_t>((timestamp_ms >> 16) & 0xFF));
                packet.push_back(static_cast<std::uint8_t>((timestamp_ms >> 8) & 0xFF));
                packet.push_back(static_cast<std::uint8_t>(timestamp_ms & 0xFF));
            }
        }
        const std::size_t n = std::min(chunk_size, size - off);
        if (payload && n > 0) {
            packet.insert(packet.end(), payload + off, payload + off + n);
        }
        off += n;
        if (size == 0) break;
    }

    if (!SendAll(sock, packet.data(), packet.size())) {
        return false;
    }
    bytes_sent += packet.size();
    return true;
}

bool PerformHandshake(SOCKET sock) {
    std::vector<std::uint8_t> c0c1(1 + 1536, 0);
    c0c1[0] = 0x03;  // RTMP version 3
    std::mt19937 rng(0xC3C31234U);
    for (std::size_t i = 9; i < c0c1.size(); ++i) {
        c0c1[i] = static_cast<std::uint8_t>(rng() & 0xFF);
    }
    if (!SendAll(sock, c0c1.data(), c0c1.size())) return false;

    std::vector<std::uint8_t> s0s1s2(1 + 1536 + 1536, 0);
    if (!RecvExact(sock, s0s1s2.data(), s0s1s2.size())) return false;
    if (s0s1s2[0] != 0x03) return false;

    // Echo S1 as C2.
    return SendAll(sock, s0s1s2.data() + 1, 1536);
}

bool SendSetChunkSize(SOCKET sock, std::uint32_t new_chunk_size, std::uint64_t& bytes_sent) {
    const std::uint8_t payload[4] = {
        static_cast<std::uint8_t>((new_chunk_size >> 24) & 0x7F),
        static_cast<std::uint8_t>((new_chunk_size >> 16) & 0xFF),
        static_cast<std::uint8_t>((new_chunk_size >> 8) & 0xFF),
        static_cast<std::uint8_t>(new_chunk_size & 0xFF),
    };
    return SendRtmpChunk(sock, 2, 1, 0, 0, payload, 4, 128, bytes_sent);
}

}  // namespace

bool ParseRtmpUrl(std::string_view url, RtmpUrl& out, std::string& error) {
    out = {};
    constexpr std::string_view kPrefix = "rtmp://";
    if (url.rfind(kPrefix, 0) != 0) {
        error = "url must start with rtmp://";
        return false;
    }
    std::string_view rest = url.substr(kPrefix.size());
    const std::size_t slash1 = rest.find('/');
    if (slash1 == std::string_view::npos) {
        error = "missing /app/stream in rtmp url";
        return false;
    }
    std::string_view authority = rest.substr(0, slash1);
    std::string_view path = rest.substr(slash1 + 1);
    const std::size_t slash2 = path.find('/');
    if (slash2 == std::string_view::npos || slash2 == 0 || slash2 + 1 >= path.size()) {
        error = "expected rtmp://host[:port]/app/stream";
        return false;
    }

    const std::size_t colon = authority.rfind(':');
    if (colon != std::string_view::npos) {
        out.host = std::string(authority.substr(0, colon));
        std::string_view port_str = authority.substr(colon + 1);
        std::uint16_t port = 0;
        auto [ptr, ec] = std::from_chars(port_str.data(), port_str.data() + port_str.size(), port);
        if (ec != std::errc{} || ptr != port_str.data() + port_str.size() || port == 0) {
            error = "invalid port in rtmp url";
            return false;
        }
        out.port = port;
    } else {
        out.host = std::string(authority);
        out.port = 1935;
    }
    if (out.host.empty()) {
        error = "empty host in rtmp url";
        return false;
    }
    out.app = std::string(path.substr(0, slash2));
    out.stream = std::string(path.substr(slash2 + 1));
    return true;
}

struct RtmpPublisher::Impl {
    ScopedWsa wsa;
    mutable std::mutex mu;
    SOCKET sock = INVALID_SOCKET;
    std::size_t out_chunk_size = 4096;
    std::uint32_t stream_id = 1;
    bool connected = false;
    std::uint64_t video_frames_sent = 0;
    std::uint64_t audio_frames_sent = 0;
    std::uint64_t bytes_sent = 0;

    // Minimal server response drainer (non-fatal on extra status messages).
    bool WaitForResponseBytes(std::uint32_t timeout_ms) {
        fd_set rfds;
        FD_ZERO(&rfds);
        FD_SET(sock, &rfds);
        timeval tv{};
        tv.tv_sec = static_cast<long>(timeout_ms / 1000);
        tv.tv_usec = static_cast<long>((timeout_ms % 1000) * 1000);
        const int r = select(0, &rfds, nullptr, nullptr, &tv);
        if (r <= 0) return false;
        char drain[2048];
        const int n = recv(sock, drain, sizeof(drain), 0);
        return n > 0;
    }

    void CloseSocketLocked() {
        if (sock != INVALID_SOCKET) {
            closesocket(sock);
            sock = INVALID_SOCKET;
        }
        connected = false;
    }
};

RtmpPublisher::RtmpPublisher() : impl_(std::make_unique<Impl>()) {}
RtmpPublisher::~RtmpPublisher() { Close(); }

media::MediaStatus RtmpPublisher::Connect(const std::string& rtmp_url) {
    Close();
    if (!impl_->wsa.ok()) {
        return media::MediaStatus::Error(media::MediaErrorCode::kPlatformError, "WSAStartup failed");
    }

    RtmpUrl url;
    std::string parse_err;
    if (!ParseRtmpUrl(rtmp_url, url, parse_err)) {
        return media::MediaStatus::Error(media::MediaErrorCode::kInvalidArgument, parse_err);
    }

    addrinfo hints{};
    hints.ai_family = AF_UNSPEC;
    hints.ai_socktype = SOCK_STREAM;
    hints.ai_protocol = IPPROTO_TCP;

    addrinfo* addrs = nullptr;
    const std::string port_str = std::to_string(url.port);
    if (getaddrinfo(url.host.c_str(), port_str.c_str(), &hints, &addrs) != 0 || !addrs) {
        return media::MediaStatus::Error(media::MediaErrorCode::kPlatformError,
                                         "DNS resolution failed for " + url.host);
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

    if (s == INVALID_SOCKET) {
        return media::MediaStatus::Error(media::MediaErrorCode::kPlatformError,
                                         "failed to connect to " + url.host + ":" + port_str);
    }

    DWORD timeout_ms = 5000;
    setsockopt(s, SOL_SOCKET, SO_RCVTIMEO, reinterpret_cast<const char*>(&timeout_ms),
               sizeof(timeout_ms));
    setsockopt(s, SOL_SOCKET, SO_SNDTIMEO, reinterpret_cast<const char*>(&timeout_ms),
               sizeof(timeout_ms));
    int nodelay = 1;
    setsockopt(s, IPPROTO_TCP, TCP_NODELAY, reinterpret_cast<const char*>(&nodelay),
               sizeof(nodelay));

    std::lock_guard<std::mutex> lock(impl_->mu);
    impl_->sock = s;
    impl_->bytes_sent = 0;
    impl_->video_frames_sent = 0;
    impl_->audio_frames_sent = 0;

    if (!PerformHandshake(impl_->sock)) {
        impl_->CloseSocketLocked();
        return media::MediaStatus::Error(media::MediaErrorCode::kPlatformError,
                                         "RTMP handshake failed");
    }

    // Set outbound chunk size to 4096 bytes.
    if (!SendSetChunkSize(impl_->sock, static_cast<std::uint32_t>(impl_->out_chunk_size),
                          impl_->bytes_sent)) {
        impl_->CloseSocketLocked();
        return media::MediaStatus::Error(media::MediaErrorCode::kPlatformError,
                                         "RTMP SetChunkSize failed");
    }

    // 1. connect
    Amf0Writer conn;
    conn.WriteString("connect");
    conn.WriteNumber(1.0);
    conn.WriteObjectBegin();
    conn.WritePropertyName("app");
    conn.WriteString(url.app);
    conn.WritePropertyName("tcUrl");
    conn.WriteString(url.tc_url());
    conn.WritePropertyName("type");
    conn.WriteString("nonprivate");
    conn.WriteObjectEnd();
    if (!SendRtmpChunk(impl_->sock, 3, 20, 0, 0, conn.bytes().data(), conn.bytes().size(),
                       impl_->out_chunk_size, impl_->bytes_sent)) {
        impl_->CloseSocketLocked();
        return media::MediaStatus::Error(media::MediaErrorCode::kPlatformError,
                                         "RTMP connect command failed");
    }
    impl_->WaitForResponseBytes(1500);

    // 2. releaseStream / FCPublish (best-effort compatibility)
    Amf0Writer rel;
    rel.WriteString("releaseStream");
    rel.WriteNumber(2.0);
    rel.WriteNull();
    rel.WriteString(url.stream);
    SendRtmpChunk(impl_->sock, 3, 20, 0, 0, rel.bytes().data(), rel.bytes().size(),
                  impl_->out_chunk_size, impl_->bytes_sent);

    Amf0Writer fcp;
    fcp.WriteString("FCPublish");
    fcp.WriteNumber(3.0);
    fcp.WriteNull();
    fcp.WriteString(url.stream);
    SendRtmpChunk(impl_->sock, 3, 20, 0, 0, fcp.bytes().data(), fcp.bytes().size(),
                  impl_->out_chunk_size, impl_->bytes_sent);

    // 3. createStream
    Amf0Writer cs;
    cs.WriteString("createStream");
    cs.WriteNumber(4.0);
    cs.WriteNull();
    if (!SendRtmpChunk(impl_->sock, 3, 20, 0, 0, cs.bytes().data(), cs.bytes().size(),
                       impl_->out_chunk_size, impl_->bytes_sent)) {
        impl_->CloseSocketLocked();
        return media::MediaStatus::Error(media::MediaErrorCode::kPlatformError,
                                         "RTMP createStream command failed");
    }
    impl_->WaitForResponseBytes(1500);

    // 4. publish on stream id 1
    Amf0Writer pub;
    pub.WriteString("publish");
    pub.WriteNumber(5.0);
    pub.WriteNull();
    pub.WriteString(url.stream);
    pub.WriteString("live");
    if (!SendRtmpChunk(impl_->sock, 8, 20, impl_->stream_id, 0, pub.bytes().data(),
                       pub.bytes().size(), impl_->out_chunk_size, impl_->bytes_sent)) {
        impl_->CloseSocketLocked();
        return media::MediaStatus::Error(media::MediaErrorCode::kPlatformError,
                                         "RTMP publish command failed");
    }
    impl_->WaitForResponseBytes(1500);

    impl_->connected = true;
    return media::MediaStatus::Ok();
}

media::MediaStatus RtmpPublisher::SendVideoPayload(
    std::uint32_t timestamp_ms, const std::vector<std::uint8_t>& flv_video_payload) {
    std::lock_guard<std::mutex> lock(impl_->mu);
    if (!impl_->connected || impl_->sock == INVALID_SOCKET) {
        return media::MediaStatus::Error(media::MediaErrorCode::kPlatformError, "not connected");
    }
    if (!SendRtmpChunk(impl_->sock, 6, 9, impl_->stream_id, timestamp_ms,
                       flv_video_payload.data(), flv_video_payload.size(), impl_->out_chunk_size,
                       impl_->bytes_sent)) {
        impl_->CloseSocketLocked();
        return media::MediaStatus::Error(media::MediaErrorCode::kPlatformError,
                                         "failed to send video payload");
    }
    ++impl_->video_frames_sent;
    return media::MediaStatus::Ok();
}

media::MediaStatus RtmpPublisher::SendAudioPayload(
    std::uint32_t timestamp_ms, const std::vector<std::uint8_t>& flv_audio_payload) {
    std::lock_guard<std::mutex> lock(impl_->mu);
    if (!impl_->connected || impl_->sock == INVALID_SOCKET) {
        return media::MediaStatus::Error(media::MediaErrorCode::kPlatformError, "not connected");
    }
    if (!SendRtmpChunk(impl_->sock, 4, 8, impl_->stream_id, timestamp_ms,
                       flv_audio_payload.data(), flv_audio_payload.size(), impl_->out_chunk_size,
                       impl_->bytes_sent)) {
        impl_->CloseSocketLocked();
        return media::MediaStatus::Error(media::MediaErrorCode::kPlatformError,
                                         "failed to send audio payload");
    }
    ++impl_->audio_frames_sent;
    return media::MediaStatus::Ok();
}

void RtmpPublisher::Close() {
    std::lock_guard<std::mutex> lock(impl_->mu);
    if (impl_->connected && impl_->sock != INVALID_SOCKET) {
        Amf0Writer cs;
        cs.WriteString("deleteStream");
        cs.WriteNumber(0.0);
        cs.WriteNull();
        cs.WriteNumber(static_cast<double>(impl_->stream_id));
        SendRtmpChunk(impl_->sock, 3, 20, 0, 0, cs.bytes().data(), cs.bytes().size(),
                      impl_->out_chunk_size, impl_->bytes_sent);
    }
    impl_->CloseSocketLocked();
}

bool RtmpPublisher::IsConnected() const {
    std::lock_guard<std::mutex> lock(impl_->mu);
    return impl_->connected;
}

RtmpPublisherStats RtmpPublisher::GetStats() const {
    std::lock_guard<std::mutex> lock(impl_->mu);
    return RtmpPublisherStats{impl_->connected, impl_->video_frames_sent, impl_->audio_frames_sent,
                              impl_->bytes_sent};
}

}  // namespace livemesh::streaming
