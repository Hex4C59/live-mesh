add_library(livemesh_protocol STATIC
    src/rtp.cpp
    src/rtcp.cpp
    src/h264_rtp.cpp
    src/aac_rtp.cpp
)

# PUBLIC 表示链接方能自动获得 include/ 这个头文件搜索路径；
# src/ 不在搜索路径内，因此库内部头文件对外不可见。
target_include_directories(livemesh_protocol PUBLIC ${CMAKE_CURRENT_SOURCE_DIR}/include)

target_compile_features(livemesh_protocol PUBLIC cxx_std_20)

livemesh_apply_warnings(livemesh_protocol)
