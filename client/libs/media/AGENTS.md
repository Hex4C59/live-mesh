# AGENTS.md (`client/libs/media/`)

本目录实现 `livemesh_media` 静态库（命名空间 `livemesh::media`），负责 Windows 客户端共享的本机音视频采集、有界帧池与无锁队列、内置模拟源、Media Foundation 摄像头、WASAPI 麦克风/监听、Win32 渲染与 C2 预览控制器。RTC 复用设备和渲染接口，本库不处理 RTP 或信令。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `AGENTS.md` | 文件 | 目录索引与维护约定 |
| `CMakeLists.txt` | 文件 | `livemesh_media` 静态库目标及 Windows 系统库链接配置 |
| `include/livemesh/media/types.hpp` | 文件 | 帧/音频块结构、设备信息、错误码与统一单调时钟基准 |
| `include/livemesh/media/frame_pool.hpp` | 文件 | 预分配有界帧池 `FramePool<T>` 与无锁丢旧有界队列 `BoundedFrameQueue<T>` |
| `include/livemesh/media/sources.hpp` | 文件 | 音视频源抽象、设备枚举和工厂；采集格式约束与监听短写、设备积压查询 |
| `include/livemesh/media/renderer.hpp` | 文件 | 渲染器抽象 `IVideoRenderer`、帧池所有权交接、呈现/丢弃计数与最近呈现的 PTS/单调时间、无头测试桩与 Win32 工厂 |
| `include/livemesh/media/preview_controller.hpp` | 文件 | 本地预览控制器 `PreviewController`（启停、静音、监听、动态切源、统计） |
| `src/synthetic_sources.cpp` | 文件 | 内置彩条测试图、显式选择的可重复动态纹理（`synthetic:motion`，供 RTC 调码实测）与 440 Hz 正弦波测试音源 |
| `src/mf_camera.cpp` | 文件 | Windows Media Foundation 摄像头枚举、RGB32 格式协商与可取消的异步读取 |
| `src/wasapi_audio.cpp` | 文件 | Windows WASAPI 枚举、采集与监听；共享模式转换、按帧偏移写入及实际提交量与设备积压 |
| `src/win32_renderer.cpp` | 文件 | Win32 GDI 显示；有界待显示槽与显示槽、可合并的窗口唤醒、无整帧拷贝的池帧交接与绘制完成打点 |
| `src/preview_controller.cpp` | 文件 | 预览控制器调度、动态切源与三段式防泄漏释放 |

## 模块约束

- **独立于信令层**：不依赖 `livemesh_session`、`livemesh_signaling`、`livemesh_protocol` 或 Protobuf。
- **热路径约束**：采集与渲染热路径使用 `FramePool` 与 `BoundedFrameQueue`，禁止逐帧堆分配与同步磁盘日志。`RenderPooled` 总是接管帧，返回值表示本帧是否已同步处理或进入待显示槽；待显示帧可被更新的帧替换。池必须比渲染器活得更久。
- **释放顺序**：调用方串行管理 `Start`/`Stop`，先停采集、再停消费并归还队列帧，停止渲染器后才能释放池。摄像头 `Stop` 取消异步读等待并等待设备工作线程释放资源；WASAPI 监听的启停和写入应走同一线程。
