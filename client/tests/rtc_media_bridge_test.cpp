#include "../src/rtc_media_bridge.hpp"

#include <gtest/gtest.h>

#include <utility>
#include <vector>

namespace {
using namespace livemesh;
using namespace livemesh::session;
constexpr auto kPublish = R"({"publish_url":"rtc://127.0.0.1:1/k?token=dummy"})";
constexpr auto kListen = R"({"listen_url":"rtc://127.0.0.1:1/k?token=dummy"})";

class Sink final : public RtcMediaSink {
public:
    void StartRtc(RtcGrant grant) override { starts.push_back(std::move(grant)); }
    void StopRtc(std::uint64_t generation) override { stops.push_back(generation); }
    void RejectRtc(std::string_view code) override { errors.emplace_back(code); }
    std::vector<RtcGrant> starts;
    std::vector<std::uint64_t> stops;
    std::vector<std::string> errors;
};

Event Joined(std::string who, std::string seat = {}, std::string live = "L1") {
    View view;
    view.room = 1001;
    view.self = std::move(who);
    view.members = {{"A", "host", true}, {"B", "guest", false}, {"C", "viewer", false}};
    view.live = {std::move(live), "LIVE", 2};
    view.seat = {std::move(seat), 1};
    return {Kind::Joined, {}, std::move(view)};
}

Event Private(std::string_view publish, std::string_view listen, std::string app = "Q1",
              std::string live = "L1") {
    Event event{Kind::Mic};
    event.mic = {std::move(app), std::move(live), "B", "ACTIVE", {}, {}, {}, 3,
                 std::string(publish), std::string(listen)};
    return event;
}

Event SeatEvent(std::string user, std::uint64_t revision = 2) {
    View view;
    view.live = {"L1", "LIVE", 2};
    view.seat = {std::move(user), revision};
    return {Kind::Seat, {}, std::move(view)};
}

TEST(RtcMediaBridge, AppliesPrivateGrantInAsymmetricOrderAC154) {
    Sink sink;
    RtcMediaBridge bridge(sink);
    bridge.OnEvent(Joined("B"));
    const rtc::Clock::time_point received{std::chrono::seconds(5)};
    bridge.OnEvent(Private(kPublish, {}), received);
    auto pending_empty = Joined("B");
    pending_empty.kind = Kind::Snapshot;  // unrelated roster update before the first public seat
    bridge.OnEvent(pending_empty);
    bridge.OnEvent(SeatEvent("B"));
    bridge.OnEvent(Private(kPublish, {}));
    ASSERT_EQ(sink.starts.size(), 1u);
    EXPECT_EQ(sink.starts[0].role, rtc::Role::Publish);
    EXPECT_EQ(sink.starts[0].received_at, received);
    EXPECT_TRUE(sink.stops.empty());

    Sink host;
    RtcMediaBridge subscriber(host);
    subscriber.OnEvent(Joined("A"));
    subscriber.OnEvent(Private({}, kListen));
    subscriber.OnEvent(SeatEvent("B"));
    EXPECT_TRUE(host.starts.empty());
    subscriber.OnEvent(Private({}, kListen));
    subscriber.OnEvent(Private({}, kListen));
    ASSERT_EQ(host.starts.size(), 1u);
    EXPECT_EQ(host.starts[0].role, rtc::Role::Listen);
}

TEST(RtcMediaBridge, RejectsRoleMismatchSimulatedHistoryAndMalformedAccessAC154) {
    Sink sink;
    RtcMediaBridge bridge(sink);
    bridge.OnEvent(Joined("C", "B"));
    bridge.OnEvent(Private(kPublish, {}));
    bridge.OnEvent(Private({}, kListen));
    bridge.OnEvent(Joined("B"));
    auto queried = Private(kPublish, {});
    queried.request = "live-8";
    bridge.OnEvent(queried);
    bridge.OnEvent(Private(kPublish, {}, "Q0", "old-live"));
    bridge.OnEvent(Private({}, {}));
    bridge.OnEvent(Private("mock://one.invalid/rtc/dummy", {}, "Q2"));
    bridge.OnEvent(Private(R"({"publish_url":"rtc://127.0.0.1:1/k?token=dummy","extra":"x"})", {}, "Q3"));
    bridge.OnEvent(Private(R"({"publish_url":"rtc://127.0.0.1:1/k?token=x","publish_url":"rtc://127.0.0.1:1/k?token=y"})", {}, "Q4"));
    bridge.OnEvent(Private(R"({"publish_url":"rtc://127.0.0.1:0/k?token=x"})", {}, "Q5"));
    EXPECT_TRUE(sink.starts.empty());
    EXPECT_EQ(sink.errors, (std::vector<std::string>{"RTC_UNSUPPORTED", "INVALID_RTC_ACCESS",
                                                     "INVALID_RTC_ACCESS", "INVALID_RTC_ACCESS"}));
}

TEST(RtcMediaBridge, StopsOnlyMatchingWorkAndDoesNotRestartAC157) {
    Sink sink;
    RtcMediaBridge bridge(sink);
    bridge.OnEvent(Joined("B"));
    bridge.OnEvent(Private(kPublish, {}));
    bridge.OnEvent(SeatEvent("B"));
    auto ended = Private({}, {});
    ended.mic.state = "ENDED";
    ended.mic.revision = 4;
    bridge.OnEvent(ended);
    bridge.OnEvent(SeatEvent("", 3));
    bridge.OnEvent(Private(kPublish, {}));
    ASSERT_EQ(sink.starts.size(), 1u);
    ASSERT_EQ(sink.stops.size(), 1u);
    EXPECT_EQ(sink.stops[0], sink.starts[0].generation);

    bridge.OnEvent(Private(kPublish, {}, "Q2"));
    bridge.OnEvent(ended);  // the previous application completed late
    bridge.OnEvent(SeatEvent("B", 4));
    ASSERT_EQ(sink.starts.size(), 2u);
    EXPECT_NE(sink.starts[0].generation, sink.starts[1].generation);
    EXPECT_EQ(sink.stops.size(), 1u);
    bridge.OnEvent(SeatEvent("", 3));  // stale public revision
    EXPECT_EQ(sink.stops.size(), 1u);
    bridge.OnEvent(SeatEvent("C", 5));
    EXPECT_EQ(sink.stops.size(), 2u);
}

TEST(RtcMediaBridge, StopsOnControlAndRoomBoundariesAC157) {
    for (auto kind : {Kind::Left, Kind::Reconnecting, Kind::Live, Kind::WatchUpdate, Kind::Joined}) {
        Sink sink;
        RtcMediaBridge bridge(sink);
        bridge.OnEvent(Joined("B"));
        bridge.OnEvent(Private(kPublish, {}));
        bridge.OnEvent(SeatEvent("B"));
        Event event{kind};
        event.view.room = 1001;
        event.view.live = {"L1", "CLOSING", 3};
        event.watch = {"W1", "L1", "EXPIRED", {}, "NONE", {}, 1, 3, {}};
        if (kind == Kind::Joined) event = Joined("B", {}, "L2");
        bridge.OnEvent(event);
        ASSERT_EQ(sink.stops.size(), 1u) << static_cast<int>(kind);
    }
    Sink sink;
    RtcMediaBridge host(sink);
    host.OnEvent(Joined("A", "B"));
    host.OnEvent(Private({}, kListen));
    host.OnEvent({Kind::Reconnecting});
    host.OnEvent(Joined("A", "B"));
    host.OnEvent(Private({}, {}));  // manage-only state on rejoin
    host.OnEvent(Private({}, kListen));  // a stale already consumed grant
    EXPECT_EQ(sink.starts.size(), 1u);
    host.OnEvent(Private({}, kListen, "Q2"));
    ASSERT_EQ(sink.starts.size(), 2u);
    host.Reset();
    host.Reset();
    EXPECT_EQ(sink.stops.size(), 2u);
}
}  // namespace
