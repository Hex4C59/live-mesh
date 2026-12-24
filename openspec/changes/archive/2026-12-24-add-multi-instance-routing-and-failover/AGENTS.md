# AGENTS.md (`openspec/changes/add-multi-instance-routing-and-failover/`)

M3 变更提案（Draft 待确认）：多实例业务路由、持久租约代次防脑裂与故障接管。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `.openspec.yaml` | 文件 | OpenSpec 变更元数据 |
| `AGENTS.md` | 文件 | 目录索引与维护约定 |
| `proposal.md` | 文件 | 变更动机、范围、能力清单与待确认边界 |
| `design.md` | 文件 | 租约代次 fencing、Redis 路由索引、NATS 转发与接管设计 |
| `tasks.md` | 文件 | TDD 实施步骤与多实例故障注入验证计划 |
| [`specs/`](specs/AGENTS.md) | 目录 | 新增与修订规格（`AC-75`～`AC-86` 及持久化增量） |

## 模块约束

- 编码前须由开发者明确确认本提案范围、场景编号与关键设计。
- 技术验证通过后保留活动变更，待开发者明确验收后再同步至 `openspec/specs/` 并归档。
