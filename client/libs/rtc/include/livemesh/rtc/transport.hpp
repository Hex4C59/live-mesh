#pragma once

#include <chrono>
#include <cstdint>
#include <memory>
#include <optional>
#include <span>
#include <stop_token>
#include <string>
#include <string_view>

namespace livemesh::rtc {

enum class Role { Publish, Listen };
struct Endpoint {
    std::string host;
    std::uint16_t port = 0;
    std::string stream_key;
    std::string token;
};
std::optional<Endpoint> ParseEndpoint(std::string_view url);

using Clock = std::chrono::steady_clock;
enum class State { Handshaking, Ready, Stopped };
enum class EndReason { None, Cancelled, HelloTimeout, Denied, IdleTimeout, PeerSilent, SocketError };
enum class Incoming { Ignore, Media, Rtcp };
enum class IoResult { Ok, Retry, Closed };
inline constexpr std::size_t kRtpSendLimit = 1200;
inline constexpr std::size_t kDatagramLimit = 1500;

// The state machine does not resolve names, open a socket, or read the clock.
class Association {
public:
    Association(Role role, const Endpoint& endpoint, Clock::time_point now);
    std::string_view Tick(Clock::time_point now);
    Incoming Receive(std::span<const std::uint8_t> data, Clock::time_point now);
    bool CanSend(std::span<const std::uint8_t> data) const;
    // Independent RTCP gate. CanSend retains its RTP-only semantics.
    bool CanSendRtcp(std::span<const std::uint8_t> data) const;
    void Stop(EndReason reason);
    State state() const { return state_; }
    EndReason reason() const { return reason_; }

private:
    Role role_;
    State state_ = State::Handshaking;
    EndReason reason_ = EndReason::None;
    std::string hello_;
    Clock::time_point next_send_, deadline_;
};

class UdpSocket {
public:
    UdpSocket();
    ~UdpSocket();
    UdpSocket(const UdpSocket&) = delete;
    UdpSocket& operator=(const UdpSocket&) = delete;
    bool Open(const Endpoint& endpoint, std::stop_token stop);
    IoResult Send(std::span<const std::uint8_t> bytes);
    IoResult Receive(std::span<std::uint8_t> buffer, std::size_t& size);
    void Close();
    std::uint16_t local_port() const;

private:
    struct Impl;
    std::unique_ptr<Impl> impl_;
};

}  // namespace livemesh::rtc
