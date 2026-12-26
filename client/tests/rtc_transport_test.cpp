#include <winsock2.h>
#include <ws2tcpip.h>

#include "livemesh/rtc/transport.hpp"

#include <gtest/gtest.h>

#include <array>
#include <chrono>
#include <string_view>
#include <thread>

namespace {
using namespace std::chrono_literals;
using namespace livemesh::rtc;

std::span<const std::uint8_t> Bytes(std::string_view text) {
    return {reinterpret_cast<const std::uint8_t*>(text.data()), text.size()};
}
constexpr std::array<std::uint8_t, 13> kVideo{0x80, 0xe0, 0, 1, 0, 0, 0, 1, 1, 2, 3, 4, 0x65};
constexpr std::array<std::uint8_t, 17> kAudio{0x80, 97, 0, 1, 0, 0, 0, 1, 4, 3, 2, 1, 0, 16, 0, 8, 0x20};
const Endpoint kEndpoint{"127.0.0.1", 1990, "opaque/nested", "test-only"};

TEST(RtcTransport, EndpointStrictlyDecodesOpaqueFieldsAC155) {
    const auto good = ParseEndpoint("rtc://localhost:1990/opaque/a%2Fb?token=test%2Donly");
    ASSERT_TRUE(good);
    EXPECT_EQ(good->host, "localhost");
    EXPECT_EQ(good->port, 1990);
    EXPECT_EQ(good->stream_key, "opaque/a/b");
    EXPECT_EQ(good->token, "test-only");
    for (auto bad : {"rtmp://127.0.0.1:1/k?token=v", "rtc://user@127.0.0.1:1/k?token=v",
                     "rtc://127.0.0.1:0/k?token=v", "rtc://127.0.0.1:65536/k?token=v",
                     "rtc://127.0.0.1/k?token=v", "rtc://127.0.0.1:1/?token=v",
                     "rtc://127.0.0.1:1/k?token=", "rtc://127.0.0.1:1/k?token=a+b",
                     "rtc://127.0.0.1:1/k?token=a%0Ab", "rtc://127.0.0.1:1/k?token=%x",
                     "rtc://127.0.0.1:1/k?token=%00", "rtc://127.0.0.1:1/k?token=v&token=x",
                     "rtc://127.0.0.1:1/k?token=v#fragment", "rtc://127.0.0.1:1/%20?token=v"}) {
        EXPECT_FALSE(ParseEndpoint(bad));
    }
    EXPECT_FALSE(ParseEndpoint("rtc://127.0.0.1:1/k?token=" + std::string(257, 'x')));
}

TEST(RtcTransport, RetriesOnlyInitialHelloAndGatesMediaAC155) {
    const Clock::time_point t{};
    Association a{Role::Publish, kEndpoint, t};
    EXPECT_FALSE(a.CanSend(kVideo));
    EXPECT_EQ(a.Tick(t), "HELLO opaque/nested test-only publish\n");
    EXPECT_TRUE(a.Tick(t + 499ms).empty());
    EXPECT_EQ(a.Tick(t + 500ms), "HELLO opaque/nested test-only publish\n");
    a.Receive(Bytes("HELLO_OK 1\n"), t + 510ms);
    EXPECT_EQ(a.state(), State::Handshaking);
    a.Receive(Bytes("HELLO_OK\n"), t + 520ms);
    EXPECT_EQ(a.state(), State::Ready);
    EXPECT_TRUE(a.CanSend(kVideo));
    EXPECT_TRUE(a.CanSend(kAudio));
    auto oversized = std::vector<std::uint8_t>(kVideo.begin(), kVideo.end());
    oversized.resize(1200, 0x54);
    EXPECT_TRUE(a.CanSend(oversized));
    oversized.push_back(0x54);
    EXPECT_FALSE(a.CanSend(oversized));
    auto optional_fields = kVideo;
    optional_fields[0] |= 0x10;
    EXPECT_FALSE(a.CanSend(optional_fields));
    EXPECT_EQ(a.Tick(t + 1520ms), "PING\n");
    a.Receive(Bytes("PONG\n"), t + 1530ms);
    EXPECT_EQ(a.Receive(kVideo, t + 2s), Incoming::Ignore);
    a.Receive(Bytes("KEEPALIVE\n"), t + 6s);
    EXPECT_EQ(a.Tick(t + 6s), "PING\n");
    EXPECT_TRUE(a.Tick(t + 6530ms).empty());
    EXPECT_EQ(a.reason(), EndReason::PeerSilent);
    EXPECT_FALSE(a.CanSend(kAudio));
}

TEST(RtcTransport, DistinctTerminalReasonsAndCancelAC155) {
    const Clock::time_point t{};
    Association silent{Role::Listen, kEndpoint, t};
    EXPECT_EQ(silent.Tick(t), "HELLO opaque/nested test-only listen\n");
    EXPECT_EQ(silent.Receive(kAudio, t + 1ms), Incoming::Ignore);
    EXPECT_TRUE(silent.Tick(t + 3s).empty());
    EXPECT_EQ(silent.reason(), EndReason::HelloTimeout);
    Association denied{Role::Listen, kEndpoint, t};
    denied.Receive(Bytes("HELLO_DENIED\n"), t + 1ms);
    EXPECT_EQ(denied.reason(), EndReason::Denied);
    Association idle{Role::Listen, kEndpoint, t};
    idle.Receive(Bytes("HELLO_OK\n"), t + 1ms);
    EXPECT_FALSE(idle.CanSend(kAudio));
    EXPECT_EQ(idle.Receive(kAudio, t + 2ms), Incoming::Media);
    EXPECT_EQ(idle.Receive(std::vector<std::uint8_t>(1501, 0x80), t + 3ms), Incoming::Ignore);
    idle.Receive(Bytes("TIMEOUT\n"), t + 4ms);
    EXPECT_EQ(idle.reason(), EndReason::IdleTimeout);
    Association cancelled{Role::Publish, kEndpoint, t};
    cancelled.Stop(EndReason::Cancelled);
    cancelled.Receive(Bytes("HELLO_OK\n"), t + 1ms);
    EXPECT_EQ(cancelled.state(), State::Stopped);
    EXPECT_TRUE(cancelled.Tick(t + 1s).empty());
}

class LoopbackPeer {
public:
    ~LoopbackPeer() { if (socket != INVALID_SOCKET) closesocket(socket); }
    SOCKET socket = INVALID_SOCKET;
    sockaddr_in address{};
    bool Bind() {
        socket = ::socket(AF_INET, SOCK_DGRAM, IPPROTO_UDP);
        if (socket == INVALID_SOCKET) return false;
        address.sin_family = AF_INET;
        address.sin_addr.s_addr = htonl(INADDR_LOOPBACK);
        DWORD timeout = 2000;
        int len = sizeof(address);
        return bind(socket, reinterpret_cast<sockaddr*>(&address), len) == 0 &&
               getsockname(socket, reinterpret_cast<sockaddr*>(&address), &len) == 0 &&
               setsockopt(socket, SOL_SOCKET, SO_RCVTIMEO,
                          reinterpret_cast<const char*>(&timeout), sizeof(timeout)) == 0;
    }
    int Send(std::span<const std::uint8_t> bytes, const sockaddr_in& to) const {
        return sendto(socket, reinterpret_cast<const char*>(bytes.data()), static_cast<int>(bytes.size()),
                      0, reinterpret_cast<const sockaddr*>(&to), sizeof(to));
    }
};

TEST(RtcTransport, WinsockUsesOnePortAndIgnoresOtherSourcesAC155) {
    struct Winsock {
        WSADATA data{};
        int result = WSAStartup(MAKEWORD(2, 2), &data);
        ~Winsock() { if (result == 0) WSACleanup(); }
    } wsa;
    ASSERT_EQ(wsa.result, 0);
    LoopbackPeer relay, other;
    ASSERT_TRUE(relay.Bind());
    ASSERT_TRUE(other.Bind());
    UdpSocket socket;
    auto ep = kEndpoint;
    ep.port = ntohs(relay.address.sin_port);
    std::stop_source cancelled;
    cancelled.request_stop();
    EXPECT_FALSE(socket.Open(ep, cancelled.get_token()));
    ASSERT_TRUE(socket.Open(ep, {}));
    ASSERT_NE(socket.local_port(), 0);
    for (const auto data : {std::span<const std::uint8_t>(kVideo), std::span<const std::uint8_t>(kAudio)}) {
        ASSERT_EQ(socket.Send(data), IoResult::Ok);
        sockaddr_in from{};
        int len = sizeof(from);
        std::array<char, 64> buffer{};
        EXPECT_EQ(recvfrom(relay.socket, buffer.data(), buffer.size(), 0,
                           reinterpret_cast<sockaddr*>(&from), &len), static_cast<int>(data.size()));
        EXPECT_EQ(ntohs(from.sin_port), socket.local_port());
    }
    sockaddr_in client = relay.address;
    client.sin_port = htons(socket.local_port());
    ASSERT_EQ(other.Send(Bytes("HELLO_DENIED\n"), client), 13);
    ASSERT_EQ(relay.Send(std::vector<std::uint8_t>(1700, 0x80), client), 1700);
    ASSERT_EQ(relay.Send(Bytes("HELLO_OK\n"), client), 9);
    std::array<std::uint8_t, kDatagramLimit> buffer{};
    std::size_t size = 0;
    IoResult result = IoResult::Retry;
    const auto until = Clock::now() + 2s;
    do {
        result = socket.Receive(buffer, size);
        if (result != IoResult::Retry) break;
        std::this_thread::yield();
    } while (Clock::now() < until);
    ASSERT_EQ(result, IoResult::Ok);
    EXPECT_EQ(std::string_view(reinterpret_cast<const char*>(buffer.data()), size), "HELLO_OK\n");
    socket.Close();
    EXPECT_EQ(socket.local_port(), 0);
}
}  // namespace
