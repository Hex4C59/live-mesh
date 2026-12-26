#include "console.hpp"
#include "livemesh/signaling/codec.hpp"

#include <algorithm>
#include <charconv>
#include <iomanip>
#include <iostream>
#include <sstream>
#include <syncstream>

namespace livemesh {
namespace {
using namespace session;
void Write(std::wstring_view value) {
    DWORD written{};
    WriteConsoleW(GetStdHandle(STD_OUTPUT_HANDLE), value.data(), static_cast<DWORD>(value.size()), &written,
                  nullptr);
}
void Print(std::string line) {
    DWORD mode{};
    if (!GetConsoleMode(GetStdHandle(STD_OUTPUT_HANDLE), &mode)) {
        std::osyncstream(std::cout) << line << std::endl;
        return;
    }
    line += "\r\n";
    const auto size = static_cast<int>(line.size());
    std::wstring wide(size, L'\0');
    const auto n = MultiByteToWideChar(CP_UTF8, MB_ERR_INVALID_CHARS, line.data(), size, wide.data(), size);
    if (!n) throw std::runtime_error("INVALID_TEXT");
    wide.resize(n);
    Write(wide);
}

std::optional<Command> Parse(const std::string& line) {
    std::istringstream input(line);
    std::string verb, number, tail;
    if (!(input >> verb)) return {};
    if (verb == "chat") {
        Command command{Action::Chat};
        if (input.get() == ' ') std::getline(input, command.text);
        return command;
    }
    if (verb == "rank" || verb == "hot") {
        Command cmd{verb == "hot" ? Action::Hot : Action::Rank};
        if (!(input >> number)) return cmd;
        auto* end = number.data() + number.size();
        auto [ptr, err] = std::from_chars(number.data(), end, cmd.limit);
        if (err == std::errc{} && ptr == end && cmd.limit && cmd.limit <= 50 && !(input >> tail))
            return cmd;
    }
    if (verb == "like" && !(input >> tail)) return Command{Action::Like};
    if (verb == "quit" && !(input >> tail)) return Command{Action::Quit};
    if (verb == "start" && !(input >> tail)) return Command{Action::Start};
    if (verb == "mic-apply" && (input >> number) && !(input >> tail))
        return Command{Action::MicApply, 0, {}, {}, number};
    if (verb == "mic-status" && (input >> number) && !(input >> tail))
        return Command{Action::MicQuery, 0, {}, number};
    std::string application;
    if ((verb == "mic-approve" || verb == "mic-reject" || verb == "mic-leave") &&
        (input >> number >> application) && !(input >> tail)) {
        const auto action = verb == "mic-approve"  ? Action::MicApprove
                            : verb == "mic-reject" ? Action::MicReject
                                                   : Action::MicLeave;
        return Command{action, 0, {}, application, number};
    }
    if (verb == "watch-status" && (input >> number) && !(input >> tail))
        return Command{Action::WatchQuery, 0, {}, number};
    if (verb == "result" && (input >> number) && !(input >> tail)) {
        if (signaling::ValidCommandId(number))
            return Command{Action::CommandResult, 0, {}, number, {}, {}, 10, number};
        Print("REJECTED INVALID_COMMAND_ID");
        return {};
    }
    if ((verb == "stop" || verb == "op") && (input >> number) && !(input >> tail))
        return Command{verb == "stop" ? Action::Stop : Action::Query, 0, {}, number};
    if ((verb == "join" || verb == "leave" || verb == "get-room") && input >> number) {
        std::uint64_t id{};
        auto end = number.data() + number.size();
        auto [ptr, err] = std::from_chars(number.data(), end, id);
        std::getline(input >> std::ws, tail);
        if (err == std::errc{} && ptr == end && id) {
            if (verb == "join") return Command{Action::Join, id, std::move(tail)};
            if (tail.empty()) return Command{verb == "get-room" ? Action::GetRoom : Action::Leave, id};
        }
    }
    Print(
        "COMMANDS  chat <text> | like | rank [K] | hot [K] | get-room <room> | join <room> [nickname] | leave <room> | start | stop <live_id> | "
        "op <operation_id> | result <command_id> | watch-status <watch_id> | mic-apply <live> | mic-approve <live> <id> | mic-reject <live> <id> | "
        "mic-leave <live> <id> | mic-status <id> | quit");
    return {};
}
}  // namespace

std::string Utf8(std::wstring_view value) {
    if (value.empty()) return {};
    const auto length = static_cast<int>(value.size());
    const auto size = WideCharToMultiByte(CP_UTF8, WC_ERR_INVALID_CHARS, value.data(), length, nullptr, 0,
                                          nullptr, nullptr);
    if (!size) throw std::runtime_error("INVALID_TEXT");
    std::string text(size, '\0');
    if (WideCharToMultiByte(CP_UTF8, WC_ERR_INVALID_CHARS, value.data(), length, text.data(), size, nullptr,
                            nullptr) != size)
        throw std::runtime_error("INVALID_TEXT");
    return text;
}

// Only read available input. Neither a partial command nor an open idle pipe
// should ever suspend the network loop or require a detached input thread.
std::optional<std::string> Console::ReadLine() {
    DWORD mode{};
    if (GetConsoleMode(input_, &mode)) {
        DWORD available{};
        if (!GetNumberOfConsoleInputEvents(input_, &available)) return {};
        for (DWORD i = 0; i < std::min<DWORD>(available, 128); ++i) {
            INPUT_RECORD record{};
            DWORD count{};
            if (!ReadConsoleInputW(input_, &record, 1, &count) || !count) break;
            const auto& key = record.Event.KeyEvent;
            if (record.EventType != KEY_EVENT || !key.bKeyDown) continue;
            const auto ch = key.uChar.UnicodeChar;
            if (ch == L'\r') {
                Write(L"\r\n");
                auto line = Utf8(typed_);
                typed_.clear();
                return line;
            }
            if (ch == L'\b' && !typed_.empty()) {
                auto last = typed_.back();
                typed_.pop_back();
                if (last >= 0xdc00 && last <= 0xdfff && !typed_.empty()) typed_.pop_back();
                Write(L"\b \b");
            } else if (ch >= L' ' && typed_.size() < 4096) {
                typed_ += ch;
                Write(std::wstring_view(&ch, 1));
            }
        }
        return {};
    }
    if (buffered_.find('\n') == std::string::npos) {
        DWORD available = 512;
        const auto type = GetFileType(input_);
        if (type == FILE_TYPE_PIPE) {
            if (!PeekNamedPipe(input_, nullptr, 0, nullptr, &available, nullptr)) return "quit";
            if (!available) return {};
        } else if (type != FILE_TYPE_DISK)
            return {};
        char data[512];
        DWORD count{};
        if (!ReadFile(input_, data, std::min<DWORD>(available, sizeof(data)), &count, nullptr) || !count)
            return "quit";
        buffered_.append(data, count);
        if (buffered_.size() > 16384) throw std::runtime_error("INPUT_TOO_LONG");
    }
    auto end = buffered_.find('\n');
    if (end == std::string::npos) return {};
    auto line = buffered_.substr(0, end);
    buffered_.erase(0, end + 1);
    if (!line.empty() && line.back() == '\r') line.pop_back();
    return line;
}

std::optional<Command> Console::ReadCommand() {
    auto line = ReadLine();
    return line ? Parse(*line) : std::nullopt;
}

void Console::Present(const Event& e) {
    std::ostringstream out;
    switch (e.kind) {
        case Kind::Protection:
            if (e.level == 0) {
                out << "RESUMED level=0";
            } else {
                out << "DEGRADED level=" << e.level << " rank_interval_ms=1000 hot_interval_ms=1000";
                if (e.level >= 2) out << " like=paused";
                if (e.level >= 3) out << " chat=paused";
            }
            break;
        case Kind::Heat: {
            const auto& h = e.heat;
            out << "HOT start_ms=" << h.start << " end_ms=" << h.end << " as_of_ms=" << h.as_of_ms
                << " count=" << h.entries.size();
            for (const auto& row : h.entries)
                out << "\n" << row.position << " room=" << row.room << " live=" << row.live
                    << " score=" << row.score;
            break;
        }
        case Kind::Rank: {
            const auto& r = e.rank;
            out << "RANK live=" << r.live << " version=" << r.version << " as_of_ms=" << r.as_of_ms
                << " lag_ms=" << r.lag_ms << " count=" << r.entries.size();
            for (const auto& row : r.entries)
                out << "\n" << row.position << " " << row.user << " " << row.score;
            out << "\nSELF ";
            if (r.self) out << r.self->position << " " << r.self->user << " " << r.self->score;
            else out << "UNRANKED";
            break;
        }
        case Kind::LikeAccepted:
            out << "LIKE_ACCEPTED";
            break;
        case Kind::LikeDuplicate:
            out << "LIKE_DUPLICATE";
            break;
        case Kind::Likes:
            out << "LIKES live=" << e.likes.live << " batch=" << e.likes.id
                << " delta=" << e.likes.delta << " total=" << e.likes.total;
            break;
        case Kind::ChatAccepted:
            out << "CHAT_ACCEPTED";
            break;
        case Kind::ChatDuplicate:
            out << "CHAT_DUPLICATE";
            break;
        case Kind::ChatBatch:
            for (const auto& line : e.chat.lines) {
                std::ostringstream text;
                text << "CHAT live=" << e.chat.live << " batch=" << e.chat.id
                     << " user=" << line.user << " text=" << std::quoted(line.text);
                Print(text.str());
            }
            return;
        case Kind::Profile:
            out << "ROOM_PROFILE";
            break;
        case Kind::Reconnecting:
            out << "RECONNECTING " << e.error;
            break;
        case Kind::Resumed:
            out << "SESSION_RESUMED";
            break;
        case Kind::Connected:
            out << "CONNECTED";
            break;
        case Kind::Pong:
            out << "PONG";
            break;
        case Kind::Left:
            out << "LEFT";
            break;
        case Kind::Joined:
            if (!e.recovery.empty()) out << "RECOVERED mode=" << e.recovery;
            else out << "JOINED";
            break;
        case Kind::Snapshot:
            out << "SNAPSHOT";
            break;
        case Kind::Rejected:
            out << "REJECTED " << e.error;
            if (!e.command_id.empty()) out << " " << e.command_id;
            if (e.retry_after_ms) {
                const auto operation = e.request.starts_with("hot-") ? "hot" :
                                       e.request.starts_with("rank-") ? "rank" : "join";
                out << " action=" << operation << " retry_after_ms=" << e.retry_after_ms;
            }
            break;
        case Kind::Live:
            out << "LIVE id=" << e.view.live.id << " phase=" << e.view.live.phase
                << " revision=" << e.view.live.revision;
            break;
        case Kind::Access:
            out << "ACCESS_GRANTED";
            break;
        case Kind::WatchUpdate:
            out << "WATCH " << e.watch.id << " " << e.watch.live << " " << e.watch.state
                << " generation=" << e.watch.generation;
            if (!e.watch.reason.empty()) out << " " << e.watch.reason;
            if (!e.request.empty()) out << " revoke=" << e.watch.revoke;
            if (!e.watch.revoke_reason.empty()) out << " " << e.watch.revoke_reason;
            break;
        case Kind::Mic:
            out << "MOCK_MIC " << e.mic.id << " " << e.mic.live << " " << e.mic.state
                << " user=" << e.mic.user;
            if (!e.mic.reason.empty()) out << " " << e.mic.reason;
            if (e.mic.revoke != "NONE") out << " revoke=" << e.mic.revoke;
            if (!e.mic.revoke_reason.empty()) out << " " << e.mic.revoke_reason;
            break;
        case Kind::Seat:
            out << "MOCK_SEAT " << e.view.live.id
                << " guest=" << (e.view.seat.user.empty() ? "empty" : e.view.seat.user)
                << " revision=" << e.view.seat.revision;
            break;
        case Kind::Operation:
            out << "OP " << e.receipt.kind << " " << e.receipt.live << " " << e.receipt.operation << " "
                << e.receipt.status;
            if (!e.receipt.reason.empty()) out << " " << e.receipt.reason;
            break;
        case Kind::CommandIssued:
            out << "COMMAND " << e.receipt.kind << " " << e.command_id;
            break;
        case Kind::CommandResult: {
            const auto& cr = e.command_result;
            out << "COMMAND_RESULT " << cr.command_id << " " << cr.action;
            if (cr.outcome == "ACCEPTED") {
                if (cr.receipt) {
                    out << " " << cr.receipt->live << " " << cr.receipt->operation << " "
                        << cr.receipt->status;
                    if (!cr.receipt->reason.empty()) out << " " << cr.receipt->reason;
                } else if (cr.mic) {
                    out << " " << cr.mic->id << " " << cr.mic->live << " " << cr.mic->state
                        << " user=" << cr.mic->user;
                    if (!cr.mic->reason.empty()) out << " " << cr.mic->reason;
                    if (cr.mic->revoke != "NONE") out << " revoke=" << cr.mic->revoke;
                    if (!cr.mic->revoke_reason.empty()) out << " " << cr.mic->revoke_reason;
                }
            } else if (cr.outcome == "REJECTED") {
                out << " REJECTED " << cr.error_code;
            } else {
                out << " " << cr.outcome;
            }
            break;
        }
        case Kind::Ignored:
            return;
    }
    if (e.kind != Kind::Rank && e.kind != Kind::Heat && e.kind != Kind::CommandIssued &&
        e.kind != Kind::CommandResult && !e.request.empty())
        out << " " << e.request;
    if (e.kind == Kind::Pong) out << " rtt_us=" << e.round_trip.count();
    if (e.kind == Kind::Profile)
        out << " room=" << e.profile.room << " title=" << std::quoted(e.profile.title)
            << " owner=" << e.profile.owner << " profile_version=" << e.profile.version;
    const auto& v = e.view;
    if (v.room) out << " room=" << v.room;
    if (v.room && e.kind != Kind::Live) out << " revision=" << v.revision;
    if (e.kind == Kind::Joined && v.live.revision)
        out << " id=" << v.live.id << " phase=" << v.live.phase << " live_revision=" << v.live.revision;
    if (!v.members.empty()) {
        out << " count=" << v.members.size() << " title=" << std::quoted(v.title) << " self=" << v.self;
        for (const auto& m : v.members)
            out << " [" << m.id << (m.host ? " HOST " : " VIEWER ") << std::quoted(m.nickname) << "]";
    }
    if (e.kind == Kind::Joined && v.seat.revision)
        out << " mock_seat=" << (v.seat.user.empty() ? "empty" : v.seat.user);
    if ((e.kind == Kind::Joined || e.kind == Kind::Live) && v.live.phase == "LIVE")
        out << " LIKES live=" << v.live.id << " total=" << v.like_total;
    if (!typed_.empty()) Write(L"\r\n");
    Print(out.str());
    if (!typed_.empty()) Write(typed_);
}
}  // namespace livemesh
