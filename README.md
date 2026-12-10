# CaptionMeet

> 🚧 **当前状态**：项目初始化与架构搭建阶段（代码与构建脚本持续更新中）。

基于 C++20 从零构建的低延迟多人实时音视频会议系统，包含**自研 Windows 客户端媒体引擎**与**高性能 SFU 媒体转发服务端**。

本项目聚焦实时音视频（RTC）底层核心技术：传输协议栈、多线程无锁管线、弱网对抗、音画同步与 SFU 媒体路由均从零手写，仅在编解码算法与声学 DSP 层面集成底层 C 库并自主掌控实时调度逻辑。

---

## 核心设计目标

### 1. 客户端自研媒体引擎（Windows）
- **原生采集与 GPU 渲染**：WASAPI 音频采集播放、DXGI / Media Foundation 视频采集（支持虚拟测试源单机多开），通过 OpenGL / D3D11 自定义 Shader 在 GPU 端完成 YUV 转 RGB 与渲染，配合 Dear ImGui 提供多路画面与实时 QoE 监控面板。
- **自研 RTP / RTCP 协议栈**：按 RFC 3550 / RFC 6184 实现 RTP 封包解包、H.264 NALU（FU-A）分片组帧，以及 RTCP SR / RR / NACK / PLI 报文构造与解析。
- **弱网对抗与 QoE 引擎**：实现平滑发送（Pacer）、视频 JitterBuffer（抗乱序与回绕处理）、NACK 丢包重传、PLI 关键帧请求、基于 RTCP SR 的音画同步（AV Sync）以及动态码率自适应（BWE）。
- **音频 3A 与编解码控制**：集成 WebRTC APM 实现 AEC / ANS / AGC；封装 x264 / FFmpeg (`libavcodec`) 与 libopus，实现低延迟编码、动态调码率与强制关键帧控制。
- **高性能基础设施**：热路径采用帧对象池（FramePool）与无锁环形队列（SPSC RingBuffer），消除高频内存分配与锁竞争。

### 2. SFU 媒体转发服务端
- **信令与房间状态机**：支持房间管理、成员上下线、发布/订阅（Publish / Subscribe）状态维护与心跳超时清理。
- **按需媒体路由**：维护 `Publisher SSRC -> Subscribers` 转发表，实现 UDP RTP 包低延迟转发（不解码、不转码）。
- **RTCP 协调与进阶优化**：精确路由 NACK / PLI 报文，规划支持服务端短时缓存重传（Server-side NACK）与 Simulcast 选流切换。

---

## 技术栈选型

| 类别 | 选型 |
| :--- | :--- |
| **语言与构建** | C++20 / CMake / vcpkg（GCC，非 MSVC） |
| **系统采集** | WASAPI、DXGI、Media Foundation |
| **编解码与 3A** | x264 / FFmpeg (`libavcodec`, `libswresample`)、libopus、WebRTC APM |
| **网络与协议** | 原生 UDP/TCP Socket（或 Asio）、自研 RTP / RTCP 协议栈 |
| **渲染与界面** | OpenGL / D3D11 + GLSL/HLSL Shader + Dear ImGui |
| **测试与弱网** | GoogleTest / Catch2、Clumsy（Windows 弱网模拟） |

---

## 开发环境要求（Windows + GCC）

- **编辑器**：Visual Studio Code，安装 C/C++（`ms-vscode.cpptools`）与 CMake Tools（`ms-vscode.cmake-tools`）扩展。
- **编译器**：GCC（MinGW-w64，例如 MSYS2 的 `mingw-w64-ucrt-x86_64-gcc`），`g++` 需支持 C++20；不使用 MSVC / `cl.exe`。
- **构建工具**：CMake >= 3.20、Ninja 或 MinGW Makefiles（CMake Tools 中选择 GCC 工具链）。
- [vcpkg](https://github.com/microsoft/vcpkg)（Windows 下使用 `x64-mingw-dynamic` 等 MinGW triplet，配置 `VCPKG_ROOT` 环境变量）。

### 安装构建工具（MSYS2）

`cmake` 与 `ninja` 装到 MSYS2 的 `mingw64` 仓库，与 `g++` 同源：

```bash
pacman -Sy
pacman -S --needed mingw-w64-x86_64-cmake mingw-w64-x86_64-ninja
```

验证：`cmake --version`（>= 3.20）、`ninja --version`。两者应位于 `D:\Dev\Toolchains\MSYS2\mingw64\bin\`。

### 构建与测试

```powershell
# 配置（vcpkg 依赖在 configure 阶段自动安装）
cmake -B build -G Ninja `
  -DCMAKE_MAKE_PROGRAM=D:/Dev/Toolchains/MSYS2/mingw64/bin/ninja.exe `
  -DCMAKE_CXX_COMPILER=D:/Dev/Toolchains/MSYS2/mingw64/bin/g++.exe `
  -DCMAKE_BUILD_TYPE=Debug

# 构建
cmake --build build

# 单元测试
ctest --test-dir build --output-on-failure
```

`CMAKE_TOOLCHAIN_FILE` 与 `VCPKG_TARGET_TRIPLET` 在 [`CMakeLists.txt`](./CMakeLists.txt) 中从 `VCPKG_ROOT` 自动推导，无需手动传参。当前仓库实时目录结构请查阅根目录 [`AGENTS.md`](./AGENTS.md)。

---

## 开发路线图

- [ ] **Phase 0 — 工程初始化**：搭建 CMake + vcpkg 构建体系、单元测试框架与基础目录结构
- [ ] **Phase 1 — 最小闭环**：SFU 基础转发 + 客户端采集 / 编解码 / 自研 RTP 收发 / GPU 渲染跑通
- [ ] **Phase 2 — 核心 RTC**：FramePool + 无锁队列 + WebRTC APM (3A) + JitterBuffer + NACK/PLI + 音画同步
- [ ] **Phase 3 — 进阶优化**：Pacer 平滑发包 + 拥塞控制（BWE/GCC）+ SFU 服务端重传 / Simulcast + 弱网压测报告
