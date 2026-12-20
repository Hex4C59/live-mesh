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
        reply.mutable_connected()->set_resume_credential(std::string(32, 'x'));
        state.Receive(reply.SerializeAsString(), start);
        reply.set_room_id(1001);
        reply.set_request_id("room-1");
        reply.set_event_seq(1);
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
        e.set_event_seq(revision);
        auto* roster = e.mutable_room_snapshot()->mutable_roster();
        *roster = reply.joined().roster();
        roster->set_revision(revision);
        return e;
    }
    template <class F> void Reject(F f, const std::string& error) {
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
TEST_F(Room, RecoveryPublicSequenceAC32AC40) {
    Join();
    auto missing = reply;
    missing.clear_event_seq();
    Reject([&] { state.Receive(missing.SerializeAsString(), start); }, "INVALID_ENVELOPE");
    reply.set_event_seq(40);
    state.Receive(reply.SerializeAsString(), start);
    auto push = Push(2);
    push.set_event_seq(41);
    EXPECT_EQ(state.Receive(push.SerializeAsString(), start).kind, Kind::Snapshot);
    EXPECT_EQ(state.Receive(push.SerializeAsString(), start).kind, Kind::Ignored);
    push.mutable_room_snapshot()->mutable_roster()->set_revision(3);
    Reject([&] { state.Receive(push.SerializeAsString(), start); }, "INVALID_ENVELOPE");
    push.set_event_seq(43);
    EXPECT_EQ(state.Receive(push.SerializeAsString(), start).kind, Kind::Ignored);
    EXPECT_TRUE(state.Issue({Action::Leave, 1001}, start).empty());
    Envelope refresh;
    ASSERT_TRUE(refresh.ParseFromString(state.Control(start)));
    EXPECT_TRUE(refresh.has_join_room());
    EXPECT_FALSE(refresh.join_room().recover());
    EXPECT_TRUE(state.Control(start).empty());
    reply.set_request_id(refresh.request_id());
    reply.set_event_seq(44);
    reply.mutable_joined()->mutable_roster()->set_revision(4);
    EXPECT_EQ(state.Receive(reply.SerializeAsString(), start).recovery, "SNAPSHOT seq=44");
    ASSERT_TRUE(refresh.ParseFromString(state.Control(start)));
    EXPECT_EQ(refresh.ack_events().event_seq(), 44u);
    EXPECT_EQ(refresh.ack_events().joined_revision(), 1u);
}
TEST_F(Room, ResumeReplayAC23AC26AC29AC31AC32AC33AC39) {
    Join();
    reply.set_event_seq(40);
    auto* joined = reply.mutable_joined();
    auto* live = joined->mutable_live();
    live->set_phase(pb::LIVE);
    live->set_revision(2);
    live->set_live_id("L1");
    joined->set_like_total(5);
    auto* seat = joined->mutable_mic();
    seat->set_live_id("L1");
    seat->set_revision(1);
    seat->set_seat(1);
    state.Receive(reply.SerializeAsString(), start);
    Envelope m;
    ASSERT_TRUE(m.ParseFromString(state.Control(start)));
    ASSERT_EQ(m.ack_events().event_seq(), 40u);
    state.Issue({Action::MicApply, 0, {}, "", "L1"}, start);
    EXPECT_TRUE(state.Uncertain());
    ASSERT_TRUE(m.ParseFromString(state.BeginResume(start)));
    EXPECT_EQ(m.resume().previous_session_id(), "secret");
    EXPECT_EQ(m.resume().cursor().event_seq(), 40u);
    EXPECT_EQ(m.resume().cursor().joined_revision(), 1u);
    EXPECT_TRUE(m.session_id().empty());
    EXPECT_FALSE(state.Busy());
    EXPECT_FALSE(state.Uncertain());
    EXPECT_FALSE(state.Connected());
    m.set_session_id("new");
    m.mutable_resumed()->set_heartbeat_interval_ms(5000);
    m.mutable_resumed()->set_resume_credential(std::string(32, 'y'));
    EXPECT_EQ(state.Receive(m.SerializeAsString(), start).kind, Kind::Resumed);
    EXPECT_TRUE(state.Issue({Action::GetRoom, 1001}, start).empty());
    ASSERT_TRUE(m.ParseFromString(state.Control(start)));
    EXPECT_TRUE(m.join_room().recover());
    EXPECT_EQ(m.join_room().nickname(), "小林");
    EXPECT_EQ(m.request_id(), "room-2");
    EXPECT_TRUE(state.Control(start).empty());
    reply.set_session_id("new");
    reply.set_request_id(m.request_id());
    reply.set_event_seq(42);
    joined->mutable_roster()->set_revision(3);
    joined->set_like_total(9);
    auto* p = joined->mutable_protection();
    p->set_joined_revision(3);
    p->set_live_id("L1");
    p->set_revision(1);
    p->set_level(2);
    auto* r = joined->mutable_recovery();
    r->set_mode(pb::Recovery::REPLAY);
    auto* first = r->mutable_batch()->add_events();
    first->set_event_seq(41);
    first->mutable_room()->mutable_roster()->set_revision(2);
    auto* last = r->mutable_batch()->add_events();
    last->set_event_seq(42);
    *last->mutable_room()->mutable_roster() = joined->roster();
    for (int i = 0; i < 5; ++i) {
        auto broken = reply;
        auto* history = broken.mutable_joined()->mutable_recovery()->mutable_batch();
        if (i == 0) history->mutable_events(1)->set_event_seq(41);
        if (i == 1) history->mutable_events(0)->set_event_seq(39);
        if (i == 2) history->mutable_events(0)->clear_change();
        if (i == 3) history->mutable_events(1)->mutable_room()->mutable_roster()->set_revision(8);
        if (i == 4) broken.mutable_joined()->mutable_live()->set_live_id("L2");
        Reject([&] { state.Receive(broken.SerializeAsString(), start); }, "INVALID_ENVELOPE");
        EXPECT_TRUE(state.Control(start).empty());
    }
    auto event = state.Receive(reply.SerializeAsString(), start);
    EXPECT_EQ(event.recovery, "REPLAY from=41 to=42 count=2");
    EXPECT_EQ(event.view.like_total, 9u);
    EXPECT_EQ(event.level, 2u);
    EXPECT_EQ(state.Receive(reply.SerializeAsString(), start).kind, Kind::Ignored);
    ASSERT_TRUE(m.ParseFromString(state.Control(start)));
    EXPECT_EQ(m.ack_events().joined_revision(), 3u);
    EXPECT_EQ(m.ack_events().event_seq(), 42u);
    EXPECT_TRUE(state.Control(start).empty());
    Envelope old;
    old.set_version(1);
    old.set_session_id("new");
    old.set_room_id(1001);
    old.set_request_id("degradation-1");
    *old.mutable_degradation_changed() = joined->protection();
    EXPECT_EQ(state.Receive(old.SerializeAsString(), start).kind, Kind::Ignored);
    old.set_request_id("likes-9");
    auto* batch = old.mutable_interaction_batch();
    batch->set_batch_id(9);
    batch->set_live_id("L1");
    batch->set_joined_revision(1);
    batch->mutable_likes()->set_delta(1);
    batch->mutable_likes()->set_total(20);
    EXPECT_EQ(state.Receive(old.SerializeAsString(), start).kind, Kind::Ignored);
}

TEST_F(Room, LeaveIntentAC27AC28) {
    Join();
    state.Receive(reply.SerializeAsString(), start);
    state.Issue({Action::Leave, 1001}, start);
    Envelope m;
    ASSERT_TRUE(m.ParseFromString(state.BeginResume(start)));
    EXPECT_FALSE(m.resume().has_cursor());
    m.mutable_resumed()->set_heartbeat_interval_ms(5000);
    m.mutable_resumed()->set_resume_credential(std::string(32, 'y'));
    m.set_session_id("secret");
    Reject([&] { state.Receive(m.SerializeAsString(), start); }, "CORRELATION_MISMATCH");
    m.set_session_id("new");
    EXPECT_EQ(state.Receive(m.SerializeAsString(), start).kind, Kind::Resumed);
    EXPECT_TRUE(state.Control(start).empty());
    EXPECT_FALSE(state.Recovering());
}

TEST_F(Room, GapDuringLeaveNeverRejoinsAC27AC32) {
    Join();
    state.Receive(reply.SerializeAsString(), start);
    state.Control(start);
    state.Issue({Action::Leave, 1001}, start);
    auto future = Push(3);
    EXPECT_EQ(state.Receive(future.SerializeAsString(), start).kind, Kind::Ignored);
    EXPECT_TRUE(state.Control(start).empty());
}
TEST_F(Room, RecoveryDeniedOrInterruptedAC27AC28) {
    for (int path = 0; path < 3; ++path) {
        Session s(start);
        Envelope m;
        m.set_version(1);
        m.set_request_id("connect-1");
        m.set_session_id("secret");
        m.mutable_connected()->set_heartbeat_interval_ms(5000);
        m.mutable_connected()->set_resume_credential(std::string(32, 'x'));
        s.Receive(m.SerializeAsString(), start);
        s.Issue({Action::Join, 1001}, start);
        if (path != 0) s.Receive(reply.SerializeAsString(), start);
        ASSERT_TRUE(m.ParseFromString(s.BeginResume(start)));
        EXPECT_EQ(m.resume().has_cursor(), path != 0);
        m.set_session_id("new");
        m.mutable_resumed()->set_heartbeat_interval_ms(5000);
        m.mutable_resumed()->set_resume_credential(std::string(32, 'y'));
        s.Receive(m.SerializeAsString(), start);
        if (path == 0) {
            EXPECT_TRUE(s.Control(start).empty());
        } else {
            ASSERT_TRUE(m.ParseFromString(s.Control(start)));
            ASSERT_TRUE(m.join_room().recover());
            if (path == 1) {
                m.clear_session_id();
                m.clear_room_id();
                m.mutable_error()->set_code("ROOM_BUSY");
                m.mutable_error()->set_retry_after_ms(200);
                EXPECT_EQ(s.Receive(m.SerializeAsString(), start).retry_after_ms, 200u);
                EXPECT_TRUE(s.Connected());
                EXPECT_FALSE(s.Recovering());
                EXPECT_TRUE(s.Control(start).empty());
                EXPECT_FALSE(s.Issue({Action::Join, 1001}, start).empty());
            } else {
                ASSERT_TRUE(m.ParseFromString(s.BeginResume(start)));
                EXPECT_FALSE(m.resume().has_cursor());
            }
        }
    }
}
TEST_F(Room, WrongReplyAC14) {
    Join();
    for (int i = 0; i < 4; i++) {
        auto e = reply;
        if (i == 0) e.set_room_id(1002);
        if (i == 1) e.set_session_id("other");
        if (i == 2) e.set_request_id("other");
        if (i == 3) {
            e.mutable_left();
            e.clear_event_seq();
        }
        Reject([&] { state.Receive(e.SerializeAsString(), start); }, "CORRELATION_MISMATCH");
    }
}
TEST_F(Room, SnapshotsAC14AC15AC20) {
    Join();
    state.Receive(reply.SerializeAsString(), start);
    auto leave = state.Issue({Action::Leave, 1001}, start);
    auto newer = Push(3);
    newer.set_event_seq(2);
    EXPECT_EQ(state.Receive(newer.SerializeAsString(), start).kind, Kind::Snapshot);
    EXPECT_EQ(state.Receive(newer.SerializeAsString(), start).kind, Kind::Ignored);
    auto older = Push(2);
    older.set_event_seq(1);
    EXPECT_EQ(state.Receive(older.SerializeAsString(), start).kind, Kind::Ignored);
    auto invalid = Push(4);
    invalid.set_event_seq(3);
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
        connect.clear_event_seq();
        connect.set_request_id("connect-1");
        connect.mutable_connected()->set_heartbeat_interval_ms(5000);
        connect.mutable_connected()->set_resume_credential(std::string(32, 'x'));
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
    error.clear_event_seq();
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
} // namespace
