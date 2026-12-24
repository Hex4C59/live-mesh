# C2 本机预览设计说明

## 1. 架构分层与依赖边界

```mermaid
flowchart LR
    CLI["preview_cli / main.cpp (--preview)"] --> CTRL["PreviewController"]
    CTRL --> VS["IVideoSource (Synthetic / MediaFoundation)"]
    CTRL --> AS["IAudioSource (Synthetic / WASAPI Capture)"]
    VS -->|Borrow Frame| VP["FramePool (Bounded)"]
    VS -->|Push SPSC| VQ["SpscRingQueue (Drop-Oldest)"]
    VQ -->|Pop| VR["IVideoRenderer (Win32 GDI / Headless)"]
    VR -->|Release Frame| VP
    AS -->|Borrow Block| AP["AudioPool (Bounded)"]
    AS -->|Push SPSC| AQ["SpscRingQueue (Drop-Oldest)"]
    AQ -->|Pop| AM["AudioMeter + Optional WASAPI Render"]
    AM -->|Release Block| AP
```

- **单向依赖**：`livemesh_media` 独立于 `livemesh_session` / `livemesh_signaling` / `livemesh_protocol`，不引用 Protobuf 或 WebSocket 头文件，也不依赖 Go 后台。
- **工具链兼容**：仅链接 Windows 系统自带库（`mfplat`、`mf`、`mfreadwrite`、`mfuuid`、`ole32`、`gdi32`、`user32`、`winmm`），在当前 MSYS2 MinGW-w64 (`g++ 16.2.0`, `-std=c++20 -Wall -Wextra -Wpedantic -Werror`) 下直接编译通过。

## 2. 帧池、有界无锁队列与背压策略

- **`FramePool<T>`**：初始化时一次性预分配固定数量槽位（例如视频 8 帧、音频 16 块），使用原子空闲栈或索引环管理借出与归还，并暴露 `in_use()` / `capacity()` / `alloc_misses()` 指标。
- **`SpscRingQueue<T>`**：单生产者单消费者固定容量环形队列（`std::atomic<size_t>` `head_` / `tail_` 配合 `acquire`/`release` 内存序）。
- **丢旧保新（Drop-Oldest）**：
  - 当渲染或音频消费线程慢于采集线程导致队列满时，生产者先尝试 `TryPopOldest` 弹出最旧帧并归还 `FramePool`，同时原子递增 `dropped_frames`，再写入最新帧；
  - 若 `FramePool` 暂时全部借出（如消费者正持有渲染中帧且队列已满），先回收最旧排队帧再复用其槽位，确保采集线程永不阻塞、永不触发热路径 `new`/`malloc`。

## 3. 统一时钟基准与静音语义

- **统一时钟**：`PreviewController` 持有启动基准 `steady_clock::time_point epoch_`，视频帧与音频块写入 `pts_us = duration_cast<microseconds>(now - epoch_).count()`，并由单调守卫保证即使动态切换源，后续帧 PTS 仍严格大于上一帧（`pts_us = max(raw_pts, last_pts + 1)`）。
- **静音语义**：开启 `muted = true` 时，音频采集线程继续从当前源拉取或推进节拍以保持 PTS 连续，并在提交前将 PCM 缓冲区清零，同时将计算出的 RMS/Peak 电平置为 `0.0f`；取消静音后立即恢复真实 PCM 数据与电平，无需重启音频设备。

## 4. Windows 原生采集与渲染细节

- **Media Foundation 摄像头采集**：
  - 在采集工作线程内按 `COINIT_MULTITHREADED` 初始化 COM 与 `MFStartup(MF_VERSION)`，通过 `MFCreateAttributes` + `MF_DEVSOURCE_ATTRIBUTE_SOURCE_TYPE_VIDCAP_GUID` 枚举设备并获取 `FriendlyName` 与 `SymbolicLink`。
  - 打开设备时通过 `IMFSourceReader` 配置首选 `MFVideoFormat_RGB32`（开启 `MF_SOURCE_READER_ENABLE_VIDEO_PROCESSING` 由系统完成 NV12/YUY2 → RGB32 硬件/SIMD 转换，失败时再回退手动 NV12/YUY2 转换），读取样本拷贝至从 `FramePool` 借出的缓冲区。
- **WASAPI 麦克风采集与可选监听**：
  - 通过 `IMMDeviceEnumerator::EnumAudioEndpoints(eCapture, DEVICE_STATE_ACTIVE, ...)` 枚举可用麦克风，使用 `IAudioClient` 共享模式（Event-Driven 或 10ms 轮询）获取浮点/整型 PCM 并统一归一化为 `float32` 写入 `AudioPool`。
  - 本地监听（默认关闭，防啸叫）启用时，由消费者线程将未静音的 PCM 送入默认输出设备的 `IAudioRenderClient`。
- **Win32 预览窗口**：
  - 独立 UI 渲染线程创建非阻塞 Win32 窗口（`WS_OVERLAPPEDWINDOW`），收到新视频帧时使用 `StretchDIBits` 渲染 BGRA32 帧，并每 ~250ms 刷新窗口标题展示：`LiveMesh C2 Preview | <video_src> <WxH> <cap/ren FPS> drop=<N> | <audio_src> <rms_db> [MUTED]`。
  - 提供 `HeadlessVideoRenderer` 实现同一 `IVideoRenderer` 接口，用于 GoogleTest 自动化单测与无桌面会话环境验证。

## 5. 动态切换与防泄漏停机顺序

1. **动态切换源**：控制器加控制锁（仅控制面，不进入采集/渲染热路径）→ 停止旧视频源或音频源并 `join()` 其生产线程 → 排空对应队列残余帧并归还 `FramePool` → 启动新源并绑定同一 `epoch_` 与单调 PTS 守卫。
2. **停止与退出**：
   - 第一步：设置原子停止标志并 `Stop()` 所有生产者（`join()` 采集线程，确保不再产生新帧或访问 `FramePool`）。
   - 第二步：停止消费者（渲染线程 / 音频监听线程 `join()`），随后排空队列中剩余项并全部归还 `FramePool`。
   - 第三步：释放 Media Foundation / WASAPI COM 对象并执行 `MFShutdown()` / `CoUninitialize()`，销毁 Win32 窗口。
   - 不变量校验：停止后 `video_pool.in_use() == 0` 且 `audio_pool.in_use() == 0`，所有后台线程均已退出。
