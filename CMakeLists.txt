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

project(caption_meet LANGUAGES CXX)

set(CMAKE_CXX_STANDARD 20)
set(CMAKE_CXX_STANDARD_REQUIRED ON)
set(CMAKE_CXX_EXTENSIONS OFF)
set(CMAKE_EXPORT_COMPILE_COMMANDS ON)

option(CM_WARNINGS_AS_ERRORS "Treat compiler warnings as errors" ON)

function(cm_apply_warnings target)
    if(NOT CM_WARNINGS_AS_ERRORS)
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

# 共享库（必须定义在 cm_apply_warnings 之后，子目录会调用它）
add_subdirectory(libs)

# 服务端程序
add_executable(sfu_server src/sfu/main.cpp)
target_link_libraries(sfu_server PRIVATE cm_protocol)
cm_apply_warnings(sfu_server)

# 客户端程序
add_executable(meeting_client src/client/main.cpp)
target_link_libraries(meeting_client PRIVATE cm_protocol)
cm_apply_warnings(meeting_client)

# 单元测试程序
add_executable(unit_tests
    tests/test_main.cpp
    tests/rtp_test.cpp
)
target_link_libraries(unit_tests PRIVATE cm_protocol GTest::gtest_main)
cm_apply_warnings(unit_tests)

include(GoogleTest)
gtest_discover_tests(unit_tests)
