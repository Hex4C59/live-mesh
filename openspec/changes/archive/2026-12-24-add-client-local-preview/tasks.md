# C2 本机预览实施任务清单

## 1. 媒体核心数据结构与无锁缓冲（TDD）
- [x] 创建 `client/libs/media/` 目录、`AGENTS.md` 与 `CMakeLists.txt`，接入 `client/libs/CMakeLists.txt`
- [x] 实现统一时钟基准、`VideoFrame` / `AudioBlock`、`FramePool<T>` 与 `BoundedFrameQueue<T>`（含丢旧保新与计数）
- [x] 编写 `client/tests/media_test.cpp` 覆盖 `AC-97`（模拟源 + PTS 单调）与 `AC-98`（帧池复用 + 满队列丢旧归还）

## 2. 内置模拟源与 Windows 原生设备采集
- [x] 实现 `SyntheticVideoSource`（动态彩条 + 帧号）与 `SyntheticAudioSource`（440 Hz 正弦波）
- [x] 实现 Windows Media Foundation 摄像头枚举与采集（`MFCameraSource`），处理无设备/占用/打开失败可读错误（含 `HRESULT`）
- [x] 实现 Windows WASAPI 麦克风枚举、采集与可选本地监听（`WasapiAudioSource` / `WasapiAudioMonitor`）
- [x] 补充 `AC-99`（设备枚举与错误路径单测）

## 3. 预览窗口、控制器、动态切换与防泄漏释放
- [x] 实现 `IVideoRenderer`、`HeadlessVideoRenderer` 与 `Win32PreviewWindow`（GDI 双缓冲渲染 + 状态标题栏）
- [x] 实现 `PreviewController`（启动/停止、静音/监听切换、运行中动态切换源、统计快照与三段式防泄漏释放）
- [x] 补充 `AC-100`（渲染与静音语义）、`AC-101`（运行中切换源 PTS 单调无残留）与 `AC-102`（连续 12 次启停 `in_use == 0` 无泄漏）单测

## 4. 客户端独立预览入口与全量回归
- [x] 在 `client/src/main.cpp` 与 `client/src/preview_cli.hpp/.cpp` 接入 `--preview` / `--list-devices` 离线入口与交互命令（并修复 PowerShell 下 UTF-8 宽字符输出与 `ReadConsoleInputW` 连续输入）
- [x] 验证 `AC-103`：`cmake --build client/build` 零警告通过，`ctest --test-dir client/build --output-on-failure` **103/103 PASS**（既有 97 项 C1 + 新增 6 项 C2）
- [x] 执行 `AC-104` 双轨实测验收：模拟源与本机实机（`Logitech BRIO` 摄像头 + 麦克风 + Win32 预览窗口 + 连续交互切源/静音）均已实测通过，待开发者最终验收并归档

## 验证记录（2026-12-24）

### 自动单测与零警告构建
- 编译器：`g++.exe (Rev7, Built by MSYS2 project) 16.2.0`，`-std=c++20 -Wall -Wextra -Wpedantic -Werror`，零警告通过。
- `ctest --test-dir client/build --output-on-failure`：**103/103 PASS**（含 `AC-97`～`AC-102` 全部 6 项新增 C2 单测与 97 项既有 C1 回归）。

### 双轨实测记录（模拟源 vs 实机源）
| 轨道 | 测试命令 / 设备 | 实测结果 | 资源归零核对 |
| --- | --- | --- | --- |
| **内置模拟源** | `--preview --headless --video synthetic --audio synthetic --duration-ms 1000` | `synthetic:colorbars 640x360 cap=30 ren=30 drop=0 fps=29.7/29.7`；`synthetic:sine440 acap=50 acon=50 adrop=0 rms=0.1773(-15.0dB)` | `PREVIEW_CLOSED pool_in_use=0/0`，退出码 `0` |
| **错误路径** | `--preview --headless --video camera:999 --duration-ms 500` | `PREVIEW_ERROR DEVICE_NOT_FOUND video device index 999 not found (available: 1)` | 退出码 `1`，无残留 |
| **实机设备枚举** | `--list-devices` | 视频 1 台：`[0] Logitech BRIO`；音频 5 台：`[0]..[4]`（含 `[4] 麦克风 (Logitech BRIO) (48000Hz 2ch)`） | 退出码 `0` |
| **实机麦克风（WASAPI）** | `--preview --headless --video synthetic --audio mic:4 --duration-ms 1000` | `mic:麦克风 (Logitech BRIO) acap=98 acon=96 adrop=0 rms=0.0008(-61.9dB)` | `PREVIEW_CLOSED pool_in_use=0/0`，退出码 `0` |
| **实机摄像头 + 桌面窗口 + 连续交互** | `--preview --video camera:0 --audio mic:4`（开发者本机 PowerShell 终端实测） | 正常打开 `Win32` 预览窗口；中文设备名 `麦克风 (Logitech BRIO)` 正常显示；`640x480` `cap=304→1121 ren=304→1121 drop=0 fps=25.7→27.3`；`acap=1157→4070 acon=1156→4070 adrop=0`；`mute on` 后 `rms=0.0000(-96.0dB) muted=1` 且 `apts` 持续推进（`11830902→40972381`）；`video synthetic` → `video camera:0` 切换成功且 `vpts` 单调递增（`11814530→40975610`） | `PREVIEW_CLOSED pool_in_use=0/0` |
