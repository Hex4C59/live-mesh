# AGENTS.md (`openspec/changes/archive/2026-12-19-add-live-lifecycle/`)

本目录保存已归档的 M1.3 开播与关播提案、设计和验收记录。开发者于 2026-12-19 验收本机模拟范围，见[正式规格](../../../specs/live-lifecycle/spec.md)。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `AGENTS.md` | 文件 | 目录索引与评审状态 |
| `.openspec.yaml` | 文件 | 创建日期和工作流 |
| [`proposal.md`](proposal.md) | 文件 | 目标、已确认的业务选择、双窗口演示和已确认范围 |
| [`specs/`](specs/AGENTS.md) | 目录 | 开播与关播的验收场景，详见其内部 AGENTS.md |
| [`design.md`](design.md) | 文件 | 场次与操作状态、模拟接口、信封字段和客户端处理 |
| [`tasks.md`](tasks.md) | 文件 | 按场景划分的 TDD 任务、验证证据与人工验收边界 |

## 模块约束

- 后续行为调整通过新变更提出。仅使用本地模拟适配器验证业务，真实媒体互通另行验收。
