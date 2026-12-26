#include "livemesh/signaling/codec.hpp"

#include <gtest/gtest.h>

namespace {
using livemesh::client::v1::Envelope;
using livemesh::signaling::DecodeError;

TEST(Signaling, HotStatusAC17AC18) {
    using namespace livemesh::signaling;
    Envelope e;
    e.set_version(1);
    e.set_request_id("degradation-1");
    e.set_room_id(1001);
    e.set_session_id("s");
    auto* m = e.mutable_degradation_changed();
    m->set_live_id("L1");
    m->set_joined_revision(2);
    m->set_revision(1);
    const auto valid = [&] {
        return std::holds_alternative<Envelope>(DecodeSession(e.SerializeAsString() + "\xa0\x06\x01"));
    };
    EXPECT_FALSE(valid());
    for (auto n : {0u, 1u, 2u, 3u, 4u}) {
        m->set_level(n);
        EXPECT_EQ(valid(), n <= 3);
    }
    m->set_level(1);
    m->clear_revision();
    EXPECT_FALSE(valid());
    m->set_revision(1);
    m->clear_joined_revision();
    EXPECT_FALSE(valid());
    m->set_joined_revision(2);
    m->clear_live_id();
    EXPECT_FALSE(valid());
}

TEST(Signaling, HotRetryAC03AC19) {
    Envelope e;
    e.set_version(1);
    e.set_request_id("join-1");
    auto* err = e.mutable_error();
    err->set_code("ROOM_BUSY");
    const auto accepted = [&] {
        return std::holds_alternative<Envelope>(livemesh::signaling::DecodeSession(e.SerializeAsString()));
    };
    EXPECT_TRUE(accepted());
    for (const auto ms : {0, 1, 1000, 1001}) {
        err->DiscardUnknownFields();
        err->GetReflection()->MutableUnknownFields(err)->AddVarint(2, ms);
        EXPECT_EQ(accepted(), ms == 1 || ms == 1000) << ms;
    }
    err->DiscardUnknownFields();
    err->GetReflection()->MutableUnknownFields(err)->AddVarint(2, 100);
    err->set_code("CHAT_BUSY");
    EXPECT_FALSE(accepted());
    const auto* retry = err->GetDescriptor()->FindFieldByNumber(2);
    ASSERT_NE(retry, nullptr);
    EXPECT_EQ(retry->name(), "retry_after_ms");
    EXPECT_TRUE(retry->has_presence());
}

TEST(Signaling, PayloadContract) {
    const auto* payload = Envelope::descriptor()->FindOneofByName("payload");
    ASSERT_NE(payload, nullptr);
    ASSERT_EQ(payload->field_count(), 43);
    for (auto [number, name] : {std::pair{25,"resume"}, {26,"resumed"}, {27,"ack_events"},
                                {5,"event_seq"}, {6,"command_id"},
                                {46,"get_command_result"}, {47,"command_result"}}) {
        const auto* f = Envelope::descriptor()->FindFieldByNumber(number);
        ASSERT_NE(f, nullptr);
        EXPECT_EQ(f->name(), name);
        EXPECT_EQ(f->containing_oneof(), (number == 5 || number == 6) ? nullptr : payload);
    }
    auto* level = Envelope::descriptor()->FindFieldByNumber(84);
    ASSERT_NE(level, nullptr);
    EXPECT_EQ(level->name(), "degradation_changed");
    EXPECT_EQ(level->containing_oneof(), payload);
    ASSERT_EQ(level->message_type()->field_count(), 4);
    EXPECT_TRUE(level->message_type()->field(3)->has_presence());
    auto* hot = Envelope::descriptor()->FindFieldByNumber(82);
    auto* heat = Envelope::descriptor()->FindFieldByNumber(83);
    ASSERT_NE(hot, nullptr);
    ASSERT_NE(heat, nullptr);
    EXPECT_EQ(hot->name(), "get_hot_rooms");
    EXPECT_EQ(heat->name(), "heat_snapshot");
    EXPECT_EQ(hot->containing_oneof(), payload);
    EXPECT_EQ(heat->containing_oneof(), payload);
    ASSERT_EQ(hot->message_type()->field_count(), 1);
    EXPECT_EQ(hot->message_type()->field(0)->type_name(), std::string("uint32"));
    ASSERT_EQ(heat->message_type()->field_count(), 5);
    auto* entries = heat->message_type()->FindFieldByNumber(5);
    ASSERT_TRUE(entries && entries->is_repeated());
    EXPECT_EQ(entries->message_type()->name(), "HeatEntry");
    ASSERT_EQ(entries->message_type()->field_count(), 4);
    EXPECT_EQ(entries->message_type()->field(3)->type_name(), std::string("uint64"));
    auto* rank = Envelope::descriptor()->FindFieldByNumber(80);
    auto* snapshot = Envelope::descriptor()->FindFieldByNumber(81);
    ASSERT_NE(rank, nullptr);
    ASSERT_NE(snapshot, nullptr);
    EXPECT_EQ(rank->name(), "get_room_rank");
    EXPECT_EQ(rank->containing_oneof(), payload);
    EXPECT_EQ(snapshot->name(), "rank_snapshot");
    EXPECT_EQ(snapshot->containing_oneof(), payload);
    ASSERT_EQ(rank->message_type()->field_count(), 3);
    ASSERT_EQ(snapshot->message_type()->field_count(), 8);
    EXPECT_TRUE(snapshot->message_type()->field(3)->is_repeated());
    EXPECT_EQ(snapshot->message_type()->field(4)->message_type()->name(), "RankEntry");
    EXPECT_EQ(snapshot->message_type()->field(5)->name(), "as_of_ms");
    ASSERT_EQ(Envelope::descriptor()->field_count(), 49);
    for (int id : {12, 100}) EXPECT_EQ(Envelope::descriptor()->FindFieldByNumber(id), nullptr);
    int chat_tag = 70;
    for (const auto* name : {"send_chat", "interaction_ack", "interaction_batch", "like"}) {
        const auto* f = Envelope::descriptor()->FindFieldByName(name);
        ASSERT_NE(f, nullptr);
        EXPECT_EQ(f->number(), chat_tag++);
        EXPECT_EQ(f->containing_oneof(), payload);
    }
    namespace pb = livemesh::client::v1;
    auto* like = Envelope::descriptor()->FindFieldByNumber(73)->message_type();
    ASSERT_EQ(like->name(), "Like");
    ASSERT_EQ(like->field_count(), 3);
    EXPECT_EQ(like->field(0)->name(), "live_id");
    EXPECT_EQ(like->field(1)->name(), "joined_revision");
    EXPECT_EQ(like->field(2)->name(), "event_id");
    const auto* total = pb::Joined::descriptor()->FindFieldByNumber(6);
    ASSERT_NE(total, nullptr);
    EXPECT_TRUE(total->has_presence());
    EXPECT_EQ(total->name(), "like_total");
    const auto* kind = pb::InteractionAck::descriptor()->FindFieldByNumber(5);
    ASSERT_NE(kind, nullptr);
    EXPECT_EQ(kind->enum_type()->FindValueByNumber(2)->name(), "INTERACTION_LIKE");
    auto* likes = pb::InteractionBatch::descriptor()->FindFieldByNumber(5);
    ASSERT_NE(likes, nullptr);
    EXPECT_EQ(likes->message_type()->name(), "LikeDelta");
    int mic_tag = 60;
    for (const auto* name : {"apply_mic", "decide_mic", "leave_mic", "mic_query", "mic_status",
                             "mic_requested", "mic_updated", "mic_changed"}) {
        const auto* f = Envelope::descriptor()->FindFieldByName(name);
        ASSERT_NE(f, nullptr);
        EXPECT_EQ(f->number(), mic_tag++);
        EXPECT_EQ(f->containing_oneof(), payload);
    }
    const auto* mic = livemesh::client::v1::Joined::descriptor()->FindFieldByName("mic");
    ASSERT_NE(mic, nullptr);
    EXPECT_EQ(mic->number(), 5);
    EXPECT_EQ(mic->message_type()->name(), "MicChanged");
    int watch_tag = 50;
    for (const auto* name : {"watch_query", "watch_status", "watch_changed"}) {
        const auto* field = Envelope::descriptor()->FindFieldByName(name);
        ASSERT_NE(field, nullptr);
        EXPECT_EQ(field->containing_oneof(), payload);
        EXPECT_EQ(field->number(), watch_tag++);
        EXPECT_EQ(field->type(), google::protobuf::FieldDescriptor::TYPE_MESSAGE);
    }
    int live_tag = 40;
    for (const auto* name : {"start_live", "stop_live", "get_operation", "operation_status", "live_snapshot",
                             "publish_access"}) {
        const auto* field = Envelope::descriptor()->FindFieldByName(name);
        ASSERT_NE(field, nullptr);
        EXPECT_EQ(field->number(), live_tag++);
        EXPECT_EQ(field->containing_oneof(), payload);
        EXPECT_EQ(field->type(), google::protobuf::FieldDescriptor::TYPE_MESSAGE);
    }
    const auto* live = livemesh::client::v1::Joined::descriptor()->FindFieldByName("live");
    ASSERT_NE(live, nullptr);
    EXPECT_EQ(live->number(), 4);
    EXPECT_EQ(live->message_type()->name(), "LiveSnapshot");
    int room_tag = 30;
    for (const auto* name : {"leave_room", "left", "room_snapshot", "get_room", "room_profile"}) {
        const auto* field = Envelope::descriptor()->FindFieldByName(name);
        ASSERT_NE(field, nullptr);
        EXPECT_EQ(field->number(), room_tag++);
        EXPECT_EQ(field->containing_oneof(), payload);
        EXPECT_EQ(field->type(), google::protobuf::FieldDescriptor::TYPE_MESSAGE);
    }
    const auto* session = Envelope::descriptor()->FindFieldByName("session_id");
    ASSERT_NE(session, nullptr);
    EXPECT_EQ(session->number(), 3);
    EXPECT_EQ(session->type(), google::protobuf::FieldDescriptor::TYPE_STRING);
    int tag = 20;
    for (const auto* name : {"connect", "connected", "ping", "pong", "error"}) {
        const auto* field = Envelope::descriptor()->FindFieldByName(name);
        ASSERT_NE(field, nullptr);
        EXPECT_EQ(field->number(), tag++);
        EXPECT_EQ(field->containing_oneof(), payload);
        EXPECT_EQ(field->type(), google::protobuf::FieldDescriptor::TYPE_MESSAGE);
    }
    EXPECT_EQ(Envelope::kVersionFieldNumber, 1);
    EXPECT_EQ(Envelope::kRequestIdFieldNumber, 2);
    EXPECT_EQ(Envelope::kRoomIdFieldNumber, 4);
    EXPECT_EQ(Envelope::kJoinRoomFieldNumber, 10);
    EXPECT_EQ(Envelope::kJoinedFieldNumber, 11);
    using namespace livemesh::client::v1;
    EXPECT_EQ(Joined::kRoomTitleFieldNumber, 1);
    EXPECT_EQ(Joined::kSelfUserIdFieldNumber, 2);
    EXPECT_EQ(Joined::kRosterFieldNumber, 3);
    EXPECT_EQ(Left::kRevisionFieldNumber, 1);
    EXPECT_EQ(RoomSnapshot::kRosterFieldNumber, 1);
    EXPECT_EQ(RoomProfile::kRoomTitleFieldNumber, 1);
    EXPECT_EQ(RoomProfile::kOwnerIdFieldNumber, 2);
    EXPECT_EQ(RoomProfile::kProfileVersionFieldNumber, 3);
    EXPECT_EQ(Roster::kRevisionFieldNumber, 1);
    EXPECT_EQ(Roster::kMembersFieldNumber, 2);
    EXPECT_EQ(Member::kUserIdFieldNumber, 1);
    EXPECT_EQ(Member::kNicknameFieldNumber, 2);
    EXPECT_EQ(Member::kRoleFieldNumber, 3);
    EXPECT_EQ(HOST, 1);
    EXPECT_EQ(VIEWER, 2);
}

TEST(Signaling, SessionResponseAC01) {
    Envelope reply;
    reply.set_version(1);
    reply.set_request_id("login");
    reply.set_session_id("session");
    reply.mutable_connected()->set_heartbeat_interval_ms(5000);
    EXPECT_TRUE(std::holds_alternative<livemesh::signaling::DecodeError>(
        livemesh::signaling::DecodeSession(reply.SerializeAsString())));
    auto* token = reply.connected().GetDescriptor()->FindFieldByNumber(2);
    ASSERT_NE(token, nullptr);
    reply.connected().GetReflection()->SetString(reply.mutable_connected(), token, std::string(32,'x'));
    const auto result = livemesh::signaling::DecodeSession(reply.SerializeAsString());
    const auto* got = std::get_if<Envelope>(&result);
    ASSERT_NE(got, nullptr);
    EXPECT_EQ(got->session_id(), "session");
    EXPECT_EQ(got->request_id(), "login");
    EXPECT_EQ(got->connected().heartbeat_interval_ms(), 5000u);
}

TEST(Signaling, EncodeJoinRoom) {
    Envelope request;
    ASSERT_TRUE(request.ParseFromString(
        livemesh::signaling::EncodeJoinRoom("join-0007", 9007199254740993ULL, "小林")));
    EXPECT_EQ(request.version(), 1u);
    EXPECT_EQ(request.request_id(), "join-0007");
    EXPECT_EQ(request.room_id(), 9007199254740993ULL);
    ASSERT_TRUE(request.has_join_room());
    EXPECT_EQ(request.join_room().nickname(), "小林");
}

Envelope Response() {
    Envelope env;
    env.set_version(1);
    env.set_request_id("join-0007");
    env.set_room_id(9007199254740993ULL);
    env.mutable_joined()->set_room_title("晚间直播");
    return env;
}

TEST(Signaling, DecodeJoined) {
    const auto result = livemesh::signaling::DecodeJoined(Response().SerializeAsString());
    const auto* response = std::get_if<Envelope>(&result);
    ASSERT_NE(response, nullptr);
    EXPECT_EQ(response->version(), 1u);
    EXPECT_EQ(response->request_id(), "join-0007");
    EXPECT_EQ(response->room_id(), 9007199254740993ULL);
    ASSERT_TRUE(response->has_joined());
    EXPECT_EQ(response->joined().room_title(), "晚间直播");
}

void ExpectRejected(const std::string& bytes, DecodeError want) {
    auto result = livemesh::signaling::DecodeJoined(bytes);
    auto* error = std::get_if<DecodeError>(&result);
    ASSERT_NE(error, nullptr);
    EXPECT_EQ(*error, want);
}

TEST(Signaling, RejectUnsupportedVersion) {
    auto env = Response();
    env.set_version(2);
    ExpectRejected(env.SerializeAsString(), DecodeError::UnsupportedVersion);
    env.clear_version();
    ExpectRejected(env.SerializeAsString(), DecodeError::UnsupportedVersion);
    ExpectRejected(env.SerializeAsString() + std::string{"\x08\x00", 2}, DecodeError::UnsupportedVersion);
}

TEST(Signaling, TruncatedThenValid) {
    const auto good = Response().SerializeAsString();
    // A final Joined tag with a declared length of two but only one byte.
    ExpectRejected(good + "\x5a\x02\x0a", DecodeError::MalformedMessage);
    const auto next = livemesh::signaling::DecodeJoined(good);
    ASSERT_TRUE(std::holds_alternative<Envelope>(next));
    EXPECT_EQ(std::get<Envelope>(next).joined().room_title(), "晚间直播");
}

TEST(Signaling, RejectInvalidIds) {
    auto env = Response();
    env.clear_request_id();
    ExpectRejected(env.SerializeAsString(), DecodeError::InvalidEnvelope);
    env.set_version(2);
    ExpectRejected(env.SerializeAsString(), DecodeError::UnsupportedVersion);
    env = Response();
    env.clear_room_id();
    ExpectRejected(env.SerializeAsString(), DecodeError::InvalidEnvelope);
}

TEST(Signaling, RejectUnexpectedPayload) {
    auto env = Response();
    env.clear_payload();
    ExpectRejected(env.SerializeAsString(), DecodeError::UnexpectedPayload);
    ExpectRejected(env.SerializeAsString() + std::string{"\x62\x00", 2}, DecodeError::UnexpectedPayload);
    env.mutable_join_room();
    ExpectRejected(env.SerializeAsString(), DecodeError::UnexpectedPayload);
    env.clear_room_id();
    ExpectRejected(env.SerializeAsString(), DecodeError::InvalidEnvelope);
}

TEST(Signaling, EmptyTitleIsStillJoined) {
    auto env = Response();
    env.mutable_joined()->clear_room_title();
    const auto result = livemesh::signaling::DecodeJoined(env.SerializeAsString());
    const auto* response = std::get_if<Envelope>(&result);
    ASSERT_NE(response, nullptr);
    ASSERT_TRUE(response->has_joined());
    EXPECT_TRUE(response->joined().room_title().empty());
}
}  // namespace

TEST(Signaling, OnlineRosterAC01AC20) {
    using namespace livemesh::client::v1;
    using namespace livemesh::signaling;
    Envelope e;
    e.set_version(1);
    e.set_request_id("room-1");
    e.set_session_id("current");
    e.set_room_id(1001);
    e.set_event_seq(1);
    auto* j = e.mutable_joined();
    j->set_self_user_id("B");
    j->set_room_title("晚间直播");
    auto* r = j->mutable_roster();
    r->set_revision(1);
    auto* m = r->add_members();
    m->set_role(VIEWER);
    m->set_user_id("B");
    m->set_nickname("小林");
    EXPECT_TRUE(std::holds_alternative<Envelope>(DecodeSession(e.SerializeAsString())));
    for (int i = 0; i < 10; ++i) {
        auto copy = e;
        auto* b = copy.mutable_joined();
        auto* list = b->mutable_roster();
        auto* first = list->mutable_members(0);
        switch (i) {
            case 0:
                b->clear_roster();
                break;
            case 1:
                list->set_revision(0);
                break;
            case 2:
                first->clear_user_id();
                break;
            case 3:
                *list->add_members() = *first;
                break;
            case 4:
                b->set_self_user_id("A");
                break;
            case 5:
                first->clear_role();
                break;
            case 6:
                first->set_role(HOST);
                *list->add_members() = *first;
                list->mutable_members(1)->set_user_id("A");
                break;
            case 7:
                b->clear_self_user_id();
                break;
            case 8:
                copy.clear_session_id();
                break;
            case 9:
                copy.clear_room_id();
                break;
        }
        auto bad = DecodeSession(copy.SerializeAsString());
        ASSERT_TRUE(std::holds_alternative<DecodeError>(bad));
        EXPECT_EQ(std::get<DecodeError>(bad), DecodeError::InvalidEnvelope) << i;
    }
}

TEST(Signaling, MicAC26) {
    using namespace livemesh::client::v1;
    Envelope e;
    e.set_version(1);
    e.set_request_id("event");
    e.set_session_id("s");
    e.set_room_id(1001);
    auto valid = [&] {
        return std::holds_alternative<Envelope>(livemesh::signaling::DecodeSession(e.SerializeAsString()));
    };
    e.set_event_seq(2);
    auto* m = e.mutable_mic_changed();
    m->set_live_id("L1");
    m->set_revision(1);
    m->set_seat(1);
    EXPECT_TRUE(valid());
    m->set_seat(2);
    EXPECT_FALSE(valid());
    e.clear_event_seq();
    auto* u = e.mutable_mic_updated();
    u->set_joined_revision(2);
    auto* s = u->mutable_status();
    s->set_user_id("B");
    s->set_application_id("Q1");
    s->set_live_id("L1");
    s->set_revision(1);
    s->set_state(MIC_WAITING);
    EXPECT_TRUE(valid());
    u->set_access("invalid");
    EXPECT_FALSE(valid());
    s->set_state(MIC_ACTIVE);
    EXPECT_TRUE(valid());
    const auto* field = MicUpdated::descriptor()->FindFieldByName("subscribe_access");
    ASSERT_NE(field, nullptr);
    EXPECT_EQ(field->number(), 4);
    EXPECT_EQ(field->type(), google::protobuf::FieldDescriptor::TYPE_STRING);
    u->set_subscribe_access("host-only");
    EXPECT_FALSE(valid()); // one recipient, never both grants
    u->clear_access();
    EXPECT_TRUE(valid());
    s->set_state(MIC_RESERVED);
    EXPECT_FALSE(valid());
    s->set_state(MIC_ACTIVE);
    s->clear_application_id();
    EXPECT_FALSE(valid());
    e.mutable_apply_mic()->set_live_id("L1");
    EXPECT_FALSE(valid());
}

TEST(Signaling, LikesAC06AC07AC16) {
    using namespace livemesh::signaling;
    namespace pb = livemesh::client::v1;
    Envelope e;
    e.set_version(1);
    e.set_session_id("test");
    e.set_room_id(1001);
    e.set_request_id("like-1");
    auto valid = [&] { return std::holds_alternative<Envelope>(
        DecodeSession(e.SerializeAsString() + "\xa0\x06\x01")); };
    e.mutable_like();
    EXPECT_FALSE(valid());
    auto* a = e.mutable_interaction_ack();
    a->set_live_id("L1");
    a->set_joined_revision(2);
    a->set_event_id(std::string(16,'x'));
    EXPECT_FALSE(valid());
    a->set_kind(static_cast<pb::InteractionKind>(9));
    EXPECT_FALSE(valid());
    a->set_kind(pb::INTERACTION_LIKE);
    EXPECT_TRUE(valid());
    auto* b = e.mutable_interaction_batch();
    b->set_live_id("L1");
    b->set_joined_revision(2);
    b->set_batch_id(1);
    auto* l = b->mutable_likes();
    l->set_total(10);
    EXPECT_FALSE(valid());
    l->set_delta(10);
    EXPECT_TRUE(valid());
    l->set_total(9);
    EXPECT_FALSE(valid());
    l->set_total(12);
    l->set_delta(11);
    EXPECT_FALSE(valid());
    l->set_delta(2);
    auto* c = b->add_chats();
    c->set_text("hello");
    c->set_user_id("B");
    EXPECT_FALSE(valid());
    e.set_event_seq(1);
    auto* j = e.mutable_joined();
    j->set_self_user_id("A");
    j->set_room_title("room");
    j->mutable_roster()->set_revision(2);
    auto* m = j->mutable_roster()->add_members();
    m->set_user_id("A");
    m->set_role(pb::HOST);
    j->set_like_total(0);
    EXPECT_FALSE(valid());
    j->mutable_live()->set_live_id("L1");
    j->mutable_live()->set_phase(pb::LIVE);
    j->mutable_live()->set_revision(2);
    j->mutable_mic()->set_live_id("L1");
    j->mutable_mic()->set_seat(1);
    j->mutable_mic()->set_revision(1);
    EXPECT_TRUE(valid());
    j->clear_like_total();
    EXPECT_FALSE(valid());
}

TEST(Signaling, ChatAC05AC06AC20) {
    using namespace livemesh::signaling;
    Envelope e;
    e.set_version(1);
    e.set_session_id("test");
    e.set_room_id(1001);
    e.set_request_id("chat-3");
    auto valid = [&]{ return std::holds_alternative<Envelope>(
        DecodeSession(e.SerializeAsString() + "\xa0\x06\x01")); };
    e.mutable_send_chat();
    EXPECT_FALSE(valid());
    auto* ack = e.mutable_interaction_ack();
    ack->set_kind(livemesh::client::v1::INTERACTION_CHAT);
    ack->set_live_id("L1");
    ack->set_joined_revision(3);
    ack->set_event_id(std::string(16, 'x'));
    EXPECT_TRUE(valid());
    ack->clear_event_id();
    EXPECT_FALSE(valid());
    auto* b = e.mutable_interaction_batch();
    b->set_batch_id(1);
    b->set_joined_revision(3);
    b->set_live_id("L1");
    EXPECT_FALSE(valid());
    auto* m = b->add_chats();
    m->set_user_id("B");
    m->set_text(std::string(293,'x')+"👋好");
    EXPECT_TRUE(valid());
    for (auto text : {"", " \u3000", "A\t", "ok\u2028", "\x1b[0m", "a\n", "\xc2\x80", "x\u2029"}) {
        m->set_text(text);
        EXPECT_FALSE(valid());
    }
    m->set_text(std::string(301, 'a'));
    EXPECT_FALSE(valid());
    m->set_text("go 中文");
    m->set_user_id("D");
    EXPECT_FALSE(valid());
    m->set_user_id("B");
    b->set_batch_id(0);
    EXPECT_FALSE(valid());
    b->set_batch_id(1);
    for (int i=0; i<3; ++i) *b->add_chats() = *m;
    EXPECT_TRUE(valid());
    m->set_text(std::string(300, 'a'));
    *b->mutable_chats(1) = *m;
    *b->mutable_chats(2) = *m;
    EXPECT_FALSE(valid());
    m->set_text("x");
    *b->add_chats() = *m;
    EXPECT_FALSE(valid());
}

TEST(Signaling, RankBoundaryAC17AC18) {
    using namespace livemesh::signaling;
    using livemesh::client::v1::Envelope;
    Envelope e;
    e.set_version(1);
    e.set_request_id("rank-1");
    e.set_session_id("s");
    e.set_room_id(1001);
    auto* s = e.mutable_rank_snapshot();
    s->set_live_id("L1");
    s->set_limit(10);
    s->set_joined_revision(2);
    s->set_as_of_ms(1234);
    auto valid = [](const Envelope& msg) {
        return std::holds_alternative<Envelope>(DecodeSession(msg.SerializeAsString() + "\xa0\x06\x01"));
    };
    EXPECT_TRUE(valid(e));
    s->set_version(1);
    for (auto id : {"B", "C"}) {
        auto* row = s->add_entries();
        row->set_user_id(id);
        row->set_score(5);
        row->set_position(s->entries_size());
    }
    *s->mutable_self() = s->entries(1);
    EXPECT_TRUE(valid(e));
    for (int i = 0; i < 13; ++i) {
        auto bad = e;
        auto* b = bad.mutable_rank_snapshot();
        switch (i) {
            case 0: b->set_limit(1); break;
            case 1: b->mutable_entries(1)->set_user_id("B"); break;
            case 2: b->mutable_entries(1)->set_position(3); break;
            case 3: b->mutable_entries(0)->set_score(0); break;
            case 4: b->mutable_entries(1)->set_score(6); break;
            case 5: b->mutable_self()->set_score(2); break;
            case 6: b->clear_as_of_ms(); break;
            case 7: b->clear_version(); break;
            case 8: b->set_limit(51); break;
            case 9: b->mutable_entries(0)->set_user_id("C");
                    b->mutable_entries(1)->set_user_id("B"); b->clear_self(); break;
            case 10: b->mutable_entries(0)->set_score(1ULL << 53); break;
            case 11: b->clear_joined_revision(); break;
            case 12: b->mutable_entries(0)->set_user_id("A"); break;
        }
        auto decoded = DecodeSession(bad.SerializeAsString());
        ASSERT_TRUE(std::holds_alternative<DecodeError>(decoded)) << i;
        EXPECT_EQ(std::get<DecodeError>(decoded), DecodeError::InvalidEnvelope) << i;
    }
    s->set_limit(1);
    s->mutable_entries()->RemoveLast();
    EXPECT_TRUE(valid(e));
    s->mutable_self()->set_position(3);
    EXPECT_FALSE(valid(e));
}

TEST(Signaling, CommandResultAndIdAC49) {
    using namespace livemesh::signaling;
    namespace pb = livemesh::client::v1;
    using pb::Envelope;
    const std::string valid_id = "0123456789abcdef0123456789abcdef";
    EXPECT_TRUE(ValidCommandId(valid_id));
    EXPECT_FALSE(ValidCommandId(""));
    EXPECT_FALSE(ValidCommandId("0123456789abcdef0123456789abcde"));
    EXPECT_FALSE(ValidCommandId("0123456789abcdef0123456789abcdef0"));
    EXPECT_FALSE(ValidCommandId("0123456789ABCDEF0123456789abcdef"));
    EXPECT_FALSE(ValidCommandId("0123456789abcdeg0123456789abcdef"));

    auto base_env = [&]() {
        Envelope e;
        e.set_version(1);
        e.set_request_id("live-1");
        e.set_session_id("s1");
        e.set_room_id(1001);
        return e;
    };
    auto ok = [](const Envelope& e) {
        return std::holds_alternative<Envelope>(DecodeSession(e.SerializeAsString()));
    };

    // Valid accepted start live result
    auto e1 = base_env();
    auto* cr1 = e1.mutable_command_result();
    cr1->set_command_id(valid_id);
    cr1->set_action(pb::COMMAND_START_LIVE);
    cr1->set_outcome(pb::COMMAND_ACCEPTED);
    auto* op = cr1->mutable_operation();
    op->set_live_id("L1");
    op->set_operation_id("P1");
    op->set_kind(pb::START);
    op->set_status(pb::SUCCEEDED);
    EXPECT_TRUE(ok(e1));

    // Top-level command_id on server response is rejected
    auto bad_top = e1;
    bad_top.set_command_id(valid_id);
    EXPECT_FALSE(ok(bad_top));

    // Mismatched operation kind vs action is rejected
    auto bad_kind = e1;
    bad_kind.mutable_command_result()->mutable_operation()->set_kind(pb::STOP);
    EXPECT_FALSE(ok(bad_kind));

    // Valid accepted mic result
    auto e2 = base_env();
    auto* cr2 = e2.mutable_command_result();
    cr2->set_command_id(valid_id);
    cr2->set_action(pb::COMMAND_APPLY_MIC);
    cr2->set_outcome(pb::COMMAND_ACCEPTED);
    auto* mic = cr2->mutable_mic();
    mic->set_application_id("Q1");
    mic->set_live_id("L1");
    mic->set_user_id("B");
    mic->set_state(pb::MIC_WAITING);
    mic->set_revision(1);
    EXPECT_TRUE(ok(e2));

    // Valid rejected result
    auto e3 = base_env();
    auto* cr3 = e3.mutable_command_result();
    cr3->set_command_id(valid_id);
    cr3->set_action(pb::COMMAND_STOP_LIVE);
    cr3->set_outcome(pb::COMMAND_REJECTED);
    cr3->set_error_code("LIVE_ENDED");
    EXPECT_TRUE(ok(e3));

    auto bad_rej = e3;
    bad_rej.mutable_command_result()->set_error_code("");
    EXPECT_FALSE(ok(bad_rej));

    // Valid STOP_PENDING and RESULT_UNKNOWN without detail
    for (auto outcome : {pb::COMMAND_STOP_PENDING, pb::COMMAND_RESULT_UNKNOWN}) {
        auto e4 = base_env();
        auto* cr4 = e4.mutable_command_result();
        cr4->set_command_id(valid_id);
        cr4->set_action(pb::COMMAND_STOP_LIVE);
        cr4->set_outcome(outcome);
        EXPECT_TRUE(ok(e4));
        cr4->set_error_code("EXTRA");
        EXPECT_FALSE(ok(e4));
    }
}
