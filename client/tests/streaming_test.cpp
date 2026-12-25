#include <winsock2.h>
#include <ws2tcpip.h>

#include "livemesh/media/sources.hpp"
#include "livemesh/streaming/av_sync.hpp"
#include "livemesh/streaming/flv.hpp"
#include "livemesh/streaming/http_flv_player.hpp"
#include "livemesh/streaming/mf_codec.hpp"
#include "livemesh/streaming/rtmp_publisher.hpp"

#include <gtest/gtest.h>

#include <atomic>
#include <chrono>
#include <cmath>
#include <cstdint>
#include <cstdio>
#include <cstring>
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

}  // namespace
}  // namespace livemesh::streaming
