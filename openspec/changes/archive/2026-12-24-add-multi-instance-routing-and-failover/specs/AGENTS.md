# AGENTS.md (`openspec/changes/add-multi-instance-routing-and-failover/specs/`)

本目录包含 M3 变更提案的新增规格与既有规格增量。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `AGENTS.md` | 文件 | 目录索引与维护约定 |
| [`multi-instance-routing/`](multi-instance-routing/AGENTS.md) | 目录 | 新增能力：多实例路由、持久租约代次防脑裂与故障接管（`AC-75`～`AC-86`） |
| [`live-control-persistence/`](live-control-persistence/AGENTS.md) | 目录 | 修订增量：Schema v3 租约列升级与 `owner_epoch` 条件写 Fencing（`AC-44`、`AC-53`） |

## 模块约束

- 所有编号场景须保持连续、唯一且可通过 `openspec.cmd validate --all --strict` 校验。
