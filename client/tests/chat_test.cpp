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
struct ChatTest : testing::Test {
    int seq = 0;
    bool fail = false;
    Session s{base, [this] {
                  if (fail) return std::string{};
                  return std::string(16, static_cast<char>(++seq));
              }};
    Event receive(const pb::Envelope& e, Time now = base) {
        return s.Receive(e.SerializeAsString(), now);
    }
    void SetUp() override {
        auto hello = frame("connect-1");
        hello.clear_room_id();
        hello.mutable_connected()->set_heartbeat_interval_ms(5000);
        receive(hello);
    }
    void enter(int n = 1, int revision = 2, bool live = true) {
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
            auto* l = j->mutable_live();
            l->set_live_id("L1");
            l->set_revision(2);
            l->set_phase(pb::LIVE);
            auto* seat = j->mutable_mic();
            seat->set_live_id("L1");
            seat->set_seat(1);
            seat->set_revision(1);
        }
        ASSERT_EQ(receive(e).kind, Kind::Joined);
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
        ack->set_live_id("L1");
        ack->set_joined_revision(2);
        ack->set_event_id(req.send_chat().event_id());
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

TEST_F(ChatTest, LocalInputAC03AC06) {
    EXPECT_TRUE(s.Issue(chat("a"), base).empty());
    EXPECT_EQ(s.ChatError(), "NOT_IN_ROOM");
    enter(1, 2, false);
    EXPECT_TRUE(s.Issue(chat("a"), base).empty());
    EXPECT_EQ(s.ChatError(), "LIVE_NOT_ACTIVE");
    for (auto text : {"a\x80", "\xc0\x80", "\xed\xa0\x80", "\xf4\x90\x80\x80", "x\xf0\x80\x80\x80",
                      "\xe0\x80\x80", "a\tb"}) {
        EXPECT_FALSE(livemesh::signaling::ValidChatText(text));
    }
}

TEST_F(ChatTest, FailedIdDoesNotSend) {
    enter();
    fail = true;
    EXPECT_TRUE(s.Issue(chat("a"), base).empty());
    EXPECT_EQ(s.ChatError(), "CHAT_ID_FAILED");
    fail = false;
    EXPECT_EQ(send().request_id(), "chat-1");
}

TEST_F(ChatTest, IndependentAC01AC15AC18) {
    enter();
    const auto now = base + 5s;
    ASSERT_FALSE(s.Poll(now).empty());
    auto first = send(now);
    ASSERT_FALSE(s.Issue({Action::GetRoom, 1001}, now).empty());
    ASSERT_FALSE(s.Issue({Action::Stop, 0, {}, "L1"}, now).empty());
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
    EXPECT_FALSE(s.QueryPending());
    EXPECT_TRUE(s.Busy());
}

TEST_F(ChatTest, TimeoutsAC19AC24) {
    enter();
    auto old = send();
    for (int i = 0; i < 3; i++) send();
    EXPECT_TRUE(s.Issue(chat("excess"), base).empty());
    EXPECT_EQ(s.ChatError(), "CHAT_PENDING_LIMIT");
    EXPECT_FALSE(s.ExpireChat(base + 4999ms));
    for (int i = 0; i < 4; i++) {
        const auto event = s.ExpireChat(base + 5s);
        ASSERT_TRUE(event);
        EXPECT_EQ(event->error, "CHAT_RESULT_UNKNOWN");
    }
    EXPECT_FALSE(s.ExpireChat(base + 5s));
    auto next = send(base + 5s);
    EXPECT_EQ(receive(old, base + 5s).kind, Kind::Ignored);
    EXPECT_EQ(receive(next, base + 6s).kind, Kind::ChatAccepted);
    EXPECT_EQ(receive(batch(1), base + 14s).kind, Kind::ChatBatch);
    EXPECT_THROW(s.Poll(base + 15s), std::runtime_error);
}

TEST_F(ChatTest, ScopeAC11AC12AC13) {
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

TEST_F(ChatTest, CorrelationAC20) {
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
}  // namespace
