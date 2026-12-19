find_package(protobuf CONFIG REQUIRED)

set(proto_root "${PROJECT_SOURCE_DIR}/../shared/protobuf")
add_library(livemesh_signaling STATIC src/codec.cpp)
protobuf_generate(
    TARGET livemesh_signaling
    IMPORT_DIRS "${proto_root}"
    PROTOS "${proto_root}/client/v1/signaling.proto"
)
target_include_directories(livemesh_signaling PUBLIC include "${CMAKE_CURRENT_BINARY_DIR}")
target_link_libraries(livemesh_signaling PUBLIC protobuf::libprotobuf)
livemesh_apply_warnings(livemesh_signaling)
