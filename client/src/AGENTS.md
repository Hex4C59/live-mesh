# AGENTS.md (`client/src/`)

Windows 控制台客户端入口，产出 `live_mesh_client`。解析命令行、驱动会话，按授权启停独立的单路直播与单嘉宾 RTC 工作器。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `main.cpp` | 文件 | 解析回环地址、临时凭据、心跳次数、预览/推拉流选项及 `--auto-access` / `--auto-rtc`，管理控制台退出 |
| `console.hpp` | 文件 | 会话界面实现与控制台输入缓冲 |
| `console.cpp` | 文件 | 非阻塞读取 Windows 控制台或管道命令，以 UTF-8 展示重连尝试、补发范围、快照、房间资料、成员、场次、观看授权（私发授权显示 `ACCESS_GRANTED`，不输出凭据）、模拟麦位、弹幕、点赞增量与总数、互动回执、保护档位与恢复、场次热度、本场排名与本人名次及脱敏的操作结果 |
| `preview_cli.hpp` | 文件 | C2 离线本机预览命令行选项与入口声明 |
| `preview_cli.cpp` | 文件 | C2 离线本机预览交互命令循环（设备枚举、切源、静音、监听、统计、启停） |
| `streaming_cli.hpp` | 文件 | C3 单路推拉流（`--publish` / `--play`）命令行选项（含后台 `ignore_stdin` 与 `auth_granted_steady_ms`）与入口声明 |
| `streaming_cli.cpp` | 文件 | C3 单路 RTMP 推流与 HTTP-FLV 拉流（支持后台免 stdin 周期输出 `PUBLISH_STATS` / `PLAY_STATS` 及 `auth_to_ready_ms` / `auth_to_first_frame_ms` 三段计时） |
| `media_bridge.hpp` / `.cpp` | 文件 | C1 × C3 纯状态机桥接层（`MediaController` 接口、`MediaControlBridge` 幂等与代次隔离、真实枚举大小写/`NONE` 撤权归一化与成员身份缓存、`RedactUrl` 脱敏、`use_access_urls` 下发 URL 模式或 `BuildPublishUrl`/`BuildPlayUrl` 模拟派生） |
| `media_control_ui.hpp` / `.cpp` | 文件 | 装饰 `Console`，分发 C3 与 RTC 控制事件，解析选项并输出脱敏状态、播放窗口和反馈统计 |
| `media_source_options.hpp` / `.cpp` | 文件 | C2、C3 与 RTC 共享的媒体源名称/索引转换与源工厂调用 |
| `rtc_media_bridge.hpp` / `.cpp` | 文件 | 核对当前场次、公开席位和一次性私发凭据，按代次启停本地任务 |
| `rtc_task_controller.hpp` / `.cpp` | 文件 | 无网络阻塞的授权/取消提交、单后台工作器与跨代次清理 |

## 模块约束

- **目标边界**：信令与房间交互通过 WebSocket + Protobuf 对接 Go 控制面，根据获准的接入信息直连外部媒体服务。客户端不得代理其他用户的媒体流或选择服务端节点。详见[架构评审稿](../../ARCHITECTURE.md)。

- **平台绑定**：本目录代码依赖 Windows 系统接口（WASAPI、DXGI、Media Foundation），非 Windows 平台不参与构建。
- **热路径铁律**：采集、编解码、RTP 收发路径禁止高频 `new/delete`、整帧大内存拷贝与同步磁盘日志；必须走 `FramePool` 与无锁队列。
- **禁止整体引入 libwebrtc**：只允许复用其底层算法库（如 APM），不得用 `PeerConnection` 替代自研流水线。
- **依赖方向** 通过客户端会话库访问 Go 后台，不得引入服务端实现。
