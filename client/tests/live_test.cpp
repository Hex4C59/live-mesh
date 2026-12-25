#include "livemesh/session/session.hpp"
#include "livemesh/signaling/codec.hpp"
#include "client/v1/signaling.pb.h"

#include <gtest/gtest.h>
#include <stdexcept>

namespace {
using namespace livemesh::session;
using namespace std::chrono_literals;
namespace pb = livemesh::client::v1;
using pb::Envelope;
constexpr Time base{};

Envelope Message(std::string id) {
    Envelope e;
    e.set_version(1);
    e.set_session_id("session");
    e.set_room_id(1001);
    e.set_request_id(std::move(id));
    return e;
}
Envelope Snapshot(std::uint64_t revision = 1, pb::LivePhase phase = pb::PREPARING, std::string id = "L1") {
    auto e = Message("live-event-" + std::to_string(revision));
    e.set_event_seq(revision);
    auto* live = e.mutable_live_snapshot();
    live->set_revision(revision);
    live->set_phase(phase);
    live->set_live_id(std::move(id));
    return e;
}
Envelope Status() {
    auto e = Message("live-1");
    auto* op = e.mutable_operation_status();
    op->set_live_id("L1");
    op->set_operation_id("P1");
    op->set_kind(pb::START);
    op->set_status(pb::PROCESSING);
    return e;
}
Envelope Access() {
    auto e = Message("access-P1");
    auto* access = e.mutable_publish_access();
    access->set_live_id("L1");
    access->set_operation_id("P1");
    access->set_access("secret-access");
    return e;
}
TEST(Live, DecodeAC03AC06AC20) {
    using namespace livemesh::signaling;
    for (auto& e : {Status(), Snapshot(), Access()}) {
        EXPECT_TRUE(std::holds_alternative<Envelope>(DecodeSession(e.SerializeAsString())));
    }
    for (int i = 0; i < 9; ++i) {
        auto e = i < 3 ? Snapshot() : i < 7 ? Status() : Access();
        switch (i) {
            case 0:
                e.mutable_live_snapshot()->clear_live_id();
                break;
            case 1:
                e.mutable_live_snapshot()->clear_revision();
                break;
            case 2:
                e.mutable_live_snapshot()->set_phase(static_cast<pb::LivePhase>(99));
                break;
            case 3:
                e.mutable_operation_status()->clear_operation_id();
                break;
            case 4:
                e.mutable_operation_status()->clear_kind();
                break;
            case 5:
                e.mutable_operation_status()->clear_status();
                break;
            case 6:
                e.mutable_operation_status()->set_kind(pb::STOP);
                e.mutable_operation_status()->set_status(pb::CANCELLED);
                break;
            case 7:
                e.mutable_publish_access()->clear_access();
                break;
            case 8:
                e.clear_session_id();
                break;
        }
        auto decoded = DecodeSession(e.SerializeAsString());
        ASSERT_TRUE(std::holds_alternative<DecodeError>(decoded));
        EXPECT_EQ(std::get<DecodeError>(decoded), DecodeError::InvalidEnvelope);
    }
}

struct BroadcastTest : testing::Test {
    Session s{base};
    std::uint64_t public_seq = 0;
    Event feed(Envelope e, Time now = base) {
        if (e.has_joined() || e.has_room_snapshot() || e.has_live_snapshot() || e.has_mic_changed())
            e.set_event_seq(public_seq + 1);
        auto event = s.Receive(e.SerializeAsString(), now);
        if (e.event_seq()) ++public_seq;
        return event;
    }
    Envelope command(Action a, std::string target = {}) {
        Envelope e;
        EXPECT_TRUE(e.ParseFromString(s.Issue({a, 0, {}, std::move(target)}, base)));
        return e;
    }
    Envelope joined;
    void SetUp() override {
        auto hello = Message("connect-1");
        hello.clear_room_id();
        hello.mutable_connected()->set_heartbeat_interval_ms(5000);
        hello.mutable_connected()->set_resume_credential(std::string(32, 'x'));
        feed(hello);
        joined = Message("room-1");
        auto* j = joined.mutable_joined();
        j->set_self_user_id("A");
        j->set_room_title("title");
        auto* r = j->mutable_roster();
        r->set_revision(1);
        auto* m = r->add_members();
        m->set_user_id("A");
        m->set_role(pb::HOST);
        s.Issue({Action::Join, 1001}, base);
        feed(joined);
    }
    void mismatch(const Envelope& e) {
        try {
            feed(e);
            FAIL() << "accepted wrong reply";
        } catch (const std::runtime_error& ex) {
            EXPECT_STREQ(ex.what(), "CORRELATION_MISMATCH");
        }
    }
};
TEST_F(BroadcastTest, StartAC03AC06AC20) {
    auto req = command(Action::Start);
    EXPECT_TRUE(req.has_start_live());
    EXPECT_EQ(req.room_id(), 1001u);
    EXPECT_EQ(req.request_id(), "live-1");
    EXPECT_EQ(feed(Status()).receipt.operation, "P1");
    auto live = feed(Snapshot());
    EXPECT_EQ(live.kind, Kind::Live);
    EXPECT_EQ(live.view.live.phase, "PREPARING");
    auto e = feed(Access());
    EXPECT_EQ(e.kind, Kind::Access);
    EXPECT_EQ(e.access, "secret-access");
    EXPECT_TRUE(e.error.empty());
    EXPECT_EQ(feed(Snapshot(2, pb::LIVE)).view.live.phase, "LIVE");
}
TEST_F(BroadcastTest, InterleavingAC19AC20) {
    command(Action::Start);

    EXPECT_EQ(feed(Snapshot()).kind, Kind::Live);
    EXPECT_TRUE(s.Busy());
    auto bad = Status();
    bad.set_room_id(42);
    mismatch(bad);
    bad = Status();
    bad.set_request_id("x");
    mismatch(bad);
    bad = Status();
    bad.set_session_id("other");
    mismatch(bad);
    bad = Status();
    bad.mutable_left();
    mismatch(bad);
    feed(Status());
    EXPECT_FALSE(s.Busy());
    mismatch(Status());
    EXPECT_EQ(feed(Snapshot(2, pb::LIVE)).kind, Kind::Live);
    EXPECT_EQ(feed(Snapshot()).kind, Kind::Ignored);
    EXPECT_EQ(feed(Snapshot(2, pb::LIVE)).kind, Kind::Ignored);
}
TEST_F(BroadcastTest, DeadlineAC21AC24) {
    s.Issue({Action::Start}, base + 1s);
    EXPECT_TRUE(s.Issue({Action::Leave, 1001}, base + 2s).empty());
    Envelope pong;
    ASSERT_TRUE(pong.ParseFromString(s.Poll(base + 5s)));
    pong.mutable_pong();
    EXPECT_EQ(feed(pong, base + 5999ms).kind, Kind::Pong);
    try {
        s.Poll(base + 6s);
        FAIL() << "no deadline";
    } catch (const std::runtime_error& ex) {
        EXPECT_STREQ(ex.what(), "LIVE_REQUEST_TIMEOUT");
    }
}

TEST_F(BroadcastTest, StopQueryAC15AC20) {
    feed(Snapshot());
    auto stop = command(Action::Stop, "L1");
    EXPECT_EQ(stop.stop_live().live_id(), "L1");
    auto op = Status();
    auto* r = op.mutable_operation_status();
    r->set_kind(pb::STOP);
    r->set_operation_id("S1");
    r->set_live_id("L2");
    mismatch(op);
    r->set_live_id("L1");
    EXPECT_EQ(feed(op).kind, Kind::Operation);
    feed(Snapshot(2, pb::ENDED));
    feed(Snapshot(3, pb::PREPARING, "L2"));
    auto query = command(Action::Query, "S1");
    EXPECT_EQ(query.get_operation().operation_id(), "S1");
    op.set_request_id("live-2");
    r->set_operation_id("S2");
    mismatch(op);
    r->set_operation_id("S1");
    EXPECT_EQ(feed(op).receipt.live, "L1");
    s.Issue({Action::Join, 1001}, base);
    joined.set_request_id("room-2");
    *joined.mutable_joined()->mutable_live() = Snapshot(2, pb::ENDED).live_snapshot();
    EXPECT_EQ(feed(joined).view.live.id, "L2");
}
TEST_F(BroadcastTest, LateJoinAC18AC19) {
    *joined.mutable_joined()->mutable_live() = Snapshot(2, pb::LIVE).live_snapshot();
    joined.mutable_joined()->set_like_total(0);
    auto* seat = joined.mutable_joined()->mutable_mic();
    seat->set_live_id("L1");
    seat->set_seat(1);
    seat->set_revision(1);
    joined.set_request_id("room-2");
    s.Issue({Action::Join, 1001}, base);
    EXPECT_EQ(feed(joined).view.live.phase, "LIVE");
    auto update = Message("room-event-2");
    *update.mutable_room_snapshot()->mutable_roster() = joined.joined().roster();
    update.mutable_room_snapshot()->mutable_roster()->set_revision(2);
    EXPECT_EQ(feed(update).view.live.revision, 2u);
    s.Issue({Action::Leave, 1001}, base);
    auto left = Message("room-3");
    left.mutable_left()->set_revision(3);
    feed(left);
    EXPECT_EQ(feed(Access()).kind, Kind::Ignored);
    EXPECT_EQ(feed(Snapshot(3, pb::ENDED)).kind, Kind::Ignored);
    EXPECT_TRUE(s.Issue({Action::Start}, base).empty());
}

TEST_F(BroadcastTest, MixedRepliesAC19AC20) {
    Envelope pong;
    ASSERT_TRUE(pong.ParseFromString(s.Poll(base + 5s)));
    pong.mutable_pong();
    ASSERT_FALSE(s.Issue({Action::Start}, base + 5s).empty());
    auto roster = Message("room-event-2");
    *roster.mutable_room_snapshot()->mutable_roster() = joined.joined().roster();
    roster.mutable_room_snapshot()->mutable_roster()->set_revision(2);
    EXPECT_EQ(feed(Snapshot(), base + 6s).kind, Kind::Live);
    EXPECT_EQ(feed(roster, base + 6s).view.live.id, "L1");
    EXPECT_EQ(feed(pong, base + 6s).kind, Kind::Pong);
    EXPECT_TRUE(s.Busy());
    EXPECT_EQ(feed(Status(), base + 6s).receipt.operation, "P1");
    EXPECT_FALSE(s.Busy());
    EXPECT_EQ(feed(Access(), base + 6s).kind, Kind::Access);
    EXPECT_EQ(feed(Snapshot(2, pb::LIVE), base + 6s).kind, Kind::Live);
    ASSERT_TRUE(pong.ParseFromString(s.Poll(base + 10s)));
    pong.mutable_pong();
    ASSERT_FALSE(s.Issue({Action::Query, 0, {}, "P1"}, base + 10s).empty());
    auto answer = Status();
    answer.set_request_id("live-2");
    answer.mutable_operation_status()->set_status(pb::SUCCEEDED);
    EXPECT_EQ(feed(answer, base + 11s).kind, Kind::Operation);
    EXPECT_EQ(feed(roster, base + 11s).kind, Kind::Ignored);
    EXPECT_EQ(feed(pong, base + 11s).kind, Kind::Pong);
}

TEST_F(BroadcastTest, NoHeartbeatAC24) {
    for (unsigned i = 1; i < 15; ++i) {
        auto now = base + std::chrono::seconds(i);
        s.Poll(now);
        EXPECT_EQ(feed(Snapshot(i), now).kind, Kind::Live);
    }
    try {
        feed(Snapshot(15), base + 15s);
        FAIL() << "live notifications renewed heartbeat";
    } catch (const std::runtime_error& ex) {
        EXPECT_STREQ(ex.what(), "HEARTBEAT_TIMEOUT");
    }
}

TEST_F(BroadcastTest, InvalidRepliesAC20) {
    command(Action::Start);
    auto wrongKind = Status();
    wrongKind.mutable_operation_status()->set_kind(pb::STOP);
    mismatch(wrongKind);
    auto badStatus = Status();
    badStatus.mutable_operation_status()->set_status(static_cast<pb::OperationState>(99));
    auto badSnapshot = Snapshot(0);
    auto badJoined = joined;
    *badJoined.mutable_joined()->mutable_live() = Snapshot(1, pb::LIVE, "").live_snapshot();
    auto noTarget = Status();
    noTarget.mutable_operation_status()->clear_live_id();
    for (const auto& value : {badStatus, badSnapshot, badJoined, noTarget}) {
        try {
            feed(value);
            FAIL() << "invalid traffic accepted";
        } catch (const std::runtime_error& ex) {
            EXPECT_STREQ(ex.what(), "INVALID_ENVELOPE");
        }
        EXPECT_TRUE(s.Busy());
    }
    feed(Status());
    feed(Snapshot());
    auto wrong = Access();
    wrong.mutable_publish_access()->set_operation_id("P2");
    mismatch(wrong);
    EXPECT_EQ(feed(Access()).kind, Kind::Access);
}

TEST_F(BroadcastTest, CommandIdAndResultAC48AC49) {
    // 1. Write commands auto-generate valid unique 32-char lowercase hex command_id.
    auto start1 = command(Action::Start);
    ASSERT_TRUE(livemesh::signaling::ValidCommandId(start1.command_id()));
    EXPECT_EQ(s.PendingCommandId(), start1.command_id());
    EXPECT_EQ(s.PendingCommandAction(), "start");
    EXPECT_TRUE(s.Uncertain());
    feed(Status());
    EXPECT_TRUE(s.PendingCommandId().empty());

    // 2. Non-write queries never carry top-level command_id.
    auto op_q = command(Action::Query, "P1");
    EXPECT_TRUE(op_q.command_id().empty());
    EXPECT_FALSE(s.Uncertain());
    auto op_reply = Status();
    op_reply.set_request_id(op_q.request_id());
    feed(op_reply);

    // 3. Invalid command_id is rejected locally before send.
    Command bad_res{Action::CommandResult, 0, {}, "BAD_ID", {}, {}, 10, "BAD_ID"};
    EXPECT_TRUE(s.Issue(bad_res, base).empty());
    EXPECT_EQ(s.CommandError(), "INVALID_COMMAND_ID");

    // 4. Valid result query returns CommandResult without altering current live view.
    const std::string cid = start1.command_id();
    Command res_cmd{Action::CommandResult, 0, {}, cid, {}, {}, 10, cid};
    Envelope q_env;
    ASSERT_TRUE(q_env.ParseFromString(s.Issue(res_cmd, base)));
    EXPECT_TRUE(q_env.command_id().empty());
    EXPECT_EQ(q_env.get_command_result().command_id(), cid);
    EXPECT_FALSE(s.Uncertain());

    // Wrong command_id in reply must fail correlation.
    auto wrong_cr = Message(q_env.request_id());
    auto* wcr = wrong_cr.mutable_command_result();
    wcr->set_command_id("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa");
    wcr->set_action(pb::COMMAND_START_LIVE);
    wcr->set_outcome(pb::COMMAND_RESULT_UNKNOWN);
    mismatch(wrong_cr);

    auto good_cr = Message(q_env.request_id());
    auto* cr = good_cr.mutable_command_result();
    cr->set_command_id(cid);
    cr->set_action(pb::COMMAND_START_LIVE);
    cr->set_outcome(pb::COMMAND_ACCEPTED);
    auto* op = cr->mutable_operation();
    op->set_live_id("L1");
    op->set_operation_id("P1");
    op->set_kind(pb::START);
    op->set_status(pb::SUCCEEDED);
    auto ev = feed(good_cr);
    EXPECT_EQ(ev.kind, Kind::CommandResult);
    EXPECT_EQ(ev.command_result.command_id, cid);
    EXPECT_EQ(ev.command_result.action, "start");
    EXPECT_EQ(ev.command_result.outcome, "ACCEPTED");
    ASSERT_TRUE(ev.command_result.receipt.has_value());
    EXPECT_EQ(ev.command_result.receipt->status, "SUCCEEDED");

    // 5. Stop receiving STOP_PENDING preserves command_id on Rejected event.
    auto stop_env = command(Action::Stop, "L1");
    ASSERT_TRUE(livemesh::signaling::ValidCommandId(stop_env.command_id()));
    EXPECT_NE(stop_env.command_id(), cid);
    auto stop_err = Message(stop_env.request_id());
    stop_err.clear_room_id();
    stop_err.clear_session_id();
    stop_err.mutable_error()->set_code("STOP_PENDING");
    auto err_ev = feed(stop_err);
    EXPECT_EQ(err_ev.kind, Kind::Rejected);
    EXPECT_EQ(err_ev.error, "STOP_PENDING");
    EXPECT_EQ(err_ev.command_id, stop_env.command_id());

    // 6. Interrupting result query via BeginResume cancels wait without auto-replay.
    ASSERT_FALSE(s.Issue(res_cmd, base).empty());
    EXPECT_FALSE(s.Uncertain());
    auto resume_bytes = s.BeginResume(base + 1s);
    EXPECT_FALSE(resume_bytes.empty());
    EXPECT_FALSE(s.Busy());
    EXPECT_TRUE(s.PendingCommandId().empty());
}

}  // namespace
