# LiveMesh

**分布式实时互动直播应用**　目标是用 Go 处理直播间、场次、权限、长连接和高并发互动，用 C/C++ 开发 Windows 主播端与观众端。客户端直接连接外部媒体服务，音视频数据不经过业务后台。

> **当前状态**　根目录是 Go 业务后台模块，`client/` 是独立的 Windows C++20 工程。两个入口目前都打印一行信息后退出。客户端已有 RTP 包头读写库和测试。网络监听、房间业务和推拉流尚未实现。

[工程基线](docs/baseline.md) · [开发制度](docs/development.md) · [系统架构与交互时序](ARCHITECTURE.md) · [目标目录](ARCHITECTURE.md#目标目录) · [业务信令](ARCHITECTURE.md#协议清单) · [分阶段路线图](ROADMAP.md)

**学习笔记**　[Protobuf 与跨语言通信](docs/protobuf-notes.md) · [C++ 语法](docs/cpp-notes.md)

## Go 后台

从仓库根目录使用 Go 1.26 或更高版本，无需安装 CMake、MinGW 或 StreamRelay。

```sh
go run ./cmd/livemesh
go build ./...
go test ./...
```

入口 [cmd/livemesh/main.go](cmd/livemesh/main.go) 当前输出 `LiveMesh server skeleton`。目前只用标准库，尚无 Go 测试文件。后续房间、网关和互动实现放入 `internal/`，按包新增测试。

## 系统边界

| 组成 | 职责 |
| --- | --- |
| Go 业务后台 | WebSocket 会话、房间与麦位、开关播、业务权限、互动、榜单、跨实例路由 |
| Windows 客户端 | 采集、编解码、推拉流、播放和渲染 |
| 外部媒体服务 | 媒体接入与鉴权执行、节点调度、转发和分发。按需选用 RTC 服务 |

**独立开发**　模拟适配器提供确定的授权、拒绝、超时和断流结果。房间与互动验证无需安装媒体服务器。模拟模式不传输真实音视频。

**可选联调**　StreamRelay 是可替换的媒体服务。先按其实际能力验证单路直播。实时连麦要求外部 RTC 支持，媒体服务器内部协议与节点拓扑不进入业务逻辑。

以下构建说明适用于独立的 C++ 工程。服务端转发练习已移出构建。

## Windows 客户端（C++20）

- **编辑器**：Visual Studio Code，安装 C/C++（`ms-vscode.cpptools`）与 CMake Tools（`ms-vscode.cmake-tools`）扩展。
- **编译器** 使用 MSYS2 MINGW64 的 GCC，`g++` 需支持 C++20。
- **构建工具**：CMake >= 3.20、Ninja 或 MinGW Makefiles（CMake Tools 中选择 GCC 工具链）。
- [vcpkg](https://github.com/microsoft/vcpkg) 使用 `x64-mingw-dynamic`。准备好清单所需的 Git 基线及 vcpkg 可执行文件。

### 安装构建工具（MSYS2）

`cmake` 与 `ninja` 装到 MSYS2 的 `mingw64` 仓库，与 `g++` 同源：

```bash
pacman -S --needed mingw-w64-x86_64-gcc mingw-w64-x86_64-cmake mingw-w64-x86_64-ninja
```

验证：`cmake --version`（>= 3.20）、`ninja --version`。两者应位于 `D:\Dev\Toolchains\MSYS2\mingw64\bin\`。

### 构建与测试

在仓库根目录的 PowerShell 中运行。按实际安装位置调整前两行，只影响当前终端。首次配置使用空的 `client/build/`，迁移工程或切换工具链后先移开旧构建目录。

```powershell
$env:VCPKG_ROOT = 'D:\Dev\Toolchains\vcpkg'
$mingw = 'D:/Dev/Toolchains/MSYS2/mingw64/bin'
$env:Path = "$mingw;$env:Path"
cmake -S client -B client/build -G Ninja "-DCMAKE_CXX_COMPILER=$mingw/g++.exe" -DCMAKE_BUILD_TYPE=Debug
cmake --build client/build
ctest --test-dir client/build --no-tests=error --output-on-failure
.\client\build\live_mesh_client.exe
```

[`client/CMakeLists.txt`](client/CMakeLists.txt) 首次配置从 `VCPKG_ROOT` 选择工具链，默认三元组为 `x64-mingw-dynamic`。当前基线包含 1 项构建冒烟测试和 11 项 RTP 测试。客户端输出 `LiveMesh client started.` 后退出。目录索引见 [AGENTS.md](AGENTS.md)。
