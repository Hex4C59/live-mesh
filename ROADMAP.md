# LiveMesh 开发路线图

**先让两端连起来，再让两个用户进入同一个房间。** 首个可运行版本用 Windows 控制台和本机 Go 进程展示真实网络往返。第一场可观看的直播需要独立的客户端和媒体验收，不能用发放地址或模拟就绪代替。

[M1 业务闭环](#m1-业务闭环) · [M2 分步计划](#m2--缓存榜单与热点房间) · [Windows 客户端](#windows-客户端) · [产品交付节点](#产品交付节点) · [媒体联调](#媒体联调) · [架构设计](ARCHITECTURE.md)

**编号约定**　M 表示 Milestone（里程碑），M1.1 是 M1 的第一个子里程碑。两个项目独立编号，跨项目引用时写明项目名，例如 `LiveMesh M2.6b` 和 `StreamRelay M1.1`。

| 工作线 | 推进顺序 | 依赖 |
| --- | --- | --- |
| Go 业务后台 | 单进程会话和房间 → 互动与持久化 → 多实例恢复 → 容量评估 | M1 用模拟媒体适配器，M2 再接存储和缓存 |
| Windows 客户端 | 真实信令 → 房间界面与设备预览 → 单路发布和播放 → 连麦 | 信令随业务功能交付，本机预览可以独立进行 |
| 媒体联调 | 模拟故障 → 外部单路互通 → 真实授权与撤权 → RTC | 根据提供方实际能力分别验收，不阻塞 M1–M4 |

里程碑列出交付顺序和验证条件。每项新功能按[开发制度](docs/development.md#新功能在编码前集中确认一次)另行确认规格。已实现范围见 [README](README.md)，以下未标为已完成的内容均为计划。

## M0 · 记录基线与隔离旧练习

- [x] 2026-12-15 在当前仓库另建 Debug 目录重测，16 项中 14 项通过。两项失败均来自始终返回空集合的 SFU 练习。见[旧练习的测试记录](docs/baseline.md#旧练习的测试记录)。
- [x] 移出旧服务端入口、四项转发测试和测试专用的 `src` 包含路径。比较清理前后的 CTest 清单，保留的 1 项构建和 11 项 RTP 测试名称一致，全部通过。客户端启动后正常退出。
- [x] 根目录建立 Go 模块和后台入口，入口现位于 [server/main.go](server/main.go)。Windows 上验证启动与 `go vet ./...`，交叉编译 Linux amd64。当时 Go 尚无测试用例。C++ 工程迁至 `client/`，重新配置后 12 项测试清单一致且全部通过。
- [x] 2026-12-18 从候选版本文件重新检出，复核 Go 构建、C++ 的 12 项测试和 OpenSpec 配置。范围与已知警告见[工程基线](docs/baseline.md)。
- [x] 2026-12-19 开发者验收 [Go 与 C++ 业务信令离线互通](openspec/specs/signaling/spec.md)。[2026-12-18 验证记录](openspec/changes/archive/2026-12-19-add-signaling-protobuf/tasks.md#验证记录)包含 Go 单测 7 项、CTest 20 项、跨语言 AC-01 至 AC-08，全部通过。

M0 的离线交换仅覆盖 `JoinRoom` / `Joined`、请求关联和错误处理。M1.1 验证联网，M1.2 验证实际入房。

## M1 业务闭环

单进程、内存状态、本机回环网络。预置独立的主播和观众测试身份、房间归属，重启后重新建会话和开播。账号注册、生产凭据和用户自助建房另行定范围。每步交付可运行的两端和对应回归测试。

**M1.1 已于 2026-12-19 验收**　[本机会话演示](README.md#本机会话演示) · [正式规格与 16 个验收场景](openspec/specs/websocket-session/spec.md) · [归档提案](openspec/changes/archive/2026-12-19-add-websocket-session/proposal.md) · [关键设计](openspec/changes/archive/2026-12-19-add-websocket-session/design.md) · [验证记录](openspec/changes/archive/2026-12-19-add-websocket-session/tasks.md#验证记录)

**M1.2 已于 2026-12-19 验收**　[双窗口操作](README.md#进入预置房间) · [20 个验收场景](openspec/specs/room-membership/spec.md) · [变更提案](openspec/changes/archive/2026-12-19-add-room-membership/proposal.md) · [关键设计](openspec/changes/archive/2026-12-19-add-room-membership/design.md) · [验证记录](openspec/changes/archive/2026-12-19-add-room-membership/tasks.md#验证记录)

**M1.3 已于 2026-12-19 验收本机模拟开关播**　[双窗口演示](README.md#开播与关播演示) · [24 个验收场景](openspec/specs/live-lifecycle/spec.md) · [变更提案](openspec/changes/archive/2026-12-19-add-live-lifecycle/proposal.md) · [关键设计](openspec/changes/archive/2026-12-19-add-live-lifecycle/design.md) · [实施记录](openspec/changes/archive/2026-12-19-add-live-lifecycle/tasks.md#验证记录)

**M1.4 已于 2026-12-19 验收本机模拟授权与撤权**　[变更提案](openspec/changes/archive/2026-12-19-add-media-authorization/proposal.md) · [21 个新增场景](openspec/specs/media-authorization/spec.md) · [原场次规格调整](openspec/changes/archive/2026-12-19-add-media-authorization/specs/live-lifecycle/spec.md) · [关键设计](openspec/changes/archive/2026-12-19-add-media-authorization/design.md) · [验证记录](openspec/changes/archive/2026-12-19-add-media-authorization/tasks.md#验证记录) · [本机观看演示](README.md#观看授权与撤权)。本步只验模拟授权、断线换发与撤权结果，真实播放和媒体鉴权仍需独立验收。

**M1.5 本机模拟麦位 · 已验收**　[提案](openspec/changes/archive/2026-12-19-add-mic-seats/proposal.md) · [麦位场景](openspec/specs/mic-seats/spec.md) · [测试身份](openspec/specs/room-membership/spec.md) · [消息可见范围](openspec/specs/live-lifecycle/spec.md) · [关键设计](openspec/changes/archive/2026-12-19-add-mic-seats/design.md) · [验证记录](openspec/changes/archive/2026-12-19-add-mic-seats/tasks.md#验证记录) · [三窗口演示](README.md#模拟嘉宾麦位)。A 不占嘉宾席。B 和可选观众 C 取得本场观看授权后竞争一个麦位。断线立即释放麦位，10 秒窗口只用于恢复观看。

| 顺序 | 本步交付 | 可观察的验收条件 |
| --- | --- | --- |
| M1.1 会话 | Go 监听，C++ 客户端用二进制 WebSocket 建连、验证测试凭据、收发心跳。记录请求、结果、连接数和断开原因 | 未进房也能认证和保活。错误凭据和未认证操作被拒。同一身份拒绝第二条连接，保留原会话，断开或超时后可重新连接 |
| M1.2 房间 | 单个房间 Actor 串行维护预置房间、成员与角色。客户端展示成员、进退房和失败原因 | 主播与观众进入同一房间，双方快照一致。重复加入不重复计数，主动退出和异常断线均清理成员，观众不能冒充主播 |
| M1.3 开播与关播 | 同步引入最小模拟适配器，处理发布接入、就绪通知、关播与撤权请求。按请求、操作和场次关联截止时间与结果 | 重复开播只产生一个 `live_id`。发放接入信息后仍在准备，确认就绪才开播。超时保持未决，准备中可关播，A 场迟到通知不能影响 B 场 |
| M1.4 授权与撤权 | 补齐发布权限校验、观看申请、私发接入信息、拒绝与撤销结果。用两套地址规则重放同一流程 | 无权限不发凭据，其他连接看不到授权。关播立即拒绝新授权。撤权失败或超时单独可查。更换地址规则不改变房间决策 |
| M1.5 麦位 | 申请、主播审批、能力检查、预占、确认、释放与下麦 | 最后一席并发审批不超占。模拟拒绝释放预占，确认后才广播。无 RTC 时明确拒绝且不占位，普通观看资格保留 |

**M1 联合验收**　[本机联合演示](openspec/changes/archive/2026-12-19-add-mic-seats/tasks.md#m1-联合演示)已于 2026-12-19 [验收](openspec/changes/archive/2026-12-19-add-mic-seats/tasks.md#开发者验收)。重放两端真实进程的主播和观众流程，覆盖建连、进房、准备、开播、观看申请、上下麦、关播、重开及断开。注入拒绝、超时、旧通知和无 RTC 能力，按操作记录核对。汇总各步证据，不重复立项。模拟结果仅证明业务决策，真实首帧和媒体容量单独验收。

## Windows 客户端

Windows 客户端位于 `client/`（独立 C++20 + CMake + vcpkg 工程），遵循[客户端架构边界](ARCHITECTURE.md#windows-客户端)：界面与渲染层不直接解析 Protobuf 或维护授权真值，统一复用会话层；音视频热路径使用帧池与有界无锁队列，避免逐帧分配、整帧复制与同步日志；设备、连接与解码器由各自所有者负责按「先停生产、再排空/回收」顺序释放。

| 节点 | 最早可启动时间 | 客户端交付与验收 |
| --- | --- | --- |
| [C1 信令与交互](#c1-信令与交互) | 随 M1.1–M1.5、M2 逐项交付 | 先交付控制台建连和可读错误。M1.2 起分离界面与会话，房间界面显示成员、场次和角色操作。M2 展示弹幕、点赞、榜单和降级状态 |
| [C2 本机预览](#c2-本机预览) | C1 有可运行入口后即可并行 | 内置测试图和测试音，接入摄像头与麦克风，完成本地预览、静音、切换、停止和资源释放。无外部服务也能验收，实机与模拟源分记 |
| [C3 单路直播](#c3-单路直播) | C2 和外部单路协议可用后 | 主播端编码发布，观众端拉流、解码、渲染和音画同步。记录中途加入首帧、断流、重连及重新开播，不用 OBS 结果替代自研客户端 |
| [C4 多人连麦](#c4-多人连麦) | M1.5 与 C4.0–C4.3 已验收；下一项 C4.4 | 单嘉宾 Windows 音视频和弱网恢复已验证；下一步扩展多麦位 |

### C1 信令与交互

**已随 M1.1–M1.5、M2.1–M2.6c 逐项交付并验收。** 已完成二进制 WebSocket 建连、认证、心跳、断线恢复、成员快照、开关播控制、观看/麦位申请、实时弹幕与点赞、个人榜与热度榜查询以及热点房间降级提示。

### C2 本机预览

**C2 已于 2026-12-24 验收**　[正式规格（AC-97～AC-104）](openspec/specs/client-local-preview/spec.md) · [归档提案](openspec/changes/archive/2026-12-24-add-client-local-preview/proposal.md) · [关键设计](openspec/changes/archive/2026-12-24-add-client-local-preview/design.md) · [验证记录](openspec/changes/archive/2026-12-24-add-client-local-preview/tasks.md#验证记录2026-12-24)

**不依赖外部媒体服务，可独立推进与验收。** 搭建客户端音视频采集、缓冲、预览渲染与本地音频监听底座，为 C3 编码推流提供稳定帧源。

- **内置模拟源**：实现无硬件依赖的内置视频测试图（如彩条 + 递增帧号/时间戳叠加，固定分辨率与帧率）和内置测试音（如 440 Hz 正弦波 / PCM 脉冲），保证 CI、无摄像头/无麦克风环境可重复验收。
- **本机设备枚举与采集**：接入 Windows 原生音视频设备接口（如 Media Foundation / DirectShow 采集摄像头，WASAPI 采集麦克风），支持列出可用视频/音频设备、读取分辨率/帧率/采样率与声道格式，并处理无设备、设备被占用、权限拒绝等可读错误。
- **视频预览与音频状态**：提供独立桌面预览窗口（如 Win32 + Direct3D 11 / GDI 或轻量化渲染后端），实时渲染当前选定视频源；支持本地音频采集电平显示、可选本地监听与独立静音开关（静音后仍保持连续静音帧/时间戳推进，不中断采集管线）。
- **源切换与管线控制**：支持在运行中于「内置测试源 ↔ 真实摄像头/麦克风」及多设备之间动态切换，支持随时启动、停止并重新打开预览；切换或停止期间不得阻塞 UI 线程，不得崩溃或死锁。
- **帧池、队列与时间戳**：采集热路径落地有界帧池与单生产单消费有界队列（满队列按策略丢旧保新并计数）；视频帧与音频块均携带单调递增的统一时钟基准时间戳（PTS），支持实时统计采集帧率、渲染帧率与丢帧数。
- **验收与留证**：分别记录**内置模拟源**与**本机实机摄像头/麦克风**两组验证结果，覆盖冷启动预览、运行中切换源、静音/取消静音、连续开关 10 次以上及进程退出，核对无线程残留、无设备句柄占用、无内存持续增长与 PTS 单调递增。

### C3 单路直播

**C3 已于 2026-12-24 验收（提交 `0071131`）**　[正式规格（AC-105～AC-112）](openspec/specs/client-single-stream/spec.md) · [归档提案](openspec/changes/archive/2026-12-24-add-client-single-stream/proposal.md) · [关键设计](openspec/changes/archive/2026-12-24-add-client-single-stream/design.md) · [验证记录](openspec/changes/archive/2026-12-24-add-client-single-stream/tasks.md)

**C1 × C3 控制面与媒体面联动已于 2026-12-25 验收**　[正式规格（AC-113～AC-118）](openspec/specs/client-media-control-binding/spec.md) · [归档提案](openspec/changes/archive/2026-12-25-add-client-media-control-binding/proposal.md) · [关键设计](openspec/changes/archive/2026-12-25-add-client-media-control-binding/design.md) · [验证记录](openspec/changes/archive/2026-12-25-add-client-media-control-binding/tasks.md)

**依赖 C2 本机预览 与 媒体联调第 1 步（StreamRelay 单路协议互通）。** 用自研 Windows 客户端打通端到端真实发布与播放，不以 OBS / VLC 结果替代客户端验收。

- **主播端编码与发布**：承接 C2 输出的视频帧（NV12/YUV420P）与音频 PCM，完成 H.264 视频编码（含关键帧间隔 GOP 与 CBR 码率控制）和 AAC 音频编码；通过 LiveMesh 信令获取发布地址后，以 RTMP 推流至外部媒体服务（如 StreamRelay），并上报客户端侧发布状态。
- **观众端拉流与解码**：通过 LiveMesh 信令获准观看地址后，客户端直连外部媒体服务拉取 HTTP-FLV（或 HLS），解封装音视频 Tag 并完成 H.264/AAC 解码，复用 C2 的渲染与音频播放模块输出画面与声音。
- **音画同步与缓冲**：以音频时钟为主时钟实现视频帧追赶/等待策略，控制稳态音画偏移（A/V Sync）与抖动缓冲水位；区分并记录「业务授权成功」「上游流就绪」「客户端解码渲染首帧（TTFF）」三个独立时间戳。
- **异常与生命周期联动**：关播、撤权或网络中断时立即停止推流/拉流并释放编解码与网络资源；支持观众中途加入（GOP 秒开）、断流自动重连与主播重新开播后无残影恢复。
- **验收与留证**：分别运行自研主播端与观众端，记录编码规格、网络条件、首次开播与中途加入 TTFF、持续播放 A/V 偏移、拔网/停服断流重连与二次开播恢复结果。

### C4 多人连麦

**已验收的起点（2026-12-25）**　[单嘉宾麦位](openspec/specs/mic-seats/spec.md)与[真实 RTC 授权](openspec/specs/streamrelay-rtc-mic/spec.md)已接通 StreamRelay 最小 RTP/SFU。[AC-135 联调](openspec/changes/archive/2026-12-25-add-streamrelay-rtc-mic/tasks.md)用 Windows 主播端推送 RTMP、测试对端收发 RTP，验证了转发和撤权。该次未验证两个 Windows 客户端的实际解码与播放；端侧合成源和实机结果见 [C4.2 验收记录](openspec/changes/archive/2026-12-26-add-client-rtc-media/tasks.md)。

**下一项：C4.4 多麦位与多路订阅。** C4.2 和 C4.3 已于 2026-12-26 验收，见[单嘉宾 RTC 现行规格](openspec/specs/client-rtc-media/spec.md)。LiveMesh 管理麦位与业务权限，Windows 客户端处理本端音视频，服务端媒体转发归 StreamRelay 等外部服务。两项目独立回归与联合验收分别留证。

**C4.0 会话与撤权可靠性已于 2026-12-26 验收**　StreamRelay 侧 `harden-rtc-session-reliability`（端点索引、重复 `HELLO` 幂等、同流键发布接管、`PING`/`PONG`/`TIMEOUT` 保活与空闲 `detach`、登记与撤权并发、空流清理与 `--rtc-idle-timeout-ms`）与 LiveMesh 侧 `retry-failed-media-revocations`（批次内票据全部尝试、失败票据内存待重试与定时重试、重复撤权、新场次隔离、到期停止与上限）已验收；现行规格见 [real-media-authorization](openspec/specs/real-media-authorization/spec.md) 与 [streamrelay-rtc-mic](openspec/specs/streamrelay-rtc-mic/spec.md)，验证与联调证据见[归档变更](openspec/changes/archive/2026-12-26-retry-failed-media-revocations/tasks.md)。

**C4.1 RTP 分包与组帧已于 2026-12-26 验收**　客户端协议库 `livemesh_protocol` 新增微秒 PTS 到 RTP 时间戳换算、H.264 单 NALU/FU-A 打包与访问单元组帧（PT 96、90 kHz、带内 SPS/PPS/IDR、Marker 仅末包、关键帧同步、同访问单元乱序与重复/迟到/缺包/序号回绕处理、1024 包与 1500 字节上限）与 AAC RFC 3640 AAC-hbr 负载（PT 97、48 kHz、1024 样本、缺口只计数）；现行规格见 [client-rtp-framing](openspec/specs/client-rtp-framing/spec.md)，验证记录见[归档变更](openspec/changes/archive/2026-12-26-add-client-rtp-framing/tasks.md)。真实 UDP 传输与双端联调归 C4.2。

| 阶段 | 主要工作与责任方 | 如何验证 |
| --- | --- | --- |
| C4.0 会话与撤权可靠性（已验收，2026-12-26） | StreamRelay 完善端点索引、重复 HELLO、保活、空闲清理、同流发布冲突和并发撤权；LiveMesh 适配器保留失败票据的撤权记录并重试 | 重复接入不增加会话或重复送包；登记与撤权交错后不再转发。单张撤销失败仍尝试其余票据，未确认时不报整场成功，重试不影响新场次 |
| C4.1 RTP 分包与组帧（已验收，2026-12-26） | Windows 协议库复用 RTP 包头，按 RFC 6184 处理 H.264 单 NALU、FU-A、SPS/PPS 和 IDR，明确 AAC 负载格式、时钟及 MTU | 用独立字节样本核对 SSRC、序列号、时间戳与 Marker；覆盖乱序、重复、缺包和序号回绕，不把残帧交给解码器 |
| C4.2 双端真实音视频（已验收，2026-12-26） | Windows 客户端接入 UDP，复用 C2 采集与渲染、C3 编解码；先验证单嘉宾发布、主播订阅 | 两个自研客户端不借助 Python 收发媒体；分别记录合成源与实机的远端首帧、声音、延迟、帧率和丢包。下麦释放资源，普通观看不受影响 |
| C4.3 弱网与音画同步（已验收，2026-12-26） | 客户端实现抖动缓冲、重排、时钟校正、过期帧丢弃与码率调整；双方约定 RTCP SR/RR、NACK 重传和 PLI 关键帧请求的处理分工 | 对比正常网络、丢包、抖动、带宽下降和短暂断网下的播放连续性、音画偏移、积压和恢复用时 |
| C4.4 多麦位与多路订阅 | Go 后台从一个嘉宾席扩至三个，处理并发预占、审批、持久化与恢复；按参与者和媒体流分别授权，客户端动态增减订阅 | 最后一席不超占，满席仍可观看；下麦或断线释放对应席位和权限，重连不自动恢复麦位，关播撤销全场权限 |
| C4.5 四宫格与设备控制 | Windows 客户端多路解码、本地预览与远端动态布局、PCM 重采样与混音、独立静音和音量、摄像头开关与设备切换；评估回声消除、降噪和自动增益 | 四席画面与成员对应；切换设备或增减席位时其他路连续播放，无残影、重复放音或设备占用残留 |
| C4.6 四端联合验收 | 主播与三名嘉宾四开，另接普通观众；双项目记录版本、机器、网络、码率与持续时长 | 实测四端同时发布和接收、抢席、上下麦、撤权、断网恢复和热切换；报告延迟、音画偏移、CPU、内存、线程和句柄变化。无 RTC 时明确拒绝上麦，保留普通观看 |

**C4.2 前置：主播订阅凭据交付（2026-12-26 已验收）。** [归档变更](openspec/changes/archive/2026-12-26-add-host-rtc-subscription-access/proposal.md)将嘉宾 `MicUpdated.access`（只含 `publish_url`）与主播 `MicUpdated.subscribe_access`（只含 `listen_url`）分开私发，麦位结束或关播一并撤销；现行规格见 [rtc-subscription-access](openspec/specs/rtc-subscription-access/spec.md)，验证记录见[归档记录](openspec/changes/archive/2026-12-26-add-host-rtc-subscription-access/tasks.md)。主播暂离不单独撤票，重进不补发。C4.2 固定 AAC-LC 48 kHz 双声道、每帧 1024 样本、ASC `11 90`，不传 SDP 或配置包；C4.4 再扩展到多席位。

**C4.3 验证边界**　[验收归档与证据](openspec/changes/archive/2026-12-26-add-client-rtc-weak-network-sync/tasks.md)记录正常、三档丢包、三档抖动、定向补包、限带及一秒短断的无头回环。正常 P95 ≤80 ms、短断后 ≤2 秒恢复是自动化门槛；隔离局域网及实机听看另测。C4.4 开工按[可运行闭环切片](docs/development.md#跨模块变更按可运行闭环切分)先确认一条最小真实链路，再扩展席位及多路订阅。

## 产品交付节点

| 可演示版本 | 验收所需证据 |
| --- | --- |
| 首次联网 | M1.1 两个独立进程在本机完成建连、心跳和退出 |
| 多人同房 | M1.2 两个 Windows 客户端看到一致的成员变更 |
| 单机业务 | M1 联合验收记录，明确标出模拟的媒体步骤 |
| 可观看的单路直播 | C3 的真实发布与播放记录，另列上游授权能力和限制 |
| 实时互动 | M2 多端互动、榜单及异常恢复记录 |
| 分布式运行 | M3 跨实例请求与故障接管记录 |
| 性能评估 | M4 固定环境下的容量报告与首次失守指标 |

单路直播可在外部服务可用时插入。外部依赖未就绪时，继续本地预览、业务和互动版本，保留真实播放待验项。

## M2 · 缓存、榜单与热点房间

**目标**　启用可选测试观众 C。主播 A 开播，观众 B、C 在 Windows 客户端发弹幕、点赞、看榜单。即使 C 收得很慢、Redis 暂时不可用或 B 断线，A 仍能关播。单个 Go 进程意外退出后，重启能核对原场次和未完成的操作。

**[M2.1 方案](openspec/changes/archive/2026-12-20-persist-room-profile/proposal.md)已于 2026-12-20 [验收](openspec/changes/archive/2026-12-20-persist-room-profile/tasks.md#开发者验收)。M2.2 已于 2026-12-20 [验收](openspec/changes/archive/2026-12-20-add-room-profile-query-cache/tasks.md#开发者验收)。[M2.3a 实时弹幕](openspec/changes/archive/2026-12-20-add-live-chat/proposal.md)已于 2026-12-20 [验收](openspec/changes/archive/2026-12-20-add-live-chat/tasks.md#开发者验收)。** 建议按下表顺序推进，六个阶段共十份提案。每次只确认和实施一份，表中编号用于排期。涉及新消息时，Go 后台、共享协议、Windows 客户端的操作、显示和错误处理在同一份提案中交付。继续用模拟媒体验收，C2 本机预览可独立进行。

| 阶段 | 提案 | 完成后能演示什么 |
| --- | --- | --- |
| [M2.1 房间资料](#m21-房间资料) | 1 份 | 修改房间标题，重启后进房仍能看见新标题 |
| [M2.2 房间查询与缓存](#m22-房间查询与缓存) | 1 份 | 多人同时查同一房间，能数出实际查询数据库的次数 |
| [M2.3 弹幕与点赞](#m23-弹幕与点赞) | 2 份 | 先让三个窗口看到同一条弹幕，再让连续点赞合并显示 |
| [M2.4 互动榜与热度榜](#m24-互动榜与热度榜) | 2 份 | 先看自己在本场的名次，再比较不同场次在同一时间窗内的热度 |
| [M2.5 热点房间](#m25-热点房间) | 1 份 | 互动拥堵时显示降级，正常连接仍能完成关键操作 |
| [M2.6 断线与重启恢复](#m26-断线与重启恢复) | 3 份 | 先让客户端断线后追上进度，再让后台重启后接续原场次 |

### M2.1 房间资料

**房间资料已持久化。** [后台入口](server/main.go)启动时从 [PostgreSQL](server/internal/roomstore/store.go) 读取房间 `1001` 的资料。[房间逻辑](server/internal/room/actor.go)按归属判定身份，[网关](server/internal/gateway/session.go)在进房回复中返回本次启动读取的标题。A 为主播，B 和可选的 C 为观众。

- **交付**　把房间号、标题、主播归属和资料版本写入持久库。首次初始化可重复执行，已有资料不被默认值覆盖。修改标题时检查版本，进房从已提交的记录取得资料。
- **演示**　将「晚间直播」改成「周末直播」，重启后台后 A、B 重新登录进房。两端显示新标题，B 仍不能开播。重放旧版本的修改不覆盖新标题。分别验证房间不存在和数据库不可用，不得伪造默认房间。
- **边界**　这一步重启只保留房间资料和归属。在线名单、场次、授权与麦位仍按 M1 处理。先不做自助建房、多房间运营、Redis 和榜单。
- **2026-12-20 已验收**　使用独立的 PostgreSQL 测试实例，停服后由后台管理命令改名，重启后通过 `Joined.room_title` 显示新标题。详见[提案](openspec/changes/archive/2026-12-20-persist-room-profile/proposal.md)、[资料场景](openspec/specs/room-profile/spec.md)、[设计](openspec/changes/archive/2026-12-20-persist-room-profile/design.md)与[验证记录](openspec/changes/archive/2026-12-20-persist-room-profile/tasks.md#验证记录)。

### M2.2 房间查询与缓存

**[M2.2 方案](openspec/changes/archive/2026-12-20-add-room-profile-query-cache/proposal.md)已于 2026-12-20 [验收](openspec/changes/archive/2026-12-20-add-room-profile-query-cache/tasks.md#开发者验收)。** 详见[查询场景](openspec/specs/room-profile-query/spec.md)、[启动资料边界](openspec/specs/room-profile/spec.md)、[关键设计](openspec/changes/archive/2026-12-20-add-room-profile-query-cache/design.md)和[验证记录](openspec/changes/archive/2026-12-20-add-room-profile-query-cache/tasks.md#验证记录)。

**依赖 M2.1。** 提供可重复调用的房间资料查询，Windows 客户端能在不改变成员名单的情况下查看标题。这样可以真实比较首次读取、再次读取和修改后的结果。开播、观看和上麦权限仍由房间逻辑判定。

- **交付**　依次查进程内有界缓存（L1）、Redis（L2）和持久库。两级缓存都没有可用记录时才回源查库。按房间号用 `singleflight` 合并同进程的并发查询。限制回源并发、超时和缓存有效期，仅短暂缓存已确认的“不存在”结果。
- **验收**　清空隔离测试环境中的两级缓存，让一个进程同时收到多条查询房间 `1001` 的请求，预期只查库一次。再分别验证 L1 命中、仅 L2 命中、多个独立读取进程各自的回源次数。记录命中、耗时和失败原因。
- **故障**　标题和资料版本一起提交，成功后使两级缓存失效。让旧查询迟到，旧版本不能覆盖新版本。丢失失效通知时测量陈旧时间。Redis 停用时限制直接查库的流量，查库失败不能记成房间不存在。

### M2.3 弹幕与点赞

**M2.3a 与 M2.3b 均已验收。** 点赞见[正式规格](openspec/specs/live-likes/spec.md)与[三端验证记录](openspec/changes/archive/2026-12-20-add-live-likes/tasks.md#验证记录)。弹幕详见[验收场景](openspec/specs/live-chat/spec.md)、[慢连接边界](openspec/specs/room-membership/spec.md)、[关键设计](openspec/changes/archive/2026-12-20-add-live-chat/design.md)和[验证记录](openspec/changes/archive/2026-12-20-add-live-chat/tasks.md#验证记录)。弹幕只依赖本机身份、成员、场次与观看资格，发送和推送无需查库。[每条连接](server/internal/gateway/outbox.go)分开存放控制消息、共享互动回执、弹幕批次和点赞批次，优先写控制消息。发送回执只说明后台已受理，正文显示由批次推送决定。

| 提案 | 交付 | 可独立验收的结果 |
| --- | --- | --- |
| M2.3a 弹幕 | 校验身份、房间、场次和文本，按事件编号去重并限流。分批广播，保留批内顺序 | B 发中文弹幕，A、B、C 正常连接各显示一次。重复请求不重发。未进房、旧场次、非法文本或超限均有明确结果。离房者收不到后续消息 |
| [M2.3b 点赞](openspec/changes/archive/2026-12-20-add-live-likes/proposal.md)（[已验收](openspec/changes/archive/2026-12-20-add-live-likes/tasks.md#开发者验收)） | 复用互动通道，单独限制点赞频率。按时间、条数或字节上限合批，公开本批增量和本场总数，后台按用户核对贡献 | 固定时钟下 B 点 3 次、C 点 2 次，额外重放 B 的一个事件。正常情况下合计增加 5，能核对各自贡献。关播后迟到的点赞不会加到下一场 |

[弹幕](README.md#实时弹幕)允许在房主播和已获本场观看授权的在房观众发言。[点赞场景](openspec/specs/live-likes/spec.md)仅允许已获本场观看授权的在房观众使用 `like`，每次加 1，每人每场任意 5 秒内最多 10 次。高频互动不逐条占用房间命令队列，离房和换场仍要及时取消旧资格。

### M2.4 互动榜与热度榜

**依赖 M2.3 的有效事件和 M2.2 的 Redis 环境。** [当前场次号](server/internal/room/live.go)按进程内历史长度生成，重启后可能再次出现 `L1`。M2.4a 在进入直播时为每场分配独立的存储标识。重启演示保留旧键，验证两次 L1 不继承积分。

| 提案 | 排名对象与窗口 | 可独立验收的结果 |
| --- | --- | --- |
| [M2.4a 本场互动榜](openspec/changes/archive/2026-12-20-add-live-interaction-rank/proposal.md)（[已验收](openspec/changes/archive/2026-12-20-add-live-interaction-rank/tasks.md#开发者验收)） | 在一个 `live_id` 内按用户累计积分，查询前 K 名和本人名次 | 给定有效、重复、被拒的事件及平分样例，手算预期分数和名次。重放同一批次、模拟写入成功但确认丢失，均不重复计分 |
| [M2.4b 场次热度榜](openspec/specs/live-heat-rank/spec.md)（已验收） | 在同一时间窗内按场次汇总有效互动，查询最热的前 K 场 | 用多场固定数据核对排名、切窗和过期。一个榜写入失败后只重试未确认的目标，另一个榜不多加分。多场测试数据单独标注，不据此宣称已支持多房间并发开播 |

Go 负责计分，使用 Redis 有序集合（ZSet）异步批写，按目标榜和批次去重。客户端显示统计时间。Redis 中断时显示 `RANK_UNAVAILABLE`，恢复后核对延迟和少计量。本场榜按首次受理的观众弹幕 3 分、点赞 1 分计分，同分按用户 ID 升序。正常本机目标为 1 秒内可查，关播后保留 24 小时。M2.4b 按后台受理时的自然分钟汇总当前直播中各场的观众积分。榜单仅供实时展示，不用于结算。

### M2.5 热点房间

[M2.5 热点房间保护](openspec/specs/hot-room-protection/spec.md)（已验收）。单个慢端只影响自身。全房持续积压时依次限制重复查榜、暂停新点赞、拒绝新弹幕。已联验个人榜与热度榜在过载和恢复时的计分与查询，见[验证记录](openspec/changes/archive/2026-12-20-protect-hot-rooms/tasks.md#验证记录)。

**在 M2.3 的分队列基础上，连同 M2.4 的榜单一起验证。** 限制握手和入房速率、每轮广播量、每条连接的队列大小和最长等待时间。按积压量和等待时间分级降低刷新频率、合并或拒绝互动，进入与退出降级使用不同阈值，客户端显示降级和恢复。

1. 让 C 停止读取，同时持续发送互动直至队列满。记录积压字节、排队时间、合并量、丢弃量和慢连接断开数。
2. A、B 继续心跳，核对麦位操作和关播确认。控制消息不得随互动被丢弃。控制队列已满或写超时的连接单独断开。
3. 撤掉负载，检查队列回落、客户端恢复提示和榜单刷新。对比正常、过载、恢复三段的关键操作延迟和恢复用时。用可重复的负载验收隔离效果，容量上限留到 M4 实测。

### M2.6 断线与重启恢复

分开演练“客户端掉线，后台还在”和“后台进程也消失了”。前者能利用内存中的事件，后者只能信任已提交的数据。

| 提案 | 交付 | 可独立验收的结果 |
| --- | --- | --- |
| [M2.6a 客户端断线恢复](openspec/changes/archive/2026-12-21-add-client-session-recovery/proposal.md)（2026-12-21 [已验收](openspec/changes/archive/2026-12-21-add-client-session-recovery/tasks.md#验证记录)） | 后台持续运行。核验恢复凭据和最后确认的控制事件序号，保留有限的补发窗口。互动批次独立编号 | B 短暂断线后按序补发，重复事件不重复生效。缺口超出窗口时先取完整快照再接增量。凭据过期重新认证，旧连接不能继续操作，不重放私有接入值 |
| [M2.6b 关键业务状态持久化](openspec/changes/archive/2026-12-23-persist-live-control-state/proposal.md)（2026-12-23 [已验收](openspec/changes/archive/2026-12-23-persist-live-control-state/tasks.md)） | 在 M2.1 的持久库中原子提交场次、版本、权限、麦位、媒体引用、请求结果和未决操作。调用外部适配器前先记录意图 | 注入事务失败、提交后回复丢失和重复请求。未提交的决定不对外报成功，已提交请求可查到原结果，重复请求不会再开一场 |
| [M2.6c 单实例重启恢复](openspec/changes/archive/2026-12-24-recover-single-instance-restart/proposal.md)（2026-12-24 [已验收](openspec/changes/archive/2026-12-24-recover-single-instance-restart/tasks.md)） | 从 M2.6b 的记录恢复，重新核对成员、授权、麦位及未完成的操作，接入 M2.6a 的快照流程 | 分别在发布结果未回、已开播、已关播但撤权未确认时终止后台。重启后保留原场次标识，不重复发布，不恢复旧在线名单。已关播场次拒绝新授权，未知结果保持未决，迟到通知只更新原操作 |

沿用已验收的规则。活跃身份拒绝第二条普通连接，观众异常断开立即释放麦位，原场次观看资格只保留 10 秒。恢复凭据和事件补发窗口分别定期限，都不能延长观看资格或自动恢复麦位。M2.6b 按身份、房间和稳定命令号跨会话核对；控制库故障时先阻止新接入，关播在提交后才确认，详见[正式规格](openspec/specs/live-control-persistence/spec.md)。M2.6c 单实例重启恢复已于 2026-12-24 验收，详见[单实例重启恢复规格](openspec/specs/single-instance-restart-recovery/spec.md)与[归档记录](openspec/changes/archive/2026-12-24-recover-single-instance-restart/tasks.md)。

### M2 联合验收与 M3 准入

**M2 联合验收已于 2026-12-24 完成**　详见 [M2 联合验收汇总](docs/m2-joint-acceptance.md)（含 M2.1～M2.6c 全部 10 项已验收子里程碑、三次单实例进程终止重启实测记录及全量回归基线）。已满足 M3 准入条件；真实推拉流和 RTC 按[媒体联调](#媒体联调)另行验收。

## M3 · 业务路由与故障恢复

**M3 已于 2026-12-24 验收**　[正式规格（AC-75～AC-86）](openspec/specs/multi-instance-routing/spec.md) · [持久化租约规格](openspec/specs/live-control-persistence/spec.md) · [归档提案](openspec/changes/archive/2026-12-24-add-multi-instance-routing-and-failover/proposal.md) · [关键设计](openspec/changes/archive/2026-12-24-add-multi-instance-routing-and-failover/design.md) · [验证记录](openspec/changes/archive/2026-12-24-add-multi-instance-routing-and-failover/tasks.md)

- 至少两个 Go 实例。用 Redis 路由索引与 NATS 转发请求与事件，启用持久租约和房间代次。
- 分别中断网关和房间持有者，模拟外部服务失联、通知丢失、过期结果及重连风暴。
- 用可追踪的请求串联网关、Actor、存储和适配器，记录接管前后的持有者代次。将旧持有者的写入和迟到结果作为反例。

**验收**　跨网关用户看到一致的已提交状态，旧持有者不能继续写入。接管后无重复活动场次。媒体接入失败时仍可互动和关播，记录恢复时间、事件缺口与未决操作。

## M4 · 可观测性、容量评估和性能调优

**M4 已于 2026-12-24 验收**　[正式规格（AC-87～AC-96）](openspec/specs/observability-and-capacity/spec.md) · [容量评估报告](docs/m4-capacity-report.md) · [归档提案](openspec/changes/archive/2026-12-24-add-observability-loadtest-and-tuning/proposal.md) · [关键设计](openspec/changes/archive/2026-12-24-add-observability-loadtest-and-tuning/design.md) · [验证记录](openspec/changes/archive/2026-12-24-add-observability-loadtest-and-tuning/tasks.md)

- 整合前期结构化日志、指标和跨进程追踪，完成 Prometheus、OpenTelemetry 与告警验证。一次开播可从指标定位到 Trace，再关联 WS 请求、Actor 和适配器日志。联调时另记客户端首帧。
- 自研 Go 压测工具通过外部协议运行。对比多房间均匀流量与单热点，覆盖阶梯建连、互动突发、慢消费者、重连风暴、持续稳态和故障注入。独立测试只压业务信令，真实收流另做联合测试，记录压测机自身资源。
- 先约定成功率、P99、恢复时间和资源预算，再逐级加压。保留限流和降级触发点。用 pprof 对照 CPU、内存、阻塞和锁竞争，针对首个瓶颈调整一项参数后按原负载复测。

**验收报告**　保存版本、机器规格、网络条件、房间分布、收流比例、码率、预热与持续时长、目标和实际吞吐、并发连接、P50/P95/P99、超时及拒绝率、降级量、资源曲线和恢复时间。分别给出满足预算的最高持续连接数、互动吞吐与业务消息出口带宽，并附首次失守的指标。没有实测数据前不宣称支持特定并发规模。

## 媒体联调

真实联调按提供方公开能力推进。分别记录双方版本、环境、实际操作和失败原因。模拟适配器、通用播放器和 Windows 客户端各自留证。

1. **单路互通**　待 StreamRelay M1 就绪，先独立验证 OBS 推送 H.264/AAC 和 HTTP-FLV 播放。再经 LiveMesh 适配器获取地址，验证中途加入、首帧、断流和重新开播。只有地址时限定为隔离环境互通测试。
2. **真实业务授权（已验收）**　对接 StreamRelay 访问控制（`--media-control-url`/`--media-control-token`），已实现媒体凭据签发与校验、基于真实 `ready` 的就绪确认、单观众与整场主动撤权；已实测未授权/旧票据返回 403、关播后上游实际停流、换发撤旧与日志脱敏。现行规格见 [real-media-authorization](openspec/specs/real-media-authorization/spec.md)，联调记录见[归档记录](openspec/changes/archive/2026-12-25-add-real-media-authorization/tasks.md)。适配器真实 RTC 麦位授权已于 2026-12-25 验收，现行规格见 [streamrelay-rtc-mic](openspec/specs/streamrelay-rtc-mic/spec.md)，联调记录见[归档记录](openspec/changes/archive/2026-12-25-add-streamrelay-rtc-mic/tasks.md)；C4 客户端多路渲染仍另立变更。
3. **客户端与连麦**　C3 已用自研客户端合成源完成单路推拉流。C4.1 客户端协议库 RTP 分包与组帧已于 2026-12-26 验收；其余按 [C4.0～C4.6](#c4-多人连麦) 推进：先打通两个客户端真实 RTP 音视频，再扩多麦位，验证四开、四宫格、设备混选、静音、下麦、满席仍可观看和音画同步。服务端转发由外部提供。
