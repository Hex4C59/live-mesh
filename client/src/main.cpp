#include "console.hpp"
#include "preview_cli.hpp"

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
        bool preview_mode = false;
        livemesh::PreviewCliOptions preview_opts;
        std::string endpoint = "ws://127.0.0.1:8787/ws";
        std::optional<unsigned> count;

        for (int i = 1; i < argc; ++i) {
            const std::string_view arg = argv[i];
            if (arg == "--preview") {
                preview_mode = true;
                continue;
            }
            if (arg == "--headless") {
                preview_opts.headless = true;
                continue;
            }
            if (arg == "--list-devices") {
                preview_mode = true;
                preview_opts.list_devices_only = true;
                continue;
            }
            if (arg == "--muted") {
                preview_opts.muted = true;
                continue;
            }
            if (i + 1 == argc) throw std::runtime_error("INVALID_ARGUMENTS");
            const std::string_view value = argv[++i];
            if (arg == "--endpoint") {
                endpoint = value;
            } else if (arg == "--heartbeats") {
                const auto end = value.data() + value.size();
                auto [ptr, ec] = std::from_chars(value.data(), end, count.emplace());
                if (ec != std::errc{} || ptr != end) throw std::runtime_error("INVALID_ARGUMENTS");
            } else if (arg == "--video") {
                preview_opts.video_spec = std::string(value);
            } else if (arg == "--audio") {
                preview_opts.audio_spec = std::string(value);
            } else if (arg == "--monitor") {
                preview_opts.monitor = (value == "on" || value == "1" || value == "true");
            } else if (arg == "--duration-ms") {
                const auto end = value.data() + value.size();
                auto [ptr, ec] = std::from_chars(value.data(), end, preview_opts.duration_ms);
                if (ec != std::errc{} || ptr != end) throw std::runtime_error("INVALID_ARGUMENTS");
            } else {
                throw std::runtime_error("INVALID_ARGUMENTS");
            }
        }

        SetConsoleCtrlHandler(Interrupt, TRUE);
        if (preview_mode) {
            return livemesh::RunLocalPreview(preview_opts, stop);
        }

        livemesh::Console console;
        livemesh::session::Run(endpoint, Credential(), count, stop, console);
        std::cout << "CLOSED" << std::endl;
        return 0;
    } catch (const std::exception& ex) {
        std::cerr << "DISCONNECTED " << ex.what() << std::endl;
        return 1;
    }
}
