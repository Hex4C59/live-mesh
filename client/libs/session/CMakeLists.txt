add_library(livemesh_session STATIC src/session.cpp src/recovery.cpp src/client.cpp src/interaction.cpp)
target_include_directories(livemesh_session PUBLIC include)
target_link_libraries(livemesh_session PUBLIC livemesh_signaling PRIVATE winhttp bcrypt)
livemesh_apply_warnings(livemesh_session)
