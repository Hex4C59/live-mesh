# AGENTS.md (`client/`)

本目录是独立的 Windows C++20 客户端工程，构建时不依赖 Go 后台。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `CMakeLists.txt` | 文件 | 客户端、协议库和单元测试的构建入口 |
| `vcpkg.json` | 文件 | 固定依赖基线并声明 GoogleTest 和 Protobuf |
| `.clangd` | 文件 | 按本机工作区层级定位外置的 `Cache/Build/live-mesh/client/compile_commands.json` |
| `src/` | 目录 | Windows 客户端入口，详见其内部 AGENTS.md |
| `libs/` | 目录 | RTP、业务信令、Windows 会话、采集、单路直播和单嘉宾 RTC 库，详见其内部 AGENTS.md |
| `tests/` | 目录 | GoogleTest 单元测试和离线互通辅助程序，详见其内部 AGENTS.md |

## 模块约束

- **依赖方向** 客户端只通过公开接口接入外部媒体服务，不链接或启动媒体服务端。
- **进程边界** 客户端入口在 `src/main.cpp`，测试入口由 GoogleTest 提供。
- **新增子目录时**：必须同步创建该目录的 `AGENTS.md`，并更新本文件与根目录 `AGENTS.md` 的目录表。
