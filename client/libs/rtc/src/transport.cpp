#include <winsock2.h>
#include <ws2tcpip.h>
#include <windows.h>

#include "livemesh/rtc/transport.hpp"

#include "livemesh/protocol/rtcp.hpp"

#include <algorithm>
#include <charconv>
#include <limits>

// MinGW's import library exports these, but its ws2tcpip.h omits the declarations.
extern "C" WINSOCK_API_LINKAGE int WSAAPI GetAddrInfoExCancel(LPHANDLE);
extern "C" WINSOCK_API_LINKAGE int WSAAPI GetAddrInfoExOverlappedResult(LPOVERLAPPED);

namespace livemesh::rtc {
namespace {
using namespace std::chrono_literals;

int Hex(char c) {
    if (c >= '0' && c <= '9') return c - '0';
    if (c >= 'a' && c <= 'f') return c - 'a' + 10;
    if (c >= 'A' && c <= 'F') return c - 'A' + 10;
    return -1;
}

bool DecodeField(std::string_view encoded, std::size_t limit, std::string& out) {
    if (encoded.empty() || encoded.size() > 3 * limit) return false;
    out.reserve(std::min(limit, encoded.size()));
    for (std::size_t i = 0; i < encoded.size(); ++i) {
        const bool escaped = encoded[i] == '%';
        int ch = static_cast<unsigned char>(encoded[i]);
        if (escaped) {
            if (encoded.size() - i < 3) return false;
            const int hi = Hex(encoded[i + 1]);
            const int lo = Hex(encoded[i + 2]);
            if (hi < 0 || lo < 0) return false;
            ch = hi * 16 + lo;
            i += 2;
        }
        // Visible ASCII, no HELLO field separators. Unescaped query '+' denotes a space.
        if (ch <= 0x20 || ch >= 0x7f || (!escaped && ch == '+') || out.size() == limit)
            return false;
        out.push_back(static_cast<char>(ch));
    }
    return true;
}

bool ValidHost(std::string_view host) {
    if (host.empty() || host.size() > 253 || host.front() == '.' || host.front() == '-') return false;
    return std::all_of(host.begin(), host.end(), [](char c) {
        return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') ||
               (c >= '0' && c <= '9') || c == '-' || c == '.';
    });
}

bool LooksLikeMedia(std::span<const std::uint8_t> bytes) {
    // Version 2 with no padding, header extension, or CSRCs, plus a payload.
    if (bytes.size() <= 12 || bytes[0] != 0x80) return false;
    const auto pt = bytes[1] & 0x7f;
    return pt == 96 || pt == 97;
}

bool RtcpFrom(std::span<const std::uint8_t> bytes, Role sender) {
    // Examine the full second byte: marked H.264/AAC use 224/225, outside RTCP.
    if (bytes.size() < 2 || bytes[1] < 192 || bytes[1] > 223) return false;
    const auto packet = protocol::parse_rtcp(bytes);
    return packet && (std::holds_alternative<protocol::RtcpSenderReport>(*packet) ==
                      (sender == Role::Publish));
}

// Windows' overlapped resolver allows shutdown to cancel a slow DNS query. The numeric
// path (including the product's loopback test address) does not perform a DNS lookup.
std::optional<sockaddr_in> ResolveV4(const Endpoint& endpoint, std::stop_token stop) {
    sockaddr_in address{};
    address.sin_family = AF_INET;
    address.sin_port = htons(endpoint.port);
    if (InetPtonA(AF_INET, endpoint.host.c_str(), &address.sin_addr) == 1) return address;

    const std::wstring host(endpoint.host.begin(), endpoint.host.end());
    ADDRINFOEXW hints{};
    hints.ai_family = AF_INET;
    hints.ai_socktype = SOCK_DGRAM;
    hints.ai_protocol = IPPROTO_UDP;
    ADDRINFOEXW* result = nullptr;
    OVERLAPPED overlapped{};
    overlapped.hEvent = CreateEventW(nullptr, TRUE, FALSE, nullptr);
    if (!overlapped.hEvent) return {};
    HANDLE lookup = nullptr;
    int rc = GetAddrInfoExW(host.c_str(), nullptr, NS_DNS, nullptr, &hints, &result,
                            nullptr, &overlapped, nullptr, &lookup);
    if (rc == WSA_IO_PENDING) {
        bool cancel = false;
        const auto deadline = Clock::now() + 2s;
        while (WaitForSingleObject(overlapped.hEvent, 25) != WAIT_OBJECT_0) {
            if (stop.stop_requested() || Clock::now() >= deadline) {
                cancel = true;
                GetAddrInfoExCancel(&lookup);
                // The OS still owns the OVERLAPPED and result slot until completion.
                WaitForSingleObject(overlapped.hEvent, INFINITE);
                break;
            }
        }
        rc = cancel ? WSA_E_CANCELLED : GetAddrInfoExOverlappedResult(&overlapped);
    }
    std::optional<sockaddr_in> resolved;
    if (rc == 0 && !stop.stop_requested()) {
        for (auto* entry = result; entry; entry = entry->ai_next) {
            if (entry->ai_family == AF_INET && entry->ai_addrlen >= sizeof(sockaddr_in)) {
                address.sin_addr = reinterpret_cast<const sockaddr_in*>(entry->ai_addr)->sin_addr;
                resolved = address;
                break;
            }
        }
    }
    if (result) FreeAddrInfoExW(result);
    CloseHandle(overlapped.hEvent);
    return resolved;
}
}  // namespace

std::optional<Endpoint> ParseEndpoint(std::string_view url) {
    constexpr std::string_view scheme = "rtc://";
    constexpr std::string_view token_key = "token=";
    if (!url.starts_with(scheme) || url.size() > 2600 || url.find('#') != url.npos) return {};
    url.remove_prefix(scheme.size());
    const auto slash = url.find('/');
    if (slash == url.npos) return {};
    const auto authority = url.substr(0, slash);
    const auto colon = authority.find(':');
    if (colon == authority.npos) return {};
    const auto host = authority.substr(0, colon);
    const auto port = authority.substr(colon + 1);
    unsigned n = 0;
    const auto [end, ec] = std::from_chars(port.data(), port.data() + port.size(), n);
    if (!ValidHost(host) || ec != std::errc{} || end != port.data() + port.size() || n == 0 ||
        n > std::numeric_limits<std::uint16_t>::max()) return {};
    url.remove_prefix(slash + 1);
    const auto query_pos = url.find('?');
    if (query_pos == url.npos) return {};
    auto query = url.substr(query_pos + 1);
    if (!query.starts_with(token_key) || query.find_first_of("&;?") != query.npos) return {};
    query.remove_prefix(token_key.size());
    Endpoint out{std::string(host), static_cast<std::uint16_t>(n), {}, {}};
    if (!DecodeField(url.substr(0, query_pos), 512, out.stream_key) ||
        !DecodeField(query, 256, out.token)) return {};
    return out;
}

Association::Association(Role role, const Endpoint& endpoint, Clock::time_point now)
    : role_(role), hello_("HELLO " + endpoint.stream_key + " " + endpoint.token +
                          (role == Role::Publish ? " publish\n" : " listen\n")),
      next_send_(now), deadline_(now + 3s) {}

std::string_view Association::Tick(Clock::time_point now) {
    if (state_ == State::Stopped) return {};
    if (now >= deadline_) {
        Stop(state_ == State::Handshaking ? EndReason::HelloTimeout : EndReason::PeerSilent);
        return {};
    }
    if (now < next_send_) return {};
    if (state_ == State::Handshaking) {
        next_send_ = now + 500ms;
        return hello_;
    }
    next_send_ = now + 1s;
    return "PING\n";
}

Incoming Association::Receive(std::span<const std::uint8_t> data, Clock::time_point now) {
    if (state_ == State::Stopped || data.empty() || data.size() > kDatagramLimit) return Incoming::Ignore;
    if (now >= deadline_) {
        Stop(state_ == State::Handshaking ? EndReason::HelloTimeout : EndReason::PeerSilent);
        return Incoming::Ignore;
    }
    const std::string_view text(reinterpret_cast<const char*>(data.data()), data.size());
    if (state_ == State::Handshaking) {
        if (text == "HELLO_OK\n") {
            state_ = State::Ready;
            hello_.clear();
            next_send_ = now + 1s;
            deadline_ = now + 5s;
        } else if (text == "HELLO_DENIED\n") {
            Stop(EndReason::Denied);
        } else if (text == "TIMEOUT\n") {
            Stop(EndReason::IdleTimeout);
        }
        return Incoming::Ignore;
    }
    if (text == "PONG\n") deadline_ = now + 5s;
    else if (text == "TIMEOUT\n") Stop(EndReason::IdleTimeout);
    else if (text == "HELLO_DENIED\n") Stop(EndReason::Denied);
    else if (RtcpFrom(data, role_ == Role::Publish ? Role::Listen : Role::Publish)) return Incoming::Rtcp;
    else if (role_ == Role::Listen && LooksLikeMedia(data)) return Incoming::Media;
    return Incoming::Ignore;
}

bool Association::CanSend(std::span<const std::uint8_t> data) const {
    return state_ == State::Ready && role_ == Role::Publish && data.size() <= kRtpSendLimit &&
           LooksLikeMedia(data);
}

bool Association::CanSendRtcp(std::span<const std::uint8_t> data) const {
    return state_ == State::Ready && RtcpFrom(data, role_);
}

void Association::Stop(EndReason reason) {
    if (state_ == State::Stopped) return;
    state_ = State::Stopped;
    reason_ = reason;
    hello_.clear();
}

struct UdpSocket::Impl {
    WSADATA data{};
    const bool initialized = WSAStartup(MAKEWORD(2, 2), &data) == 0;
    SOCKET socket = INVALID_SOCKET;
    ~Impl() { if (initialized) WSACleanup(); }
};

UdpSocket::UdpSocket() : impl_(std::make_unique<Impl>()) {}
UdpSocket::~UdpSocket() { Close(); }

bool UdpSocket::Open(const Endpoint& endpoint, std::stop_token stop) {
    Close();
    if (!impl_->initialized || stop.stop_requested()) return false;
    const auto address = ResolveV4(endpoint, stop);
    if (!address || stop.stop_requested()) return false;
    impl_->socket = socket(AF_INET, SOCK_DGRAM, IPPROTO_UDP);
    if (impl_->socket == INVALID_SOCKET) return false;
    u_long nonblocking = 1;
    const int recv_bytes = 512 * 1024;
    (void)setsockopt(impl_->socket, SOL_SOCKET, SO_RCVBUF,
                     reinterpret_cast<const char*>(&recv_bytes), sizeof(recv_bytes));
    if (ioctlsocket(impl_->socket, FIONBIO, &nonblocking) != 0 ||
        connect(impl_->socket, reinterpret_cast<const sockaddr*>(&*address), sizeof(*address)) != 0) {
        Close();
        return false;
    }
    return true;
}

IoResult UdpSocket::Send(std::span<const std::uint8_t> bytes) {
    if (impl_->socket == INVALID_SOCKET) return IoResult::Closed;
    if (bytes.empty() || bytes.size() > kRtpSendLimit) return IoResult::Retry;
    const int len = static_cast<int>(bytes.size());
    const int sent = send(impl_->socket, reinterpret_cast<const char*>(bytes.data()), len, 0);
    if (sent == len) return IoResult::Ok;
    const auto code = WSAGetLastError();
    return code == WSAEWOULDBLOCK || code == WSAENOBUFS ? IoResult::Retry : IoResult::Closed;
}

IoResult UdpSocket::Receive(std::span<std::uint8_t> buffer, std::size_t& size) {
    size = 0;
    if (impl_->socket == INVALID_SOCKET) return IoResult::Closed;
    const int capacity = static_cast<int>(std::min(buffer.size(), kDatagramLimit));
    const int got = recv(impl_->socket, reinterpret_cast<char*>(buffer.data()), capacity, 0);
    if (got > 0) {
        size = static_cast<std::size_t>(got);
        return IoResult::Ok;
    }
    if (got == 0) return IoResult::Retry;
    const auto code = WSAGetLastError();
    return code == WSAEWOULDBLOCK || code == WSAEMSGSIZE ? IoResult::Retry : IoResult::Closed;
}

void UdpSocket::Close() {
    if (impl_->socket == INVALID_SOCKET) return;
    closesocket(impl_->socket);
    impl_->socket = INVALID_SOCKET;
}

std::uint16_t UdpSocket::local_port() const {
    sockaddr_in from{};
    int len = sizeof(from);
    return impl_->socket != INVALID_SOCKET &&
           getsockname(impl_->socket, reinterpret_cast<sockaddr*>(&from), &len) == 0
               ? ntohs(from.sin_port) : 0;
}
}  // namespace livemesh::rtc
