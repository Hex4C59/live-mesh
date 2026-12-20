#include "livemesh/session/session.hpp"
#include "livemesh/session/client.hpp"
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
    env.mutable_connected()->set_resume_credential(std::string(32, 'x'));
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

TEST(Session, ReconnectBudgetAC24) {
    using livemesh::session::ReconnectBudget;
    ReconnectBudget retries(start);
    EXPECT_EQ(retries.Next(start,0ms),start+250ms);
    EXPECT_EQ(retries.Next(start+1s,250ms),start+2250ms);
    EXPECT_EQ(retries.Next(start+3s,1ms),start+5001ms);
    Reject([&]{retries.Next(start+6s,0ms);},"REAUTH_REQUIRED");
    ReconnectBudget late(start);
    EXPECT_EQ(late.Next(start+19999ms,0ms),start+20s);
    Reject([&]{late.Next(start+20s,0ms);},"REAUTH_REQUIRED");
}

TEST(Session, RecoveryLoginDeadlineAC24) {
    Session s(start);
    s.Receive(Connected().SerializeAsString(),start);
    s.BeginResume(start+15s);
    EXPECT_EQ(s.Next(),start+20s);
    Reject([&]{s.Poll(start+20s);},"AUTH_TIMEOUT");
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
TEST(Session, HeartbeatTimingAC20) {
    Session client(start);
    client.Receive(Connected().SerializeAsString(), start);
    Envelope req;
    ASSERT_TRUE(req.ParseFromString(client.Poll(start + 5s)));
    req.mutable_pong();
    const auto pong = client.Receive(req.SerializeAsString(), start + 5s + 1234us);
    EXPECT_EQ(pong.round_trip, 1234us);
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

using livemesh::session::Action;
using livemesh::session::Kind;

Envelope QueryReply(Session& s, Time now = start) {
    Envelope e;
    EXPECT_TRUE(e.ParseFromString(s.Issue({Action::GetRoom, 1001}, now)));
    EXPECT_TRUE(e.has_get_room());
    EXPECT_EQ(e.session_id(), "session-A");
    EXPECT_EQ(e.room_id(), 1001u);
    auto* p = e.mutable_room_profile();
    p->set_owner_id("A");
    p->set_room_title("周末直播");
    p->set_profile_version(9007199254740993LL);
    return e;
}

TEST(Session, ProfileQueryAC01AC04AC05) {
    Session s(start);
    s.Receive(Connected().SerializeAsString(), start);
    auto e = QueryReply(s);
    auto ok = s.Receive(e.SerializeAsString() + std::string("\xa0\x06\x07", 3), start);
    EXPECT_EQ(ok.kind, Kind::Profile);
    EXPECT_EQ(ok.profile.version, 9007199254740993LL);
    EXPECT_EQ(ok.profile.title, "周末直播");
    for (int i = 0; i < 10; ++i) {
        Session client(start);
        client.Receive(Connected().SerializeAsString(), start);
        auto bad = QueryReply(client);
        switch (i) {
            case 0:
                bad.set_request_id("profile-2");
                break;
            case 1:
                bad.set_room_id(1002);
                break;
            case 2:
                bad.set_session_id("other");
                break;
            case 3:
                bad.mutable_room_profile()->set_profile_version(0);
                break;
            case 4:
                bad.mutable_room_profile()->set_owner_id("B");
                break;
            case 5:
                bad.mutable_room_profile()->set_room_title("　 ");
                break;
            case 6:
                bad.mutable_room_profile()->set_room_title("x\n");
                break;
            case 7:
                bad.mutable_room_profile()->set_room_title(std::string(129, 'z'));
                break;
            case 8:
                bad.clear_room_id();
                bad.clear_session_id();
                bad.mutable_error()->set_code("UNTRUSTED");
                break;
            case 9:
                bad.mutable_room_profile()->set_room_title("a\u2028b");
                break;
        }
        Reject([&] { client.Receive(bad.SerializeAsString(), start); },
               i < 3 ? "CORRELATION_MISMATCH" : "INVALID_ENVELOPE");
    }
}
TEST(Session, QueryDoesNotBlockAC06) {
    Session s(start);
    s.Receive(Connected().SerializeAsString(), start);
    auto old = QueryReply(s);
    EXPECT_TRUE(s.Issue({Action::GetRoom, 1001}, start).empty());
    EXPECT_FALSE(s.Busy());
    EXPECT_FALSE(s.ExpireQuery(start + 4999ms));
    EXPECT_TRUE(s.ExpireQuery(start + 5s));
    EXPECT_FALSE(s.ExpireQuery(start + 5s));
    auto next = QueryReply(s, start + 5s);
    Envelope ping;
    ASSERT_TRUE(ping.ParseFromString(s.Poll(start + 5s)));
    ping.mutable_pong();
    EXPECT_EQ(s.Receive(ping.SerializeAsString(), start + 5s).kind, Kind::Pong);
    EXPECT_EQ(s.Receive(old.SerializeAsString(), start + 5s).kind, Kind::Ignored);
    EXPECT_EQ(s.Receive(next.SerializeAsString(), start + 5s).kind, Kind::Profile);
}
} // namespace
