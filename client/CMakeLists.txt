cmake_minimum_required(VERSION 3.20)

# vcpkg 工具链必须在 project() 之前注入，否则 find_package 找不到 vcpkg 安装的包。
# 未显式指定时回落到 VCPKG_ROOT 环境变量，使 `cmake -B build` 可直接工作。
if(NOT DEFINED CMAKE_TOOLCHAIN_FILE AND DEFINED ENV{VCPKG_ROOT})
    set(CMAKE_TOOLCHAIN_FILE "$ENV{VCPKG_ROOT}/scripts/buildsystems/vcpkg.cmake"
        CACHE STRING "vcpkg toolchain file")
endif()
# 本机工具链是 MSYS2 MinGW-w64，默认 triplet 在 Windows 上是 MSVC 的 x64-windows。
if(NOT DEFINED VCPKG_TARGET_TRIPLET)
    set(VCPKG_TARGET_TRIPLET "x64-mingw-dynamic" CACHE STRING "vcpkg triplet")
endif()
if(NOT DEFINED VCPKG_HOST_TRIPLET AND VCPKG_TARGET_TRIPLET STREQUAL "x64-mingw-dynamic")
    set(VCPKG_HOST_TRIPLET "x64-mingw-dynamic" CACHE STRING "Native MinGW tools including protoc")
endif()

project(live_mesh_client LANGUAGES CXX)

set(CMAKE_CXX_STANDARD 20)
set(CMAKE_CXX_STANDARD_REQUIRED ON)
set(CMAKE_CXX_EXTENSIONS OFF)
set(CMAKE_EXPORT_COMPILE_COMMANDS ON)

option(LIVEMESH_WARNINGS_AS_ERRORS "Treat compiler warnings as errors" ON)

function(livemesh_apply_warnings target)
    if(NOT LIVEMESH_WARNINGS_AS_ERRORS)
        return()
    endif()
    if(MSVC)
        target_compile_options(${target} PRIVATE /W4 /WX)
    else()
        target_compile_options(${target} PRIVATE -Wall -Wextra -Wpedantic -Werror)
    endif()
endfunction()

enable_testing()
find_package(GTest CONFIG REQUIRED)

# 共享库（必须定义在 livemesh_apply_warnings 之后，子目录会调用它）
add_subdirectory(libs)

# 客户端程序
add_executable(live_mesh_client
    src/main.cpp
    src/console.cpp
    src/preview_cli.cpp
    src/streaming_cli.cpp
    src/media_bridge.cpp
    src/media_control_ui.cpp
    src/media_source_options.cpp
    src/rtc_media_bridge.cpp
    src/rtc_task_controller.cpp
)
target_link_libraries(live_mesh_client PRIVATE livemesh_session livemesh_media livemesh_streaming livemesh_rtc)
livemesh_apply_warnings(live_mesh_client)

# 单元测试程序
add_executable(unit_tests
    tests/test_main.cpp
    tests/rtp_test.cpp
    tests/rtp_media_test.cpp
    tests/signaling_test.cpp
    tests/session_test.cpp
    tests/interaction_test.cpp
    tests/room_test.cpp
    tests/live_test.cpp
    tests/watch_test.cpp
    tests/mic_test.cpp
    tests/media_test.cpp
    tests/streaming_test.cpp
    tests/media_bridge_test.cpp
    tests/rtcp_test.cpp
    tests/rtc_transport_test.cpp
    tests/rtc_jitter_buffer_test.cpp
    tests/rtc_publish_feedback_test.cpp
    tests/rtc_playout_test.cpp
    tests/rtc_pipeline_sim_test.cpp
    tests/rtc_media_bridge_test.cpp
    tests/rtc_media_test.cpp
    tests/rtc_task_controller_test.cpp
    src/rtc_task_controller.cpp
    src/rtc_media_bridge.cpp
    src/media_bridge.cpp
)
target_link_libraries(unit_tests PRIVATE livemesh_protocol livemesh_session livemesh_media livemesh_streaming livemesh_rtc GTest::gtest_main)
livemesh_apply_warnings(unit_tests)

add_executable(signaling_interop EXCLUDE_FROM_ALL tests/signaling_interop.cpp)
target_link_libraries(signaling_interop PRIVATE livemesh_signaling)
livemesh_apply_warnings(signaling_interop)

include(GoogleTest)
gtest_discover_tests(unit_tests)
