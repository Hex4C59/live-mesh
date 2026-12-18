#include "livemesh/session/session.hpp"
#include "client/v1/signaling.pb.h"
#include <gtest/gtest.h>
#include <stdexcept>

namespace {
using namespace livemesh::session;
using namespace std::chrono_literals;
namespace pb = livemesh::client::v1;
using pb::Envelope;
const Time start{};

struct Room : testing::Test {
    Session state{start};
    Envelope reply;
    void SetUp() override {
        reply.set_version(1);
        reply.set_session_id("secret");
        reply.set_request_id("connect-1");
        reply.mutable_connected()->set_heartbeat_interval_ms(5000);
        state.Receive(reply.SerializeAsString(), start);
        reply.set_room_id(1001);
        reply.set_request_id("room-1");
        auto* j = reply.mutable_joined();
        j->set_room_title("晚间直播");
        j->set_self_user_id("B");
        auto* r = j->mutable_roster();
        r->set_revision(1);
        auto* m = r->add_members();
        m->set_user_id("B");
        m->set_role(pb::VIEWER);
        m->set_nickname("小林");
    }
    void Join(Time now = start) {
        Envelope e;
        ASSERT_TRUE(e.ParseFromString(state.Issue({Action::Join, 1001, "小林"}, now)));
        ASSERT_TRUE(e.has_join_room());
        EXPECT_EQ(e.session_id(), "secret");
        EXPECT_EQ(e.room_id(), 1001u);
        EXPECT_EQ(e.request_id(), "room-1");
        EXPECT_EQ(e.join_room().nickname(), "小林");
    }
    Envelope Push(std::uint64_t revision) {
        Envelope e = reply;
        e.set_request_id("room-event-" + std::to_string(revision));
        auto* roster = e.mutable_room_snapshot()->mutable_roster();
        *roster = reply.joined().roster();
        roster->set_revision(revision);
        return e;
    }
    template <class F>
    void Reject(F f, const std::string& error) {
        try {
            f();
            FAIL() << "no failure";
        } catch (const std::runtime_error& ex) {
            EXPECT_EQ(ex.what(), error);
        }
    }
};
TEST_F(Room, FirstViewerAC01) {
    Join();
    auto result = state.Receive(reply.SerializeAsString(), start);
    ASSERT_EQ(result.kind, Kind::Joined);
    EXPECT_EQ(result.view.self, "B");
    EXPECT_EQ(result.view.revision, 1u);
    EXPECT_EQ(result.view.title, "晚间直播");
    ASSERT_EQ(result.view.members.size(), 1u);
    EXPECT_FALSE(result.view.members.front().host);
}
TEST_F(Room, WrongReplyAC14) {
    Join();
    for (int i = 0; i < 4; i++) {
        auto e = reply;
        if (i == 0) e.set_room_id(1002);
        if (i == 1) e.set_session_id("other");
        if (i == 2) e.set_request_id("other");
        if (i == 3) e.mutable_left();
        Reject([&] { state.Receive(e.SerializeAsString(), start); }, "CORRELATION_MISMATCH");
    }
}
TEST_F(Room, SnapshotsAC14AC15AC20) {
    Join();
    state.Receive(reply.SerializeAsString(), start);
    auto leave = state.Issue({Action::Leave, 1001}, start);
    auto newer = Push(3);
    EXPECT_EQ(state.Receive(newer.SerializeAsString(), start).kind, Kind::Snapshot);
    EXPECT_EQ(state.Receive(newer.SerializeAsString(), start).kind, Kind::Ignored);
    EXPECT_EQ(state.Receive(Push(2).SerializeAsString(), start).kind, Kind::Ignored);
    auto invalid = Push(4);
    invalid.mutable_room_snapshot()->mutable_roster()->mutable_members(0)->set_user_id("A");
    Reject([&] { state.Receive(invalid.SerializeAsString(), start); }, "INVALID_ENVELOPE");
    Envelope e;
    ASSERT_TRUE(e.ParseFromString(leave));
    ASSERT_TRUE(e.has_leave_room());
    e.mutable_left()->set_revision(4);
    EXPECT_EQ(state.Receive(e.SerializeAsString(), start).kind, Kind::Left);
    EXPECT_EQ(state.Receive(Push(5).SerializeAsString(), start).kind, Kind::Ignored);
}
TEST_F(Room, HeartbeatInterleavingAC15) {
    for (bool first : {false, true}) {
        Session client(start);
        auto connect = reply;
        connect.set_room_id(0);
        connect.set_request_id("connect-1");
        connect.mutable_connected()->set_heartbeat_interval_ms(5000);
        client.Receive(connect.SerializeAsString(), start);
        auto now = start + 5s;
        Envelope pong;
        ASSERT_TRUE(pong.ParseFromString(client.Poll(now)));
        pong.mutable_pong();
        client.Issue({Action::Join, 1001}, now);
        auto one = client.Receive((first ? pong : reply).SerializeAsString(), now);
        auto two = client.Receive((first ? reply : pong).SerializeAsString(), now);
        EXPECT_EQ(one.kind, first ? Kind::Pong : Kind::Joined);
        EXPECT_EQ(two.kind, first ? Kind::Joined : Kind::Pong);
        EXPECT_FALSE(client.Busy());
    }
}
TEST_F(Room, NoRoomKeepaliveAC12) {
    Join();
    state.Receive(reply.SerializeAsString(), start);
    state.Poll(start + 5s);
    state.Poll(start + 10s);
    state.Receive(Push(2).SerializeAsString(), start + 14s);
    Reject([&] { state.Poll(start + 15s); }, "HEARTBEAT_TIMEOUT");
}
TEST_F(Room, DeadlineAC19) {
    Join(start + 1s);
    EXPECT_TRUE(state.Busy());
    EXPECT_TRUE(state.Issue({Action::Join, 1001}, start + 2s).empty());
    Envelope pong;
    ASSERT_TRUE(pong.ParseFromString(state.Poll(start + 5s)));
    pong.mutable_pong();
    state.Receive(pong.SerializeAsString(), start + 5999ms);
    EXPECT_EQ(state.Next(), start + 6s);
    Reject([&] { state.Poll(start + 6s); }, "ROOM_REQUEST_TIMEOUT");
}
TEST_F(Room, RejectionAC18) {
    Join();
    auto error = reply;
    error.clear_room_id();
    error.clear_session_id();
    error.mutable_error()->set_code("ROOM_BUSY");
    auto event = state.Receive(error.SerializeAsString(), start);
    EXPECT_EQ(event.kind, Kind::Rejected);
    EXPECT_EQ(event.error, "ROOM_BUSY");
    EXPECT_TRUE(state.Connected());
    EXPECT_FALSE(state.Busy());
    EXPECT_FALSE(state.Issue({Action::Join, 1001}, start + 1ms).empty());
}
}  // namespace
