#include "rtc_media_bridge.hpp"

#include <algorithm>
#include <utility>

namespace livemesh {
namespace {
// The adapter emits one JSON string field. Decode that schema (not arbitrary JSON);
// reject duplicate keys/trailing data before passing the URL to the transport.
class GrantJson {
public:
    explicit GrantJson(std::string_view input) : rest_(input) {}
    std::optional<std::string> Read(std::string_view name) {
        if (rest_.size() > 4096 || !Take('{')) return {};
        const auto key = String();
        if (!key || *key != name || !Take(':')) return {};
        auto value = String();
        if (!value || !Take('}')) return {};
        Space();
        return rest_.empty() ? std::move(value) : std::nullopt;
    }

private:
    void Space() {
        const auto start = rest_.find_first_not_of(" \r\n\t");
        rest_.remove_prefix(std::min(start, rest_.size()));
    }
    bool Take(char c) {
        Space();
        if (rest_.empty() || rest_.front() != c) return false;
        rest_.remove_prefix(1);
        return true;
    }
    std::optional<std::string> String() {
        if (!Take('"')) return {};
        std::string out;
        while (!rest_.empty()) {
            auto c = static_cast<unsigned char>(rest_.front());
            rest_.remove_prefix(1);
            if (c == '"') return out;
            if (c < 0x20 || c > 0x7e) return {};
            if (c == '\\') {
                if (rest_.empty()) return {};
                c = static_cast<unsigned char>(rest_.front());
                rest_.remove_prefix(1);
                if (c == 'u') {
                    // Only printable ASCII is valid in the adapter URL. Go may escape HTML punctuation.
                    if (rest_.size() < 4 || !rest_.starts_with("00")) return {};
                    unsigned ch = 0;
                    for (const char digit : rest_.substr(2, 2)) {
                        if (digit >= '0' && digit <= '9') ch = ch * 16 + (digit - '0');
                        else if (digit >= 'a' && digit <= 'f') ch = ch * 16 + (digit - 'a' + 10);
                        else if (digit >= 'A' && digit <= 'F') ch = ch * 16 + (digit - 'A' + 10);
                        else return {};
                    }
                    if (ch < 0x20 || ch > 0x7e) return {};
                    c = static_cast<unsigned char>(ch);
                    rest_.remove_prefix(4);
                } else if (c != '/' && c != '\\' && c != '"') {
                    return {};
                }
            }
            out.push_back(static_cast<char>(c));
        }
        return {};
    }
    std::string_view rest_;
};
}  // namespace

void RtcMediaBridge::Stop() {
    if (!active_) return;
    const auto id = active_->generation;
    active_.reset();
    sink_.StopRtc(id);
}

void RtcMediaBridge::Reset() {
    Stop();
    joined_ = false;
    host_ = false;
    watch_ = {};
    seat_ = {};
}

void RtcMediaBridge::Seat(const session::Seat& seat) {
    if (seat.revision <= seat_.revision) return;
    seat_ = seat;
    if (active_ && seat_.user != active_->user) Stop();
}

void RtcMediaBridge::Reconcile(const session::View& view, bool full) {
    if (view.room != room_ || view.live.id != live_.id) {
        Stop();
        consumed_.clear();
        watch_ = {};
        seat_ = {};
    } else if (view.live.revision < live_.revision) {
        return;
    }
    room_ = view.room;
    live_ = view.live;
    if (full) {
        const auto member = std::ranges::find(view.members, view.self, &session::Member::id);
        if (member == view.members.end() || !view.room) {
            Reset();
            return;
        }
        if ((joined_ && self_ != view.self) || (joined_ && host_ != member->host)) Stop();
        self_ = view.self;
        host_ = member->host;
        joined_ = true;
        Seat(view.seat);
    }
    if (live_.phase != "LIVE") Stop();
}

void RtcMediaBridge::Mic(const session::Event& event, rtc::Clock::time_point now) {
    const auto& mic = event.mic;
    if (!joined_ || live_.phase != "LIVE" || mic.live != live_.id || mic.id.empty()) return;
    if (mic.state == "ENDED") {
        if (!event.request.empty()) return;  // Public seat or unsolicited termination drives stop.
        if (active_ && mic.id == active_->application && mic.user == active_->user &&
            mic.revision > active_->mic_revision) Stop();
        auto& revision = consumed_[mic.id];
        revision = std::max(revision, mic.revision);
        return;
    }
    if (mic.state != "ACTIVE" || !event.request.empty() || consumed_.contains(mic.id)) return;
    const auto role = host_ ? rtc::Role::Listen : rtc::Role::Publish;
    if (host_ && (seat_.user != mic.user || mic.user == self_ || !mic.access.empty())) return;
    if (!host_ && (mic.user != self_ || !mic.subscribe_access.empty() ||
                   (!seat_.user.empty() && seat_.user != self_))) return;
    const auto& access = host_ ? mic.subscribe_access : mic.access;
    if (access.empty()) return;
    consumed_.try_emplace(mic.id, mic.revision);
    if (access.starts_with("mock://")) {
        sink_.RejectRtc("RTC_UNSUPPORTED");
        return;
    }
    auto url = GrantJson(access).Read(host_ ? "listen_url" : "publish_url");
    auto endpoint = url ? rtc::ParseEndpoint(*url) : std::nullopt;
    if (!endpoint) {
        sink_.RejectRtc("INVALID_RTC_ACCESS");
        return;
    }
    Stop();
    active_ = Active{role, mic.user, mic.id, mic.revision, ++generation_};
    sink_.StartRtc(RtcGrant{role, std::move(*endpoint), generation_, now});
}

void RtcMediaBridge::OnEvent(const session::Event& event, rtc::Clock::time_point now) {
    using session::Kind;
    switch (event.kind) {
        case Kind::Joined:
            Reconcile(event.view, true);
            break;
        case Kind::Snapshot:
            if (joined_ && event.view.room == room_) Reconcile(event.view, true);
            break;
        case Kind::Live:
            if (joined_ && event.view.room == room_) Reconcile(event.view, false);
            break;
        case Kind::Seat:
            if (joined_ && event.view.live.id == live_.id && live_.phase == "LIVE")
                Seat(event.view.seat);
            break;
        case Kind::Mic:
            Mic(event, now);
            break;
        case Kind::WatchUpdate: {
            const auto& w = event.watch;
            if (!joined_ || host_ || w.live != live_.id || !event.request.empty()) break;
            if (w.generation < watch_.generation ||
                (w.generation == watch_.generation && w.revision <= watch_.revision)) break;
            // Copy only public qualifiers, never C3 access URLs.
            watch_.generation = w.generation;
            watch_.revision = w.revision;
            if (w.state != "GRANTED") Stop();
            break;
        }
        case Kind::Left:
        case Kind::Reconnecting:
            Reset();
            break;
        default:
            break;
    }
}
}  // namespace livemesh
