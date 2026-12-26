add_library(livemesh_rtc STATIC src/transport.cpp src/media_framing.cpp src/pipeline.cpp)
target_include_directories(livemesh_rtc PUBLIC include)
target_link_libraries(livemesh_rtc PUBLIC livemesh_media livemesh_protocol PRIVATE livemesh_streaming ws2_32)
livemesh_apply_warnings(livemesh_rtc)
