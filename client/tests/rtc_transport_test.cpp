#include <winsock2.h>
#include <ws2tcpip.h>

#include "livemesh/rtc/transport.hpp"

#include <gtest/gtest.h>

#include <algorithm>
#include <array>
#include <chrono>
#include <string_view>
#include <thread>
#include <vector>

namespace {
using namespace std::chrono_literals;
using namespace livemesh::rtc;

std::span<const std::uint8_t> Bytes(std::string_view text) {
    return {reinterpret_cast<const std::uint8_t*>(text.data()), text.size()};
}
constexpr std::array<std::uint8_t, 13> kVideo{0x80, 0xe0, 0, 1, 0, 0, 0, 1, 1, 2, 3, 4, 0x65};
constexpr std::array<std::uint8_t, 17> kAudio{0x80, 97, 0, 1, 0, 0, 0, 1, 4, 3, 2, 1, 0, 16, 0, 8, 0x20};
constexpr std::array<std::uint8_t, 28> kSr{
    0x80, 200, 0, 6, 1, 2, 3, 4, 0xd1, 0x23, 0x45, 0x67, 0x89, 0xab, 0xcd, 0xef,
    0, 0, 0, 1, 0, 0, 0, 1, 0, 0, 0, 1};
constexpr std::array<std::uint8_t, 32> kRr{
    0x81, 201, 0, 7, 7, 8, 9, 10, 4, 3, 2, 1, 0, 0, 0, 0,
    0, 0, 0, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0};
constexpr std::array<std::uint8_t, 16> kNack{0x81, 205, 0, 3, 7, 8, 9, 10, 4, 3, 2, 1, 0, 1, 0, 0};
constexpr std::array<std::uint8_t, 12> kPli{0x81, 206, 0, 2, 7, 8, 9, 10, 1, 2, 3, 4};
constexpr std::array<std::uint8_t, 20> kOverfullNack{
    0x81, 205, 0, 4, 7, 8, 9, 10, 4, 3, 2, 1, 0, 1, 0xff, 0xff, 0, 1, 0xff, 0xff};
constexpr std::array<std::span<const std::uint8_t>, 3> kFeedback{kRr, kNack, kPli};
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

TEST(RtcTransport, GatesRtcpByRoleAndReadyWithoutChangingRtpAC161) {
    const Clock::time_point t{};
    Association publisher{Role::Publish, kEndpoint, t};
    Association listener{Role::Listen, kEndpoint, t};
    for (auto packet : {std::span<const std::uint8_t>(kSr), kFeedback[0], kFeedback[1], kFeedback[2]}) {
        for (auto* endpoint : {&publisher, &listener}) {
            EXPECT_FALSE(endpoint->CanSendRtcp(packet));
            EXPECT_EQ(endpoint->Receive(packet, t + 1ms), Incoming::Ignore);
            EXPECT_EQ(endpoint->state(), State::Handshaking);
        }
    }
    publisher.Receive(Bytes("HELLO_OK\n"), t + 2ms);
    listener.Receive(Bytes("HELLO_OK\n"), t + 2ms);
    EXPECT_TRUE(publisher.CanSendRtcp(kSr));
    EXPECT_FALSE(listener.CanSendRtcp(kSr));
    EXPECT_EQ(publisher.Receive(kSr, t + 3ms), Incoming::Ignore);
    EXPECT_EQ(listener.Receive(kSr, t + 3ms), Incoming::Rtcp);
    EXPECT_FALSE(publisher.CanSend(kSr));
    for (const auto feedback : kFeedback) {
        EXPECT_FALSE(publisher.CanSendRtcp(feedback));
        EXPECT_TRUE(listener.CanSendRtcp(feedback));
        EXPECT_EQ(publisher.Receive(feedback, t + 3ms), Incoming::Rtcp);
        EXPECT_EQ(listener.Receive(feedback, t + 3ms), Incoming::Ignore);
        EXPECT_FALSE(publisher.CanSend(feedback));
    }
    auto marked_audio = kAudio;
    marked_audio[1] |= 0x80;
    for (auto rtp : {std::span<const std::uint8_t>(kVideo), std::span<const std::uint8_t>(marked_audio)}) {
        EXPECT_TRUE(publisher.CanSend(rtp));
        EXPECT_FALSE(listener.CanSend(rtp));
        EXPECT_FALSE(publisher.CanSendRtcp(rtp));
        EXPECT_FALSE(listener.CanSendRtcp(rtp));
        EXPECT_EQ(publisher.Receive(rtp, t + 4ms), Incoming::Ignore);
        EXPECT_EQ(listener.Receive(rtp, t + 4ms), Incoming::Media);
    }
    publisher.Stop(EndReason::Cancelled);
    listener.Stop(EndReason::Cancelled);
    EXPECT_FALSE(publisher.CanSendRtcp(kSr));
    EXPECT_FALSE(listener.CanSendRtcp(kPli));
    EXPECT_EQ(publisher.Receive(kPli, t + 5ms), Incoming::Ignore);
    EXPECT_EQ(listener.Receive(kSr, t + 5ms), Incoming::Ignore);
    EXPECT_EQ(publisher.reason(), EndReason::Cancelled);
    EXPECT_EQ(listener.reason(), EndReason::Cancelled);
}

TEST(RtcTransport, InvalidRtcpDoesNotDispatchAndRtcpNeverReplacesPongAC161) {
    const Clock::time_point t{};
    Association publisher{Role::Publish, kEndpoint, t};
    Association listener{Role::Listen, kEndpoint, t};
    publisher.Receive(Bytes("HELLO_OK\n"), t);
    listener.Receive(Bytes("HELLO_OK\n"), t);
    auto wrong_length = kSr;
    wrong_length[3] = 5;
    auto compound = std::vector<std::uint8_t>(kSr.begin(), kSr.end());
    compound.insert(compound.end(), kPli.begin(), kPli.end());
    for (auto packet : {std::span<const std::uint8_t>(wrong_length), std::span<const std::uint8_t>(compound),
                        std::span<const std::uint8_t>(kOverfullNack)}) {
        EXPECT_FALSE(publisher.CanSendRtcp(packet));
        EXPECT_FALSE(listener.CanSendRtcp(packet));
        EXPECT_EQ(publisher.Receive(packet, t + 1ms), Incoming::Ignore);
        EXPECT_EQ(listener.Receive(packet, t + 1ms), Incoming::Ignore);
    }
    EXPECT_EQ(publisher.Tick(t + 1s), "PING\n");
    EXPECT_EQ(listener.Tick(t + 1s), "PING\n");
    publisher.Receive(Bytes("PONG\n"), t + 1100ms);
    EXPECT_EQ(publisher.Receive(kRr, t + 4999ms), Incoming::Rtcp);
    EXPECT_EQ(listener.Receive(kSr, t + 4999ms), Incoming::Rtcp);
    EXPECT_EQ(listener.Receive(kSr, t + 5s), Incoming::Ignore);
    EXPECT_EQ(listener.reason(), EndReason::PeerSilent);
    EXPECT_TRUE(listener.Tick(t + 5s).empty());
    EXPECT_EQ(publisher.Tick(t + 5s), "PING\n");
    EXPECT_EQ(publisher.Receive(kPli, t + 6099ms), Incoming::Rtcp);
    EXPECT_TRUE(publisher.Tick(t + 6100ms).empty());
    EXPECT_EQ(publisher.reason(), EndReason::PeerSilent);
    EXPECT_FALSE(publisher.CanSendRtcp(kSr));
    EXPECT_FALSE(listener.CanSendRtcp(kPli));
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

TEST(RtcTransport, RtcpAndRtpShareTheConnectedUdpSocketAC161) {
    UdpSocket socket;
    LoopbackPeer relay;
    ASSERT_TRUE(relay.Bind());
    auto ep = kEndpoint;
    ep.port = ntohs(relay.address.sin_port);
    ASSERT_TRUE(socket.Open(ep, {}));
    const auto port = socket.local_port();
    ASSERT_NE(port, 0);
    const Clock::time_point t{};
    Association publisher{Role::Publish, ep, t};
    publisher.Receive(Bytes("HELLO_OK\n"), t);
    ASSERT_TRUE(publisher.CanSend(kVideo));
    ASSERT_TRUE(publisher.CanSendRtcp(kSr));
    for (const auto data : {std::span<const std::uint8_t>(kVideo), std::span<const std::uint8_t>(kSr)}) {
        ASSERT_EQ(socket.Send(data), IoResult::Ok);
        sockaddr_in from{};
        int len = sizeof(from);
        std::array<std::uint8_t, kDatagramLimit> buffer{};
        ASSERT_EQ(recvfrom(relay.socket, reinterpret_cast<char*>(buffer.data()), buffer.size(), 0,
                           reinterpret_cast<sockaddr*>(&from), &len), static_cast<int>(data.size()));
        EXPECT_EQ(ntohs(from.sin_port), port);
        EXPECT_TRUE(std::equal(data.begin(), data.end(), buffer.begin()));
    }
    sockaddr_in client = relay.address;
    client.sin_port = htons(port);
    ASSERT_EQ(relay.Send(kNack, client), static_cast<int>(kNack.size()));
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
    ASSERT_EQ(size, kNack.size());
    EXPECT_TRUE(std::equal(kNack.begin(), kNack.end(), buffer.begin()));
    EXPECT_EQ(publisher.Receive(std::span(buffer).first(size), t + 1ms), Incoming::Rtcp);
}
}  // namespace
