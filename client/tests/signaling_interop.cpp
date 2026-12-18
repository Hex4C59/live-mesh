#include "livemesh/signaling/codec.hpp"

#include <charconv>
#include <fstream>
#include <iostream>
#include <iterator>
#include <string_view>

namespace {
using livemesh::signaling::DecodeError;

std::string_view ErrorName(DecodeError error) {
    switch (error) {
        case DecodeError::MalformedMessage: return "MALFORMED_MESSAGE";
        case DecodeError::UnsupportedVersion: return "UNSUPPORTED_VERSION";
        case DecodeError::InvalidEnvelope: return "INVALID_ENVELOPE";
        case DecodeError::UnexpectedPayload: return "UNEXPECTED_PAYLOAD";
    }
    return "UNKNOWN_ERROR";
}
}  // namespace

int main(int argc, char** argv) {
    if (argc < 4) return 2;
    const std::string_view action = argv[1];
    const std::string_view room = argv[3];
    std::uint64_t room_id{};
    const auto [end, error] = std::from_chars(room.data(), room.data() + room.size(), room_id);
    if (error != std::errc{} || end != room.data() + room.size()) return 2;

    if (action == "write") {
        std::ofstream out("request.bin", std::ios::binary);
        out << livemesh::signaling::EncodeJoinRoom(argv[2], room_id, "小林");
        out.close();
        return out ? 0 : 1;
    }
    if (action != "read" || argc < 5) return 2;
    for (int i = 4; i < argc; ++i) {
        std::ifstream in(argv[i], std::ios::binary);
        if (!in) return 1;
        const std::string bytes(std::istreambuf_iterator<char>{in}, {});
        const auto result = livemesh::signaling::DecodeJoined(bytes);
        const auto* env = std::get_if<livemesh::client::v1::Envelope>(&result);
        if (!env) {
            std::cout << ErrorName(std::get<DecodeError>(result)) << '\n';
        } else if (env->version() != 1 || !env->has_joined() || env->joined().room_title() != "晚间直播") {
            std::cerr << "invalid Joined fields\n";
            return 1;
        } else if (env->request_id() != argv[2] || env->room_id() != room_id) {
            std::cout << "CORRELATION_MISMATCH\n";
        } else {
            std::cout << "OK\n";
        }
    }
    return 0;
}
