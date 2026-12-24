# AGENTS.md (`client/libs/media/`)

本目录实现 `livemesh_media` 静态库（命名空间 `livemesh::media`），负责 Windows 客户端 C2 本机音视频采集、有界帧池与无锁队列、内置模拟源、Media Foundation 摄像头、WASAPI 麦克风/监听、Win32 本地预览渲染与预览控制器。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `AGENTS.md` | 文件 | 目录索引与维护约定 |
| `CMakeLists.txt` | 文件 | `livemesh_media` 静态库目标及 Windows 系统库链接配置 |
| `include/livemesh/media/types.hpp` | 文件 | 帧/音频块结构、设备信息、错误码与统一单调时钟基准 |
| `include/livemesh/media/frame_pool.hpp` | 文件 | 预分配有界帧池 `FramePool<T>` 与无锁丢旧有界队列 `BoundedFrameQueue<T>` |
| `include/livemesh/media/sources.hpp` | 文件 | 音视频源抽象、设备枚举与模拟/实机源工厂 |
| `include/livemesh/media/renderer.hpp` | 文件 | 渲染器抽象 `IVideoRenderer`、无头测试桩与 Win32 预览窗口工厂 |
| `include/livemesh/media/preview_controller.hpp` | 文件 | 本地预览控制器 `PreviewController`（启停、静音、监听、动态切源、统计） |
| `src/synthetic_sources.cpp` | 文件 | 内置彩条测试图与 440 Hz 正弦波测试音源 |
| `src/mf_camera.cpp` | 文件 | Windows Media Foundation 摄像头枚举与采集实现 |
| `src/wasapi_audio.cpp` | 文件 | Windows WASAPI 麦克风枚举、采集与可选本地监听实现 |
| `src/win32_renderer.cpp` | 文件 | Win32 GDI 双缓冲本地预览窗口与无头测试桩实现 |
| `src/preview_controller.cpp` | 文件 | 预览控制器调度、动态切源与三段式防泄漏释放 |

## 模块约束

- **独立于信令层**：不依赖 `livemesh_session`、`livemesh_signaling`、`livemesh_protocol` 或 Protobuf。
- **热路径约束**：采集与渲染热路径使用 `FramePool` 与 `BoundedFrameQueue`，禁止逐帧堆分配与同步磁盘日志。
- **释放顺序**：停机时严格先停生产线程（`join`），再停消费线程并排空队列归还帧池，最后释放 COM / Win32 资源。
