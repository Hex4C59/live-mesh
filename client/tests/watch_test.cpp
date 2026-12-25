#include "livemesh/session/session.hpp"
#include "client/v1/signaling.pb.h"

#include <gtest/gtest.h>
#include <stdexcept>

namespace {
using namespace livemesh::session;
using namespace std::chrono_literals;
namespace pb = livemesh::client::v1;
using pb::Envelope;
constexpr Time base{};

Envelope frame(std::string request) {
    Envelope e;
    e.set_version(1);
    e.set_session_id("s");
    e.set_room_id(1001);
    e.set_request_id(request);
    return e;
}

Envelope push(pb::WatchState state, int generation = 1, int revision = 1) {
    auto e = frame("watch-event");
    auto* c = e.mutable_watch_changed();
    c->set_joined_revision(2);
    auto* s = c->mutable_status();
    s->set_live_id("L1");
    s->set_watch_id("W1");
    s->set_generation(generation);
    s->set_revision(revision);
    s->set_state(state);
    if (state == pb::WATCH_GRANTED) c->set_access("private-access");
    return e;
}

struct WatchTest : testing::Test {
    Session s{base};
    std::uint64_t public_seq = 0;
    Event receive(Envelope e, Time now = base) {
        if (e.has_joined() || e.has_room_snapshot() || e.has_live_snapshot() || e.has_mic_changed())
            e.set_event_seq(public_seq + 1);
        auto event = s.Receive(e.SerializeAsString(), now);
        if (e.event_seq()) ++public_seq;
        return event;
    }
    void SetUp() override {
        auto hello = frame("connect-1");
        hello.clear_room_id();
        hello.mutable_connected()->set_heartbeat_interval_ms(5000);
        hello.mutable_connected()->set_resume_credential(std::string(32, 'x'));
        receive(hello);
        join(2, "room-1");
    }
    void join(int revision, std::string request) {
        s.Issue({Action::Join, 1001}, base);
        auto joined = frame(request);
        auto* j = joined.mutable_joined();
        j->set_room_title("title");
        j->set_self_user_id("B");
        j->mutable_roster()->set_revision(revision);
        auto* m = j->mutable_roster()->add_members();
        m->set_user_id("B");
        m->set_role(pb::VIEWER);
        j->set_like_total(0);
        auto* l = j->mutable_live();
        l->set_live_id("L1");
        l->set_revision(2);
        l->set_phase(pb::LIVE);
        auto* seat = j->mutable_mic();
        seat->set_live_id("L1");
        seat->set_revision(1);
        seat->set_seat(1);
        receive(joined);
    }
};

TEST_F(WatchTest, GrantAC02AC19) {
    auto initial = push(pb::WATCH_REQUESTING);
    EXPECT_NO_THROW(receive(initial));
    auto granted = push(pb::WATCH_GRANTED, 1, 2);
    auto ev = receive(granted);
    EXPECT_EQ(ev.kind, Kind::WatchUpdate);
    EXPECT_EQ(ev.watch.access, "private-access");
    EXPECT_EQ(receive(granted).kind, Kind::Ignored);
}

TEST_F(WatchTest, MismatchAC19) {
    receive(push(pb::WATCH_REQUESTING));
    for (int i = 0; i < 8; i++) {
        auto e = push(pb::WATCH_GRANTED, 1, 2);
        auto* c = e.mutable_watch_changed();
        switch (i) {
            case 0:
                e.set_session_id("different");
                break;
            case 1:
                e.set_room_id(1002);
                break;
            case 2:
                c->mutable_status()->set_watch_id("W2");
                break;
            case 3:
                c->mutable_status()->set_generation(2);
                break;
            case 4:
                c->clear_access();
                break;
            case 5:
                c->mutable_status()->set_revision(0);
                break;
            case 6:
                c->mutable_status()->set_state(pb::WATCH_FAILED);
                break;
            case 7:
                e.mutable_watch_query()->set_watch_id("W1");
                break;
        }
        EXPECT_THROW(receive(e), std::runtime_error);
    }
    auto old = push(pb::WATCH_GRANTED, 1, 2);
    old.mutable_watch_changed()->mutable_status()->set_live_id("old");
    EXPECT_EQ(receive(old).kind, Kind::Ignored);
    EXPECT_NO_THROW(receive(push(pb::WATCH_GRANTED, 1, 2)));
}

TEST_F(WatchTest, ReentryAC10AC19) {
    receive(push(pb::WATCH_RENEWING, 2, 4));
    auto success = push(pb::WATCH_GRANTED, 2, 5);
    EXPECT_NO_THROW(receive(success));
    s.Issue({Action::Leave, 1001}, base);
    auto left = frame("room-2");
    left.mutable_left()->set_revision(3);
    receive(left);
    EXPECT_EQ(receive(success).kind, Kind::Ignored);
    join(4, "room-3");
    EXPECT_EQ(receive(success).kind, Kind::Ignored);
    auto ended = frame("end");
    auto* l = ended.mutable_live_snapshot();
    l->set_live_id("L1");
    l->set_phase(pb::ENDED);
    l->set_revision(3);
    receive(ended);
    EXPECT_EQ(receive(success).kind, Kind::Ignored);
}
TEST_F(WatchTest, HistoryAC16AC17AC19) {
    Envelope req;
    ASSERT_TRUE(req.ParseFromString(s.Issue({Action::WatchQuery, 0, {}, "W9"}, base)));
    ASSERT_EQ(req.watch_query().watch_id(), "W9");
    EXPECT_EQ(req.room_id(), 1001);
    auto progress = receive(push(pb::WATCH_REQUESTING));
    EXPECT_EQ(progress.watch.id, "W1");
    EXPECT_TRUE(s.Busy());
    auto history = frame("mismatch");
    auto* status = history.mutable_watch_status();
    *status = push(pb::WATCH_GRANTED).watch_changed().status();
    status->set_state(pb::WATCH_EXPIRED);
    status->set_live_id("L0");
    status->set_revoke(pb::PENDING);
    EXPECT_THROW(receive(history), std::runtime_error);
    history.set_request_id(req.request_id());
    EXPECT_THROW(receive(history), std::runtime_error);
    status->set_watch_id("W9");
    auto result = receive(history);
    EXPECT_EQ(result.watch.revoke, "PENDING");
    EXPECT_EQ(result.watch.id, "W9");
    EXPECT_FALSE(s.Busy());
    EXPECT_EQ(receive(push(pb::WATCH_GRANTED, 1, 2)).watch.id, "W1");
    auto invalid = s.Issue({Action::WatchQuery, 0, {}, "W3"}, base);
    req.ParseFromString(invalid);
    auto rejected = frame(req.request_id());
    rejected.clear_room_id();
    rejected.clear_session_id();
    rejected.mutable_error()->set_code("WATCH_NOT_FOUND");
    EXPECT_EQ(receive(rejected).kind, Kind::Rejected);
}
TEST_F(WatchTest, TimeoutAC19AC24) {
    auto bytes = s.Issue({Action::WatchQuery, 0, {}, "W1"}, base);
    ASSERT_FALSE(bytes.empty());
    receive(push(pb::WATCH_REQUESTING), base + 4s);
    EXPECT_TRUE(s.Busy());
    EXPECT_THROW(s.Poll(base + 5s), std::runtime_error);
}
TEST_F(WatchTest, NoHeartbeatAC19AC24) {
    auto request = push(pb::WATCH_REQUESTING);
    receive(request, base + 4s);
    Envelope ping;
    ASSERT_TRUE(ping.ParseFromString(s.Poll(base + 5s)));
    receive(push(pb::WATCH_GRANTED, 1, 2), base + 14s);
    EXPECT_THROW(s.Poll(base + 15s), std::runtime_error);
}
}  // namespace
