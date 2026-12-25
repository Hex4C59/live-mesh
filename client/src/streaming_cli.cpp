#include "streaming_cli.hpp"

#include "console.hpp"
#include "media_bridge.hpp"
#include "livemesh/media/frame_pool.hpp"
#include "livemesh/media/renderer.hpp"
#include "livemesh/media/sources.hpp"
#include "livemesh/streaming/av_sync.hpp"
#include "livemesh/streaming/flv.hpp"
#include "livemesh/streaming/http_flv_player.hpp"
#include "livemesh/streaming/mf_codec.hpp"
#include "livemesh/streaming/rtmp_publisher.hpp"

#include <windows.h>

#include <algorithm>
#include <atomic>
#include <charconv>
#include <chrono>
#include <cmath>
#include <cstdio>
#include <iostream>
#include <memory>
#include <mutex>
#include <queue>
#include <sstream>
#include <string>
#include <string_view>
#include <thread>
#include <vector>

namespace livemesh {
namespace {

void WriteConsoleLine(HANDLE handle, std::string_view utf8_line) {
    if (!handle || handle == INVALID_HANDLE_VALUE) {
        std::cout << utf8_line << std::endl;
        return;
    }
    DWORD mode = 0;
    if (!GetConsoleMode(handle, &mode)) {
        std::cout << utf8_line << std::endl;
        return;
    }
    std::string line(utf8_line);
    line += "\r\n";
    const int needed = MultiByteToWideChar(CP_UTF8, 0, line.data(),
                                           static_cast<int>(line.size()), nullptr, 0);
    if (needed > 0) {
        std::wstring wide(static_cast<std::size_t>(needed), L'\0');
        MultiByteToWideChar(CP_UTF8, 0, line.data(), static_cast<int>(line.size()), wide.data(),
                            needed);
        DWORD written = 0;
        WriteConsoleW(handle, wide.data(), static_cast<DWORD>(wide.size()), &written, nullptr);
    }
}

void PrintOut(std::string_view line) { WriteConsoleLine(GetStdHandle(STD_OUTPUT_HANDLE), line); }
void PrintErr(std::string_view line) { WriteConsoleLine(GetStdHandle(STD_ERROR_HANDLE), line); }

bool ParseIndex(std::string_view text, std::size_t& out) {
    if (text.empty()) return false;
    auto [ptr, ec] = std::from_chars(text.data(), text.data() + text.size(), out);
    return ec == std::errc{} && ptr == text.data() + text.size();
}

media::MediaStatus MakeVideoSource(std::string_view spec,
                                   const PublishCliOptions& opts,
                                   std::unique_ptr<media::IVideoSource>& out) {
    out.reset();
    if (spec == "none") return media::MediaStatus::Ok();
    if (spec == "synthetic") {
        out = media::CreateSyntheticVideoSource({opts.width, opts.height, opts.fps});
        return media::MediaStatus::Ok();
    }
    if (spec == "camera") {
        return media::CreateCameraVideoSource(0, {opts.width, opts.height, opts.fps}, out);
    }
    if (spec.rfind("camera:", 0) == 0) {
        std::size_t idx = 0;
        if (!ParseIndex(spec.substr(7), idx)) {
            return media::MediaStatus::Error(media::MediaErrorCode::kInvalidArgument,
                                             "invalid camera index");
        }
        return media::CreateCameraVideoSource(idx, {opts.width, opts.height, opts.fps}, out);
    }
    return media::MediaStatus::Error(media::MediaErrorCode::kInvalidArgument,
                                     "unknown video source: " + std::string(spec));
}

media::MediaStatus MakeAudioSource(std::string_view spec,
                                   std::unique_ptr<media::IAudioSource>& out) {
    out.reset();
    if (spec == "none") return media::MediaStatus::Ok();
    if (spec == "synthetic") {
        out = media::CreateSyntheticAudioSource({48000, 2, 20});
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

class NonBlockingReader {
public:
    NonBlockingReader() : h_in_(GetStdHandle(STD_INPUT_HANDLE)), h_out_(GetStdHandle(STD_OUTPUT_HANDLE)) {}

    std::optional<std::string> ReadLine(std::atomic_bool& stop_flag) {
        if (!h_in_ || h_in_ == INVALID_HANDLE_VALUE) return {};
        DWORD mode = 0;
        if (GetConsoleMode(h_in_, &mode)) {
            DWORD avail = 0;
            if (!GetNumberOfConsoleInputEvents(h_in_, &avail) || avail == 0) return {};
            const DWORD to_read = std::min<DWORD>(avail, 128);
            for (DWORD i = 0; i < to_read; ++i) {
                INPUT_RECORD rec{};
                DWORD cnt = 0;
                if (!ReadConsoleInputW(h_in_, &rec, 1, &cnt) || cnt == 0) break;
                if (rec.EventType != KEY_EVENT || !rec.Event.KeyEvent.bKeyDown) continue;
                const wchar_t ch = rec.Event.KeyEvent.uChar.UnicodeChar;
                if (ch == 3) {
                    stop_flag.store(true, std::memory_order_release);
                    return "quit";
                }
                if (ch == L'\r' || ch == L'\n') {
                    DWORD w = 0;
                    WriteConsoleW(h_out_, L"\r\n", 2, &w, nullptr);
                    auto line = Utf8(typed_);
                    typed_.clear();
                    return line;
                }
                if (ch == L'\b') {
                    if (!typed_.empty()) {
                        typed_.pop_back();
                        DWORD w = 0;
                        WriteConsoleW(h_out_, L"\b \b", 3, &w, nullptr);
                    }
                } else if (ch >= L' ' && typed_.size() < 4096) {
                    typed_.push_back(ch);
                    DWORD w = 0;
                    WriteConsoleW(h_out_, &ch, 1, &w, nullptr);
                }
            }
            return {};
        }
        return {};
    }

private:
    HANDLE h_in_ = INVALID_HANDLE_VALUE;
    HANDLE h_out_ = INVALID_HANDLE_VALUE;
    std::wstring typed_;
};

}  // namespace

int RunPublishStream(const PublishCliOptions& opts, std::atomic_bool& stop_flag) {
    std::unique_ptr<media::IVideoSource> vsrc;
    auto st = MakeVideoSource(opts.video_spec, opts, vsrc);
    if (!st.ok()) {
        PrintErr(std::string("PUBLISH_ERROR ") + media::ErrorCodeName(st.code) + " " + st.message);
        return 1;
    }
    std::unique_ptr<media::IAudioSource> asrc;
    st = MakeAudioSource(opts.audio_spec, asrc);
    if (!st.ok()) {
        PrintErr(std::string("PUBLISH_ERROR ") + media::ErrorCodeName(st.code) + " " + st.message);
        return 1;
    }

    streaming::RtmpPublisher pub;
    st = pub.Connect(opts.rtmp_url);
    if (!st.ok()) {
        PrintErr(std::string("PUBLISH_ERROR ") + media::ErrorCodeName(st.code) + " " + st.message);
        return 1;
    }

    streaming::H264Encoder venc;
    bool video_enc_ok = false;
    if (vsrc) {
        streaming::H264EncoderConfig vcfg{opts.width, opts.height, opts.fps, opts.bitrate_kbps,
                                          opts.gop_sec};
        st = venc.Open(vcfg);
        if (!st.ok()) {
            PrintErr(std::string("PUBLISH_ERROR ") + media::ErrorCodeName(st.code) + " " +
                     st.message);
            return 1;
        }
        video_enc_ok = true;
    }

    streaming::AacEncoder aenc;
    bool audio_enc_ok = false;
    if (asrc) {
        st = aenc.Open({48000, 2, 96});
        if (!st.ok()) {
            PrintErr(std::string("PUBLISH_ERROR ") + media::ErrorCodeName(st.code) + " " +
                     st.message);
            return 1;
        }
        audio_enc_ok = true;
    }

    media::FramePool<media::VideoFrame> vpool(8, [&](media::VideoFrame& f) {
        f.data.reserve(1920 * 1080 * 4);
    });
    media::BoundedFrameQueue<media::VideoFrame> vq(4);
    media::FramePool<media::AudioBlock> apool(16, [](media::AudioBlock& b) {
        b.samples.reserve(9600);
    });
    media::BoundedFrameQueue<media::AudioBlock> aq(8);
    media::MonotonicClock clock;
    std::atomic<bool> muted{opts.muted};
    std::atomic<std::uint64_t> vcap{0}, vdrop{0}, acap{0}, adrop{0};

    if (vsrc) {
        st = vsrc->Start(vpool, vq, clock, vcap, vdrop);
        if (!st.ok()) {
            PrintErr(std::string("PUBLISH_ERROR ") + media::ErrorCodeName(st.code) + " " +
                     st.message);
            return 1;
        }
    }
    if (asrc) {
        st = asrc->Start(apool, aq, clock, muted, acap, adrop);
        if (!st.ok()) {
            if (vsrc) vsrc->Stop();
            PrintErr(std::string("PUBLISH_ERROR ") + media::ErrorCodeName(st.code) + " " +
                     st.message);
            return 1;
        }
    }

    bool sent_v_seq = false;
    bool sent_a_seq = false;
    std::atomic<bool> worker_stop{false};
    std::atomic<std::uint64_t> v_enc_cnt{0}, a_enc_cnt{0};

    std::thread v_thread([&]() {
        std::vector<streaming::EncodedVideoPacket> pkts;
        while (!worker_stop.load(std::memory_order_acquire)) {
            media::VideoFrame* f = nullptr;
            if (!vq.TryPop(f) || !f) {
                std::this_thread::sleep_for(std::chrono::milliseconds(2));
                continue;
            }
            if (video_enc_ok && venc.EncodeBgra32(*f, pkts).ok()) {
                if (!sent_v_seq && venc.has_config()) {
                    const auto seq_payload =
                        streaming::FlvMuxer::BuildAvcSequenceHeaderTag(venc.avc_config_record());
                    pub.SendVideoPayload(0, seq_payload);
                    sent_v_seq = true;
                }
                for (const auto& p : pkts) {
                    const auto flv_payload = streaming::FlvMuxer::BuildAvcNaluPayload(
                        p.is_keyframe, 0, p.avcc_data.data(), p.avcc_data.size());
                    pub.SendVideoPayload(static_cast<std::uint32_t>(std::max<std::int64_t>(0, p.pts_ms)),
                                         flv_payload);
                    v_enc_cnt.fetch_add(1, std::memory_order_relaxed);
                }
            }
            vpool.Release(f);
        }
    });

    std::thread a_thread([&]() {
        std::vector<streaming::EncodedAudioPacket> pkts;
        while (!worker_stop.load(std::memory_order_acquire)) {
            media::AudioBlock* b = nullptr;
            if (!aq.TryPop(b) || !b) {
                std::this_thread::sleep_for(std::chrono::milliseconds(2));
                continue;
            }
            if (audio_enc_ok) {
                if (!sent_a_seq && aenc.has_config()) {
                    const auto seq_payload = streaming::FlvMuxer::BuildAacSequenceHeaderPayload(
                        aenc.audio_specific_config());
                    pub.SendAudioPayload(0, seq_payload);
                    sent_a_seq = true;
                }
                if (aenc.EncodeFloatPcm(*b, pkts).ok()) {
                    for (const auto& p : pkts) {
                        const auto flv_payload = streaming::FlvMuxer::BuildAacRawPayload(
                            p.aac_data.data(), p.aac_data.size());
                        pub.SendAudioPayload(
                            static_cast<std::uint32_t>(std::max<std::int64_t>(0, p.pts_ms)),
                            flv_payload);
                        a_enc_cnt.fetch_add(1, std::memory_order_relaxed);
                    }
                }
            }
            apool.Release(b);
        }
    });

    PrintOut("PUBLISH_STARTED url=" + RedactUrl(opts.rtmp_url) + " video=" + opts.video_spec +
             " audio=" + opts.audio_spec + " bitrate=" + std::to_string(opts.bitrate_kbps) +
             "kbps");

    const auto start_tp = std::chrono::steady_clock::now();
    NonBlockingReader reader;
    auto print_pub_stats = [&]() {
        const auto ps = pub.GetStats();
        char buf[256];
        std::snprintf(buf, sizeof(buf),
                      "PUBLISH_STATS connected=%d vcap=%llu venc=%llu vsent=%llu vdrop=%llu "
                      "acap=%llu aenc=%llu asent=%llu bytes=%llu muted=%d",
                      ps.connected ? 1 : 0, static_cast<unsigned long long>(vcap.load()),
                      static_cast<unsigned long long>(v_enc_cnt.load()),
                      static_cast<unsigned long long>(ps.video_frames_sent),
                      static_cast<unsigned long long>(vdrop.load()),
                      static_cast<unsigned long long>(acap.load()),
                      static_cast<unsigned long long>(a_enc_cnt.load()),
                      static_cast<unsigned long long>(ps.audio_frames_sent),
                      static_cast<unsigned long long>(ps.bytes_sent), muted.load() ? 1 : 0);
        PrintOut(buf);
    };

    auto last_pub_report = start_tp;
    while (!stop_flag.load(std::memory_order_acquire) && pub.IsConnected()) {
        if (opts.duration_ms > 0) {
            const auto ms = std::chrono::duration_cast<std::chrono::milliseconds>(
                                std::chrono::steady_clock::now() - start_tp)
                                .count();
            if (ms >= static_cast<long long>(opts.duration_ms)) break;
        }
        if (opts.duration_ms == 0 && !opts.ignore_stdin) {
            while (auto line = reader.ReadLine(stop_flag)) {
                std::istringstream iss(*line);
                std::string cmd;
                iss >> cmd;
                if (cmd == "quit" || cmd == "stop" || cmd == "exit") {
                    stop_flag.store(true, std::memory_order_release);
                    break;
                } else if (cmd == "stats") {
                    print_pub_stats();
                } else if (cmd == "mute") {
                    std::string arg;
                    iss >> arg;
                    muted.store(arg != "off", std::memory_order_release);
                    PrintOut(std::string("PUBLISH_MUTED ") + (muted.load() ? "1" : "0"));
                }
            }
        }
        if (opts.ignore_stdin &&
            std::chrono::steady_clock::now() - last_pub_report >= std::chrono::seconds(2)) {
            print_pub_stats();
            last_pub_report = std::chrono::steady_clock::now();
        }
        std::this_thread::sleep_for(std::chrono::milliseconds(10));
    }

    if (vsrc) vsrc->Stop();
    if (asrc) asrc->Stop();
    worker_stop.store(true, std::memory_order_release);
    if (v_thread.joinable()) v_thread.join();
    if (a_thread.joinable()) a_thread.join();

    media::VideoFrame* lf = nullptr;
    while (vq.TryPop(lf)) vpool.Release(lf);
    media::AudioBlock* lb = nullptr;
    while (aq.TryPop(lb)) apool.Release(lb);

    print_pub_stats();
    pub.Close();
    venc.Close();
    aenc.Close();
    PrintOut("PUBLISH_CLOSED pool_in_use=" + std::to_string(vpool.in_use()) + "/" +
             std::to_string(apool.in_use()));
    return 0;
}

int RunPlayStream(const PlayCliOptions& opts, std::atomic_bool& stop_flag) {
    std::unique_ptr<media::IVideoRenderer> renderer =
        opts.headless ? std::unique_ptr<media::IVideoRenderer>(
                            std::make_unique<media::HeadlessVideoRenderer>())
                      : media::CreateWin32PreviewRenderer("LiveMesh C3 Player");
    auto st = renderer->Start();
    if (!st.ok()) {
        PrintErr(std::string("PLAY_ERROR ") + media::ErrorCodeName(st.code) + " " + st.message);
        return 1;
    }

    auto monitor = opts.monitor ? media::CreateWasapiAudioMonitor() : nullptr;
    bool monitor_started = false;

    streaming::AvSyncEngine sync;
    if (opts.auth_granted_steady_ms >= 0) {
        const auto now_steady_ms = std::chrono::duration_cast<std::chrono::milliseconds>(
                                       std::chrono::steady_clock::now().time_since_epoch())
                                       .count();
        sync.MarkAuthGrantedOffsetMs(opts.auth_granted_steady_ms - now_steady_ms);
    }
    streaming::H264Decoder vdec;
    streaming::AacDecoder adec;
    std::mutex q_mu;
    std::queue<streaming::FlvTag> tag_queue;
    std::atomic<bool> stop_dec{false};
    std::atomic<std::uint64_t> v_dec_frames{0}, v_ren_frames{0}, a_dec_blocks{0};
    std::atomic<bool> need_keyframe{true};

    streaming::HttpFlvPlayer player;
    st = player.Start(
        opts.http_flv_url,
        [&](const streaming::FlvTag& tag) {
            std::lock_guard<std::mutex> lock(q_mu);
            if (tag_queue.size() < 256) {
                tag_queue.push(tag);
            }
        },
        [&]() {
            need_keyframe.store(true, std::memory_order_release);
        });
    if (!st.ok()) {
        renderer->Stop();
        PrintErr(std::string("PLAY_ERROR ") + media::ErrorCodeName(st.code) + " " + st.message);
        return 1;
    }

    std::thread dec_thread([&]() {
        std::vector<media::VideoFrame> frames;
        std::vector<media::AudioBlock> blocks;
        while (!stop_dec.load(std::memory_order_acquire)) {
            streaming::FlvTag tag;
            {
                std::lock_guard<std::mutex> lock(q_mu);
                if (tag_queue.empty()) {
                    std::this_thread::sleep_for(std::chrono::milliseconds(2));
                    continue;
                }
                tag = std::move(tag_queue.front());
                tag_queue.pop();
            }

            if (tag.type == streaming::FlvTagType::kVideo) {
                streaming::FlvVideoInfo info;
                if (!streaming::ParseFlvVideoPayload(tag.payload, info)) continue;
                if (info.is_sequence_header) {
                    std::vector<std::uint8_t> rec(info.data, info.data + info.size);
                    vdec.Open(rec);
                    need_keyframe.store(true, std::memory_order_release);
                    continue;
                }
                if (!vdec.is_open()) continue;
                if (need_keyframe.load(std::memory_order_acquire)) {
                    if (!info.is_keyframe) continue;
                    need_keyframe.store(false, std::memory_order_release);
                    sync.MarkStreamReady();
                }
                if (vdec.DecodeAvcc(info.data, info.size, tag.timestamp_ms, frames).ok()) {
                    for (const auto& f : frames) {
                        v_dec_frames.fetch_add(1, std::memory_order_relaxed);
                        const bool is_first = (v_ren_frames.load(std::memory_order_relaxed) == 0);
                        const auto decision = sync.EvaluateVideo(f.pts_us / 1000);
                        if (!is_first && decision.action == streaming::SyncAction::kDropLate) {
                            continue;
                        }
                        if (!is_first && decision.action == streaming::SyncAction::kWait &&
                            decision.wait_ms > 0) {
                            std::this_thread::sleep_for(
                                std::chrono::milliseconds(decision.wait_ms));
                        }
                        media::PreviewStats snap;
                        snap.video_source = "stream:h264";
                        snap.audio_source = "stream:aac";
                        snap.width = f.width;
                        snap.height = f.height;
                        snap.video_rendered = v_ren_frames.load(std::memory_order_relaxed) + 1;
                        renderer->Render(f, snap);
                        v_ren_frames.fetch_add(1, std::memory_order_relaxed);
                        sync.MarkFirstFrameRendered();
                    }
                }
            } else if (tag.type == streaming::FlvTagType::kAudio) {
                streaming::FlvAudioInfo info;
                if (!streaming::ParseFlvAudioPayload(tag.payload, info)) continue;
                if (info.is_sequence_header) {
                    std::vector<std::uint8_t> asc(info.data, info.data + info.size);
                    adec.Open(asc);
                    continue;
                }
                if (!adec.is_open()) continue;
                if (adec.DecodeRawAac(info.data, info.size, tag.timestamp_ms, blocks).ok()) {
                    for (const auto& b : blocks) {
                        a_dec_blocks.fetch_add(1, std::memory_order_relaxed);
                        sync.UpdateAudioClockMs(b.pts_us / 1000);
                        if (monitor) {
                            if (!monitor_started) {
                                monitor_started = monitor->Start(b.sample_rate, b.channels).ok();
                            }
                            if (monitor_started) {
                                monitor->Write(b);
                            }
                        }
                    }
                }
            }
        }
    });

    PrintOut("PLAY_STARTED url=" + RedactUrl(opts.http_flv_url) +
             " headless=" + (opts.headless ? "1" : "0"));

    const auto start_tp = std::chrono::steady_clock::now();
    NonBlockingReader reader;
    auto print_play_stats = [&]() {
        const auto ps = player.GetStats();
        const auto tm = sync.GetMetrics();
        char buf[320];
        std::snprintf(
            buf, sizeof(buf),
            "PLAY_STATS connected=%d reconnects=%llu bytes=%llu vtags=%llu vdec=%llu vren=%llu "
            "atags=%llu adec=%llu auth_ms=%lld ready_ms=%lld first_frame_ms=%lld ttff_ms=%lld "
            "auth_to_ready_ms=%lld auth_to_first_frame_ms=%lld av_offset_ms=%lld av_drop=%llu",
            ps.connected ? 1 : 0, static_cast<unsigned long long>(ps.reconnect_count),
            static_cast<unsigned long long>(ps.bytes_received),
            static_cast<unsigned long long>(ps.video_tags),
            static_cast<unsigned long long>(v_dec_frames.load()),
            static_cast<unsigned long long>(v_ren_frames.load()),
            static_cast<unsigned long long>(ps.audio_tags),
            static_cast<unsigned long long>(a_dec_blocks.load()),
            static_cast<long long>(tm.auth_granted_at_ms),
            static_cast<long long>(tm.stream_ready_at_ms),
            static_cast<long long>(tm.first_frame_at_ms), static_cast<long long>(tm.ttff_ms),
            static_cast<long long>(tm.auth_to_ready_ms),
            static_cast<long long>(tm.auth_to_first_frame_ms),
            static_cast<long long>(tm.av_offset_ms),
            static_cast<unsigned long long>(tm.av_dropped_late));
        PrintOut(buf);
    };

    auto last_play_report = start_tp;
    bool auth_failed_exit = false;
    while (!stop_flag.load(std::memory_order_acquire) && !renderer->IsClosed()) {
        if (player.AuthFailed()) {
            auth_failed_exit = true;
            break;
        }
        if (opts.duration_ms > 0) {
            const auto ms = std::chrono::duration_cast<std::chrono::milliseconds>(
                                std::chrono::steady_clock::now() - start_tp)
                                .count();
            if (ms >= static_cast<long long>(opts.duration_ms)) break;
        }
        if (opts.duration_ms == 0 && !opts.ignore_stdin) {
            while (auto line = reader.ReadLine(stop_flag)) {
                std::istringstream iss(*line);
                std::string cmd;
                iss >> cmd;
                if (cmd == "quit" || cmd == "stop" || cmd == "exit") {
                    stop_flag.store(true, std::memory_order_release);
                    break;
                } else if (cmd == "stats") {
                    print_play_stats();
                }
            }
        }
        if (opts.ignore_stdin) {
            const auto now = std::chrono::steady_clock::now();
            if (now - last_play_report >= std::chrono::seconds(2)) {
                print_play_stats();
                last_play_report = now;
            }
        }
        std::this_thread::sleep_for(std::chrono::milliseconds(10));
    }

    player.Stop();
    stop_dec.store(true, std::memory_order_release);
    if (dec_thread.joinable()) dec_thread.join();
    if (monitor && monitor_started) monitor->Stop();
    vdec.Close();
    adec.Close();
    renderer->Stop();

    print_play_stats();
    if (auth_failed_exit) {
        PrintErr("PLAY_AUTH_FAILED status=" + std::to_string(player.GetStats().http_status));
        return 2;
    }
    PrintOut("PLAY_CLOSED");
    return 0;
}

}  // namespace livemesh
