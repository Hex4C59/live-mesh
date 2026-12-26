# AGENTS.md (`openspec/specs/`)

本目录按能力保存开发者已验收的现行功能规格。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `AGENTS.md` | 文件 | 目录索引与维护约定 |
| `.gitkeep` | 文件 | OpenSpec 初始化生成的目录占位文件 |
| [`signaling/`](signaling/AGENTS.md) | 目录 | 已验收的 Go 与 Windows C++ 离线互通规格，详见其内部 AGENTS.md |
| [`websocket-session/`](websocket-session/AGENTS.md) | 目录 | 已验收的本机 WebSocket 会话、身份独占、心跳与恢复认证规格，详见其内部 AGENTS.md |
| [`room-control-recovery/`](room-control-recovery/AGENTS.md) | 目录 | 已验收的断线回房、事件确认、有界补发与快照恢复规格，详见其内部 AGENTS.md |
| [`room-membership/`](room-membership/AGENTS.md) | 目录 | 已验收的预置房间、角色和成员名单同步规格，详见其内部 AGENTS.md |
| [`live-lifecycle/`](live-lifecycle/AGENTS.md) | 目录 | 已验收的本机模拟开关播与场次隔离规格，详见其内部 AGENTS.md |
| [`media-authorization/`](media-authorization/AGENTS.md) | 目录 | 已验收的本机发布和观看授权、换发与撤权规格，详见其内部 AGENTS.md |
| [`mic-seats/`](mic-seats/AGENTS.md) | 目录 | 已验收的模拟嘉宾麦位申请、审批、释放与撤权规格，详见其内部 AGENTS.md |
| [`room-profile/`](room-profile/AGENTS.md) | 目录 | 已验收的房间资料持久化、离线改名与启动快照规格，详见其内部 AGENTS.md |
| [`room-profile-query/`](room-profile-query/AGENTS.md) | 目录 | 已验收的登录后房间资料查询与多级缓存规格，详见其内部 AGENTS.md |
| [`live-chat/`](live-chat/AGENTS.md) | 目录 | 已验收的实时弹幕、分批推送和慢连接隔离规格，详见其内部 AGENTS.md |
| [`live-likes/`](live-likes/AGENTS.md) | 目录 | 已验收的直播点赞、合批和累计数校正规格，详见其内部 AGENTS.md |
| [`live-interaction-rank/`](live-interaction-rank/AGENTS.md) | 目录 | 已验收的本场互动计分、排名查询与故障核对规格，详见其内部 AGENTS.md |
| [`live-heat-rank/`](live-heat-rank/AGENTS.md) | 目录 | 已验收的 M2.4b 场次热度榜规格，详见其内部 AGENTS.md |
| [`hot-room-protection/`](hot-room-protection/AGENTS.md) | 目录 | 已验收的 M2.5 热点房间保护规格，详见其内部 AGENTS.md |
| [`live-control-persistence/`](live-control-persistence/AGENTS.md) | 目录 | 已验收的 M2.6b 关键业务控制状态持久化、命令核对与启动检查规格，详见其内部 AGENTS.md |
| [`single-instance-restart-recovery/`](single-instance-restart-recovery/AGENTS.md) | 目录 | 已验收的 M2.6c 单实例重启恢复、在线授权/麦位收敛、未决操作核对与互动重绑规格，详见其内部 AGENTS.md |
| [`multi-instance-routing/`](multi-instance-routing/AGENTS.md) | 目录 | 已验收的 M3 多实例业务路由、持久租约代次 Fencing、跨网关互斥与故障接管规格（AC-75～AC-86），详见其内部 AGENTS.md |
| [`observability-and-capacity/`](observability-and-capacity/AGENTS.md) | 目录 | 已验收的 M4 统一可观测性、外部协议压测工具、SLO 预算与容量调优规格（AC-87～AC-96），详见其内部 AGENTS.md |
| [`client-local-preview/`](client-local-preview/AGENTS.md) | 目录 | 已验收的 Windows 客户端 C2 本机预览、内置模拟源、Media Foundation / WASAPI 采集与防泄漏释放规格（AC-97～AC-104），详见其内部 AGENTS.md |
| [`client-single-stream/`](client-single-stream/AGENTS.md) | 目录 | 已验收的 Windows 客户端 C3 单路推拉流、Media Foundation H.264/AAC 编解码、A/V 同步与 StreamRelay 真实单路互通规格（AC-105～AC-112），详见其内部 AGENTS.md |
| [`client-media-control-binding/`](client-media-control-binding/AGENTS.md) | 目录 | 已验收的 Windows 客户端 C1 × C3 控制面驱动单路媒体自动启停、代次隔离、断线对账与三段 TTFF 联动规格（AC-113～AC-118），详见其内部 AGENTS.md |
| [`real-media-authorization/`](real-media-authorization/AGENTS.md) | 目录 | 已验收的真实媒体授权与撤权、就绪确认、客户端凭据使用与脱敏、失败票据批量尝试与重试规格（AC-119～AC-130、AC-136～AC-141），详见其内部 AGENTS.md |
| [`streamrelay-rtc-mic/`](streamrelay-rtc-mic/AGENTS.md) | 目录 | 已验收的 StreamRelay 适配器真实 RTC 麦位授权、嘉宾发布/主播订阅双票据签发与撤权规格（AC-131～AC-135，AC-133 含失败票据重试），详见其内部 AGENTS.md |
| [`client-rtp-framing/`](client-rtp-framing/AGENTS.md) | 目录 | 已验收的 Windows 客户端 C4.1 RTP 时钟换算、H.264 单 NALU/FU-A 打包与访问单元组帧、AAC RFC 3640 负载规格（AC-142～AC-148），详见其内部 AGENTS.md |
| [`rtc-subscription-access/`](rtc-subscription-access/AGENTS.md) | 目录 | 已验收的 C4.2 前置主播 RTC 订阅凭据签发与隔离、释放撤权、离房不重放与客户端校验规格（AC-149～AC-153），详见其内部 AGENTS.md |
| [`client-rtc-media/`](client-rtc-media/AGENTS.md) | 目录 | 已验收的 C4.2 单嘉宾 RTC 发布与订阅、UDP、编解码及资源生命周期规格（AC-154～AC-160） |

## 模块约束

- 行为变更先在 `../changes/` 中描述增量。仅在验收后同步，按已确认的增删改核对场景和兼容范围，移除已废止的要求。
