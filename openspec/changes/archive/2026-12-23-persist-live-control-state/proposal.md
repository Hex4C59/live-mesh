# Proposal

## Why

主播 A 输入 `start`，后台已受理，回复却在断线时丢失。[M2.6a](../../../../README.md#客户端断线恢复) 能让 A 回房，但 A 还不知道操作号，而[现有请求记录](../../../../server/internal/room/actor.go)会随旧连接清除。

## What Changes

**M2.6b · Draft 待确认**　2026-12-21 已确定跨会话按身份、房间和稳定命令号去重，以及控制库故障时先阻止新接入、落库后确认关播。以下是这两项选择的具体实现范围。

| 主播或观众遇到的情况 | 建议行为 |
| --- | --- |
| A 没收到开播回执 | 发送前窗口显示命令号。A 登录并回房后输入 `result <命令号>`，取回原场次、操作号和当前结果。查询不触发开播，重连不重发写命令 |
| 数据库明确回滚 | 普通写命令不产生新场次、占位、接入或模拟调用。若提交结果无法确定，提示先核对 |
| 仅资料查询阻塞 | 资料按原缓存规则处理。控制写入可用时开关播照常 |
| 控制库不可写，A 输入 `stop L1` | 立即在本机拦住新接入，显示关播待确认。后台保留本场关播意愿，恢复后核对并提交一次，才能公布结束。外部撤权单独核对 |
| 同库重启 | 已结束的 L1 不复用编号。查到仍在进行的场次或未决外部操作时，建议停止就绪并保留记录，接续工作留给 M2.6c |

- 将场次、版本、权限决定、麦位、媒体引用、请求结果及相关操作写入同一 PostgreSQL 事务。外部调用前先提交意图，结果不明时保留未决状态。
- **BREAKING** 开关播和麦位写命令增加稳定命令号。客户端、后台及测试对端同步升级。现有 `op`、`watch-status`、`mic-status` 继续按各自的编号查状态。
- **BREAKING** 区分资料读取失败和控制事务失败。停止用进程内计数分配可跨重启复用的场次号。旧房间资料需先执行一次显式初始化升级。

## Capabilities

### New Capabilities

- [`live-control-persistence`](specs/live-control-persistence/spec.md) 定义业务提交、命令核对、调用意图与恢复前的启动检查。

### Modified Capabilities

- [`live-lifecycle`](specs/live-lifecycle/spec.md) 持久场次号、重复开播与关播受理。
- [`media-authorization`](specs/media-authorization/spec.md) 观看准入、换发与事务失败。
- [`mic-seats`](specs/mic-seats/spec.md) 麦位审批提交与离房清理。
- [`room-profile`](specs/room-profile/spec.md) 启动资料与控制记录的重启边界。
- [`room-profile-query`](specs/room-profile-query/spec.md) 资料读取与控制写入的故障隔离。
- [`live-chat`](specs/live-chat/spec.md) 依赖故障下的弹幕和关播。
- [`live-interaction-rank`](specs/live-interaction-rank/spec.md) 个人榜跨进程场次隔离。
- [`live-heat-rank`](specs/live-heat-rank/spec.md) 热度榜跨进程场次隔离。
- [`room-control-recovery`](specs/room-control-recovery/spec.md) 重启时会话与业务记录的边界。

## Impact

影响 [Go 房间与网关](../../../../server/AGENTS.md)、[PostgreSQL 初始化](../../../../server/internal/roomstore/store.go)、[共享协议](../../../../shared/protobuf/client/v1/signaling.proto)、生成类型、Windows 交互窗口和测试。沿用 PostgreSQL 与模拟媒体。Redis 仍只服务缓存和榜单。公开事件历史、在线成员、心跳、弹幕正文、点赞流水与私有接入值不进入控制事务。

**待集中确认**　建议每笔在线控制请求从接收到回复决定共用 2 秒预算，已提交命令在同一库中保留，暂不自动删除。请一并审查上表的重启限制、查询入口、[故障行为](specs/live-control-persistence/spec.md)和[技术设计](design.md)。[任务清单](tasks.md)把 43 个验收场景分到 23 项任务。范围不含重启续播、跨实例接管、自动重试外部调用或真实媒体联调。
