# AGENTS.md (`openspec/changes/recover-single-instance-restart/`)

本目录保存 M2.6c「单实例重启恢复」的 OpenSpec 变更提案、规格增量、技术设计与任务清单。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `AGENTS.md` | 文件 | 目录索引与维护约定 |
| `.openspec.yaml` | 文件 | OpenSpec 变更元数据 |
| `proposal.md` | 文件 | M2.6c 变更范围、能力清单与待确认事项 |
| `design.md` | 文件 | 启动恢复状态机、失效授权与麦位核对、模拟器衔接及故障边界设计 |
| `tasks.md` | 文件 | 按验收编号拆分的 TDD 实施与验证任务清单 |
| [`specs/`](specs/AGENTS.md) | 目录 | 本次新增与修订的规格增量，详见其内部 AGENTS.md |

## 模块约束

- 编码前须经开发者确认本提案范围、验收场景与关键设计。
- 仅在开发者明确验收后，才将 `specs/` 同步至 `openspec/specs/` 并归档本目录。
