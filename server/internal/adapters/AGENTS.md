# AGENTS.md (`server/internal/adapters/`)

本目录实现媒体适配器：默认的进程内媒体模拟器 `Mock`，以及对接上游 StreamRelay 的 `StreamRelay` 适配器（支持鉴权模式的真实票据、就绪轮询、主动撤权与可选 RTC 麦位授权），接收房间业务操作并返回结果。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `AGENTS.md` | 文件 | 目录索引与约束 |
| [`mock_test.go`](mock_test.go) | 文件 | 验证RTC 能力、连麦授权、两种地址、代次换发、撤销先到、接入与就绪的顺序、未决操作隔离及停机取消 |
| [`mock.go`](mock.go) | 文件 | 本机模拟发布、观看与嘉宾连麦接入、换发、就绪和撤权，可选扣留指定结果 |
| [`streamrelay.go`](streamrelay.go) | 文件 | StreamRelay 适配器：配置控制 URL/令牌时签发不透明票据、登记/撤销票据、异步轮询真实 `ready`（超时 `PublishDenied`）、换发撤旧与整场/单观众撤权；批次内票据逐张尝试并保留失败票据的待重试记录，在 `Run` 定时器内按间隔重试至成功或到期；配置 `RTCURL` 时分别为嘉宾和主播签发 `rtc_publish`/`rtc_listen` 票据，以独立的 `Access`/`SubscribeAccess` JSON 交给房间私发；未配置控制参数时保留隔离单路地址派生行为，无 RTC 时麦位回 `MicDenied` |
| [`streamrelay_test.go`](streamrelay_test.go) | 文件 | 验证未启用控制参数时 `StreamRelay` 的单路地址派生、授权/就绪顺序及撤权/RTC 能力边界（AC-112） |
| [`streamrelay_control_test.go`](streamrelay_control_test.go) | 文件 | 以可控 HTTP 桩验证真实票据登记/换发/撤权、就绪轮询与超时、控制失败与撤权取消（AC-119～AC-128） |
| [`streamrelay_rtc_test.go`](streamrelay_rtc_test.go) | 文件 | 以可控 HTTP 桩验证 `SupportsRTC` 开关、麦位双票据按角色隔离、下麦/关播撤权与登记失败隔离（AC-131～AC-134、AC-149～AC-150） |
| [`streamrelay_revoke_retry_test.go`](streamrelay_revoke_retry_test.go) | 文件 | 以可控 HTTP 桩验证批内全部尝试、失败票据自动重试、重复撤权、新场次隔离、重试到期/上限/不阻塞与脱敏（AC-133、AC-136～AC-140） |

## 模块约束

- `mock.go` 仅模拟发布、观看与嘉宾连麦接入、换发、就绪和撤权，不部署、代理或转发真实媒体。等待中的操作不能阻塞后续请求。事件投递须响应取消，停机不依赖剩余结果到达。
- `streamrelay.go` 只允许业务层通过 `room.Media` 接口和外部基础 URL / 控制接口交互；不得跨目录引用上游源码。票据状态、待重试记录（`pendingRevokes`）只在 `Run` 内串行维护，发布轮询在独立 goroutine 中执行并随 `ctx` 或本场撤权取消，失败票据经 `retryCh` 交回 `Run`；重试不发送 `MediaEvent`，票据与控制令牌不得进入 `Reference`、日志或公开消息。
