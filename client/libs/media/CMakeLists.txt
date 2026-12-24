add_library(livemesh_media STATIC
    src/synthetic_sources.cpp
    src/mf_camera.cpp
    src/wasapi_audio.cpp
    src/win32_renderer.cpp
    src/preview_controller.cpp
)
target_include_directories(livemesh_media PUBLIC include)
target_link_libraries(livemesh_media PRIVATE
    mfplat
    mf
    mfreadwrite
    mfuuid
    ole32
    gdi32
    user32
    winmm
)
livemesh_apply_warnings(livemesh_media)
