# Implementation Tasks (M3: 多实例业务路由与故障恢复)

> 状态：已实现并通过真库、真 Redis、真 NATS 与双网关多进程联调验证，待开发者最终验收。

## 1. 依赖与 Schema v3 持久化租约（TDD）

- [x] 1.1 在 `go.mod` 引入 `github.com/nats-io/nats.go`（`v1.56.0`）与 `github.com/nats-io/nats-server/v2`（`v2.15.4`，测试内嵌使用）。
- [x] 1.2 为 `server/internal/controlstore` 编写 `dbtest` 单测，覆盖 `AC-53`（Schema v2 → v3 幂等升级）、`AC-75`（租约抢占、续租、`owner_epoch` 单调递增、主动释放）、`AC-76`（`owner_id` + `owner_epoch` + `control_version` 条件写 Fencing 拦截旧代次）。
- [x] 1.3 实现 `room_controls` Schema v3 迁移、`AcquireRoomLease` / `RenewRoomLease` / `ReleaseRoomLease` / `CurrentRoomLease` 及全量控制写事务的 `owner_epoch` Fencing 条件。

## 2. 集群基础设施：Redis 路由索引、跨网关会话互斥与 NATS 总线（TDD）

- [x] 2.1 新建 `server/internal/cluster/` 目录及 `AGENTS.md`，封装测试用内嵌 NATS 服务器辅助工具（含进程内单测与 TCP 多进程模式）。
- [x] 2.2 编写 `cachetest` 测试覆盖 `AC-78`（Redis 房间路由缓存、过期/失配回源 PostgreSQL）与 `AC-79`（跨网关单会话互斥、原连接断开/失活网关接管/TTL 过期后允许重新登录）。
- [x] 2.3 实现 Redis 路由索引、Lua 原子跨网关会话锁（含 `TakeoverDeadGatewaySession`）与网关存活心跳注册器。
- [x] 2.4 编写 NATS 转发与事件总线单元测试，覆盖 `AC-80`（跨网关请求定向转发与 `NOT_OWNER` 自动刷新重试）与 `AC-81`（事件按 `owner_epoch` 过滤、`event_seq` 缺口触发快照恢复、私发定向消息不泄露）。

## 3. Room Owner 看门狗、失租自裁与远端网关接入（TDD）

- [x] 3.1 为 `server/internal/room` 编写测试覆盖 `AC-77`（续租失败立即自裁停止写入、拒绝新命令与迟到回调）与 `AC-85`（旧 Owner 过期写入与迟到媒体回调被彻底拦截，新 Owner 场次不受污染）。
- [x] 3.2 在 `server/internal/room` 实现自栅栏（`SetOwnerEpoch` / `Fence` / `Fenced`），在 `server/internal/gateway/cluster.go` 实现 Owner 租约看门狗、失租自裁与失效网关批量清理逻辑。
- [x] 3.3 在 `server/internal/gateway` 与 `server/main.go` 接入 `-instance-id`、`-nats-url`、`-lease-ttl` 参数与多实例路由模式（未传 `-instance-id` 时保持单实例 100% 向后兼容）。
- [x] 3.4 接入全链路关联日志字段（`request_id`、`command_id`、`instance_id`、`owner_epoch`）与脱敏断言测试（`AC-86`）。

## 4. 多实例真实进程故障演练与跨端验证

- [x] 4.1 编写 `sessiontest` 多实例联调测试（2 个真实 `livemesh.exe` 进程 + 真实 Windows C++ 客户端 + 内嵌 NATS + 真 PG/Redis）：
  - `TestMultiInstanceCrossGatewayFlowAC79AC80AC82AC86`（`1.28s` PASS）：覆盖跨网关 `SESSION_IN_USE`、A 连 I1 与 B/C 连 I2 的进房/开播/观看授权/弹幕/点赞/麦位/关播全链路，以及关联日志字段与零敏感信息泄露断言。
  - `TestMultiInstanceGatewayCrashRecoveryAC83`（`2.15s` PASS）：强杀非 Owner 网关 I2，Owner I1 上 A 无中断，B 麦位与成员资格经 `cluster_reaped_dead_gateway` 自动回收。
  - `TestMultiInstanceOwnerCrashFailoverAC84AC85`（`1.89s` PASS）：在 `PREPARING`（`hold-ready`）强杀 Owner I1，I2 在 **1.16s** 内以 `owner_epoch=2` 接管（满足 `<= 2s` 预算），旧 I1（`epoch=1`）写库被 `ErrLeaseLost` 拒绝，主播 A 重连 I2 见恢复态 `L1 PREPARING` 且无重复场次、干净关播。
- [x] 4.2 全量回归验证：
  - `go test -mod=mod -race ./...`：全包 PASS
  - `go test -mod=mod -tags=dbtest -count=1 ./server/internal/controlstore`：9/9 PASS（`3.359s`）
  - `go test -mod=mod -tags=cachetest -count=1 -v ./server/internal/cluster`：4/4 PASS（`1.045s`）
  - `go test -mod=mod -tags=sessiontest -count=1 -timeout 180s -v -run '^TestMultiInstance' ./server`：3/3 PASS（`5.582s`）
  - `ctest --test-dir client/build --output-on-failure`：97/97 PASS
  - `.\.agents\node_modules\.bin\openspec.cmd validate --all --strict`：17/17 PASS
- [x] 4.3 已汇总验证记录与脱敏实测指标，待开发者确认验收后归档提案。
