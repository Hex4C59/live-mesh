#include "livemesh/session/session.hpp"
#include "client/v1/signaling.pb.h"
#include <gtest/gtest.h>
#include <stdexcept>
namespace {
using namespace livemesh::session;
namespace pb = livemesh::client::v1;
using namespace std::chrono_literals;
using pb::Envelope;
constexpr Time base{};
Envelope frame(std::string id = "push") {
    Envelope e;
    e.set_version(1);
    e.set_request_id(id);
    e.set_session_id("s");
    e.set_room_id(1001);
    return e;
}
pb::MicStatus status(pb::MicState phase, int revision) {
    pb::MicStatus m;
    m.set_application_id("Q1");
    m.set_live_id("L1");
    m.set_user_id("B");
    m.set_revision(revision);
    m.set_state(phase);
    if (phase == pb::MIC_ENDED) m.set_reason("REMOVED");
    return m;
}
Envelope update(pb::MicState phase, int rev) {
    auto e = frame();
    auto* u = e.mutable_mic_updated();
    u->set_joined_revision(2);
    *u->mutable_status() = status(phase, rev);
    if (phase == pb::MIC_ACTIVE) u->set_access("guest-secret");
    return e;
}
Envelope seat(int rev, std::string user) {
    auto e = frame();
    auto* m = e.mutable_mic_changed();
    m->set_seat(1);
    m->set_live_id("L1");
    m->set_revision(rev);
    m->set_user_id(user);
    return e;
}
struct MicTest : testing::Test {
    Session s{base};
    std::uint64_t public_seq = 0;
    Event receive(Envelope e, Time now = base) {
        if (e.has_joined() || e.has_room_snapshot() || e.has_live_snapshot() || e.has_mic_changed())
            e.set_event_seq(public_seq + 1);
        auto event = s.Receive(e.SerializeAsString(), now);
        if (e.event_seq()) ++public_seq;
        return event;
    }
    Event enter(bool host = false, bool occupied = false) {
        auto hello = frame("connect-1");
        hello.clear_room_id();
        hello.mutable_connected()->set_heartbeat_interval_ms(5000);
        hello.mutable_connected()->set_resume_credential(std::string(32, 'x'));
        receive(hello);
        s.Issue({Action::Join, 1001}, base);
        auto e = frame("room-1");
        auto* j = e.mutable_joined();
        j->set_self_user_id(host ? "A" : "B");
        j->set_room_title("room");
        j->mutable_roster()->set_revision(2);
        for (auto user : {"A", "B"}) {
            auto* m = j->mutable_roster()->add_members();
            m->set_user_id(user);
            m->set_role(*user == 'A' ? pb::HOST : pb::VIEWER);
        }
        j->set_like_total(0);
        auto* l = j->mutable_live();
        l->set_live_id("L1");
        l->set_phase(pb::LIVE);
        l->set_revision(2);
        *j->mutable_mic() = seat(occupied ? 2 : 1, occupied ? "B" : "").mic_changed();
        auto result = receive(e);
        if (!host) {
            auto w = frame();
            auto* c = w.mutable_watch_changed();
            c->set_joined_revision(2);
            auto* x = c->mutable_status();
            x->set_generation(1);
            x->set_watch_id("W1");
            x->set_live_id("L1");
            x->set_state(pb::WATCH_REQUESTING);
            x->set_revision(1);
            receive(w);
            x->set_state(pb::WATCH_GRANTED);
            x->set_revision(2);
            c->set_access("watch-secret");
            receive(w);
        }
        return result;
    }
    Envelope issue(Action action, std::string id = "Q1", std::string live = "L1") {
        Envelope e;
        EXPECT_TRUE(e.ParseFromString(s.Issue({action, 0, {}, id, live}, base)));
        return e;
    }
    void apply() {
        auto cmd = issue(Action::MicApply, "");
        EXPECT_EQ(cmd.apply_mic().live_id(), "L1");
        auto reply = frame(cmd.request_id());
        *reply.mutable_mic_status() = status(pb::MIC_WAITING, 1);
        EXPECT_EQ(receive(reply).kind, Kind::Mic);
        EXPECT_FALSE(s.Busy());
    }
};
TEST_F(MicTest, CommandsAC01AC09AC15AC20) {
    enter();
    apply();
    auto query = issue(Action::MicQuery, "Q1", "");
    EXPECT_EQ(query.mic_query().application_id(), "Q1");
    auto reservation = update(pb::MIC_RESERVED, 2);
    EXPECT_EQ(receive(reservation).mic.state, "RESERVED");
    EXPECT_TRUE(s.Busy());
    EXPECT_EQ(receive(reservation).kind, Kind::Ignored);
    auto reply = frame(query.request_id());
    *reply.mutable_mic_status() = status(pb::MIC_WAITING, 1);
    EXPECT_EQ(receive(reply).mic.state, "WAITING");
    EXPECT_EQ(receive(update(pb::MIC_ACTIVE, 3)).mic.state, "ACTIVE");
    auto leave = issue(Action::MicLeave);
    EXPECT_EQ(leave.leave_mic().application_id(), "Q1");
}
TEST_F(MicTest, DecisionAC06) {
    enter(true);
    auto e = frame();
    auto* q = e.mutable_mic_requested();
    q->set_joined_revision(2);
    *q->mutable_status() = status(pb::MIC_WAITING, 1);
    EXPECT_EQ(receive(e).kind, Kind::Mic);
    EXPECT_EQ(receive(e).kind, Kind::Ignored);
    auto req = issue(Action::MicReject);
    EXPECT_EQ(req.decide_mic().decision(), pb::MIC_REJECT);
    auto reply = frame(req.request_id());
    *reply.mutable_mic_status() = status(pb::MIC_ENDED, 2);
    reply.mutable_mic_status()->set_reason("REJECTED");
    EXPECT_EQ(receive(reply).mic.reason, "REJECTED");
    EXPECT_EQ(issue(Action::MicApprove).decide_mic().decision(), pb::MIC_APPROVE);
}
TEST_F(MicTest, SeatAC17AC21) {
    EXPECT_EQ(enter(true, true).view.seat.user, "B");
    auto managed = update(pb::MIC_ACTIVE, 3);
    managed.mutable_mic_updated()->clear_access();
    EXPECT_EQ(receive(managed).mic.id, "Q1");
    EXPECT_EQ(receive(seat(3, "")).kind, Kind::Seat);
    EXPECT_EQ(receive(seat(2, "B")).kind, Kind::Ignored);
    auto stale = seat(6, "B");
    stale.mutable_mic_changed()->set_live_id("old");
    EXPECT_EQ(receive(stale).kind, Kind::Ignored);
    s.Issue({Action::Leave, 1001}, base);
    auto left = frame("room-2");
    left.mutable_left()->set_revision(3);
    receive(left);
    EXPECT_EQ(receive(seat(4, "B")).kind, Kind::Ignored);
}
TEST_F(MicTest, InvalidAC23AC26) {
    enter();
    apply();
    receive(update(pb::MIC_RESERVED, 2));
    for (int i = 0; i < 7; i++) {
        auto e = update(pb::MIC_ACTIVE, 3);
        auto* u = e.mutable_mic_updated();
        switch (i) {
            case 0:
                u->clear_access();
                break;
            case 1:
                u->mutable_status()->set_application_id("Q2");
                break;
            case 2:
                u->mutable_status()->set_user_id("C");
                break;
            case 3:
                e.set_room_id(1002);
                break;
            case 4:
                e.set_session_id("other");
                break;
            case 5:
                u->set_joined_revision(1);
                EXPECT_EQ(receive(e).kind, Kind::Ignored);
                continue;
            case 6:
                u->mutable_status()->set_live_id("old");
                EXPECT_EQ(receive(e).kind, Kind::Ignored);
                continue;
        }
        EXPECT_THROW(receive(e), std::runtime_error);
    }
    EXPECT_EQ(receive(update(pb::MIC_ACTIVE, 3)).kind, Kind::Mic);
    EXPECT_EQ(receive(update(pb::MIC_ENDED, 4)).kind, Kind::Mic);
    EXPECT_EQ(receive(update(pb::MIC_ACTIVE, 3)).kind, Kind::Ignored);
}
TEST_F(MicTest, TimeoutAC26AC30) {
    enter();
    auto cmd = issue(Action::MicQuery, "Q1", "");
    auto e = frame("wrong");
    *e.mutable_mic_status() = status(pb::MIC_WAITING, 1);
    EXPECT_THROW(receive(e), std::runtime_error);
    e.set_request_id(cmd.request_id());
    e.mutable_mic_status()->set_application_id("Q2");
    EXPECT_THROW(receive(e), std::runtime_error);
    EXPECT_EQ(receive(seat(2, "B"), base + 4s).kind, Kind::Seat);
    EXPECT_THROW(s.Poll(base + 5s), std::runtime_error);
}
TEST_F(MicTest, NoHeartbeatAC24AC30) {
    enter();
    receive(seat(2, "B"), base + 14s);
    EXPECT_THROW(s.Poll(base + 15s), std::runtime_error);
}
TEST_F(MicTest, InvalidPublicOrPrivateAC21AC23AC26) {
    enter();
    apply();
    auto e = update(pb::MIC_ENDED, 2);
    e.mutable_mic_updated()->mutable_status()->set_reason("unexpected-payload");
    EXPECT_THROW(receive(e), std::runtime_error);
    EXPECT_THROW(receive(seat(2, "A")), std::runtime_error);
    EXPECT_THROW(receive(seat(2, "outsider")), std::runtime_error);
}
TEST_F(MicTest, HostMustNotReceiveAccessAC23) {
    enter(true, true);
    EXPECT_THROW(receive(update(pb::MIC_ACTIVE, 3)), std::runtime_error);
}

TEST_F(MicTest, HostSubscribeAccessAC149AC152) {
    enter(true, true);
    auto legal = update(pb::MIC_ACTIVE, 3);
    legal.mutable_mic_updated()->clear_access();
    legal.mutable_mic_updated()->set_subscribe_access("host-subscribe-secret");
    auto ev = receive(legal);
    EXPECT_EQ(ev.kind, Kind::Mic);
    EXPECT_EQ(ev.mic.state, "ACTIVE");
    EXPECT_EQ(ev.mic.subscribe_access, "host-subscribe-secret");
    EXPECT_TRUE(ev.mic.access.empty());
    EXPECT_EQ(ev.mic.user, "B");

    // Late or non-ACTIVE updates never carry the private subscribe access.
    auto ended = update(pb::MIC_ENDED, 4);
    ended.mutable_mic_updated()->set_subscribe_access("host-subscribe-secret");
    EXPECT_THROW(receive(ended), std::runtime_error);
    auto wrong_seat = update(pb::MIC_ACTIVE, 4);
    wrong_seat.mutable_mic_updated()->clear_access();
    wrong_seat.mutable_mic_updated()->mutable_status()->set_user_id("C");
    wrong_seat.mutable_mic_updated()->set_subscribe_access("host-subscribe-secret");
    EXPECT_THROW(receive(wrong_seat), std::runtime_error);
    EXPECT_EQ(receive(legal).kind, Kind::Ignored);
    auto query = issue(Action::MicQuery, "Q1", "");
    auto reply = frame(query.request_id());
    *reply.mutable_mic_status() = status(pb::MIC_ACTIVE, 3);
    auto history = receive(reply);
    EXPECT_EQ(history.mic.id, "Q1");
    EXPECT_TRUE(history.mic.access.empty());
    EXPECT_TRUE(history.mic.subscribe_access.empty());
    receive(seat(3, ""));
    EXPECT_EQ(receive(update(pb::MIC_ENDED, 4)).mic.state, "ENDED");
    auto stale = receive(legal);
    EXPECT_EQ(stale.kind, Kind::Ignored);
    EXPECT_TRUE(stale.mic.subscribe_access.empty());
}

TEST_F(MicTest, HostSubscriptionFollowsApprovedSeatAC152) {
    enter(true);
    auto requested = frame();
    auto* q = requested.mutable_mic_requested();
    q->set_joined_revision(2);
    *q->mutable_status() = status(pb::MIC_WAITING, 1);
    ASSERT_EQ(receive(requested).kind, Kind::Mic);
    auto approval = issue(Action::MicApprove);
    auto reserved = frame(approval.request_id());
    *reserved.mutable_mic_status() = status(pb::MIC_RESERVED, 2);
    ASSERT_EQ(receive(reserved).mic.state, "RESERVED");
    auto grant = update(pb::MIC_ACTIVE, 3);
    grant.mutable_mic_updated()->clear_access();
    grant.mutable_mic_updated()->set_subscribe_access("host-only");
    EXPECT_THROW(receive(grant), std::runtime_error); // no matching seat yet
    ASSERT_EQ(receive(seat(2, "B")).kind, Kind::Seat);
    auto stale = grant;
    stale.mutable_mic_updated()->set_joined_revision(1);
    EXPECT_EQ(receive(stale).kind, Kind::Ignored);
    auto active = receive(grant);
    EXPECT_EQ(active.mic.subscribe_access, "host-only");
    EXPECT_TRUE(active.mic.access.empty());
    EXPECT_EQ(receive(grant).kind, Kind::Ignored);
}

TEST_F(MicTest, ViewerMustNotReceiveSubscribeAccessAC152) {
    enter();
    apply();
    receive(update(pb::MIC_RESERVED, 2));
    auto bad = update(pb::MIC_ACTIVE, 3);
    bad.mutable_mic_updated()->set_subscribe_access("host-subscribe-secret");
    EXPECT_THROW(receive(bad), std::runtime_error);
    bad.mutable_mic_updated()->clear_access();
    EXPECT_THROW(receive(bad), std::runtime_error);
    auto good = update(pb::MIC_ACTIVE, 3);
    auto grant = receive(good);
    EXPECT_EQ(grant.mic.access, "guest-secret");
    EXPECT_TRUE(grant.mic.subscribe_access.empty());
    auto duplicate = receive(good);
    EXPECT_EQ(duplicate.kind, Kind::Ignored);
    EXPECT_TRUE(duplicate.mic.access.empty());
}

TEST_F(MicTest, StaleCommandAC26) {
    enter();
    auto cmd = issue(Action::MicApply, "", "old");
    auto e = frame(cmd.request_id());
    *e.mutable_mic_status() = status(pb::MIC_WAITING, 1);
    e.mutable_mic_status()->set_live_id("old");
    EXPECT_THROW(receive(e), std::runtime_error);
    EXPECT_TRUE(s.Busy());
}
TEST_F(MicTest, ReceiptOwnerAC26) {
    enter(true);
    auto cmd = issue(Action::MicApprove);
    auto e = frame(cmd.request_id());
    *e.mutable_mic_status() = status(pb::MIC_RESERVED, 2);
    e.mutable_mic_status()->set_user_id("A");
    EXPECT_THROW(receive(e), std::runtime_error);
    EXPECT_TRUE(s.Busy());
}
}  // namespace
