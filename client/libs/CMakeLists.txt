# libs/ 下每个子目录是一个独立的 CMake 库目标，各自负责自己的定义。
add_subdirectory(protocol)
add_subdirectory(signaling)
add_subdirectory(session)
add_subdirectory(media)
add_subdirectory(streaming)
add_subdirectory(rtc)
