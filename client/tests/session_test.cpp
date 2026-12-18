#include "livemesh/session/session.hpp"
#include "livemesh/signaling/codec.hpp"
#include <gtest/gtest.h>

namespace {
using namespace std::chrono_literals;
using livemesh::client::v1::Envelope;
using livemesh::session::Session;
using livemesh::session::Time;

const Time start{};
Envelope Connected() {
    Envelope env;
    env.set_version(1);
    env.set_request_id("connect-1");
    env.set_session_id("session-A");
    env.mutable_connected()->set_heartbeat_interval_ms(5000);
    return env;
}

template <class F>
void Reject(F call, const std::string& code) {
    try {
        call();
        FAIL() << "expected " << code;
    } catch (const std::runtime_error& ex) {
        EXPECT_EQ(ex.what(), code);
    }
}

TEST(Session, LoginAC01) {
    Session client(start);
    Envelope req;
    ASSERT_TRUE(req.ParseFromString(client.Connect("local")));
    EXPECT_EQ(req.request_id(), "connect-1");
    EXPECT_EQ(req.connect().credential(), "local");
    EXPECT_TRUE(req.session_id().empty());
    EXPECT_EQ(req.room_id(), 0u);
    const auto result = client.Receive(Connected().SerializeAsString(), start);
    EXPECT_EQ(result.kind, livemesh::session::Kind::Connected);
    EXPECT_EQ(result.request, "connect-1");
}
TEST(Session, AuthDeadlineAC04) {
    Session client(start);
    EXPECT_TRUE(client.Poll(start + 4999ms).empty());
    EXPECT_EQ(client.Next(), start + 5s);
    Reject([&] { client.Poll(start + 5s); }, "AUTH_TIMEOUT");
}
TEST(Session, HeartbeatAC08) {
    Session client(start);
    client.Receive(Connected().SerializeAsString(), start);
    for (int n = 1; n <= 4; ++n) {
        const auto now = start + 5s * n;
        EXPECT_EQ(client.Next(), now);
        EXPECT_TRUE(client.Poll(now - 1ms).empty());
        Envelope req;
        ASSERT_TRUE(req.ParseFromString(client.Poll(now)));
        ASSERT_TRUE(req.has_ping());
        EXPECT_EQ(req.request_id(), "ping-" + std::to_string(n));
        EXPECT_EQ(req.session_id(), "session-A");
        EXPECT_EQ(req.room_id(), 0u);
        req.mutable_pong();
        const auto result = client.Receive(req.SerializeAsString(), now);
        EXPECT_EQ(result.kind, livemesh::session::Kind::Pong);
        EXPECT_EQ(result.request, req.request_id());
    }
}
TEST(Session, MismatchAC10) {
    Session client(start);
    auto reply = Connected();
    reply.set_request_id("other");
    Reject([&] { client.Receive(reply.SerializeAsString(), start); }, "CORRELATION_MISMATCH");
    client.Receive(Connected().SerializeAsString(), start);
    client.Poll(start + 5s);
    reply.mutable_pong();
    Reject([&] { client.Receive(reply.SerializeAsString(), start + 6s); }, "CORRELATION_MISMATCH");
    reply.set_request_id("ping-1");
    reply.set_session_id("other");
    Reject([&] { client.Receive(reply.SerializeAsString(), start + 6s); }, "CORRELATION_MISMATCH");
}
TEST(Session, SilenceAC11) {
    Session client(start);
    client.Receive(Connected().SerializeAsString(), start);
    client.Poll(start + 5s);
    client.Poll(start + 10s);
    EXPECT_TRUE(client.Poll(start + 14999ms).empty());
    Reject([&] { client.Poll(start + 15s); }, "HEARTBEAT_TIMEOUT");
}
TEST(Session, NoReplayAC11) {
    Session client(start);
    client.Receive(Connected().SerializeAsString(), start);
    Envelope request;
    ASSERT_TRUE(request.ParseFromString(client.Poll(start + 5s)));
    request.mutable_pong();
    client.Receive(request.SerializeAsString(), start + 14s);
    Reject([&] { client.Receive(request.SerializeAsString(), start + 14s); }, "CORRELATION_MISMATCH");
    EXPECT_FALSE(client.Poll(start + 15s).empty());
    Reject([&] { client.Poll(start + 29s); }, "HEARTBEAT_TIMEOUT");
}
}  // namespace
