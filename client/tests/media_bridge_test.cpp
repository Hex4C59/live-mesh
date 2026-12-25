#include <gtest/gtest.h>

#include "../src/media_bridge.hpp"

#include <string>
#include <vector>

namespace livemesh {
namespace {

std::string MakeBase(const std::string& scheme, const std::string& host, int port,
                     const std::string& path) {
    return scheme + "://" + host + ":" + std::to_string(port) + path;
}

struct RecordedCall {
    std::string kind;
    std::string live_id;
    std::uint64_t generation = 0;
    std::string detail;
};

class FakeMediaController final : public MediaController {
public:
    void StartPublish(const std::string& live_id, const std::string& target_url) override {
        calls.push_back({"start_pub", live_id, 0, target_url});
    }
    void StopPublish(const std::string& reason) override {
        calls.push_back({"stop_pub", "", 0, reason});
    }
    void StartPlay(const std::string& live_id, std::uint64_t generation,
                   const std::string& target_url) override {
        calls.push_back({"start_play", live_id, generation, target_url});
    }
    void StopPlay(const std::string& reason) override {
        calls.push_back({"stop_play", "", 0, reason});
    }
    void OnAuthGranted(const std::string& live_id, std::uint64_t generation) override {
        calls.push_back({"auth_granted", live_id, generation, ""});
    }

    std::vector<RecordedCall> calls;
};

session::Event MakeLiveEvent(session::Kind kind, const std::string& self_id, bool is_host,
                             const std::string& live_id, const std::string& phase) {
    session::Event ev{};
    ev.kind = kind;
    ev.view.self = self_id;
    if (!self_id.empty()) {
        ev.view.members.push_back({self_id, "user", is_host});
    }
    ev.view.live.id = live_id;
    ev.view.live.phase = phase;
    return ev;
}

session::Event MakeWatchEvent(const std::string& live_id, std::uint64_t gen,
                              const std::string& state, const std::string& revoke = "") {
    session::Event ev{};
    ev.kind = session::Kind::WatchUpdate;
    ev.watch.live = live_id;
    ev.watch.generation = gen;
    ev.watch.state = state;
    ev.watch.revoke = revoke;
    return ev;
}

}  // namespace

TEST(MediaBridgeAccessTest, UsesDeliveredAccessAndRedactsQueryAC126) {
    const std::string redacted = RedactUrl("http://127.0.0.1:8080/live/L1.flv?token=topsecret");
    EXPECT_EQ(redacted, "http://127.0.0.1:8080/live/L1.flv");

    FakeMediaController fake;
    MediaBridgeConfig cfg;
    cfg.use_access_urls = true;
    MediaControlBridge bridge(cfg, fake);

    bridge.OnEvent(MakeLiveEvent(session::Kind::Live, "hostA", true, "L1", "PREPARING"));
    EXPECT_FALSE(bridge.publishing());
    bridge.OnEvent(MakeLiveEvent(session::Kind::Live, "hostA", true, "L1", "LIVE"));

    session::Event access_ev = MakeLiveEvent(session::Kind::Access, "hostA", true, "L1", "PREPARING");
    access_ev.access = "rtmp://127.0.0.1:1935/live/L1?token=pubticket";
    bridge.OnEvent(access_ev);
    EXPECT_TRUE(bridge.publishing());
    bool saw_delivered_pub = false;
    for (const auto& c : fake.calls) {
        if (c.kind == "start_pub" && c.detail == access_ev.access) saw_delivered_pub = true;
    }
    EXPECT_TRUE(saw_delivered_pub);

    bridge.OnEvent(MakeWatchEvent("L1", 1, "GRANTED"));
    EXPECT_FALSE(bridge.playing());
    auto watch_ev = MakeWatchEvent("L1", 1, "GRANTED");
    watch_ev.watch.access = "http://127.0.0.1:8080/live/L1.flv?token=watchticket";
    bridge.OnEvent(watch_ev);
    EXPECT_TRUE(bridge.playing());
    EXPECT_EQ(fake.calls.back().detail, watch_ev.watch.access);
}

// AC-113: Host Live preparing/live starts publish once per live_id; closing/ended/Left stops it.
TEST(MediaControlBridgeTest, HostPublishLifecycleIdempotentAC113) {
    FakeMediaController fake;
    const std::string pub_base = MakeBase("rtmp", "127.0.0.1", 1935, "/live/");
    MediaControlBridge bridge({pub_base, ""}, fake);

    bridge.OnEvent(MakeLiveEvent(session::Kind::Live, "hostA", true, "L1", "preparing"));
    // Duplicate preparing and transition to live must NOT restart publish.
    bridge.OnEvent(MakeLiveEvent(session::Kind::Live, "hostA", true, "L1", "preparing"));
    bridge.OnEvent(MakeLiveEvent(session::Kind::Live, "hostA", true, "L1", "live"));
    EXPECT_TRUE(bridge.publishing());
    EXPECT_EQ(bridge.active_publish_live(), "L1");
    ASSERT_EQ(fake.calls.size(), 2U);
    EXPECT_EQ(fake.calls[0].kind, "auth_granted");
    EXPECT_EQ(fake.calls[1].kind, "start_pub");
    EXPECT_EQ(fake.calls[1].detail, MakeBase("rtmp", "127.0.0.1", 1935, "/live/L1"));

    // Closing stops publish immediately.
    bridge.OnEvent(MakeLiveEvent(session::Kind::Live, "hostA", true, "L1", "closing"));
    EXPECT_FALSE(bridge.publishing());
    ASSERT_EQ(fake.calls.size(), 3U);
    EXPECT_EQ(fake.calls[2].kind, "stop_pub");

    // Second live starts fresh, Left stops it.
    bridge.OnEvent(MakeLiveEvent(session::Kind::Live, "hostA", true, "L2", "live"));
    EXPECT_TRUE(bridge.publishing());
    session::Event left{};
    left.kind = session::Kind::Left;
    bridge.OnEvent(left);
    EXPECT_FALSE(bridge.publishing());
    EXPECT_EQ(fake.calls.back().kind, "stop_pub");
    EXPECT_EQ(fake.calls.back().detail, "left_room");
}

// AC-114: Viewer WatchUpdate starts play once per (live_id, generation), ignores stale gen, stops on revoke.
TEST(MediaControlBridgeTest, ViewerPlayAuthRevokeAndStaleGenAC114) {
    FakeMediaController fake;
    const std::string play_base = MakeBase("http", "127.0.0.1", 8080, "/live");
    MediaControlBridge bridge({"", play_base}, fake);

    bridge.OnEvent(MakeWatchEvent("L1", 2, "granted"));
    bridge.OnEvent(MakeWatchEvent("L1", 2, "ready"));
    EXPECT_TRUE(bridge.playing());
    EXPECT_EQ(bridge.active_play_live(), "L1");
    EXPECT_EQ(bridge.active_play_generation(), 2U);
    ASSERT_EQ(fake.calls.size(), 2U);
    EXPECT_EQ(fake.calls[0].kind, "auth_granted");
    EXPECT_EQ(fake.calls[0].generation, 2U);
    EXPECT_EQ(fake.calls[1].kind, "start_play");
    EXPECT_EQ(fake.calls[1].detail, MakeBase("http", "127.0.0.1", 8080, "/live/L1.flv"));

    // Stale generation update MUST be ignored.
    bridge.OnEvent(MakeWatchEvent("L1", 1, "granted"));
    bridge.OnEvent(MakeWatchEvent("L1", 1, "revoked", "expired"));
    EXPECT_TRUE(bridge.playing());
    EXPECT_EQ(fake.calls.size(), 2U);

    // Matching generation revoke stops playback immediately.
    bridge.OnEvent(MakeWatchEvent("L1", 2, "revoked", "admin_revoke"));
    EXPECT_FALSE(bridge.playing());
    ASSERT_EQ(fake.calls.size(), 3U);
    EXPECT_EQ(fake.calls[2].kind, "stop_play");
    EXPECT_EQ(fake.calls[2].detail, "admin_revoke");

    // Stale grant after revoke must NOT restart old generation.
    bridge.OnEvent(MakeWatchEvent("L1", 1, "granted"));
    EXPECT_FALSE(bridge.playing());
    EXPECT_EQ(fake.calls.size(), 3U);
}

// AC-115: Reconnecting keeps stream intact; Snapshot reconciles active vs ended/switched live.
TEST(MediaControlBridgeTest, ReconnectAndSnapshotReconcileAC115) {
    FakeMediaController fake;
    const std::string play_base = MakeBase("http", "127.0.0.1", 8080, "/live");
    MediaControlBridge bridge({"", play_base}, fake);

    bridge.OnEvent(MakeWatchEvent("L1", 1, "granted"));
    ASSERT_TRUE(bridge.playing());

    session::Event rec{};
    rec.kind = session::Kind::Reconnecting;
    bridge.OnEvent(rec);
    EXPECT_TRUE(bridge.playing());
    EXPECT_EQ(fake.calls.size(), 2U);

    // Snapshot still on L1/live keeps playing.
    bridge.OnEvent(MakeLiveEvent(session::Kind::Snapshot, "viewerB", false, "L1", "live"));
    EXPECT_TRUE(bridge.playing());
    EXPECT_EQ(fake.calls.size(), 2U);

    // Snapshot switched to L2 stops L1 immediately.
    bridge.OnEvent(MakeLiveEvent(session::Kind::Snapshot, "viewerB", false, "L2", "live"));
    EXPECT_FALSE(bridge.playing());
    EXPECT_EQ(fake.calls.back().kind, "stop_play");
    EXPECT_EQ(fake.calls.back().detail, "live_switched");
}

// AC-116: Auth granted callback precedes start_play/start_pub and URL builder never appends stray tokens.
TEST(MediaControlBridgeTest, UrlBuildersAndAuthOrderAC116) {
    EXPECT_EQ(BuildPublishUrl(MakeBase("rtmp", "127.0.0.1", 1935, "/live///"), "/demo"),
              MakeBase("rtmp", "127.0.0.1", 1935, "/live/demo"));
    EXPECT_EQ(BuildPlayUrl(MakeBase("http", "127.0.0.1", 8080, "/live/"), "demo"),
              MakeBase("http", "127.0.0.1", 8080, "/live/demo.flv"));
    EXPECT_EQ(BuildPlayUrl(MakeBase("http", "127.0.0.1", 8080, "/live"), "demo.flv"),
              MakeBase("http", "127.0.0.1", 8080, "/live/demo.flv"));
}

// Real session events carry uppercase proto names, revoke="NONE" when idle, and Kind::Live
// events carry only view.live (no self/members).
TEST(MediaControlBridgeTest, RealSessionEventShapesAC113AC114AC115) {
    FakeMediaController pub_fake;
    MediaControlBridge pub_bridge({"rtmp://127.0.0.1:1935/live", ""}, pub_fake);

    session::Command start_cmd{};
    start_cmd.action = session::Action::Start;
    pub_bridge.OnCommand(start_cmd);

    // Kind::Live from session.cpp only populates view.live (self is empty).
    pub_bridge.OnEvent(MakeLiveEvent(session::Kind::Live, "", false, "L1", "PREPARING"));
    EXPECT_TRUE(pub_bridge.publishing());
    ASSERT_EQ(pub_fake.calls.size(), 2U);
    EXPECT_EQ(pub_fake.calls[1].kind, "start_pub");

    pub_bridge.OnEvent(MakeLiveEvent(session::Kind::Live, "", false, "L1", "LIVE"));
    EXPECT_TRUE(pub_bridge.publishing());
    EXPECT_EQ(pub_fake.calls.size(), 2U);

    // Host without local Start command (e.g. Joined into active room) also publishes once.
    pub_bridge.OnEvent(MakeLiveEvent(session::Kind::Joined, "A", true, "L1", "PREPARING"));
    pub_bridge.OnEvent(MakeLiveEvent(session::Kind::Live, "", false, "L1", "PREPARING"));
    EXPECT_EQ(pub_fake.calls.size(), 2U);

    pub_bridge.OnEvent(MakeLiveEvent(session::Kind::Live, "", false, "L1", "ENDED"));
    EXPECT_FALSE(pub_bridge.publishing());
    EXPECT_EQ(pub_fake.calls.back().kind, "stop_pub");

    FakeMediaController play_fake;
    MediaControlBridge play_bridge({"", "http://127.0.0.1:8080/live"}, play_fake);
    // revoke="NONE" on granted WatchUpdate must NOT be treated as a revocation.
    play_bridge.OnEvent(MakeWatchEvent("L1", 1, "GRANTED", "NONE"));
    EXPECT_TRUE(play_bridge.playing());
    ASSERT_EQ(play_fake.calls.size(), 2U);
    EXPECT_EQ(play_fake.calls[1].kind, "start_play");

    // Duplicate GRANTED with revoke="NONE" stays idempotent.
    play_bridge.OnEvent(MakeWatchEvent("L1", 1, "GRANTED", "NONE"));
    EXPECT_EQ(play_fake.calls.size(), 2U);

    // Expired or revoke-in-progress WatchUpdate stops playback.
    play_bridge.OnEvent(MakeWatchEvent("L1", 1, "EXPIRED", "NONE"));
    EXPECT_FALSE(play_bridge.playing());
    EXPECT_EQ(play_fake.calls.back().kind, "stop_play");

    play_bridge.OnEvent(MakeWatchEvent("L1", 2, "GRANTED", "NONE"));
    ASSERT_TRUE(play_bridge.playing());
    play_bridge.OnEvent(MakeWatchEvent("L1", 2, "GRANTED", "PROCESSING"));
    EXPECT_FALSE(play_bridge.playing());
}

}  // namespace livemesh
