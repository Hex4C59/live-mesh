# AGENTS.md (`openspec/changes/archive/`)

本目录保存已验收变更的设计与规格差异。历史命令保留当时的路径，源码链接指向现行位置。复核时可查阅[新旧目录对照](../../../docs/qa/project-layout.md#新旧目录对照)和[当前构建步骤](../../../README.md#从哪里看代码)。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `AGENTS.md` | 文件 | 目录索引与维护约定 |
| `.gitkeep` | 文件 | OpenSpec 初始化生成的目录占位文件 |
| [`2026-12-19-add-signaling-protobuf/`](2026-12-19-add-signaling-protobuf/AGENTS.md) | 目录 | M0 已验收的进房信令离线互通、验证记录和规格增量，详见其内部 AGENTS.md |
| [`2026-12-19-add-websocket-session/`](2026-12-19-add-websocket-session/AGENTS.md) | 目录 | M1.1 已验收的本机会话、设计与验证记录，详见其内部 AGENTS.md |
| [`2026-12-19-add-room-membership/`](2026-12-19-add-room-membership/AGENTS.md) | 目录 | M1.2 已验收的房间成员、双窗口演示与验证记录，详见其内部 AGENTS.md |
| [`2026-12-19-add-live-lifecycle/`](2026-12-19-add-live-lifecycle/AGENTS.md) | 目录 | M1.3 已验收的本机模拟开关播、场次隔离与验证记录，详见其内部 AGENTS.md |
| [`2026-12-19-add-media-authorization/`](2026-12-19-add-media-authorization/AGENTS.md) | 目录 | M1.4 已验收的本机发布与观看授权、断线换发和撤权验证记录，详见其内部 AGENTS.md |
| [`2026-12-19-add-mic-seats/`](2026-12-19-add-mic-seats/AGENTS.md) | 目录 | M1.5 已验收的本机模拟麦位、三窗口演示与 M1 联合验证记录，详见其内部 AGENTS.md |
| [`2026-12-20-persist-room-profile/`](2026-12-20-persist-room-profile/AGENTS.md) | 目录 | M2.1 已验收的房间资料持久化、离线改名和重启演示记录，详见其内部 AGENTS.md |
| [`2026-12-20-add-room-profile-query-cache/`](2026-12-20-add-room-profile-query-cache/AGENTS.md) | 目录 | M2.2 已验收的房间查询与多级缓存、并发查库计数和故障验证记录，详见其内部 AGENTS.md |
| [`2026-12-20-add-live-chat/`](2026-12-20-add-live-chat/AGENTS.md) | 目录 | M2.3a 已验收的实时弹幕、三端演示和故障隔离记录，详见其内部 AGENTS.md |
| [`2026-12-20-add-live-likes/`](2026-12-20-add-live-likes/AGENTS.md) | 目录 | M2.3b 已验收的直播点赞、三端计数校正及慢连接和存储故障验证，详见其内部 AGENTS.md |
| [`2026-12-20-add-live-interaction-rank/`](2026-12-20-add-live-interaction-rank/AGENTS.md) | 目录 | M2.4a 已验收的本场互动榜、重启隔离及故障差额核对记录，详见其内部 AGENTS.md |
| [`2026-12-20-add-live-heat-rank/`](2026-12-20-add-live-heat-rank/AGENTS.md) | 目录 | M2.4b 已验收的场次热度榜、设计与验证记录，详见其内部 AGENTS.md |
| [`2026-12-20-protect-hot-rooms/`](2026-12-20-protect-hot-rooms/AGENTS.md) | 目录 | M2.5 已验收的热点房间保护、设计与验证记录，详见其内部 AGENTS.md |
| [`2026-12-21-add-client-session-recovery/`](2026-12-21-add-client-session-recovery/AGENTS.md) | 目录 | M2.6a 已验收的客户端断线恢复、补发与快照验证，详见其内部 AGENTS.md |
| [`2026-12-23-persist-live-control-state/`](2026-12-23-persist-live-control-state/AGENTS.md) | 目录 | M2.6b 已验收的关键业务控制状态持久化、命令核对、关播隔离与跨端验证记录，详见其内部 AGENTS.md |
| [`2026-12-24-recover-single-instance-restart/`](2026-12-24-recover-single-instance-restart/AGENTS.md) | 目录 | M2.6c 已验收的单实例重启恢复、在线授权/麦位收敛、未决操作核对与三次跨进程重启验证记录，详见其内部 AGENTS.md |
| [`2026-12-24-add-multi-instance-routing-and-failover/`](2026-12-24-add-multi-instance-routing-and-failover/AGENTS.md) | 目录 | M3 已验收的多实例业务路由、持久租约代次 Fencing、跨网关会话互斥与故障接管验证记录，详见其内部 AGENTS.md |
| [`2026-12-24-add-observability-loadtest-and-tuning/`](2026-12-24-add-observability-loadtest-and-tuning/AGENTS.md) | 目录 | M4 已验收的可观测性（Prometheus/OTel/告警/pprof）、自研 Go 压测工具、单变量调优与容量报告归档记录，详见其内部 AGENTS.md |
| [`2026-12-24-add-client-local-preview/`](2026-12-24-add-client-local-preview/AGENTS.md) | 目录 | Windows 客户端 C2 已验收的本机预览、内置模拟源、Media Foundation / WASAPI 采集与防泄漏释放归档记录，详见其内部 AGENTS.md |
| [`2026-12-24-add-client-single-stream/`](2026-12-24-add-client-single-stream/AGENTS.md) | 目录 | Windows 客户端 C3 已验收的单路推拉流、Media Foundation H.264/AAC 编解码、A/V 同步与 StreamRelay 互通归档记录（AC-105～AC-112），详见其内部 AGENTS.md |
| [`2026-12-25-add-client-media-control-binding/`](2026-12-25-add-client-media-control-binding/AGENTS.md) | 目录 | Windows 客户端 C1 × C3 已验收的控制面驱动单路媒体自动启停、代次隔离、三段 TTFF 与 StreamRelay 端到端联动归档记录（AC-113～AC-118），详见其内部 AGENTS.md |
| [`2026-12-25-add-real-media-authorization/`](2026-12-25-add-real-media-authorization/AGENTS.md) | 目录 | 已验收的真实媒体授权与撤权、就绪确认、客户端 access 透传脱敏与 StreamRelay 双项目联调归档记录（AC-119～AC-130），详见其内部 AGENTS.md |
| [`2026-12-26-retry-failed-media-revocations/`](2026-12-26-retry-failed-media-revocations/AGENTS.md) | 目录 | C4.0 已验收的失败票据撤权记录与重试、批次全部尝试、重复撤权与新场次隔离归档记录（AC-133 修订，AC-136～AC-141），详见其内部 AGENTS.md |
| [`2026-12-26-add-client-rtp-framing/`](2026-12-26-add-client-rtp-framing/AGENTS.md) | 目录 | C4.1 已验收的客户端 RTP 时钟换算、H.264 单 NALU/FU-A 打包与访问单元组帧、AAC RFC 3640 负载及乱序/缺包/畸形处理归档记录（AC-142～AC-148），详见其内部 AGENTS.md |
| [`2026-12-26-add-host-rtc-subscription-access/`](2026-12-26-add-host-rtc-subscription-access/AGENTS.md) | 目录 | C4.2 前置已验收的主播 RTC 订阅凭据私发与隔离、释放撤权、离房不重放与客户端校验归档记录（AC-149～AC-153，AC-12/AC-132/AC-135 修订），详见其内部 AGENTS.md |
| [`2026-12-26-add-client-rtc-media/`](2026-12-26-add-client-rtc-media/AGENTS.md) | 目录 | C4.2 双 Windows 客户端单嘉宾 RTC 音视频、合成源回归和实机验收记录（AC-154～AC-160） |
| [`2026-12-26-add-client-rtc-weak-network-sync/`](2026-12-26-add-client-rtc-weak-network-sync/AGENTS.md) | 目录 | C4.3 单嘉宾 RTC 弱网恢复、音画同步与联合回环验收记录（AC-161～AC-168） |

## 模块约束

- 归档时核对变更名、验收范围及对应现行规格。后续行为调整通过新变更提出，保留旧记录。
