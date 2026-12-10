# AGENTS.md (`src/client/`)

Windows 客户端媒体引擎入口，负责采集、编解码、RTP 收发与 GPU 渲染，产出 `meeting_client`。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `main.cpp` | 文件 | 客户端进程入口。当前仅打印启动信息，媒体引擎尚未接入 |

## 模块约束

- **平台绑定**：本目录代码依赖 Windows 系统接口（WASAPI、DXGI、Media Foundation），非 Windows 平台不参与构建。
- **热路径铁律**：采集、编解码、RTP 收发路径禁止高频 `new/delete`、整帧大内存拷贝与同步磁盘日志；必须走 `FramePool` 与无锁队列。
- **禁止整体引入 libwebrtc**：只允许复用其底层算法库（如 APM），不得用 `PeerConnection` 替代自研流水线。
- **依赖方向**：只能依赖共享契约库，不得依赖 `src/sfu/`。
