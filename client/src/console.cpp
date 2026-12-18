#include "console.hpp"

#include <algorithm>
#include <charconv>
#include <iomanip>
#include <iostream>
#include <sstream>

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
        std::cout << line << std::endl;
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
    if (verb == "quit" && !(input >> tail)) return Command{Action::Quit};
    if ((verb == "join" || verb == "leave") && input >> number) {
        std::uint64_t id{};
        auto end = number.data() + number.size();
        auto [ptr, err] = std::from_chars(number.data(), end, id);
        std::getline(input >> std::ws, tail);
        if (err == std::errc{} && ptr == end && id && (verb == "join" || tail.empty()))
            return Command{verb == "join" ? Action::Join : Action::Leave, id, std::move(tail)};
    }
    Print("COMMANDS  join <room> [nickname] | leave <room> | quit");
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
            if (!PeekNamedPipe(input_, nullptr, 0, nullptr, &available, nullptr) || !available) return {};
        } else if (type != FILE_TYPE_DISK)
            return {};
        char data[512];
        DWORD count{};
        if (!ReadFile(input_, data, std::min<DWORD>(available, sizeof(data)), &count, nullptr) || !count)
            return {};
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
            out << "JOINED";
            break;
        case Kind::Snapshot:
            out << "SNAPSHOT";
            break;
        case Kind::Rejected:
            out << "REJECTED " << e.error;
            break;
        case Kind::Ignored:
            return;
    }
    if (!e.request.empty()) out << " " << e.request;
    const auto& v = e.view;
    if (v.room) out << " room=" << v.room << " revision=" << v.revision;
    if (!v.members.empty()) {
        out << " count=" << v.members.size() << " title=" << std::quoted(v.title) << " self=" << v.self;
        for (const auto& m : v.members)
            out << " [" << m.id << (m.host ? " HOST " : " VIEWER ") << std::quoted(m.nickname) << "]";
    }
    if (!typed_.empty()) Write(L"\r\n");
    Print(out.str());
    if (!typed_.empty()) Write(typed_);
}
}  // namespace livemesh
