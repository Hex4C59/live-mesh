# Proposal: 失败票据撤权记录与重试（LiveMesh）

## Why

LiveMesh C4.0 要求适配器保留失败票据的撤权记录并重试：单张撤销失败仍尝试其余票据，未确认时不报整场成功，重试不影响新场次。现行 `adapters.StreamRelay` 在 `RevokeMic`、`RevokeLive` 与 `RevokeWatch` 中按顺序逐张撤销，遇到首个错误就返回 `RevokeDenied`，同批其余票据不再尝试，且失败票据的状态已从内存表删除，之后不会重试；`RenewWatch` 换发旧票据、就绪超时/出错以及 `RequestMic` 失败清理中的撤销错误被直接忽略。上游控制面短暂不可用时，未撤销的票据只能等自身 TTL（10–15 分钟）自然过期。

## What Changes

- 适配器对一次撤权涉及的全部票据（`RevokeMic` 的发布与订阅两枚、`RevokeLive` 的发布/观看/全部 RTC 票据、`RevokeWatch` 单张）逐张尝试，单张失败不阻止其余票据；全部确认才回报 `Revoked`，任一未确认回报 `RevokeDenied`。
- 适配器在 `Run` 内保存失败票据的待撤权记录（票据、所属 `live_id`、目标 `application_id`/`watch_id`、到期时间、下次尝试时间），由 `Run` 的定时器按间隔重试，成功或到达票据到期时间后移除；重试不发送 `MediaEvent`、不改变已记录的操作结果。
- 重复的 `RevokeMic`/`RevokeLive`/`RevokeWatch` 会连同仍待重试的票据一起重试；未全部确认前继续回报 `RevokeDenied`，全部确认后才回报 `Revoked`。
- `RenewWatch` 旧票据撤销、`pollReady` 超时/出错撤销与 `RequestMic` 失败清理撤销同样纳入失败记录与重试；重试只按票据本身进行，不触碰其他场次或新签发的票据。
- 新增可注入的重试间隔配置（默认 1 秒，测试可缩短）与待重试记录上限；新增 HTTP 桩单测覆盖批内继续尝试、自动重试、重复撤权、新场次隔离、到期停止与脱敏；同步 `server/internal/adapters/AGENTS.md`、`README.md`、`ARCHITECTURE.md` 与 `ROADMAP.md`。

## 现状（已核对）

- `server/internal/adapters/streamrelay.go:327-369`：`RevokeLive`/`RevokeWatch` 先从内存表删除发布、观看与 RTC 票据再逐张撤销，遇到首个错误立即 `return RevokeDenied`，其余票据不尝试。
- `server/internal/adapters/streamrelay.go:450-466`：`processRevokeMic` 先删除 `rtcByID` 记录，再按 `[publishToken, listenToken]` 顺序撤销，首张失败即返回 `RevokeDenied`，第二张不尝试且失败票据丢失。
- `server/internal/adapters/streamrelay.go:242,251,323-325,429,440-441`：`pollReady` 超时/查询失败、`RenewWatch` 撤销旧票据、`RequestMic` 登记失败清理均以 `_ = s.revokeGrant(...)` 忽略错误。
- `server/internal/adapters/streamrelay.go:469-494`：`Run` 单协程串行处理 `jobs`，票据状态仅在 `Run` 内维护；控制面 HTTP 客户端默认 2 秒超时。
- `server/internal/room/media.go:67-77`、`server/internal/room/mic.go:558-588`、`server/internal/room/recovery.go:149-180`：房间只接受活动操作的结果，`RevokeDenied` 将操作记为 `FAILED`/`REVOKE_DENIED`；非活动操作的迟到事件被忽略。
- `server/internal/adapters/streamrelay_rtc_test.go` 与 `streamrelay_control_test.go`：现有 `AC-131`–`AC-134` 与 `AC-119`–`AC-128` 桩测试覆盖撤权失败回报，但未覆盖其余票据继续尝试与重试。

## 非目标

- 不修改 `signaling.proto`、`room` 业务状态机、控制态持久化（`controlstore`）或 `mock` 适配器；房间对 `RevokeDenied` 的操作结果语义保持不变。
- 不把待重试记录持久化到磁盘或数据库；适配器/进程重启后丢失，未撤销票据仍由自身 TTL 到期失效。
- 不改变 StreamRelay 控制接口协议；不实现跨实例共享或队列调度。
- 不涉及 C4.1 客户端 RTP 分包与 C4.2 双端媒体。

## 受影响能力

- 修改现行规格 `real-media-authorization`（真实撤权的批量尝试与重试）与 `streamrelay-rtc-mic`（RTC 麦位撤权结果与重复撤权）。
- 对端 StreamRelay 变更 `harden-rtc-session-reliability`（RTC 会话与撤权可靠性）；本变更不依赖其新增报文，仅需控制接口 `revoke` 保持幂等。

## 已确认事项（2026-12-26）

1. 待重试记录仅保存在适配器内存（不持久化）：进程重启后未撤销票据依赖 TTL 自然过期。
2. 重试策略采用固定间隔（默认 1 秒）直到票据到期或成功，不做指数退避；每次重试沿用控制面客户端 2 秒超时并按批次限量，避免阻塞新任务。
3. 重复 `RevokeMic`/`RevokeLive` 在仍有未确认票据时回报 `RevokeDenied`，全部确认后才回报 `Revoked`；房间将首次 `RevokeDenied` 记为 `FAILED` 的既有语义不变。

## 验收编号

- `AC-133`（修订）下麦与关播撤权：`RevokeMic` 两张 RTC 票据都尝试，任一失败回报 `RevokeDenied` 并进入重试；`RevokeLive` 尝试该场次全部票据；重复撤销在全部确认后幂等回报 `Revoked`。
- `AC-136` 单张失败仍尝试其余票据：`RevokeMic` 与 `RevokeLive` 批次中任意一张（含第一张、中间、最后一张）撤销失败时，其余票据均被调用撤销；整体回报 `RevokeDenied`；失败票据进入待重试记录。
- `AC-137` 失败票据自动重试直至确认：控制面恢复后，待重试票据在重试间隔内被再次撤销并成功；不产生改变房间操作结果的 `MediaEvent`；成功后记录移除，不再重复撤销。
- `AC-138` 重试不影响新场次与其他授权：旧场次待重试票据撤销时，新场次的发布、观看与 RTC 票据保持活动且事件不变；新场次撤权只处理本场票据。
- `AC-139` 未确认前重复撤权不误报成功：首次撤权回报 `RevokeDenied` 后、重试确认前，再次派发同一 `RevokeMic`/`RevokeLive` 会重试剩余票据并仍回报 `RevokeDenied`；全部确认后回报 `Revoked`。
- `AC-140` 重试有界、到期停止与脱敏：控制面持续不可用时重试按间隔进行、不阻塞其他任务且待重试记录有上限；票据到期后停止重试并移除记录；日志、事件与错误文本不含票据或控制令牌。
- `AC-141` 全量回归与双项目联调：Go 全量测试与客户端 CTest 通过；与 StreamRelay `harden-rtc-session-reliability` 真实进程联调，注入一次撤权失败后验证重试清理、旧票据 `HELLO_DENIED` 与新场次不受影响。
