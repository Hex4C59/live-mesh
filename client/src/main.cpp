#include "console.hpp"

#include <windows.h>

#include <charconv>
#include <cstdlib>
#include <iostream>
#include <stdexcept>
#include <string>
#include <string_view>

namespace {
std::atomic_bool stop{false};

// Protobuf strings use UTF-8. The narrow Windows environment uses the system code page.
std::string Credential() {
    const auto* value = _wgetenv(L"LIVEMESH_TOKEN");
    if (!value || !*value) throw std::runtime_error("MISSING_CREDENTIAL");
    return livemesh::Utf8(value);
}

BOOL WINAPI Interrupt(DWORD signal) {
    if (signal != CTRL_C_EVENT && signal != CTRL_BREAK_EVENT) return FALSE;
    stop.store(true);
    return TRUE;
}
}  // namespace

int main(int argc, char** argv) {
    try {
        std::string endpoint = "ws://127.0.0.1:8787/ws";
        std::optional<unsigned> count;
        for (int i = 1; i < argc; i += 2) {
            if (i + 1 == argc) throw std::runtime_error("INVALID_ARGUMENTS");
            const std::string_view arg = argv[i], value = argv[i + 1];
            if (arg == "--endpoint") {
                endpoint = value;
            } else if (arg == "--heartbeats") {
                const auto end = value.data() + value.size();
                auto [ptr, ec] = std::from_chars(value.data(), end, count.emplace());
                if (ec != std::errc{} || ptr != end) throw std::runtime_error("INVALID_ARGUMENTS");
            } else {
                throw std::runtime_error("INVALID_ARGUMENTS");
            }
        }
        SetConsoleCtrlHandler(Interrupt, TRUE);
        livemesh::Console console;
        livemesh::session::Run(endpoint, Credential(), count, stop, console);
        std::cout << "CLOSED" << std::endl;
        return 0;
    } catch (const std::exception& ex) {
        std::cerr << "DISCONNECTED " << ex.what() << std::endl;
        return 1;
    }
}
