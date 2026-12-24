# C2 本机预览（Windows 客户端本地音视频采集与预览）

## Why

Go 业务后台（M0–M4）已完成全部业务与容量里程碑，而 `client/` 目前仅具备 C1 控制台信令与交互能力。为给后续 C3（自研客户端单路编码推流与拉流播放）提供稳定的帧源、缓冲与渲染底座，并确保在无外部媒体服务、无真实硬件设备时也能独立开发与回归验证，需要落地 Windows 客户端 **C2 本机预览**能力。

## What Changes

1. **新增客户端媒体基础库 `client/libs/media/`**（纯 Windows 原生 C++20，零新增第三方重型依赖）：
   - **统一时钟与帧格式**：定义 `VideoFrame`（BGRA32 预览格式，预留像素格式扩展）、`AudioBlock`（48 kHz 立体声 float32/int16 PCM）以及基于 `std::chrono::steady_clock` 的单调递增 PTS 微秒时钟基准。
   - **有界帧池与无锁 SPSC 队列**：实现固定容量 `FramePool` 与单生产单消费有界无锁队列 `SpscRingQueue`，采集热路径零逐帧堆分配、零整帧复制、零同步日志；队列满时执行「丢旧保新」并归还帧池，准确统计丢帧数。
   - **内置模拟源**：实现 `SyntheticVideoSource`（动态彩条 + 递增帧号/移动扫描块，默认 `640x360@30fps`）与 `SyntheticAudioSource`（440 Hz 正弦波，默认 `48kHz / 2ch / 20ms` 块），不依赖硬件即可完整跑通采集、静音、切换与释放测试。
   - **Windows 原生设备枚举与采集**：
     - 视频：基于 Windows **Media Foundation**（`MFEnumDeviceSources` + `IMFSourceReader`）枚举摄像头并采集视频帧，支持常见输出格式（NV12 / YUY2 / RGB32）转换为预览帧。
     - 音频：基于 **WASAPI**（`IMMDeviceEnumerator` + `IAudioClient` / `IAudioCaptureClient` / `IAudioRenderClient`）枚举麦克风、采集 PCM、计算 RMS/Peak 电平，支持独立静音开关与可选本地监听回放。
   - **独立本地预览窗口与渲染解耦**：抽象 `VideoRenderer` 接口，提供基于 Win32 窗口 + GDI 双缓冲 DIB 的原生预览实现（实时显示画面，标题栏/状态区展示当前源、分辨率、采集/渲染 FPS、丢帧数、音频电平与静音状态），便于自动化测试注入无头（Headless）渲染桩。
   - **预览控制器 `PreviewController`**：统一管理视频源、音频源、队列、渲染与监听生命周期；支持运行中无缝切换音视频源、静音/取消静音、监听开关与连续启停，严格执行「先停生产线程 → 排空队列 → 释放设备与帧池」的顺序回收资源。
2. **扩展 `client/src/main.cpp` 与交互控制**：
   - 新增独立离线模式 `live_mesh_client --preview [--video synthetic|camera[:index]] [--audio synthetic|mic[:index]] [--monitor on|off] [--headless] [--duration-ms N]`，无需启动 Go 服务端或配置 `LIVEMESH_TOKEN` 即可直接体验与验收 C2。
   - 在预览交互命令中支持 `devices`（列出设备）、`video synthetic|camera [idx]`、`audio synthetic|mic [idx]`、`mute on|off`、`monitor on|off`、`stats`、`stop`、`start`、`quit`。
   - 保持既有 C1 命令行参数、会话逻辑与全部 97 项既有 CTest 零破坏、零回归。
3. **新增 GoogleTest 单元测试与双轨验收留证**：
   - 新增 `client/tests/media_test.cpp`，覆盖 AC-97～AC-103 全部可自动化场景（含无硬件环境可稳定通过的模拟源、帧池/SPSC 压力、动态切换、连续 12 次启停无泄漏验证）。
   - 提供并记录本机模拟源与真实摄像头/麦克风双轨实测验收记录（AC-104）。

## Non-Goals

- 不在本提案中实现 H.264/AAC 编码、RTMP 推流、HTTP-FLV/HLS 拉流解码与音画同步（归属 **C3 单路直播**）。
- 不在本提案中实现多人连麦、四宫格与外部 RTC 接入（归属 **C4 多人连麦**）。
- 不修改 `shared/protobuf/client/v1/` 线协议与 Go 服务端代码。
- 不引入 Qt / SDL / FFmpeg 等重型外部依赖，保持当前 MSYS2 MinGW-w64 + CMake + vcpkg 轻量构建体验。

## Impact

- Affected specs: 新增 `openspec/specs/client-local-preview/spec.md`（AC-97～AC-104）。
- Affected code:
  - 新增 `client/libs/media/`（头文件、实现与 `CMakeLists.txt`、`AGENTS.md`）
  - 新增 `client/tests/media_test.cpp`
  - 修改 `client/CMakeLists.txt`、`client/libs/CMakeLists.txt`、`client/src/main.cpp`（及新增预览交互辅助模块 `client/src/preview_cli.hpp/.cpp`）
  - 更新相关目录 `AGENTS.md` 与 `ROADMAP.md`。
