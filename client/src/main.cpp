#include "console.hpp"
#include "media_control_ui.hpp"
#include "preview_cli.hpp"
#include "streaming_cli.hpp"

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

template <typename T>
void ParseUint(std::string_view value, T& out) {
    const auto end = value.data() + value.size();
    auto [ptr, ec] = std::from_chars(value.data(), end, out);
    if (ec != std::errc{} || ptr != end) throw std::runtime_error("INVALID_ARGUMENTS");
}
}  // namespace

int main(int argc, char** argv) {
    try {
        bool preview_mode = false;
        bool publish_mode = false;
        bool play_mode = false;
        livemesh::PreviewCliOptions preview_opts;
        livemesh::PublishCliOptions pub_opts;
        livemesh::PlayCliOptions play_opts;
        std::string auto_publish_base;
        std::string auto_play_base;
        bool auto_access = false;
        bool auto_rtc = false;
        std::string endpoint = "ws://127.0.0.1:8787/ws";
        std::optional<unsigned> count;

        for (int i = 1; i < argc; ++i) {
            const std::string_view arg = argv[i];
            if (arg == "--preview") {
                preview_mode = true;
                continue;
            }
            if (arg == "--auto-access") {
                auto_access = true;
                continue;
            }
            if (arg == "--auto-rtc") {
                auto_rtc = true;
                continue;
            }
            if (arg == "--headless") {
                preview_opts.headless = true;
                pub_opts.headless = true;
                play_opts.headless = true;
                continue;
            }
            if (arg == "--list-devices") {
                preview_mode = true;
                preview_opts.list_devices_only = true;
                continue;
            }
            if (arg == "--muted") {
                preview_opts.muted = true;
                pub_opts.muted = true;
                continue;
            }
            if (i + 1 == argc) throw std::runtime_error("INVALID_ARGUMENTS");
            const std::string_view value = argv[++i];
            if (arg == "--endpoint") {
                endpoint = value;
            } else if (arg == "--heartbeats") {
                ParseUint(value, count.emplace());
            } else if (arg == "--publish") {
                publish_mode = true;
                pub_opts.rtmp_url = std::string(value);
            } else if (arg == "--play") {
                play_mode = true;
                play_opts.http_flv_url = std::string(value);
            } else if (arg == "--auto-publish-base") {
                auto_publish_base = std::string(value);
            } else if (arg == "--auto-play-base") {
                auto_play_base = std::string(value);
            } else if (arg == "--video") {
                preview_opts.video_spec = std::string(value);
                pub_opts.video_spec = std::string(value);
            } else if (arg == "--audio") {
                preview_opts.audio_spec = std::string(value);
                pub_opts.audio_spec = std::string(value);
            } else if (arg == "--monitor") {
                const bool on = (value == "on" || value == "1" || value == "true");
                preview_opts.monitor = on;
                play_opts.monitor = on;
            } else if (arg == "--duration-ms") {
                std::uint32_t ms = 0;
                ParseUint(value, ms);
                preview_opts.duration_ms = ms;
                pub_opts.duration_ms = ms;
                play_opts.duration_ms = ms;
            } else if (arg == "--bitrate-kbps") {
                ParseUint(value, pub_opts.bitrate_kbps);
            } else if (arg == "--gop-sec") {
                ParseUint(value, pub_opts.gop_sec);
            } else {
                throw std::runtime_error("INVALID_ARGUMENTS");
            }
        }

        SetConsoleCtrlHandler(Interrupt, TRUE);
        if (publish_mode) {
            return livemesh::RunPublishStream(pub_opts, stop);
        }
        if (play_mode) {
            return livemesh::RunPlayStream(play_opts, stop);
        }
        if (preview_mode) {
            return livemesh::RunLocalPreview(preview_opts, stop);
        }

        livemesh::Console console;
        if (auto_rtc || auto_access || !auto_publish_base.empty() || !auto_play_base.empty()) {
            livemesh::AutoMediaOptions auto_opts;
            auto_opts.auto_rtc = auto_rtc;
            auto_opts.bridge.use_access_urls = auto_access;
            auto_opts.bridge.publish_base = std::move(auto_publish_base);
            auto_opts.bridge.play_base = std::move(auto_play_base);
            auto_opts.publish_defaults = pub_opts;
            auto_opts.play_defaults = play_opts;
            livemesh::MediaControlUi ui(console, std::move(auto_opts));
            livemesh::session::Run(endpoint, Credential(), count, stop, ui);
        } else {
            livemesh::session::Run(endpoint, Credential(), count, stop, console);
        }
        std::cout << "CLOSED" << std::endl;
        return 0;
    } catch (const std::exception& ex) {
        std::cerr << "DISCONNECTED " << ex.what() << std::endl;
        return 1;
    }
}
