# AGENTS.md (`client/src/`)

Windows 客户端媒体引擎入口，计划负责采集、编解码、推拉流与 GPU 渲染，产出 `live_mesh_client`。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `main.cpp` | 文件 | 客户端进程入口。当前仅打印启动信息，媒体引擎尚未接入 |

## 模块约束

- **目标边界**：信令与房间交互通过 WebSocket + Protobuf 对接 Go 控制面，根据获准的接入信息直连外部媒体服务。客户端不得代理其他用户的媒体流或选择服务端节点。详见[架构评审稿](../../ARCHITECTURE.md)。

- **平台绑定**：本目录代码依赖 Windows 系统接口（WASAPI、DXGI、Media Foundation），非 Windows 平台不参与构建。
- **热路径铁律**：采集、编解码、RTP 收发路径禁止高频 `new/delete`、整帧大内存拷贝与同步磁盘日志；必须走 `FramePool` 与无锁队列。
- **禁止整体引入 libwebrtc**：只允许复用其底层算法库（如 APM），不得用 `PeerConnection` 替代自研流水线。
- **依赖方向** 只能依赖共享契约库，不得引入服务端实现。
