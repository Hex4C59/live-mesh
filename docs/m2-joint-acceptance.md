# M2 联合验收汇总（缓存、榜单、热点房间与单实例恢复）

**状态**：Verified（技术全量验证通过，待开发者确认 M2 联合验收并进入 M3）  
**汇总日期**：2026-12-24  
**覆盖范围**：M2.1 至 M2.6c 共 10 份已验收子提案（单进程 Go 后台 + Windows C++ 客户端 + PostgreSQL + Redis，模拟媒体适配器）

## 1. 子里程碑验收清单

| 阶段 | 提案与归档记录 | 验收日期 | 核心交付与正式规格 |
| --- | --- | --- | --- |
| M2.1 | [persist-room-profile](../openspec/changes/archive/2026-12-20-persist-room-profile/tasks.md) | 2026-12-20 | PostgreSQL 房间资料持久化、版本化离线改名与启动快照（[room-profile](../openspec/specs/room-profile/spec.md)） |
| M2.2 | [add-room-profile-query-cache](../openspec/changes/archive/2026-12-20-add-room-profile-query-cache/tasks.md) | 2026-12-20 | L1 + Redis L2 + PG 多级缓存、`singleflight` 回源合并、版本防回退与失效保护（[room-profile-query](../openspec/specs/room-profile-query/spec.md)） |
| M2.3a | [add-live-chat](../openspec/changes/archive/2026-12-20-add-live-chat/tasks.md) | 2026-12-20 | 资格快照解耦、按事件号去重限流、分批弹幕广播与慢连接隔离（[live-chat](../openspec/specs/live-chat/spec.md)） |
| M2.3b | [add-live-likes](../openspec/changes/archive/2026-12-20-add-live-likes/tasks.md) | 2026-12-20 | 独立点赞限流合批、本场总数校正、关播贡献结算与跨场隔离（[live-likes](../openspec/specs/live-likes/spec.md)） |
| M2.4a | [add-live-interaction-rank](../openspec/changes/archive/2026-12-20-add-live-interaction-rank/tasks.md) | 2026-12-20 | 弹幕 3 分 / 点赞 1 分独立批写 Redis ZSet、个人名次与 Top K 查询、故障差额核对（[live-interaction-rank](../openspec/specs/live-interaction-rank/spec.md)） |
| M2.4b | [add-live-heat-rank](../openspec/changes/archive/2026-12-20-add-live-heat-rank/tasks.md) | 2026-12-20 | 自然分钟左闭右开热度窗、场次热度 Top K 查询与独立对账（[live-heat-rank](../openspec/specs/live-heat-rank/spec.md)） |
| M2.5 | [protect-hot-rooms](../openspec/changes/archive/2026-12-20-protect-hot-rooms/tasks.md) | 2026-12-20 | 连接队列字节/等待上限、公共入口阶梯降级（查榜 → 点赞 → 弹幕）与自动恢复，核心开关播不受阻（[hot-room-protection](../openspec/specs/hot-room-protection/spec.md)） |
| M2.6a | [add-client-session-recovery](../openspec/changes/archive/2026-12-21-add-client-session-recovery/tasks.md) | 2026-12-21 | 恢复凭据轮换、`event_seq` 累计确认、有界补发与超窗快照恢复（[room-control-recovery](../openspec/specs/room-control-recovery/spec.md)、[websocket-session](../openspec/specs/websocket-session/spec.md)） |
| M2.6b | [persist-live-control-state](../openspec/changes/archive/2026-12-23-persist-live-control-state/tasks.md) | 2026-12-23 | 控制面 6 表原子持久化、乐观 `control_version`、`command_id` 幂等账本与 `COMMAND_RESULT` 核对（[live-control-persistence](../openspec/specs/live-control-persistence/spec.md)） |
| M2.6c | [recover-single-instance-restart](../openspec/changes/archive/2026-12-24-recover-single-instance-restart/tasks.md) | 2026-12-24 | 单实例强杀重启单事务收敛、不重发发布、未决撤权单次派发、互动与新榜单重绑（[single-instance-restart-recovery](../openspec/specs/single-instance-restart-recovery/spec.md)） |

## 2. M3 准入前提：三次真实进程强杀与重启演练证据

对应 [ARCHITECTURE.md](../ARCHITECTURE.md#持久化与恢复边界) 与 [ROADMAP.md](../ROADMAP.md#m2-联合验收与-m3-准入) 要求的三组强杀重启演练，已在 `TestSingleInstanceRestartRecoveryAC41AC71AC73AC74`、`TestProfileRestartAC18` 与 `TestRestartRecoveryLiveInteractionAndRankAC72` 中使用真实 Go 后台进程 + Windows 客户端 + PostgreSQL + Redis 复验通过：

1. **发布结果未返回时终止（`PREPARING` + `-mock-media hold-ready`）**：重启后保留 `L1` 处于 `PREPARING`，不触发重复 `Publish`，`op P1` 维持 `PENDING`，旧 `Resume` 凭据被拒（`REAUTH_REQUIRED`），主播重新进房可直接 `stop L1` 收敛至 `ENDED`。
2. **开播已提交时终止（`LIVE` + 活跃 `W1`/`Q1` + 互动与榜单）**：重启后无幽灵成员，崩溃前 `W1` 收敛为 `EXPIRED`、`Q1` 收敛为 `ENDED (DEPARTED)` 并推进席位版本，观众新进房自动获发 `W2`，`like_total` 从 0 重新计起，弹幕/点赞/`rank`/`hot` 均在新绑定上正常工作，关播后新开播推进至 `L2`/`P2`/`W3`。
3. **关播撤权未确认时终止（`ENDED` + `-mock-media hold-revoke`）**：确认 `S1` 已派发后强杀，重启后 `S1` 维持 `PENDING` 不盲目重发，且不阻塞主播立即开启 `L2`；后台日志无凭据、连接串或驱动诊断泄露。

## 3. 最新全量工程回归汇总（2026-12-24，提交 `f3a3a3f`）

| 检查项 | 命令 / 范围 | 结果 |
| --- | --- | --- |
| Go 构建与静态检查 | `go build -mod=mod -o ./out/livemesh.exe ./server`、`go vet -mod=mod ./server/...` | 通过 |
| Go 单元测试与竞态检测 | `go test -mod=mod -race -count=1 ./server/internal/{adapters,controlstore,gateway,interaction,ranking,room,roomquery,roomstore,signaling}` | 全部通过 |
| PostgreSQL 控制存储测试 | `go test -mod=mod -tags=dbtest -count=1 -v ./server/internal/controlstore` | 6/6 通过 |
| C++ 客户端单元测试 | `ctest --test-dir ./client/build --output-on-failure` | 97/97 通过 |
| 跨进程会话集成回归 | `go test -mod=mod -tags=sessiontest -count=1 -timeout 300s ./server` | 通过（126.282s） |
| 跨进程缓存与榜单回归 | `go test -mod=mod -tags="cachetest,sessiontest" -count=1 -timeout 300s ./server` | 通过（225.713s） |
| OpenSpec 严格校验与格式 | `openspec.cmd validate --all --strict`、`git diff --check` | 16/16 通过 |

## 4. 模拟边界与未验证项（显式留档）

- **单进程边界**：M2 仅验证单个 Go 后台进程与单预置房间 `1001`，尚未验证跨网关转发、多实例房间租约切换与旧持有者写隔离（归入 M3）。
- **模拟媒体边界**：所有发布、观看、连麦授权与撤权均由进程内模拟适配器（`adapters.Mock`）完成，未接入真实 StreamRelay / OBS / RTC 媒体流，未测量真实音视频首帧与带宽容量（归入独立媒体联调与 M4）。
- **身份与接入边界**：使用预置测试身份 A/B/C 与本机回环地址，未覆盖生产账号注册、JWT/OAuth 签发与公网 TLS 部署。

## 5. 结论

M2 全部 10 份子提案的技术验证、跨端回归与 M3 准入演练均已满足要求，具备进入 **M3（业务路由与故障恢复）** 的前置条件。
