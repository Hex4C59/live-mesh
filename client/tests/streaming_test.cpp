#include <winsock2.h>
#include <ws2tcpip.h>

#include "livemesh/media/frame_pool.hpp"
#include "livemesh/streaming/av_sync.hpp"
#include "livemesh/streaming/flv.hpp"
#include "livemesh/streaming/http_flv_player.hpp"
#include "livemesh/streaming/mf_codec.hpp"
#include "livemesh/streaming/rtmp_publisher.hpp"

#include <gtest/gtest.h>

#include <algorithm>
#include <atomic>
#include <chrono>
#include <cmath>
#include <cstdint>
#include <cstdio>
#include <cstring>
#include <numbers>
#include <span>
#include <string>
#include <thread>
#include <vector>

namespace livemesh::streaming {
namespace {

class ScopedTestWsa {
public:
    ScopedTestWsa() {
        WSADATA data{};
        ok_ = (WSAStartup(MAKEWORD(2, 2), &data) == 0);
    }
    ~ScopedTestWsa() {
        if (ok_) WSACleanup();
    }

private:
    bool ok_ = false;
};

std::string MakeUrl(const std::string& scheme,
                    const std::string& host,
                    std::uint16_t port,
                    const std::string& path) {
    return scheme + "://" + host + ":" + std::to_string(port) + path;
}

SOCKET BindLoopback(std::uint16_t& out_port) {
    SOCKET s = socket(AF_INET, SOCK_STREAM, IPPROTO_TCP);
    if (s == INVALID_SOCKET) return INVALID_SOCKET;
    sockaddr_in addr{};
    addr.sin_family = AF_INET;
    addr.sin_addr.s_addr = htonl(INADDR_LOOPBACK);
    addr.sin_port = 0;
    if (bind(s, reinterpret_cast<sockaddr*>(&addr), sizeof(addr)) != 0) {
        closesocket(s);
        return INVALID_SOCKET;
    }
    int len = sizeof(addr);
    getsockname(s, reinterpret_cast<sockaddr*>(&addr), &len);
    out_port = ntohs(addr.sin_port);
    listen(s, 4);
    return s;
}

// AC-105: FLV mux/demux round-trip (arbitrary fragmentation + extended timestamps) & malformed reject.
TEST(ClientSingleStreamTest, FlvMuxDemuxAndMalformedRejectionAC105) {
    std::vector<std::uint8_t> stream;
    auto header = FlvMuxer::BuildHeader(true, true);
    stream.insert(stream.end(), header.begin(), header.end());
    stream.insert(stream.end(), {0, 0, 0, 0});

    const std::vector<std::uint8_t> sps = {0x67, 0x42, 0xE0, 0x1E, 0xDA, 0x02, 0x80};
    const std::vector<std::uint8_t> pps = {0x68, 0xCE, 0x3C, 0x80};
    auto avc_cfg = BuildAvcDecoderConfigRecord(sps, pps);
    auto vseq_payload = FlvMuxer::BuildAvcSequenceHeaderTag(avc_cfg);
    auto vseq_tag = FlvMuxer::BuildTag(FlvTagType::kVideo, 0, vseq_payload.data(), vseq_payload.size());
    stream.insert(stream.end(), vseq_tag.begin(), vseq_tag.end());

    const std::vector<std::uint8_t> nalu = {0x00, 0x00, 0x00, 0x03, 0x65, 0x88, 0x84};
    auto vframe_payload = FlvMuxer::BuildAvcNaluPayload(true, 16, nalu.data(), nalu.size());
    const std::uint32_t ext_ts = 0x01020304U;
    auto vframe_tag = FlvMuxer::BuildTag(FlvTagType::kVideo, ext_ts, vframe_payload.data(),
                                         vframe_payload.size());
    stream.insert(stream.end(), vframe_tag.begin(), vframe_tag.end());

    const std::vector<std::uint8_t> asc = {0x11, 0x90};
    auto aseq_payload = FlvMuxer::BuildAacSequenceHeaderPayload(asc);
    auto aseq_tag = FlvMuxer::BuildTag(FlvTagType::kAudio, 0, aseq_payload.data(), aseq_payload.size());
    stream.insert(stream.end(), aseq_tag.begin(), aseq_tag.end());

    FlvDemuxer demuxer;
    std::vector<FlvTag> parsed;
    for (std::size_t off = 0; off < stream.size(); off += 3) {
        const std::size_t len = std::min<std::size_t>(3, stream.size() - off);
        ASSERT_TRUE(demuxer.Feed(stream.data() + off, len,
                                 [&](const FlvTag& t) { parsed.push_back(t); }))
            << demuxer.error();
    }
    ASSERT_TRUE(demuxer.header_parsed());
    ASSERT_EQ(parsed.size(), 3U);

    FlvVideoInfo vinfo0{};
    ASSERT_TRUE(ParseFlvVideoPayload(parsed[0].payload, vinfo0));
    EXPECT_TRUE(vinfo0.is_sequence_header);
    EXPECT_TRUE(vinfo0.is_keyframe);
    std::vector<std::uint8_t> out_sps, out_pps;
    ASSERT_TRUE(ParseAvcDecoderConfigRecord(vinfo0.data, vinfo0.size, out_sps, out_pps));
    EXPECT_EQ(out_sps, sps);
    EXPECT_EQ(out_pps, pps);

    FlvVideoInfo vinfo1{};
    ASSERT_TRUE(ParseFlvVideoPayload(parsed[1].payload, vinfo1));
    EXPECT_FALSE(vinfo1.is_sequence_header);
    EXPECT_TRUE(vinfo1.is_keyframe);
    EXPECT_EQ(vinfo1.composition_time_ms, 16);
    EXPECT_EQ(parsed[1].timestamp_ms, ext_ts);

    FlvAudioInfo ainfo{};
    ASSERT_TRUE(ParseFlvAudioPayload(parsed[2].payload, ainfo));
    EXPECT_TRUE(ainfo.is_sequence_header);
    ASSERT_EQ(ainfo.size, 2U);
    EXPECT_EQ(ainfo.data[0], 0x11);
    EXPECT_EQ(ainfo.data[1], 0x90);

    FlvDemuxer bad_hdr;
    const std::uint8_t garbage[12] = {'B', 'A', 'D', 0, 0, 0, 0, 0, 9, 0, 0, 0};
    EXPECT_FALSE(bad_hdr.Feed(garbage, sizeof(garbage), nullptr));
    EXPECT_EQ(bad_hdr.error(), "INVALID_FLV_HEADER");

    FlvDemuxer small_lim(16);
    std::vector<std::uint8_t> huge_stream = FlvMuxer::BuildHeader(false, true);
    huge_stream.insert(huge_stream.end(), {0, 0, 0, 0});
    std::vector<std::uint8_t> big_payload(64, 0xAA);
    auto big_tag = FlvMuxer::BuildTag(FlvTagType::kVideo, 0, big_payload.data(), big_payload.size());
    huge_stream.insert(huge_stream.end(), big_tag.begin(), big_tag.end());
    EXPECT_FALSE(small_lim.Feed(huge_stream.data(), huge_stream.size(), nullptr));
    EXPECT_EQ(small_lim.error(), "FLV_TAG_TOO_LARGE");
}

// AC-106: Media Foundation H.264 & AAC encode -> decode loopback on synthetic sources.
TEST(ClientSingleStreamTest, MediaFoundationH264AndAacLoopbackAC106) {
    H264Encoder venc;
    auto st = venc.Open({320, 180, 30, 800, 1});
    ASSERT_TRUE(st.ok()) << st.message;

    media::VideoFrame frame;
    frame.width = 320;
    frame.height = 180;
    frame.stride = 320 * 4;
    frame.data.resize(static_cast<std::size_t>(frame.stride) * frame.height);
    for (std::uint32_t y = 0; y < frame.height; ++y) {
        for (std::uint32_t x = 0; x < frame.width; ++x) {
            const std::size_t off = (static_cast<std::size_t>(y) * frame.width + x) * 4;
            frame.data[off + 0] = static_cast<std::uint8_t>((x * 255) / frame.width);
            frame.data[off + 1] = static_cast<std::uint8_t>((y * 255) / frame.height);
            frame.data[off + 2] = 180;
            frame.data[off + 3] = 255;
        }
    }

    std::vector<EncodedVideoPacket> vpkts;
    std::vector<EncodedVideoPacket> collected_v;
    for (int i = 0; i < 30; ++i) {
        frame.pts_us = static_cast<std::int64_t>(i) * 33333;
        ASSERT_TRUE(venc.EncodeBgra32(frame, vpkts).ok());
        for (auto& p : vpkts) collected_v.push_back(std::move(p));
    }
    ASSERT_TRUE(venc.Flush(vpkts).ok());
    for (auto& p : vpkts) collected_v.push_back(std::move(p));
    EXPECT_TRUE(venc.has_config());
    ASSERT_FALSE(collected_v.empty());

    H264Decoder vdec;
    ASSERT_TRUE(vdec.Open(venc.avc_config_record()).ok());
    std::vector<media::VideoFrame> decoded_frames;
    std::size_t total_decoded_v = 0;
    for (const auto& p : collected_v) {
        ASSERT_TRUE(vdec.DecodeAvcc(p.avcc_data.data(), p.avcc_data.size(), p.pts_ms,
                                    decoded_frames)
                        .ok());
        total_decoded_v += decoded_frames.size();
    }
    EXPECT_GT(total_decoded_v, 0U);
    vdec.Close();
    venc.Close();

    AacEncoder aenc;
    st = aenc.Open({48000, 2, 96});
    ASSERT_TRUE(st.ok()) << st.message;
    EXPECT_TRUE(aenc.has_config());

    std::vector<EncodedAudioPacket> apkts;
    std::vector<EncodedAudioPacket> collected_a;
    media::AudioBlock ablock;
    ablock.sample_rate = 48000;
    ablock.channels = 2;
    ablock.frame_count = 960;
    ablock.samples.resize(960 * 2);
    for (int blk = 0; blk < 12; ++blk) {
        ablock.pts_us = static_cast<std::int64_t>(blk) * 20000;
        for (std::uint32_t i = 0; i < ablock.frame_count; ++i) {
            const float s = static_cast<float>(
                0.3 * std::sin(2.0 * 3.1415926535 * 440.0 * (blk * 960 + i) / 48000.0));
            ablock.samples[i * 2 + 0] = s;
            ablock.samples[i * 2 + 1] = s;
        }
        ASSERT_TRUE(aenc.EncodeFloatPcm(ablock, apkts).ok());
        for (auto& p : apkts) collected_a.push_back(std::move(p));
    }
    ASSERT_FALSE(collected_a.empty());

    AacDecoder adec;
    ASSERT_TRUE(adec.Open(aenc.audio_specific_config()).ok());
    std::vector<media::AudioBlock> decoded_blocks;
    std::size_t total_decoded_a = 0;
    float max_rms = 0.0f;
    for (const auto& p : collected_a) {
        ASSERT_TRUE(adec.DecodeRawAac(p.aac_data.data(), p.aac_data.size(), p.pts_ms,
                                      decoded_blocks)
                        .ok());
        for (const auto& b : decoded_blocks) {
            ++total_decoded_a;
            if (b.rms > max_rms) max_rms = b.rms;
        }
    }
    EXPECT_GT(total_decoded_a, 0U);
    EXPECT_GT(max_rms, 0.05f);
    adec.Close();
    aenc.Close();
}

// AC-107: RTMP URL parsing & loopback mock server handshake/command/media flow.
TEST(ClientSingleStreamTest, RtmpPublisherLoopbackHandshakeAndSendAC107) {
    const std::string host = "127.0.0.1";
    RtmpUrl url;
    std::string err;
    ASSERT_TRUE(ParseRtmpUrl(MakeUrl("rtmp", host, 1935, "/live/demo"), url, err));
    EXPECT_EQ(url.host, host);
    EXPECT_EQ(url.port, 1935U);
    EXPECT_EQ(url.app, "live");
    EXPECT_EQ(url.stream, "demo");

    ScopedTestWsa wsa;
    std::uint16_t port = 0;
    SOCKET listener = BindLoopback(port);
    ASSERT_NE(listener, INVALID_SOCKET);

    std::atomic<bool> server_saw_c0c1{false};
    std::atomic<std::size_t> server_total_bytes{0};
    std::thread server([&]() {
        SOCKET client = accept(listener, nullptr, nullptr);
        if (client == INVALID_SOCKET) return;
        std::vector<std::uint8_t> c0c1(1 + 1536);
        std::size_t got = 0;
        while (got < c0c1.size()) {
            const int n = recv(client, reinterpret_cast<char*>(c0c1.data() + got),
                               static_cast<int>(c0c1.size() - got), 0);
            if (n <= 0) break;
            got += static_cast<std::size_t>(n);
        }
        if (got == c0c1.size() && c0c1[0] == 0x03) {
            server_saw_c0c1.store(true);
            std::vector<std::uint8_t> s0s1s2(1 + 1536 + 1536, 0x03);
            send(client, reinterpret_cast<const char*>(s0s1s2.data()),
                 static_cast<int>(s0s1s2.size()), 0);
        }
        char buf[4096];
        while (true) {
            const int n = recv(client, buf, sizeof(buf), 0);
            if (n <= 0) break;
            server_total_bytes.fetch_add(static_cast<std::size_t>(n));
        }
        closesocket(client);
    });

    RtmpPublisher pub;
    const std::string target = MakeUrl("rtmp", host, port, "/live/test");
    const auto conn_st = pub.Connect(target);
    EXPECT_TRUE(conn_st.ok()) << conn_st.message;
    if (conn_st.ok()) {
        EXPECT_TRUE(pub.IsConnected());
        EXPECT_TRUE(pub.SendVideoPayload(0, {0x17, 0x00, 0, 0, 0, 0x01}).ok());
        EXPECT_TRUE(pub.SendAudioPayload(20, {0xAF, 0x01, 0xDE, 0xAD}).ok());
        const auto st = pub.GetStats();
        EXPECT_EQ(st.video_frames_sent, 1U);
        EXPECT_EQ(st.audio_frames_sent, 1U);
        EXPECT_GT(st.bytes_sent, 0U);
        pub.Close();
        EXPECT_FALSE(pub.IsConnected());
    }

    closesocket(listener);
    server.join();
    EXPECT_TRUE(server_saw_c0c1.load());
    EXPECT_GT(server_total_bytes.load(), 1536U);
}

TEST(ClientSingleStreamTest, HttpFlvPlayerStopsReconnectOn401And403AC127) {
    for (int status : {401, 403}) {
        ScopedTestWsa wsa;
        std::uint16_t port = 0;
        SOCKET listener = BindLoopback(port);
        ASSERT_NE(listener, INVALID_SOCKET);

        std::atomic<int> accepted{0};
        std::atomic<bool> done{false};
        std::thread server([&]() {
            while (!done.load()) {
                SOCKET c = accept(listener, nullptr, nullptr);
                if (c == INVALID_SOCKET) break;
                accepted.fetch_add(1);
                char buf[1024];
                (void)recv(c, buf, sizeof(buf), 0);
                const std::string resp = "HTTP/1.1 " + std::to_string(status) +
                    " Forbidden\r\nContent-Length: 9\r\nConnection: close\r\n\r\ndenied\n";
                (void)send(c, resp.data(), static_cast<int>(resp.size()), 0);
                closesocket(c);
            }
        });

        HttpFlvPlayer player;
        const auto st = player.Start(MakeUrl("http", "127.0.0.1", port, "/live/demo.flv?token=expired"),
                                     [](const FlvTag&) {});
        ASSERT_TRUE(st.ok());
        std::this_thread::sleep_for(std::chrono::milliseconds(900));
        player.Stop();
        done.store(true);
        closesocket(listener);
        server.join();

        const auto stats = player.GetStats();
        EXPECT_TRUE(stats.auth_failed);
        EXPECT_EQ(stats.http_status, status);
        EXPECT_EQ(accepted.load(), 1);
        EXPECT_EQ(stats.reconnect_count, 0U);
    }
}

// AC-108: HTTP-FLV Chunked pull & automatic reconnect after disconnect.
TEST(ClientSingleStreamTest, HttpFlvPlayerChunkedAndReconnectAC108) {
    const std::string host = "127.0.0.1";
    HttpUrl url;
    std::string err;
    ASSERT_TRUE(ParseHttpUrl(MakeUrl("http", host, 8080, "/live/demo.flv"), url, err));
    EXPECT_EQ(url.host, host);
    EXPECT_EQ(url.port, 8080U);
    EXPECT_EQ(url.path, "/live/demo.flv");

    ScopedTestWsa wsa;
    std::uint16_t port = 0;
    SOCKET listener = BindLoopback(port);
    ASSERT_NE(listener, INVALID_SOCKET);

    std::vector<std::uint8_t> flv = FlvMuxer::BuildHeader(true, true);
    flv.insert(flv.end(), {0, 0, 0, 0});
    const std::vector<std::uint8_t> payload = {0xAF, 0x00, 0x11, 0x90};
    auto tag = FlvMuxer::BuildTag(FlvTagType::kAudio, 0, payload.data(), payload.size());
    flv.insert(flv.end(), tag.begin(), tag.end());

    std::atomic<int> connections{0};
    std::thread server([&]() {
        for (int i = 0; i < 2; ++i) {
            SOCKET client = accept(listener, nullptr, nullptr);
            if (client == INVALID_SOCKET) break;
            connections.fetch_add(1);
            char req[1024];
            recv(client, req, sizeof(req), 0);

            const std::string hdr =
                "HTTP/1.1 200 OK\r\nContent-Type: video/x-flv\r\nTransfer-Encoding: chunked\r\n\r\n";
            send(client, hdr.data(), static_cast<int>(hdr.size()), 0);
            char sz_line[32];
            std::snprintf(sz_line, sizeof(sz_line), "%zx\r\n", flv.size());
            send(client, sz_line, static_cast<int>(std::strlen(sz_line)), 0);
            send(client, reinterpret_cast<const char*>(flv.data()),
                 static_cast<int>(flv.size()), 0);
            send(client, "\r\n0\r\n\r\n", 7, 0);
            closesocket(client);
        }
    });

    std::atomic<int> tags_seen{0};
    std::atomic<int> disconnects{0};
    HttpFlvPlayer player;
    const std::string target = MakeUrl("http", host, port, "/live/demo.flv");
    ASSERT_TRUE(player.Start(
                          target, [&](const FlvTag&) { tags_seen.fetch_add(1); },
                          [&]() { disconnects.fetch_add(1); })
                    .ok());

    for (int i = 0; i < 50 && tags_seen.load() < 2; ++i) {
        std::this_thread::sleep_for(std::chrono::milliseconds(40));
    }
    player.Stop();
    closesocket(listener);
    server.join();

    EXPECT_GE(connections.load(), 2);
    EXPECT_GE(tags_seen.load(), 2);
    EXPECT_GE(disconnects.load(), 1);
}

// AC-109: Audio-clock master A/V sync decisions & three-stage independent TTFF timing.
TEST(ClientSingleStreamTest, AvSyncEngineAndThreeStageTimingAC109) {
    AvSyncEngine sync;
    sync.MarkAuthGranted();
    std::this_thread::sleep_for(std::chrono::milliseconds(5));
    sync.MarkStreamReady();
    std::this_thread::sleep_for(std::chrono::milliseconds(15));
    sync.MarkFirstFrameRendered();

    sync.UpdateAudioClockMs(1000);
    EXPECT_EQ(sync.EvaluateVideo(1000).action, SyncAction::kRender);
    const auto early = sync.EvaluateVideo(1090);
    EXPECT_EQ(early.action, SyncAction::kWait);
    EXPECT_GT(early.wait_ms, 0);
    const auto late = sync.EvaluateVideo(850);
    EXPECT_EQ(late.action, SyncAction::kDropLate);

    const auto m = sync.GetMetrics();
    EXPECT_GE(m.auth_granted_at_ms, 0);
    EXPECT_GE(m.stream_ready_at_ms, m.auth_granted_at_ms);
    EXPECT_GE(m.first_frame_at_ms, m.stream_ready_at_ms);
    EXPECT_GE(m.ttff_ms, 10);
    EXPECT_EQ(m.av_dropped_late, 1U);
}

TEST(ClientRtcCodecTest, DecidesVideoFromInjectedPlaybackCursorAC164) {
    constexpr std::int64_t cursor = 25'000;
    const auto early = AvSyncEngine::DecideVideo(cursor + 70, cursor);
    EXPECT_EQ(early.action, SyncAction::kWait);
    EXPECT_EQ(early.wait_ms, 30);
    EXPECT_EQ(early.offset_ms, 70);
    EXPECT_EQ(AvSyncEngine::DecideVideo(cursor + 999, cursor).wait_ms, 100);
    EXPECT_EQ(AvSyncEngine::DecideVideo(cursor + 40, cursor).action, SyncAction::kRender);
    EXPECT_EQ(AvSyncEngine::DecideVideo(cursor - 80, cursor).action, SyncAction::kRender);
    const auto late = AvSyncEngine::DecideVideo(cursor - 81, cursor);
    EXPECT_EQ(late.action, SyncAction::kDropLate);
    EXPECT_EQ(late.wait_ms, 0);
    EXPECT_EQ(late.offset_ms, -81);
}

// AC-116: When C1 authorization precedes the play worker's AvSyncEngine construction,
// the recorded auth_granted_at_ms must reflect that earlier real authorization instant.
TEST(ClientSingleStreamTest, AvSyncEngineAuthOffsetPreservesTrueGrantTimeAC116) {
    AvSyncEngine sync;
    sync.MarkAuthGrantedOffsetMs(-120);
    std::this_thread::sleep_for(std::chrono::milliseconds(5));
    sync.MarkStreamReady();
    sync.MarkFirstFrameRendered();

    const auto m = sync.GetMetrics();
    EXPECT_EQ(m.auth_granted_at_ms, -120);
    EXPECT_GE(m.stream_ready_at_ms, 0);
    EXPECT_GE(m.stream_ready_at_ms - m.auth_granted_at_ms, 120);

    // Boundary: exact -1 ms offset must NOT collide with the -1 "unmarked" sentinel.
    AvSyncEngine sync_one_ms;
    sync_one_ms.MarkAuthGrantedOffsetMs(-1);
    sync_one_ms.MarkStreamReady();
    sync_one_ms.MarkFirstFrameRendered();
    const auto m1 = sync_one_ms.GetMetrics();
    EXPECT_TRUE(m1.auth_granted_recorded);
    EXPECT_GE(m1.auth_to_ready_ms, 0);
    EXPECT_LE(m1.auth_to_ready_ms, 10);
}

// AC-156: start decoding at a subsequent IDR with in-band parameter sets. The
// callback owns the actual pool slot and timestamps retain sub-millisecond precision.
TEST(ClientRtcCodecTest, LateH264IdrDecodesIntoCallerPoolAC156) {
    constexpr std::uint32_t kWidth = 320;
    constexpr std::uint32_t kHeight = 180;
    constexpr std::size_t kBytes = kWidth * kHeight * 4;
    H264Encoder encoder;
    const auto opened = encoder.Open({kWidth, kHeight, 30, 800, 1});
    ASSERT_TRUE(opened.ok()) << opened.message;
    H264Decoder decoder;
    media::FramePool<media::VideoFrame> pool(1, [](media::VideoFrame& slot) {
        slot.data.resize(kBytes);
    });
    auto* slot = pool.Acquire();
    ASSERT_NE(slot, nullptr);
    const auto* storage = slot->data.data();
    pool.Release(slot);

    media::VideoFrame frame;
    frame.width = kWidth;
    frame.height = kHeight;
    frame.stride = kWidth * 4;
    frame.data.resize(kBytes);
    for (std::size_t i = 0; i < kBytes; i += 4) {
        frame.data[i + 0] = 40;
        frame.data[i + 1] = 100;
        frame.data[i + 2] = 220;
        frame.data[i + 3] = 255;
    }

    int idrs = 0;
    int delivered = 0;
    std::int64_t first_idr_pts = -1;
    std::int64_t first_decoded_pts = -1;
    std::int64_t last_decoded_pts = -1;
    std::vector<std::uint8_t> sps, pps;
    for (std::int64_t i = 0; i < 100 && delivered < 3; ++i) {
        frame.pts_us = i * 33333 + 137;
        const auto encoded = encoder.EncodeBgra32To(frame, [&](std::span<const std::uint8_t> avcc,
                                                               std::int64_t pts, bool keyframe) {
            EXPECT_EQ((pts - 137) % 33333, 0);
            if (keyframe) {
                if (idrs == 0) first_idr_pts = pts;
                if (idrs == 1) {
                    EXPECT_GT(pts, first_idr_pts);
                    EXPECT_LE(pts - first_idr_pts, 31 * 33333);
                }
                ++idrs;
            }
            if (idrs < 2) return;
            std::vector<std::span<const std::uint8_t>> nalus;
            if (!decoder.is_open()) {
                ASSERT_TRUE(keyframe);
                const auto& config = encoder.avc_config_record();
                ASSERT_TRUE(ParseAvcDecoderConfigRecord(config.data(), config.size(), sps, pps));
                const auto decoder_opened = decoder.Open(config);
                ASSERT_TRUE(decoder_opened.ok()) << decoder_opened.message;
                first_decoded_pts = pts;
                nalus = {std::span<const std::uint8_t>(sps), std::span<const std::uint8_t>(pps)};
            }
            bool contains_idr = false;
            while (!avcc.empty()) {
                ASSERT_GE(avcc.size(), 4U);
                const std::size_t len = (std::size_t{avcc[0]} << 24) |
                                        (std::size_t{avcc[1]} << 16) |
                                        (std::size_t{avcc[2]} << 8) | avcc[3];
                avcc = avcc.subspan(4);
                ASSERT_GT(len, 0U);
                ASSERT_GE(avcc.size(), len);
                const auto type = avcc[0] & 0x1f;
                EXPECT_NE(type, 7);
                EXPECT_NE(type, 8);
                contains_idr |= type == 5;
                nalus.push_back(avcc.first(len));
                avcc = avcc.subspan(len);
            }
            EXPECT_EQ(contains_idr, keyframe);
            const auto decoded = decoder.DecodeNalusTo(nalus, pts, pool, [&](media::VideoFrame* f) {
                EXPECT_EQ(f, slot);
                EXPECT_EQ(f->data.data(), storage);
                EXPECT_EQ(f->data.size(), kBytes);
                EXPECT_EQ(f->width, kWidth);
                EXPECT_EQ(f->height, kHeight);
                EXPECT_EQ(f->format, media::PixelFormat::kBgra32);
                EXPECT_EQ(f->pts_us, delivered == 0 ? first_decoded_pts : last_decoded_pts + 33333);
                last_decoded_pts = f->pts_us;
                if (f->data.size() == kBytes) {
                    EXPECT_NEAR(f->data[2], 220, 12);
                    EXPECT_EQ(f->data[3], 255);
                }
                EXPECT_EQ(pool.in_use(), 1U);
                ++delivered;
                pool.Release(f);
            });
            EXPECT_TRUE(decoded.ok()) << decoded.message;
        });
        ASSERT_TRUE(encoded.ok()) << encoded.message;
    }
    EXPECT_GE(idrs, 2);
    EXPECT_GE(delivered, 3);
    EXPECT_EQ(pool.in_use(), 0U);
}

TEST(ClientRtcCodecTest, ForcesNextSubmittedH264FrameToActualIdrAC163) {
    H264Encoder encoder;
    const auto opened = encoder.Open({320, 180, 30, 800, 8});
    ASSERT_TRUE(opened.ok()) << opened.message;
    media::VideoFrame frame;
    frame.width = 320;
    frame.height = 180;
    frame.stride = frame.width * 4;
    frame.data.resize(frame.stride * frame.height, 0x80);
    constexpr auto forced_pts = 4 * 33'333 + 137;
    bool saw_before = false;
    bool saw_forced = false;
    bool saw_after = false;
    for (std::int64_t i = 0; i < 12; ++i) {
        frame.pts_us = i * 33'333 + 137;
        if (frame.pts_us == forced_pts) {
            encoder.RequestIdr();
            encoder.RequestIdr();
            auto invalid = frame;
            invalid.width = 0;
            EXPECT_FALSE(encoder.EncodeBgra32To(invalid, [](auto, auto, auto) {}).ok());
        }
        const auto status = encoder.EncodeBgra32To(frame, [&](auto avcc, auto pts, bool keyframe) {
            bool has_idr = false;
            while (!avcc.empty()) {
                ASSERT_GE(avcc.size(), 4U);
                const std::size_t len = (std::size_t{avcc[0]} << 24) |
                                        (std::size_t{avcc[1]} << 16) |
                                        (std::size_t{avcc[2]} << 8) | avcc[3];
                avcc = avcc.subspan(4);
                ASSERT_GT(len, 0U);
                ASSERT_GE(avcc.size(), len);
                has_idr |= (avcc[0] & 0x1f) == 5;
                avcc = avcc.subspan(len);
            }
            EXPECT_EQ(keyframe, has_idr);
            if (pts == forced_pts - 33'333) {
                saw_before = true;
                EXPECT_FALSE(has_idr);
            } else if (pts == forced_pts) {
                saw_forced = true;
                EXPECT_TRUE(has_idr);
                const auto& config = encoder.avc_config_record();
                std::vector<std::uint8_t> sps, pps;
                ASSERT_TRUE(ParseAvcDecoderConfigRecord(config.data(), config.size(), sps, pps));
                ASSERT_FALSE(sps.empty());
                ASSERT_FALSE(pps.empty());
                EXPECT_EQ(sps[0] & 0x1f, 7);
                EXPECT_EQ(pps[0] & 0x1f, 8);
            } else if (pts == forced_pts + 33'333) {
                saw_after = true;
                EXPECT_FALSE(has_idr);
            }
        });
        ASSERT_TRUE(status.ok()) << status.message;
    }
    EXPECT_TRUE(saw_before);
    EXPECT_TRUE(saw_forced);
    EXPECT_TRUE(saw_after);
}

TEST(ClientRtcCodecTest, ChangesH264EncoderRateWithoutResettingInputFormatOrTimeAC165) {
    H264Encoder encoder;
    EXPECT_FALSE(encoder.SetBitrateKbps(400).ok());
    const auto opened = encoder.Open({320, 180, 30, 800, 8});
    ASSERT_TRUE(opened.ok()) << opened.message;
    EXPECT_EQ(encoder.applied_bitrate_kbps(), 800U);
    EXPECT_FALSE(encoder.SetBitrateKbps(0).ok());
    EXPECT_FALSE(encoder.SetBitrateKbps(4'294'968).ok());
    EXPECT_EQ(encoder.applied_bitrate_kbps(), 800U);
    media::VideoFrame frame;
    frame.width = 320;
    frame.height = 180;
    frame.stride = frame.width * 4;
    frame.data.resize(frame.stride * frame.height, 0x80);
    std::int64_t last_pts = -1;
    bool saw_new_rate_frame = false;
    for (std::int64_t i = 0; i < 12; ++i) {
        if (i == 4) {
            const auto changed = encoder.SetBitrateKbps(400);
            ASSERT_TRUE(changed.ok()) << changed.message;
            EXPECT_EQ(encoder.applied_bitrate_kbps(), 400U);
        }
        frame.pts_us = 1'234'567 + i * 33'333;
        const auto status = encoder.EncodeBgra32To(frame, [&](auto avcc, auto pts, bool) {
            EXPECT_FALSE(avcc.empty());
            EXPECT_GT(pts, last_pts);
            EXPECT_LE(pts, frame.pts_us);
            EXPECT_EQ((pts - 1'234'567) % 33'333, 0);
            last_pts = pts;
            if (pts >= 1'234'567 + 4 * 33'333) saw_new_rate_frame = true;
        });
        ASSERT_TRUE(status.ok()) << status.message;
    }
    EXPECT_TRUE(saw_new_rate_frame);
    encoder.Close();
    EXPECT_EQ(encoder.applied_bitrate_kbps(), 0U);
}

// AC-156: verify the encoder's actual negotiated ASC, a full AAC-LC block,
// decoded frequency/amplitude, and pool exhaustion/recovery without allocating a frame.
TEST(ClientRtcCodecTest, NativeAacConfigAndRealFloatPcmInCallerPoolAC156) {
    const std::vector<std::uint8_t> kRtcAsc{0x11, 0x90};
    constexpr std::uint32_t kRate = 48000;
    constexpr std::uint32_t kFrames = 1024;
    constexpr std::uint32_t kChannels = 2;
    AacEncoder encoder;
    EXPECT_FALSE(encoder.has_native_config());
    const auto opened = encoder.Open({kRate, kChannels, 96});
    ASSERT_TRUE(opened.ok()) << opened.message;
    ASSERT_TRUE(encoder.has_native_config());
    ASSERT_EQ(encoder.audio_specific_config(), kRtcAsc);
    AacDecoder decoder;
    const auto decoder_opened = decoder.Open(kRtcAsc);
    ASSERT_TRUE(decoder_opened.ok()) << decoder_opened.message;

    media::FramePool<media::AudioBlock> pool(1, [](media::AudioBlock& slot) {
        slot.samples.resize(kFrames * kChannels);
    });
    auto* slot = pool.Acquire();
    ASSERT_NE(slot, nullptr);
    const auto* storage = slot->samples.data();
    media::AudioBlock input;
    input.sample_rate = kRate;
    input.channels = kChannels;
    input.frame_count = kFrames;
    input.samples.resize(kFrames * kChannels);
    std::int64_t previous_pts = -1;
    std::size_t encoded_count = 0;
    std::size_t delivered = 0;
    std::size_t tone_blocks = 0;
    std::vector<std::int64_t> submitted_pts;
    std::int64_t previous_decoded_pts = -1;
    for (std::int64_t i = 0; i < 40; ++i) {
        input.pts_us = 137 + i * kFrames * 1000000 / kRate;
        for (std::uint32_t j = 0; j < kFrames; ++j) {
            const float sample = static_cast<float>(0.3 * std::sin(
                2.0 * std::numbers::pi * 440.0 * (i * kFrames + j) / kRate));
            input.samples[j * 2] = sample;
            input.samples[j * 2 + 1] = sample;
        }
        const auto encoded = encoder.EncodeFloatPcmTo(input, [&](std::span<const std::uint8_t> raw,
                                                                std::int64_t pts) {
            EXPECT_FALSE(raw.empty());
            if (previous_pts >= 0) {
                EXPECT_NEAR(pts - previous_pts, 21333, 1);
            }
            previous_pts = pts;
            ++encoded_count;
            submitted_pts.push_back(pts);
            const auto decoded = decoder.DecodeRawAacTo(raw, pts, pool, [&](media::AudioBlock* b) {
                EXPECT_EQ(b, slot);
                EXPECT_EQ(b->samples.data(), storage);
                EXPECT_EQ(b->sample_rate, kRate);
                EXPECT_EQ(b->channels, kChannels);
                EXPECT_EQ(b->frame_count, kFrames);
                EXPECT_EQ(b->samples.size(), kFrames * kChannels);
                // The transform can buffer an AU; expect its original PTS,
                // not necessarily that of the latest submitted packet.
                EXPECT_TRUE(std::find(submitted_pts.begin(), submitted_pts.end(), b->pts_us) !=
                            submitted_pts.end());
                EXPECT_GT(b->pts_us, previous_decoded_pts);
                previous_decoded_pts = b->pts_us;
                EXPECT_LE(b->peak, 1.0f);
                EXPECT_TRUE(std::all_of(b->samples.begin(), b->samples.end(),
                                        [](float s) { return std::isfinite(s); }));
                if (b->rms > 0.10f) {
                    std::size_t positive_crossings = 0;
                    for (std::size_t j = kChannels; j < b->samples.size(); j += kChannels) {
                        if (b->samples[j - kChannels] < 0.0f && b->samples[j] >= 0.0f) {
                            ++positive_crossings;
                        }
                    }
                    EXPECT_GE(positive_crossings, 8U);
                    EXPECT_LE(positive_crossings, 10U);
                    ++tone_blocks;
                }
                EXPECT_EQ(pool.in_use(), 1U);
                ++delivered;
                pool.Release(b);
            });
            EXPECT_TRUE(decoded.ok()) << decoded.message;
        });
        ASSERT_TRUE(encoded.ok()) << encoded.message;
        if (pool.alloc_misses() > 0 && pool.in_use() == 1) pool.Release(slot);
    }
    EXPECT_GE(encoded_count, 37U);
    EXPECT_EQ(pool.alloc_misses(), 1U);
    EXPECT_GE(delivered, 34U);
    EXPECT_GE(tone_blocks, 30U);
    EXPECT_EQ(pool.in_use(), 0U);

    EXPECT_FALSE(encoder.Open({0, kChannels, 96}).ok());
    EXPECT_FALSE(encoder.has_native_config());
    EXPECT_TRUE(encoder.audio_specific_config().empty());
    ASSERT_TRUE(encoder.Open({44100, kChannels, 96}).ok());
    EXPECT_TRUE(encoder.has_native_config());
    EXPECT_EQ(encoder.audio_specific_config(), (std::vector<std::uint8_t>{0x12, 0x10}));
    ASSERT_TRUE(encoder.Open({kRate, kChannels, 96}).ok());
    EXPECT_TRUE(encoder.has_native_config());
    EXPECT_EQ(encoder.audio_specific_config(), kRtcAsc);
}

}  // namespace
}  // namespace livemesh::streaming
