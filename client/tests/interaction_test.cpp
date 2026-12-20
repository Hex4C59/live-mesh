#include "livemesh/session/session.hpp"
#include "livemesh/signaling/codec.hpp"

#include <gtest/gtest.h>
#include <stdexcept>

namespace {
using namespace livemesh::session;
namespace pb = livemesh::client::v1;
using namespace std::chrono_literals;
constexpr Time base{};
pb::Envelope frame(std::string id) {
    pb::Envelope e;
    e.set_version(1);
    e.set_request_id(id);
    e.set_session_id("user");
    e.set_room_id(1001);
    return e;
}
Command chat(std::string text) {
    Command c{Action::Chat};
    c.text = std::move(text);
    return c;
}
struct InteractionTest : testing::Test {
    int seq = 0;
    bool fail = false;
    Session s{base, [this] {
                  if (fail) return std::string{};
                  return std::string(16, static_cast<char>(++seq));
              }};
    std::uint64_t public_seq = 0;
    Event receive(pb::Envelope e, Time now = base) {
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
    }
    void enter(int n = 1, int revision = 2, bool live = true, std::uint64_t total = 0) {
        s.Issue({Action::Join, 1001}, base);
        auto e = frame("room-" + std::to_string(n));
        auto* j = e.mutable_joined();
        j->set_self_user_id("A");
        j->set_room_title("room");
        j->mutable_roster()->set_revision(revision);
        auto* a = j->mutable_roster()->add_members();
        a->set_user_id("A");
        a->set_role(pb::HOST);
        if (live) {
            j->set_like_total(total);
            auto* l = j->mutable_live();
            l->set_live_id("L1");
            l->set_revision(2);
            l->set_phase(pb::LIVE);
            auto* seat = j->mutable_mic();
            seat->set_live_id("L1");
            seat->set_seat(1);
            seat->set_revision(1);
        }
        auto result = receive(e);
        ASSERT_EQ(result.kind, Kind::Joined);
        EXPECT_EQ(result.view.like_total, total);
    }
    pb::Envelope send(Time now = base) {
        pb::Envelope req;
        EXPECT_TRUE(req.ParseFromString(s.Issue(chat(" 你好 🙂 "), now)));
        EXPECT_EQ(req.send_chat().text(), " 你好 🙂 ");
        EXPECT_EQ(req.send_chat().joined_revision(), 2u);
        EXPECT_EQ(req.send_chat().live_id(), "L1");
        EXPECT_EQ(req.send_chat().event_id().size(), 16u);
        auto e = frame(req.request_id());
        auto* ack = e.mutable_interaction_ack();
        ack->set_kind(pb::INTERACTION_CHAT);
        ack->set_live_id("L1");
        ack->set_joined_revision(2);
        ack->set_event_id(req.send_chat().event_id());
        return e;
    }
    pb::Envelope like(Time now = base) {
        pb::Envelope req;
        EXPECT_TRUE(req.ParseFromString(s.Issue({Action::Like}, now)));
        EXPECT_EQ(req.version(), 1u);
        EXPECT_EQ(req.room_id(), 1001u);
        EXPECT_EQ(req.session_id(), "user");
        EXPECT_EQ(req.like().joined_revision(), 2u);
        EXPECT_EQ(req.like().live_id(), "L1");
        EXPECT_EQ(req.like().event_id().size(), 16u);
        auto e = frame(req.request_id());
        auto* ack = e.mutable_interaction_ack();
        ack->set_kind(pb::INTERACTION_LIKE);
        ack->set_live_id("L1");
        ack->set_joined_revision(2);
        ack->set_event_id(req.like().event_id());
        return e;
    }
    pb::Envelope likes(int n, int delta, int total, int revision = 2) {
        auto e = frame("likes-" + std::to_string(n));
        auto* b = e.mutable_interaction_batch();
        b->set_live_id("L1");
        b->set_batch_id(n);
        b->set_joined_revision(revision);
        b->mutable_likes()->set_delta(delta);
        b->mutable_likes()->set_total(total);
        return e;
    }
    pb::Envelope batch(int n, int revision = 2) {
        auto e = frame("batch-" + std::to_string(n));
        auto* b = e.mutable_interaction_batch();
        b->set_live_id("L1");
        b->set_batch_id(n);
        b->set_joined_revision(revision);
        for (auto text : {"first", "第二条"}) {
            auto* m = b->add_chats();
            m->set_user_id("B");
            m->set_text(text);
        }
        return e;
    }
};

TEST_F(InteractionTest, LocalInputAC03AC06) {
    EXPECT_TRUE(s.Issue(chat("a"), base).empty());
    EXPECT_EQ(s.InteractionError(), "NOT_IN_ROOM");
    enter(1, 2, false);
    EXPECT_TRUE(s.Issue(chat("a"), base).empty());
    EXPECT_EQ(s.InteractionError(), "LIVE_NOT_ACTIVE");
    for (auto text : {"a\x80", "\xc0\x80", "\xed\xa0\x80", "\xf4\x90\x80\x80", "x\xf0\x80\x80\x80",
                      "\xe0\x80\x80", "a\tb"}) {
        EXPECT_FALSE(livemesh::signaling::ValidChatText(text));
    }
}

TEST_F(InteractionTest, FailedIdDoesNotSend) {
    enter();
    fail = true;
    EXPECT_TRUE(s.Issue(chat("a"), base).empty());
    EXPECT_EQ(s.InteractionError(), "CHAT_ID_FAILED");
    fail = false;
    EXPECT_EQ(send().request_id(), "chat-1");
}

TEST_F(InteractionTest, IndependentAC01AC15AC18) {
    enter();
    const auto now = base + 5s;
    ASSERT_FALSE(s.Poll(now).empty());
    auto early = like(now);
    auto first = send(now);
    ASSERT_FALSE(s.Issue({Action::GetRoom, 1001}, now).empty());
    ASSERT_FALSE(s.Issue({Action::Stop, 0, {}, "L1"}, now).empty());
    auto late = like(now);
    EXPECT_NE(early.interaction_ack().event_id(), late.interaction_ack().event_id());
    EXPECT_NE(early.request_id(), late.request_id());
    EXPECT_EQ(receive(late, now).kind, Kind::LikeAccepted);
    EXPECT_EQ(receive(likes(1, 2, 2), now).likes.delta, 2u);
    auto second = send(now);
    EXPECT_NE(first.interaction_ack().event_id(), second.interaction_ack().event_id());
    second.mutable_interaction_ack()->set_duplicate(true);
    EXPECT_EQ(receive(second, now).kind, Kind::ChatDuplicate);
    auto pong = frame("ping-1");
    pong.clear_room_id();
    pong.mutable_pong();
    EXPECT_EQ(receive(pong, now).kind, Kind::Pong);
    auto push = receive(batch(1), now);
    ASSERT_EQ(push.kind, Kind::ChatBatch);
    ASSERT_EQ(push.chat.lines.size(), 2u);
    EXPECT_EQ(push.chat.lines[1].text, "第二条");
    EXPECT_TRUE(s.QueryPending());
    auto query = frame("profile-1");
    auto* profile = query.mutable_room_profile();
    profile->set_room_title("title");
    profile->set_owner_id("A");
    profile->set_profile_version(1);
    EXPECT_EQ(receive(query, now).kind, Kind::Profile);
    EXPECT_EQ(receive(first, now).kind, Kind::ChatAccepted);
    EXPECT_EQ(receive(first, now).kind, Kind::Ignored);
    early.mutable_interaction_ack()->set_duplicate(true);
    EXPECT_EQ(receive(early, now).kind, Kind::LikeDuplicate);
    EXPECT_EQ(receive(early, now).kind, Kind::Ignored);
    EXPECT_FALSE(s.QueryPending());
    EXPECT_TRUE(s.Busy());
}

TEST_F(InteractionTest, TimeoutsAC19AC24) {
    enter();
    auto old = send();
    for (int i = 0; i < 3; i++) send();
    EXPECT_TRUE(s.Issue(chat("excess"), base).empty());
    EXPECT_EQ(s.InteractionError(), "CHAT_PENDING_LIMIT");
    EXPECT_FALSE(s.ExpireInteraction(base + 4999ms));
    for (int i = 0; i < 4; i++) {
        const auto event = s.ExpireInteraction(base + 5s);
        ASSERT_TRUE(event);
        EXPECT_EQ(event->error, "CHAT_RESULT_UNKNOWN");
    }
    EXPECT_FALSE(s.ExpireInteraction(base + 5s));
    auto next = send(base + 5s);
    EXPECT_EQ(receive(old, base + 5s).kind, Kind::Ignored);
    EXPECT_EQ(receive(next, base + 6s).kind, Kind::ChatAccepted);
    EXPECT_EQ(receive(batch(1), base + 14s).kind, Kind::ChatBatch);
    EXPECT_THROW(s.Poll(base + 15s), std::runtime_error);
}

TEST_F(InteractionTest, ScopeAC11AC12AC13) {
    enter();
    for (auto id : {1, 3}) EXPECT_EQ(receive(batch(id)).kind, Kind::ChatBatch);
    enter(2, 3);
    for (auto id : {1, 3, 2}) EXPECT_EQ(receive(batch(id)).kind, Kind::Ignored);
    EXPECT_EQ(receive(batch(4)).kind, Kind::ChatBatch);
    auto old = send();
    s.Issue({Action::Leave, 1001}, base);
    auto left = frame("room-3");
    left.mutable_left()->set_revision(4);
    receive(left);
    EXPECT_EQ(receive(batch(5)).kind, Kind::Ignored);
    enter(4, 5);
    EXPECT_EQ(receive(old).kind, Kind::Ignored);
    EXPECT_EQ(receive(batch(6)).kind, Kind::Ignored);
    EXPECT_EQ(receive(batch(6, 5)).kind, Kind::ChatBatch);
    auto live = frame("live-event-3");
    live.mutable_live_snapshot()->set_live_id("L1");
    live.mutable_live_snapshot()->set_revision(3);
    live.mutable_live_snapshot()->set_phase(pb::ENDED);
    receive(live);
    EXPECT_EQ(receive(batch(7, 5)).kind, Kind::Ignored);
    live.mutable_live_snapshot()->set_live_id("L2");
    live.mutable_live_snapshot()->set_revision(5);
    live.mutable_live_snapshot()->set_phase(pb::LIVE);
    receive(live);
    EXPECT_EQ(receive(batch(8, 5)).kind, Kind::Ignored);
    auto fresh = batch(1, 5);
    fresh.mutable_interaction_batch()->set_live_id("L2");
    EXPECT_EQ(receive(fresh).kind, Kind::ChatBatch);
}

TEST_F(InteractionTest, CorrelationAC20) {
    enter();
    auto ack = send();
    auto reject = [&](const pb::Envelope& e, const char* expected) {
        try {
            receive(e);
            FAIL() << "expected " << expected;
        } catch (const std::runtime_error& ex) {
            EXPECT_STREQ(ex.what(), expected);
        }
    };
    auto bad = ack;
    bad.mutable_interaction_ack()->set_event_id(std::string(16, 'x'));
    reject(bad, "CORRELATION_MISMATCH");
    bad = ack;
    bad.mutable_interaction_ack()->set_live_id("L2");
    reject(bad, "CORRELATION_MISMATCH");
    bad = ack;
    bad.set_request_id("chat-99");
    reject(bad, "CORRELATION_MISMATCH");
    bad = batch(1);
    bad.set_session_id("other");
    reject(bad, "CORRELATION_MISMATCH");
    bad = batch(1);
    bad.set_room_id(1002);
    reject(bad, "CORRELATION_MISMATCH");
    bad = batch(1);
    bad.mutable_interaction_batch()->mutable_chats(1)->set_text("");
    reject(bad, "INVALID_ENVELOPE");
    bad = ack;
    bad.clear_room_id();
    bad.clear_session_id();
    bad.mutable_error()->set_code("UNKNOWN");
    reject(bad, "INVALID_ENVELOPE");
    bad.mutable_error()->set_code("CHAT_BUSY");
    EXPECT_EQ(receive(bad).error, "CHAT_BUSY");
}

TEST_F(InteractionTest, LikeLocalAC05) {
    EXPECT_TRUE(s.Issue({Action::Like}, base).empty());
    EXPECT_EQ(s.InteractionError(), "NOT_IN_ROOM");
    enter(1, 2, false);
    EXPECT_TRUE(s.Issue({Action::Like}, base).empty());
    EXPECT_EQ(s.InteractionError(), "LIVE_NOT_ACTIVE");
    enter(2);
    fail = true;
    EXPECT_TRUE(s.Issue({Action::Like}, base).empty());
    EXPECT_EQ(s.InteractionError(), "LIKE_ID_FAILED");
    fail = false;
    EXPECT_EQ(like().request_id(), "like-1");
}

TEST_F(InteractionTest, LikeConfirmAC07AC18) {
    enter();
    auto ok = like();
    auto chat_ack = send();
    auto mismatch = [&](pb::Envelope bad, const char* reason = "CORRELATION_MISMATCH") {
        try {
            receive(bad);
            FAIL() << "expected " << reason;
        } catch (const std::runtime_error& ex) {
            EXPECT_STREQ(ex.what(), reason);
        }
    };
    for (int i = 0; i < 7; ++i) {
        auto bad = ok;
        auto* ack = bad.mutable_interaction_ack();
        switch (i) {
            case 0: bad.set_request_id("like-2"); break;
            case 1: bad.set_session_id("wrong"); break;
            case 2: bad.set_room_id(1002); break;
            case 3: ack->set_event_id(std::string(16, 'x')); break;
            case 4: ack->set_joined_revision(3); break;
            case 5: ack->set_live_id("L2"); break;
            case 6: ack->set_kind(pb::INTERACTION_CHAT); break;
        }
        mismatch(bad);
    }
    auto bad = chat_ack;
    bad.mutable_interaction_ack()->set_kind(pb::INTERACTION_LIKE);
    mismatch(bad);
    bad = ok;
    bad.clear_room_id();
    bad.clear_session_id();
    bad.mutable_error()->set_code("CHAT_BUSY");
    mismatch(bad, "INVALID_ENVELOPE");
    EXPECT_EQ(receive(chat_ack).kind, Kind::ChatAccepted);
    bad.mutable_error()->set_code("LIKE_BUSY");
    EXPECT_EQ(receive(bad).error, "LIKE_BUSY");
    EXPECT_EQ(receive(ok).kind, Kind::Ignored);
}

TEST_F(InteractionTest, LikeLimitsAC18AC19AC22) {
    enter();
    auto old = like();
    for (int i = 1; i < 10; ++i) like();
    EXPECT_TRUE(s.Issue({Action::Like}, base).empty());
    EXPECT_EQ(s.InteractionError(), "LIKE_PENDING_LIMIT");
    for (int i = 0; i < 4; ++i) send();
    EXPECT_TRUE(s.Issue(chat("full"), base).empty());
    EXPECT_EQ(s.InteractionError(), "CHAT_PENDING_LIMIT");
    EXPECT_EQ(receive(likes(1, 1, 1)).kind, Kind::Likes);
    EXPECT_FALSE(s.ExpireInteraction(base + 4999ms));
    int expired = 0, chat_expired = 0;
    while (auto e = s.ExpireInteraction(base + 5s)) {
        if (e->error == "LIKE_RESULT_UNKNOWN") ++expired;
        if (e->error == "CHAT_RESULT_UNKNOWN") ++chat_expired;
    }
    EXPECT_EQ(expired, 10);
    EXPECT_EQ(chat_expired, 4);
    auto next = like(base + 5s);
    EXPECT_EQ(next.request_id(), "like-11");
    EXPECT_EQ(receive(old, base + 5s).kind, Kind::Ignored);
    EXPECT_EQ(receive(next, base + 6s).kind, Kind::LikeAccepted);
    auto late = like(base + 7s);
    EXPECT_EQ(receive(late, base + 12s).error, "LIKE_RESULT_UNKNOWN");
    EXPECT_FALSE(s.ExpireInteraction(base + 12s));
    EXPECT_EQ(receive(likes(2, 1, 2), base + 14s).kind, Kind::Likes);
    EXPECT_THROW(s.Poll(base + 15s), std::runtime_error);
}

TEST_F(InteractionTest, LikeTotalsAC14AC15AC16AC17) {
    enter();
    auto pending = like();
    enter(2, 3, true, 2);
    auto first = receive(likes(1, 3, 3));
    EXPECT_EQ(first.kind, Kind::Likes);
    EXPECT_EQ(first.likes.delta, 1u);
    EXPECT_EQ(first.likes.total, 3u);
    auto next = receive(likes(3, 1, 6));
    EXPECT_EQ(next.likes.delta, 1u);
    EXPECT_EQ(next.likes.total, 6u);
    EXPECT_EQ(receive(likes(3, 1, 6)).kind, Kind::Ignored);
    EXPECT_EQ(receive(likes(2, 2, 5)).kind, Kind::Ignored);
    EXPECT_EQ(receive(batch(3)).kind, Kind::ChatBatch);
    enter(3, 3, true, 9);
    EXPECT_EQ(receive(likes(4, 3, 9)).kind, Kind::Ignored);
    s.Issue({Action::Leave, 1001}, base);
    auto left = frame("room-4");
    left.mutable_left()->set_revision(4);
    receive(left);
    enter(5, 5, true, 10);
    EXPECT_EQ(receive(pending).kind, Kind::Ignored);
    EXPECT_EQ(receive(likes(6, 1, 11)).kind, Kind::Ignored);
    EXPECT_EQ(receive(likes(6, 1, 11, 5)).kind, Kind::Likes);
    auto l = frame("live-event-3");
    auto* snap = l.mutable_live_snapshot();
    snap->set_live_id("L1");
    snap->set_revision(3);
    snap->set_phase(pb::ENDED);
    receive(l);
    EXPECT_EQ(receive(likes(7, 1, 12, 5)).kind, Kind::Ignored);
    snap->set_live_id("L2");
    snap->set_revision(5);
    snap->set_phase(pb::LIVE);
    EXPECT_EQ(receive(l).view.like_total, 0u);
    EXPECT_EQ(receive(likes(8, 1, 13, 5)).kind, Kind::Ignored);
    auto fresh = likes(1, 1, 1, 5);
    fresh.mutable_interaction_batch()->set_live_id("L2");
    EXPECT_EQ(receive(fresh).likes.total, 1u);
}
TEST_F(InteractionTest, PressureAC17AC18) {
    enter();
    auto status = [](std::uint64_t rev, unsigned level) {
        auto e = frame("degradation-" + std::to_string(rev));
        auto* m = e.mutable_degradation_changed();
        m->set_live_id("L1");
        m->set_joined_revision(2);
        m->set_revision(rev);
        m->set_level(level);
        return e;
    };
    ASSERT_FALSE(s.Issue({Action::Rank}, base).empty());
    ASSERT_FALSE(s.Issue({Action::Leave, 1001}, base).empty());
    EXPECT_EQ(receive(status(1, 1)).kind, Kind::Protection);
    EXPECT_TRUE(s.Busy());
    EXPECT_TRUE(s.RankPending());
    EXPECT_EQ(receive(status(1, 1)).kind, Kind::Ignored);
    EXPECT_THROW(receive(status(1, 2)), std::runtime_error);
    auto next = status(4, 3);
    next.set_session_id("bad");
    EXPECT_THROW(receive(next), std::runtime_error);
    next = status(4, 3);
    next.set_room_id(4);
    EXPECT_THROW(receive(next), std::runtime_error);
    next = status(4, 3);
    next.mutable_degradation_changed()->set_joined_revision(1);
    EXPECT_EQ(receive(next).kind, Kind::Ignored);
    next.mutable_degradation_changed()->set_joined_revision(3);
    EXPECT_THROW(receive(next), std::runtime_error);
    next = status(4, 3);
    next.mutable_degradation_changed()->set_live_id("L0");
    EXPECT_EQ(receive(next).kind, Kind::Ignored);
    EXPECT_EQ(receive(status(3, 2)).level, 2u);
    EXPECT_EQ(receive(status(2, 3)).kind, Kind::Ignored);
    next = status(2, 3);
    next.mutable_degradation_changed()->set_joined_revision(3);
    EXPECT_THROW(receive(next), std::runtime_error);
    EXPECT_EQ(receive(status(6, 0)).kind, Kind::Protection);
    EXPECT_EQ(receive(status(6, 0)).kind, Kind::Ignored);
    auto left = frame("room-2");
    left.mutable_left()->set_revision(3);
    EXPECT_EQ(receive(left).kind, Kind::Left);
    EXPECT_EQ(receive(status(7, 1)).kind, Kind::Ignored);
}

TEST_F(InteractionTest, RetryAdviceAC19) {
    enter();
    for (auto action : {Action::Rank, Action::Hot, Action::Join}) {
        pb::Envelope request;
        ASSERT_TRUE(request.ParseFromString(s.Issue({action, 1001}, base)));
        pb::Envelope rejected;
        rejected.set_request_id(request.request_id());
        rejected.set_version(1);
        rejected.mutable_error()->set_code("ROOM_BUSY");
        rejected.mutable_error()->set_retry_after_ms(521);
        EXPECT_EQ(receive(rejected).retry_after_ms, 521u);
        EXPECT_TRUE(s.Poll(base).empty());
    }
}

TEST_F(InteractionTest, RetryAssociationAC19) {
    auto bad = frame("room-1");
    bad.clear_room_id();
    bad.clear_session_id();
    bad.mutable_error()->set_code("ROOM_BUSY");
    bad.mutable_error()->set_retry_after_ms(500);
    ASSERT_FALSE(s.Issue({Action::Leave, 1001}, base).empty());
    EXPECT_THROW(receive(bad), std::runtime_error);
}

pb::Envelope heatReply(int n) {
    auto e = frame("hot-" + std::to_string(n));
    e.clear_room_id();
    auto* h = e.mutable_heat_snapshot();
    h->set_limit(10);
    h->set_window_start_ms(60000);
    h->set_window_end_ms(120000);
    h->set_as_of_ms(60100);
    for (auto room : {2u, 10u}) {
        auto* row = h->add_entries();
        row->set_room_id(room);
        row->set_live_id("L1");
        row->set_position(h->entries_size());
        row->set_score(8);
    }
    return e;
}

TEST(Heat, SnapshotAC13AC14AC15) {
    using namespace livemesh::signaling;
    auto valid = heatReply(1);
    EXPECT_TRUE(std::holds_alternative<pb::Envelope>(DecodeSession(valid.SerializeAsString())));
    for (int n = 0; n < 14; ++n) {
        auto bad = valid;
        auto* h = bad.mutable_heat_snapshot();
        auto* row = h->mutable_entries(1);
        switch (n) {
            case 0: h->set_window_start_ms(60001); break;
            case 1: h->set_window_end_ms(180000); break;
            case 2: h->set_as_of_ms(120000); break;
            case 3: h->set_limit(1); break;
            case 4: row->set_room_id(2); break;
            case 5: row->clear_live_id(); break;
            case 6: row->set_position(3); break;
            case 7: row->set_score(0); break;
            case 8: row->set_score(9); break;
            case 9: row->set_room_id(1); break;
            case 10: bad.set_room_id(1001); break;
            case 11: bad.clear_session_id(); break;
            case 12: h->mutable_entries(0)->set_score(1ull << 53); break;
            case 13: row->set_room_id(0); break;
        }
        auto result = DecodeSession(bad.SerializeAsString());
        ASSERT_TRUE(std::holds_alternative<DecodeError>(result));
        EXPECT_EQ(std::get<DecodeError>(result), DecodeError::InvalidEnvelope) << n;
    }
}

TEST_F(InteractionTest, HeatIndependentAC09AC10AC11AC12AC14AC15) {
    Command cmd{Action::Hot};
    for (auto k : {0u, 51u}) {
        cmd.limit = k;
        EXPECT_TRUE(s.Issue(cmd, base).empty());
    }
    cmd.limit = 10;
    pb::Envelope query;
    ASSERT_TRUE(query.ParseFromString(s.Issue(cmd, base)));
    EXPECT_EQ(query.request_id(), "hot-1");
    EXPECT_EQ(query.room_id(), 0u);
    EXPECT_EQ(query.get_hot_rooms().limit(), 10u);
    EXPECT_TRUE(s.Issue(cmd, base).empty());
    EXPECT_EQ(s.HeatError(), "HEAT_QUERY_PENDING");
    enter();
    EXPECT_FALSE(s.Issue({Action::Rank}, base).empty());
    EXPECT_FALSE(s.ExpireHeat(base + 4999ms));
    EXPECT_TRUE(s.ExpireHeat(base + 5s));
    EXPECT_FALSE(s.ExpireHeat(base + 5s));
    ASSERT_FALSE(s.Issue(cmd, base + 5s).empty());
    EXPECT_EQ(receive(heatReply(1), base + 5s).kind, Kind::Ignored);
    for (int n = 0; n < 4; ++n) {
        auto bad = heatReply(2);
        if (n == 0) bad.set_request_id("hot-3");
        if (n == 1) bad.set_session_id("wrong");
        if (n == 2) bad.mutable_heat_snapshot()->set_limit(50);
        if (n == 3) {
            bad.clear_session_id();
            bad.mutable_error()->set_code("UNKNOWN");
        }
        try {
            receive(bad, base + 5s);
            FAIL() << n;
        } catch (const std::runtime_error& e) {
            EXPECT_STREQ(e.what(), n == 3 ? "INVALID_ENVELOPE" : "CORRELATION_MISMATCH");
        }
    }
    auto got = receive(heatReply(2), base + 5s);
    ASSERT_EQ(got.kind, Kind::Heat);
    ASSERT_EQ(got.heat.entries.size(), 2u);
    EXPECT_EQ(got.heat.entries.back().room, 10u);
    EXPECT_TRUE(s.RankPending());
}

pb::Envelope rankReply(int n, int revision = 2) {
    auto e = frame("rank-" + std::to_string(n));
    auto* r = e.mutable_rank_snapshot();
    r->set_joined_revision(revision);
    r->set_live_id("L1");
    r->set_limit(10);
    r->set_as_of_ms(1000);
    r->set_lag_ms(20);
    return e;
}

TEST_F(InteractionTest, RankInputAC06AC08) {
    Command cmd{Action::Rank};
    EXPECT_TRUE(s.Issue(cmd, base).empty());
    EXPECT_EQ(s.RankError(), "NOT_IN_ROOM");
    enter(1, 2, false);
    EXPECT_TRUE(s.Issue(cmd, base).empty());
    EXPECT_EQ(s.RankError(), "LIVE_NOT_ACTIVE");
    auto live = frame("live-event-2");
    auto* l = live.mutable_live_snapshot();
    l->set_live_id("L1");
    l->set_phase(pb::LIVE);
    l->set_revision(2);
    receive(live);
    EXPECT_EQ(cmd.limit, 10u);
    int n = 0;
    for (auto k : {0u, 51u, 10u, 1u, 50u}) {
        cmd.limit = k;
        auto data = s.Issue(cmd, base);
        if (k == 0 || k > 50) {
            EXPECT_TRUE(data.empty());
            EXPECT_FALSE(s.RankPending());
            continue;
        }
        pb::Envelope req;
        ASSERT_TRUE(req.ParseFromString(data));
        EXPECT_EQ(req.request_id(), "rank-" + std::to_string(++n));
        EXPECT_EQ(req.session_id(), "user");
        EXPECT_EQ(req.room_id(), 1001u);
        EXPECT_EQ(req.get_room_rank().joined_revision(), 2u);
        EXPECT_EQ(req.get_room_rank().live_id(), "L1");
        EXPECT_EQ(req.get_room_rank().limit(), k);
        auto e = rankReply(n);
        e.mutable_rank_snapshot()->set_limit(k);
        const auto event = receive(e);
        ASSERT_EQ(event.kind, Kind::Rank);
        EXPECT_TRUE(event.rank.entries.empty());
        EXPECT_FALSE(event.rank.self);
        EXPECT_EQ(event.rank.lag_ms, 20u);
    }
}

TEST_F(InteractionTest, RankCorrelationAC17AC18) {
    enter();
    ASSERT_FALSE(s.Issue({Action::Rank}, base).empty());
    for (int i = 0; i < 9; ++i) {
        auto e = rankReply(1);
        auto* r = e.mutable_rank_snapshot();
        switch (i) {
            case 0: e.set_session_id("other"); break;
            case 1: e.set_request_id("rank-2"); break;
            case 2: e.set_room_id(1002); break;
            case 3: r->set_joined_revision(3); break;
            case 4: r->set_live_id("L2"); break;
            case 5: r->set_limit(1); break;
            case 6: e.set_request_id("rank-01"); break;
            case 7: {
                r->set_version(1);
                auto* row = r->add_entries();
                row->set_user_id("B");
                row->set_score(1);
                row->set_position(1);
                *r->mutable_self() = *row;
                break;
            }
            case 8: e.clear_session_id(); e.clear_room_id(); e.mutable_error()->set_code("UNKNOWN"); break;
        }
        try {
            receive(e);
            FAIL() << i;
        } catch (const std::runtime_error& err) {
            EXPECT_STREQ(err.what(), i < 7 ? "CORRELATION_MISMATCH" : "INVALID_ENVELOPE") << i;
        }
    }
}

TEST_F(InteractionTest, RankConcurrentTimeoutAC14AC15) {
    enter();
    EXPECT_FALSE(s.Issue({Action::Rank}, base).empty());
    EXPECT_TRUE(s.Issue({Action::Rank}, base).empty());
    EXPECT_EQ(s.RankError(), "RANK_QUERY_PENDING");
    EXPECT_FALSE(s.Issue({Action::GetRoom, 1001}, base + 1s).empty());
    EXPECT_EQ(receive(send(base + 1s), base + 1s).kind, Kind::ChatAccepted);
    EXPECT_EQ(receive(like(base + 1s), base + 1s).kind, Kind::LikeAccepted);
    EXPECT_FALSE(s.ExpireRank(base + 4999ms));
    pb::Envelope ping;
    ASSERT_TRUE(ping.ParseFromString(s.Poll(base + 5s)));
    EXPECT_TRUE(ping.has_ping());
    EXPECT_EQ(s.Next(), base + 5s);
    EXPECT_TRUE(s.ExpireRank(base + 5s));
    EXPECT_FALSE(s.ExpireRank(base + 5s));
    EXPECT_TRUE(s.Poll(base + 5s).empty());
    ASSERT_TRUE(s.QueryPending());
    EXPECT_FALSE(s.Issue({Action::Rank}, base + 5s).empty());
    EXPECT_EQ(receive(rankReply(1), base + 5s).kind, Kind::Ignored);
    auto err = frame("rank-1");
    err.clear_session_id();
    err.clear_room_id();
    err.mutable_error()->set_code("RANK_UNAVAILABLE");
    EXPECT_EQ(receive(err, base + 5s).kind, Kind::Ignored);
    EXPECT_TRUE(s.RankPending());
    err.set_request_id("rank-2");
    EXPECT_EQ(receive(err, base + 5s).error, "RANK_UNAVAILABLE");
    EXPECT_FALSE(s.Issue({Action::Rank}, base + 5s).empty());
    EXPECT_EQ(receive(rankReply(3), base + 10s).error, "RANK_QUERY_TIMEOUT");
    EXPECT_FALSE(s.ExpireRank(base + 10s));
}

TEST_F(InteractionTest, RankInvalidationAC16) {
    enter();
    s.Issue({Action::Leave, 1001}, base);
    ASSERT_FALSE(s.Issue({Action::Rank}, base).empty());
    auto left = frame("room-2");
    left.mutable_left()->set_revision(3);
    receive(left);
    EXPECT_FALSE(s.RankPending());
    enter(3, 4);
    ASSERT_FALSE(s.Issue({Action::Rank}, base).empty());
    EXPECT_EQ(receive(rankReply(1)).kind, Kind::Ignored);
    auto l = frame("live-event-3");
    auto* snap = l.mutable_live_snapshot();
    snap->set_live_id("L1");
    snap->set_revision(3);
    snap->set_phase(pb::ENDED);
    receive(l);
    EXPECT_FALSE(s.RankPending());
    snap->set_live_id("L2");
    snap->set_phase(pb::LIVE);
    snap->set_revision(5);
    receive(l);
    ASSERT_FALSE(s.Issue({Action::Rank}, base).empty());
    EXPECT_EQ(receive(rankReply(2, 4)).kind, Kind::Ignored);
    auto fresh = rankReply(3, 4);
    fresh.mutable_rank_snapshot()->set_live_id("L2");
    EXPECT_EQ(receive(fresh).kind, Kind::Rank);
}
}  // namespace
