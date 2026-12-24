#include "preview_cli.hpp"

#include "console.hpp"
#include "livemesh/media/preview_controller.hpp"
#include "livemesh/media/renderer.hpp"
#include "livemesh/media/sources.hpp"

#include <windows.h>

#include <algorithm>
#include <charconv>
#include <chrono>
#include <cmath>
#include <cstdio>
#include <iostream>
#include <memory>
#include <sstream>
#include <string>
#include <string_view>
#include <thread>
#include <vector>

namespace livemesh {
namespace {

void WriteConsoleText(HANDLE handle, std::wstring_view text) {
    if (!handle || handle == INVALID_HANDLE_VALUE || text.empty()) return;
    DWORD written = 0;
    WriteConsoleW(handle, text.data(), static_cast<DWORD>(text.size()), &written, nullptr);
}

void PrintOut(std::string_view utf8_line) {
    HANDLE h_out = GetStdHandle(STD_OUTPUT_HANDLE);
    DWORD mode = 0;
    if (h_out && h_out != INVALID_HANDLE_VALUE && GetConsoleMode(h_out, &mode)) {
        std::string line(utf8_line);
        line += "\r\n";
        const int needed = MultiByteToWideChar(CP_UTF8, 0, line.data(),
                                               static_cast<int>(line.size()), nullptr, 0);
        if (needed > 0) {
            std::wstring wide(static_cast<std::size_t>(needed), L'\0');
            MultiByteToWideChar(CP_UTF8, 0, line.data(), static_cast<int>(line.size()),
                                wide.data(), needed);
            WriteConsoleText(h_out, wide);
            return;
        }
    }
    std::cout << utf8_line << std::endl;
}

void PrintErr(std::string_view utf8_line) {
    HANDLE h_err = GetStdHandle(STD_ERROR_HANDLE);
    DWORD mode = 0;
    if (h_err && h_err != INVALID_HANDLE_VALUE && GetConsoleMode(h_err, &mode)) {
        std::string line(utf8_line);
        line += "\r\n";
        const int needed = MultiByteToWideChar(CP_UTF8, 0, line.data(),
                                               static_cast<int>(line.size()), nullptr, 0);
        if (needed > 0) {
            std::wstring wide(static_cast<std::size_t>(needed), L'\0');
            MultiByteToWideChar(CP_UTF8, 0, line.data(), static_cast<int>(line.size()),
                                wide.data(), needed);
            WriteConsoleText(h_err, wide);
            return;
        }
    }
    std::cerr << utf8_line << std::endl;
}

bool ParseIndex(std::string_view text, std::size_t& out) {
    if (text.empty()) return false;
    auto [ptr, ec] = std::from_chars(text.data(), text.data() + text.size(), out);
    return ec == std::errc{} && ptr == text.data() + text.size();
}

media::MediaStatus MakeVideoSource(std::string_view spec,
                                   std::unique_ptr<media::IVideoSource>& out) {
    out.reset();
    if (spec == "none") {
        return media::MediaStatus::Ok();
    }
    if (spec == "synthetic") {
        out = media::CreateSyntheticVideoSource();
        return media::MediaStatus::Ok();
    }
    if (spec == "camera") {
        return media::CreateCameraVideoSource(0, {}, out);
    }
    if (spec.rfind("camera:", 0) == 0) {
        std::size_t idx = 0;
        if (!ParseIndex(spec.substr(7), idx)) {
            return media::MediaStatus::Error(media::MediaErrorCode::kInvalidArgument,
                                             "invalid camera index");
        }
        return media::CreateCameraVideoSource(idx, {}, out);
    }
    return media::MediaStatus::Error(media::MediaErrorCode::kInvalidArgument,
                                     "unknown video source: " + std::string(spec));
}

media::MediaStatus MakeAudioSource(std::string_view spec,
                                   std::unique_ptr<media::IAudioSource>& out) {
    out.reset();
    if (spec == "none") {
        return media::MediaStatus::Ok();
    }
    if (spec == "synthetic") {
        out = media::CreateSyntheticAudioSource();
        return media::MediaStatus::Ok();
    }
    if (spec == "mic") {
        return media::CreateMicrophoneAudioSource(0, {}, out);
    }
    if (spec.rfind("mic:", 0) == 0) {
        std::size_t idx = 0;
        if (!ParseIndex(spec.substr(4), idx)) {
            return media::MediaStatus::Error(media::MediaErrorCode::kInvalidArgument,
                                             "invalid mic index");
        }
        return media::CreateMicrophoneAudioSource(idx, {}, out);
    }
    return media::MediaStatus::Error(media::MediaErrorCode::kInvalidArgument,
                                     "unknown audio source: " + std::string(spec));
}

void PrintDevices() {
    const auto videos = media::EnumerateVideoDevices();
    const auto audios = media::EnumerateAudioCaptureDevices();
    PrintOut("VIDEO_DEVICES count=" + std::to_string(videos.size()));
    for (std::size_t i = 0; i < videos.size(); ++i) {
        PrintOut("  [" + std::to_string(i) + "] " + videos[i].name);
    }
    PrintOut("AUDIO_DEVICES count=" + std::to_string(audios.size()));
    for (std::size_t i = 0; i < audios.size(); ++i) {
        PrintOut("  [" + std::to_string(i) + "] " + audios[i].name + " (" +
                 std::to_string(audios[i].default_sample_rate) + "Hz " +
                 std::to_string(audios[i].default_channels) + "ch)");
    }
}

void PrintStats(const media::PreviewStats& s) {
    const float db = (s.audio_rms > 1e-6f) ? (20.0f * std::log10(s.audio_rms)) : -96.0f;
    char buf[512];
    std::snprintf(
        buf, sizeof(buf),
        "PREVIEW_STATS video=%s %ux%u cap=%llu ren=%llu drop=%llu fps=%.1f/%.1f vpts=%lld "
        "audio=%s acap=%llu acon=%llu adrop=%llu apts=%lld rms=%.4f(%.1fdB) muted=%d monitor=%d "
        "pool_in_use=%zu/%zu",
        s.video_source.c_str(), s.width, s.height,
        static_cast<unsigned long long>(s.video_captured),
        static_cast<unsigned long long>(s.video_rendered),
        static_cast<unsigned long long>(s.video_dropped), s.video_capture_fps, s.video_render_fps,
        static_cast<long long>(s.last_video_pts_us), s.audio_source.c_str(),
        static_cast<unsigned long long>(s.audio_captured),
        static_cast<unsigned long long>(s.audio_consumed),
        static_cast<unsigned long long>(s.audio_dropped),
        static_cast<long long>(s.last_audio_pts_us), static_cast<double>(s.audio_rms),
        static_cast<double>(db), s.muted ? 1 : 0, s.monitor_enabled ? 1 : 0, s.video_pool_in_use,
        s.audio_pool_in_use);
    PrintOut(buf);
}

class PreviewConsoleReader {
public:
    PreviewConsoleReader()
        : h_in_(GetStdHandle(STD_INPUT_HANDLE)),
          h_out_(GetStdHandle(STD_OUTPUT_HANDLE)) {}

    std::optional<std::string> ReadLine(std::atomic_bool& stop_flag) {
        if (!h_in_ || h_in_ == INVALID_HANDLE_VALUE) return {};

        DWORD mode = 0;
        if (GetConsoleMode(h_in_, &mode)) {
            DWORD available = 0;
            if (!GetNumberOfConsoleInputEvents(h_in_, &available) || available == 0) {
                return {};
            }
            const DWORD to_read = std::min<DWORD>(available, 128);
            for (DWORD i = 0; i < to_read; ++i) {
                INPUT_RECORD record{};
                DWORD count = 0;
                if (!ReadConsoleInputW(h_in_, &record, 1, &count) || count == 0) break;
                if (record.EventType != KEY_EVENT || !record.Event.KeyEvent.bKeyDown) continue;
                const wchar_t ch = record.Event.KeyEvent.uChar.UnicodeChar;
                if (ch == 3) {  // Ctrl+C
                    stop_flag.store(true, std::memory_order_release);
                    return "quit";
                }
                if (ch == L'\r' || ch == L'\n') {
                    WriteConsoleText(h_out_, L"\r\n");
                    std::string line = Utf8(typed_);
                    typed_.clear();
                    return line;
                }
                if (ch == L'\b') {
                    if (!typed_.empty()) {
                        const wchar_t last = typed_.back();
                        typed_.pop_back();
                        if (last >= 0xDC00 && last <= 0xDFFF && !typed_.empty()) {
                            typed_.pop_back();
                        }
                        WriteConsoleText(h_out_, L"\b \b");
                    }
                } else if (ch >= L' ' && typed_.size() < 4096) {
                    typed_.push_back(ch);
                    WriteConsoleText(h_out_, std::wstring_view(&ch, 1));
                }
            }
            return {};
        }

        // Pipe / redirected stdin fallback.
        if (pipe_buf_.find('\n') == std::string::npos) {
            DWORD available = 512;
            const DWORD type = GetFileType(h_in_);
            if (type == FILE_TYPE_PIPE) {
                if (!PeekNamedPipe(h_in_, nullptr, 0, nullptr, &available, nullptr)) {
                    return "quit";
                }
                if (available == 0) return {};
            } else if (type != FILE_TYPE_DISK) {
                return {};
            }
            char data[512];
            DWORD count = 0;
            if (!ReadFile(h_in_, data, std::min<DWORD>(available, sizeof(data)), &count, nullptr) ||
                count == 0) {
                return "quit";
            }
            pipe_buf_.append(data, count);
        }

        const auto pos = pipe_buf_.find('\n');
        if (pos == std::string::npos) return {};
        std::string line = pipe_buf_.substr(0, pos);
        pipe_buf_.erase(0, pos + 1);
        if (!line.empty() && line.back() == '\r') {
            line.pop_back();
        }
        return line;
    }

private:
    HANDLE h_in_ = INVALID_HANDLE_VALUE;
    HANDLE h_out_ = INVALID_HANDLE_VALUE;
    std::wstring typed_;
    std::string pipe_buf_;
};

}  // namespace

int RunLocalPreview(const PreviewCliOptions& opts, std::atomic_bool& stop_flag) {
    if (opts.list_devices_only) {
        PrintDevices();
        return 0;
    }

    std::unique_ptr<media::IVideoSource> vsrc;
    auto st = MakeVideoSource(opts.video_spec, vsrc);
    if (!st.ok()) {
        PrintErr(std::string("PREVIEW_ERROR ") + media::ErrorCodeName(st.code) + " " + st.message);
        return 1;
    }

    std::unique_ptr<media::IAudioSource> asrc;
    st = MakeAudioSource(opts.audio_spec, asrc);
    if (!st.ok()) {
        PrintErr(std::string("PREVIEW_ERROR ") + media::ErrorCodeName(st.code) + " " + st.message);
        return 1;
    }

    media::PreviewConfig cfg;
    cfg.start_muted = opts.muted;
    cfg.enable_audio_monitor = opts.monitor;

    std::unique_ptr<media::IVideoRenderer> renderer =
        opts.headless ? std::unique_ptr<media::IVideoRenderer>(
                            std::make_unique<media::HeadlessVideoRenderer>())
                      : media::CreateWin32PreviewRenderer("LiveMesh C2 Preview");

    media::PreviewController ctrl(cfg, std::move(renderer), media::CreateWasapiAudioMonitor());
    st = ctrl.Start(std::move(vsrc), std::move(asrc));
    if (!st.ok()) {
        PrintErr(std::string("PREVIEW_ERROR ") + media::ErrorCodeName(st.code) + " " + st.message);
        return 1;
    }

    PrintOut("PREVIEW_STARTED video=" + opts.video_spec + " audio=" + opts.audio_spec +
             " headless=" + (opts.headless ? "1" : "0"));

    const auto start_tp = std::chrono::steady_clock::now();
    PreviewConsoleReader reader;

    while (!stop_flag.load(std::memory_order_acquire) && !ctrl.IsWindowClosed()) {
        if (opts.duration_ms > 0) {
            const auto elapsed_ms = std::chrono::duration_cast<std::chrono::milliseconds>(
                                        std::chrono::steady_clock::now() - start_tp)
                                        .count();
            if (elapsed_ms >= static_cast<long long>(opts.duration_ms)) {
                break;
            }
        }

        if (opts.duration_ms == 0) {
            while (auto cmd_line = reader.ReadLine(stop_flag)) {
                std::istringstream iss(*cmd_line);
                std::string cmd;
                iss >> cmd;
                if (cmd.empty()) {
                    continue;
                }
                if (cmd == "quit" || cmd == "exit") {
                    stop_flag.store(true, std::memory_order_release);
                    break;
                } else if (cmd == "devices") {
                    PrintDevices();
                } else if (cmd == "stats") {
                    PrintStats(ctrl.GetStats());
                } else if (cmd == "mute") {
                    std::string arg;
                    iss >> arg;
                    ctrl.SetMuted(arg != "off");
                    PrintOut(std::string("PREVIEW_MUTED ") + (ctrl.IsMuted() ? "1" : "0"));
                } else if (cmd == "monitor") {
                    std::string arg;
                    iss >> arg;
                    ctrl.SetMonitorEnabled(arg == "on");
                    PrintOut(std::string("PREVIEW_MONITOR ") +
                             (ctrl.IsMonitorEnabled() ? "1" : "0"));
                } else if (cmd == "video") {
                    std::string spec;
                    iss >> spec;
                    std::unique_ptr<media::IVideoSource> next_v;
                    const auto vst = MakeVideoSource(spec, next_v);
                    if (!vst.ok()) {
                        PrintOut(std::string("PREVIEW_ERROR ") + media::ErrorCodeName(vst.code) +
                                 " " + vst.message);
                    } else {
                        const auto sw = ctrl.SwitchVideoSource(std::move(next_v));
                        if (!sw.ok()) {
                            PrintOut(std::string("PREVIEW_ERROR ") + media::ErrorCodeName(sw.code) +
                                     " " + sw.message);
                        } else {
                            PrintOut("PREVIEW_VIDEO_SWITCHED " + spec);
                        }
                    }
                } else if (cmd == "audio") {
                    std::string spec;
                    iss >> spec;
                    std::unique_ptr<media::IAudioSource> next_a;
                    const auto ast = MakeAudioSource(spec, next_a);
                    if (!ast.ok()) {
                        PrintOut(std::string("PREVIEW_ERROR ") + media::ErrorCodeName(ast.code) +
                                 " " + ast.message);
                    } else {
                        const auto sw = ctrl.SwitchAudioSource(std::move(next_a));
                        if (!sw.ok()) {
                            PrintOut(std::string("PREVIEW_ERROR ") + media::ErrorCodeName(sw.code) +
                                     " " + sw.message);
                        } else {
                            PrintOut("PREVIEW_AUDIO_SWITCHED " + spec);
                        }
                    }
                } else if (cmd == "stop") {
                    ctrl.Stop();
                    PrintOut("PREVIEW_STOPPED");
                } else if (cmd == "start") {
                    std::unique_ptr<media::IVideoSource> nv;
                    std::unique_ptr<media::IAudioSource> na;
                    MakeVideoSource(opts.video_spec, nv);
                    MakeAudioSource(opts.audio_spec, na);
                    const auto rst = ctrl.Start(std::move(nv), std::move(na));
                    if (!rst.ok()) {
                        PrintOut(std::string("PREVIEW_ERROR ") + media::ErrorCodeName(rst.code) +
                                 " " + rst.message);
                    } else {
                        PrintOut("PREVIEW_STARTED");
                    }
                } else {
                    PrintOut("COMMANDS: devices | video <synthetic|camera[:idx]|none> | "
                             "audio <synthetic|mic[:idx]|none> | mute <on|off> | "
                             "monitor <on|off> | stats | stop | start | quit");
                }
            }
        }
        std::this_thread::sleep_for(std::chrono::milliseconds(10));
    }

    const auto final_stats = ctrl.GetStats();
    ctrl.Stop();
    const auto post_stop = ctrl.GetStats();
    PrintStats(final_stats);
    PrintOut("PREVIEW_CLOSED pool_in_use=" + std::to_string(post_stop.video_pool_in_use) + "/" +
             std::to_string(post_stop.audio_pool_in_use));
    return 0;
}

}  // namespace livemesh
