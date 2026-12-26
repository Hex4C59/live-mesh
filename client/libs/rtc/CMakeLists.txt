add_library(livemesh_rtc STATIC
    src/transport.cpp
    src/media_framing.cpp
    src/publish_feedback.cpp
    src/jitter_buffer.cpp
    src/playout.cpp
    src/pipeline.cpp
    src/pipeline_steps.hpp
)
target_include_directories(livemesh_rtc PUBLIC include)
target_link_libraries(livemesh_rtc PUBLIC livemesh_media livemesh_protocol PRIVATE livemesh_streaming ws2_32)
livemesh_apply_warnings(livemesh_rtc)
