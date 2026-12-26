add_library(livemesh_streaming STATIC
    src/flv.cpp
    src/av_sync.cpp
    src/mf_codec.cpp
    src/rtmp_publisher.cpp
    src/http_flv_player.cpp
)
target_include_directories(livemesh_streaming PUBLIC include)
target_link_libraries(livemesh_streaming PUBLIC livemesh_media PRIVATE
    ws2_32
    mfplat
    mf
    mfuuid
    ole32
    oleaut32
    wmcodecdspuuid
)
livemesh_apply_warnings(livemesh_streaming)
