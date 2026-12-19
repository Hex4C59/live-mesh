# AGENTS.md (`client/src/`)

Windows 控制台客户端入口，产出 `live_mesh_client`。当前负责启动本机会话和控制退出。采集、编解码、推拉流与 GPU 渲染留到后续阶段。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `main.cpp` | 文件 | 解析回环地址、临时凭据与心跳次数，管理控制台退出 |
| `console.hpp` | 文件 | 会话界面实现与控制台输入缓冲 |
| `console.cpp` | 文件 | 非阻塞读取 Windows 控制台或管道命令，以 UTF-8 展示成员、场次、观看授权、模拟麦位及脱敏的操作结果 |

## 模块约束

- **目标边界**：信令与房间交互通过 WebSocket + Protobuf 对接 Go 控制面，根据获准的接入信息直连外部媒体服务。客户端不得代理其他用户的媒体流或选择服务端节点。详见[架构评审稿](../../ARCHITECTURE.md)。

- **平台绑定**：本目录代码依赖 Windows 系统接口（WASAPI、DXGI、Media Foundation），非 Windows 平台不参与构建。
- **热路径铁律**：采集、编解码、RTP 收发路径禁止高频 `new/delete`、整帧大内存拷贝与同步磁盘日志；必须走 `FramePool` 与无锁队列。
- **禁止整体引入 libwebrtc**：只允许复用其底层算法库（如 APM），不得用 `PeerConnection` 替代自研流水线。
- **依赖方向** 通过客户端会话库访问 Go 后台，不得引入服务端实现。
