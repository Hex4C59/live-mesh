#include "livemesh/session/client.hpp"
#include "livemesh/session/session.hpp"

#include <windows.h>
#include <winhttp.h>

#include <algorithm>
#include <array>
#include <charconv>
#include <condition_variable>
#include <memory>
#include <random>
#include <thread>
#include <mutex>
#include <stdexcept>
#include <string_view>

namespace livemesh::session {
namespace {
using namespace std::chrono_literals;
using Handle = std::unique_ptr<void, decltype(&WinHttpCloseHandle)>;

Handle Checked(HINTERNET handle) {
    if (!handle) throw std::runtime_error("TRANSPORT_FAILED");
    return Handle(handle, WinHttpCloseHandle);
}

INTERNET_PORT Port(std::string_view endpoint) {
    constexpr std::string_view prefix = "ws://127.0.0.1:";
    if (!endpoint.starts_with(prefix) || !endpoint.ends_with("/ws"))
        throw std::runtime_error("INVALID_ENDPOINT");
    endpoint.remove_prefix(prefix.size());
    endpoint.remove_suffix(3);
    INTERNET_PORT port{};
    const auto end = endpoint.data() + endpoint.size();
    const auto [ptr, ec] = std::from_chars(endpoint.data(), end, port);
    if (ec != std::errc{} || ptr != end || !port) throw std::runtime_error("INVALID_ENDPOINT");
    return port;
}

// A callback may arrive after CloseHandle. Each asynchronous handle keeps one
// reference until HANDLE_CLOSING, including the buffers WinHTTP may still access.
struct Events {
    std::mutex mutex;
    std::condition_variable ready;
    DWORD completed{};
    WINHTTP_WEB_SOCKET_STATUS received{};
    std::array<char, 8192> input{};
    std::string output;

    bool Wait(DWORD event, Time until) {
        std::unique_lock lock(mutex);
        if (!ready.wait_until(lock, until,
                              [&] { return completed & (event | WINHTTP_CALLBACK_STATUS_REQUEST_ERROR); }))
            return false;
        if (completed & WINHTTP_CALLBACK_STATUS_REQUEST_ERROR) throw std::runtime_error("DISCONNECTED");
        completed &= ~event;
        return true;
    }
};
using Owner = std::shared_ptr<Events>;

void CALLBACK Notify(HINTERNET, DWORD_PTR context, DWORD status, void* data, DWORD length) {
    if (!context) return;
    auto* owner = reinterpret_cast<Owner*>(context);
    if (status == WINHTTP_CALLBACK_STATUS_HANDLE_CLOSING) {
        delete owner;
        return;
    }
    if (!(status & (WINHTTP_CALLBACK_STATUS_SENDREQUEST_COMPLETE | WINHTTP_CALLBACK_STATUS_HEADERS_AVAILABLE |
                    WINHTTP_CALLBACK_STATUS_READ_COMPLETE | WINHTTP_CALLBACK_STATUS_WRITE_COMPLETE |
                    WINHTTP_CALLBACK_STATUS_REQUEST_ERROR | WINHTTP_CALLBACK_STATUS_SHUTDOWN_COMPLETE)))
        return;
    const auto events = *owner;
    std::lock_guard lock(events->mutex);
    if (status == WINHTTP_CALLBACK_STATUS_READ_COMPLETE) {
        if (length != sizeof(WINHTTP_WEB_SOCKET_STATUS) || !data)
            status = WINHTTP_CALLBACK_STATUS_REQUEST_ERROR;
        else
            events->received = *static_cast<WINHTTP_WEB_SOCKET_STATUS*>(data);
    }
    events->completed |= status;
    events->ready.notify_all();
}

Handle Upgrade(HINTERNET connection, const Owner& events, Time limit, const std::function<void()>& poll) {
    auto request = Checked(WinHttpOpenRequest(connection, L"GET", L"/ws", nullptr, nullptr, nullptr, 0));
    DWORD disable = WINHTTP_DISABLE_REDIRECTS | WINHTTP_DISABLE_COOKIES;
    auto handshake = std::make_shared<Events>();
    auto owner = std::make_unique<Owner>(handshake);
    auto context = reinterpret_cast<DWORD_PTR>(owner.get());
    if (!WinHttpSetOption(request.get(), WINHTTP_OPTION_DISABLE_FEATURE, &disable, sizeof(disable)) ||
        !WinHttpSetOption(request.get(), WINHTTP_OPTION_UPGRADE_TO_WEB_SOCKET, nullptr, 0) ||
        !WinHttpSetOption(request.get(), WINHTTP_OPTION_CONTEXT_VALUE, &context, sizeof(context)))
        throw std::runtime_error("SETUP_FAILED");
    owner.release(); // callback owns this reference
    const auto deadline = std::min(limit, Clock::now() + 5s);
    const auto wait = [&](DWORD status) {
        do {
            if (handshake->Wait(status, std::min(deadline, Clock::now() + 50ms))) return true;
            poll();
        } while (Clock::now() < deadline);
        return false;
    };
    if (!WinHttpSendRequest(request.get(), nullptr, 0, nullptr, 0, 0, context) ||
        !wait(WINHTTP_CALLBACK_STATUS_SENDREQUEST_COMPLETE) ||
        !WinHttpReceiveResponse(request.get(), nullptr) || !wait(WINHTTP_CALLBACK_STATUS_HEADERS_AVAILABLE))
        throw std::runtime_error("UPGRADE_FAILED");
    DWORD code = 0, size = sizeof(code);
    if (!WinHttpQueryHeaders(request.get(), WINHTTP_QUERY_STATUS_CODE | WINHTTP_QUERY_FLAG_NUMBER, nullptr,
                             &code, &size, nullptr))
        throw std::runtime_error("UPGRADE_REJECTED");
    if (code == 429) {
        wchar_t retry[16]{};
        size = sizeof(retry);
        if (WinHttpQueryHeaders(request.get(), WINHTTP_QUERY_CUSTOM, L"Retry-After", retry, &size, nullptr) &&
            std::wstring_view(retry) == L"1")
            throw std::runtime_error("UPGRADE_RATE_LIMITED retry_after_ms=1000");
        throw std::runtime_error("UPGRADE_RATE_LIMITED");
    }
    if (code != 101) throw std::runtime_error("UPGRADE_REJECTED");
    auto socket_owner = std::make_unique<Owner>(events);
    auto socket = Checked(
        WinHttpWebSocketCompleteUpgrade(request.get(), reinterpret_cast<DWORD_PTR>(socket_owner.get())));
    socket_owner.release();
    return socket;
}

void Send(HINTERNET socket, Events& events, std::string data, Time limit = Time::max()) {
    if (data.size() > 65536) throw std::runtime_error("MESSAGE_TOO_LARGE");
    events.output = std::move(data);
    const auto err = WinHttpWebSocketSend(socket, WINHTTP_WEB_SOCKET_BINARY_MESSAGE_BUFFER_TYPE,
                                          events.output.data(), static_cast<DWORD>(events.output.size()));
    if ((err != NO_ERROR && err != ERROR_IO_PENDING) ||
        !events.Wait(WINHTTP_CALLBACK_STATUS_WRITE_COMPLETE, std::min(limit, Clock::now() + 2s)))
        throw std::runtime_error("WRITE_FAILED");
}

void BeginRead(HINTERNET socket, Events& events) {
    const auto err = WinHttpWebSocketReceive(socket, events.input.data(),
                                             static_cast<DWORD>(events.input.size()), nullptr, nullptr);
    if (err != NO_ERROR && err != ERROR_IO_PENDING) throw std::runtime_error("READ_FAILED");
}
} // namespace

Time ReconnectBudget::Next(Time now, std::chrono::milliseconds jitter) {
    constexpr std::array delays{250ms, 1000ms, 2000ms};
    if (attempts_ >= delays.size() || now >= deadline_) throw std::runtime_error("REAUTH_REQUIRED");
    return std::min(deadline_, now + delays[attempts_++] + jitter);
}

void Run(const std::string& endpoint, std::string token, std::optional<unsigned> heartbeats,
         const std::atomic_bool& stop, Interface& ui) {
    auto port = Port(endpoint);
    auto http =
        Checked(WinHttpOpen(L"LiveMesh", WINHTTP_ACCESS_TYPE_NO_PROXY, nullptr, nullptr, WINHTTP_FLAG_ASYNC));
    if (WinHttpSetStatusCallback(http.get(), Notify, WINHTTP_CALLBACK_FLAG_ALL_NOTIFICATIONS, 0) ==
        WINHTTP_INVALID_STATUS_CALLBACK)
        throw std::runtime_error("CALLBACK_FAILED");
    Session state(Clock::now());
    std::string reason;
    std::optional<ReconnectBudget> budget;
    struct Cancelled {};
    const auto cancel = [&] {
        if (stop.load()) throw Cancelled{};
        if (auto cmd = ui.ReadCommand()) {
            if (cmd->action == Action::Quit) throw Cancelled{};
            ui.Present({Kind::Rejected, {}, {}, "RECOVERY_IN_PROGRESS"});
        }
    };
    while (!stop.load()) {
        const bool retrying = !reason.empty();
        bool authenticating = false;
        const auto limit = budget ? budget->Deadline() : Time::max();
        try {
            if (retrying) {
                const auto jitter = std::chrono::milliseconds(std::random_device{}() % 251);
                const auto until = budget->Next(Clock::now(), jitter);
                ui.Present(
                    {Kind::Reconnecting, {}, {}, reason + " attempt=" + std::to_string(budget->Attempts())});
                do {
                    cancel();
                    std::this_thread::sleep_until(std::min(until, Clock::now() + 25ms));
                } while (Clock::now() < until);
                cancel();
                if (Clock::now() >= limit) throw std::runtime_error("REAUTH_REQUIRED");
            }
            auto conn = Checked(WinHttpConnect(http.get(), L"127.0.0.1", port, 0));
            auto events = std::make_shared<Events>();
            auto socket = Upgrade(conn.get(), events, retrying ? limit : Time::max(), [&] {
                if (retrying) cancel();
            });
            reason.clear();
            if (retrying) {
                cancel();
                if (Clock::now() >= limit) throw std::runtime_error("REAUTH_REQUIRED");
                authenticating = true;
                Send(socket.get(), *events, state.BeginResume(Clock::now()), limit);
            } else {
                Send(socket.get(), *events, Session::Connect(std::move(token)));
                state = Session(Clock::now());
            }
            std::string message;
            unsigned received = 0;
            BeginRead(socket.get(), *events);
            while (!stop.load()) {
                if (authenticating && Clock::now() >= limit) throw std::runtime_error("REAUTH_REQUIRED");
                while (const auto expired = state.ExpireInteraction(Clock::now()))
                    ui.Present(*expired);
                if (state.ExpireHeat(Clock::now()))
                    ui.Present({Kind::Rejected, {}, {}, "HEAT_QUERY_TIMEOUT"});
                if (state.ExpireRank(Clock::now()))
                    ui.Present({Kind::Rejected, {}, {}, "RANK_QUERY_TIMEOUT"});
                if (state.ExpireQuery(Clock::now()))
                    ui.Present({Kind::Rejected, {}, {}, "PROFILE_QUERY_TIMEOUT"});
                auto ping = state.Poll(Clock::now());
                if (!ping.empty()) Send(socket.get(), *events, std::move(ping));
                if (state.Recovering()) {
                    cancel();
                } else if (state.Connected()) {
                    if (auto cmd = ui.ReadCommand()) {
                        if (cmd->action == Action::Quit) break;
                        const auto data = state.Issue(*cmd, Clock::now());
                        if (!data.empty()) {
                            if (!state.PendingCommandId().empty()) {
                                Event issued{Kind::CommandIssued};
                                issued.command_id = state.PendingCommandId();
                                issued.receipt.kind = state.PendingCommandAction();
                                ui.Present(issued);
                            }
                            Send(socket.get(), *events, data);
                        } else if (cmd->action == Action::Hot) {
                            ui.Present({Kind::Rejected, {}, {}, state.HeatError()});
                        } else if (cmd->action == Action::Rank) {
                            ui.Present({Kind::Rejected, {}, {}, state.RankError()});
                        } else if (cmd->action == Action::Chat || cmd->action == Action::Like) {
                            ui.Present({Kind::Rejected, {}, {}, state.InteractionError()});
                        } else if (!state.CommandError().empty()) {
                            ui.Present({Kind::Rejected, {}, {}, state.CommandError()});
                        } else if (cmd->action == Action::GetRoom && state.QueryPending()) {
                            ui.Present({Kind::Rejected, {}, {}, "PROFILE_QUERY_PENDING"});
                        } else {
                            ui.Present({Kind::Rejected,
                                        {},
                                        {},
                                        state.Busy() ? "ROOM_REQUEST_PENDING" : "NOT_IN_ROOM"});
                        }
                    }
                }
                if (!events->Wait(
                        WINHTTP_CALLBACK_STATUS_READ_COMPLETE,
                        std::min({state.Next(), Clock::now() + 50ms, authenticating ? limit : Time::max()})))
                    continue;
                auto [count, type] = events->received;
                if (type == WINHTTP_WEB_SOCKET_CLOSE_BUFFER_TYPE) throw std::runtime_error("REMOTE_CLOSED");
                if (type != WINHTTP_WEB_SOCKET_BINARY_MESSAGE_BUFFER_TYPE &&
                    type != WINHTTP_WEB_SOCKET_BINARY_FRAGMENT_BUFFER_TYPE)
                    throw std::runtime_error("UNSUPPORTED_DATA");
                if (count > 65536 - message.size()) throw std::runtime_error("MESSAGE_TOO_LARGE");
                message.append(events->input.data(), count);
                if (type == WINHTTP_WEB_SOCKET_BINARY_MESSAGE_BUFFER_TYPE) {
                    const auto received_at = Clock::now();
                    if (authenticating && received_at >= limit) throw std::runtime_error("REAUTH_REQUIRED");
                    const auto result = state.Receive(message, received_at);
                    message.clear();
                    if (result.kind != Kind::Ignored) ui.Present(result);
                    if (result.kind == Kind::Resumed) authenticating = false;
                    if (result.kind == Kind::Pong || result.kind == Kind::Joined) {
                        budget.reset();
                    }
                    if (result.kind == Kind::Joined && result.level) {
                        Event protection{Kind::Protection};
                        protection.level = result.level;
                        ui.Present(protection);
                    }
                    auto control = state.Control(Clock::now());
                    if (!control.empty()) Send(socket.get(), *events, std::move(control));
                    if (result.kind == Kind::Pong) ++received;
                    if (heartbeats && received >= *heartbeats) break;
                }
                BeginRead(socket.get(), *events);
            }
            const auto err = WinHttpWebSocketShutdown(socket.get(), 1000, nullptr, 0);
            if (err == NO_ERROR || err == ERROR_IO_PENDING)
                events->Wait(WINHTTP_CALLBACK_STATUS_SHUTDOWN_COMPLETE, Clock::now() + 500ms);
            return;
        } catch (const Cancelled&) {
            return;
        } catch (const std::runtime_error& e) {
            if (heartbeats || stop.load()) throw;
            const std::string_view code = e.what();
            if (authenticating) throw std::runtime_error("REAUTH_REQUIRED");
            if (!reason.empty()) {
                if (code == "TRANSPORT_FAILED" || code == "DISCONNECTED" || code == "UPGRADE_FAILED")
                    continue;
                throw;
            }
            if (!state.Connected() ||
                (code != "DISCONNECTED" && code != "REMOTE_CLOSED" && code != "READ_FAILED" &&
                 code != "WRITE_FAILED" && code != "HEARTBEAT_TIMEOUT"))
                throw;
            if (state.Uncertain()) {
                Event uncertain{Kind::Rejected, {}, {}, "RESULT_UNKNOWN"};
                uncertain.command_id = state.PendingCommandId();
                ui.Present(uncertain);
            }
            if (!budget) budget.emplace(Clock::now());
            reason = code;
        }
    }
}
} // namespace livemesh::session
