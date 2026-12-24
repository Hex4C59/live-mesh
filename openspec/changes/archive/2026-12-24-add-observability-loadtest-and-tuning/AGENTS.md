# AGENTS.md (`openspec/changes/add-observability-loadtest-and-tuning/`)

本目录保存 M4（可观测性、容量评估与性能调优）变更提案、架构设计、规格增量与实施任务清单。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `AGENTS.md` | 文件 | 目录索引与维护约定 |
| `.openspec.yaml` | 文件 | OpenSpec 变更元数据 |
| `proposal.md` | 文件 | M4 变更背景、范围边界、不变量与影响评估 |
| `design.md` | 文件 | Prometheus / OpenTelemetry / 告警、自研压测工具与 `pprof` 单变量调优设计 |
| `tasks.md` | 文件 | 分阶段实施、压测与验收任务清单 |
| [`specs/`](specs/AGENTS.md) | 目录 | M4 新增能力规格增量（`AC-87`–`AC-96`） |

## 模块约束

- 本提案为 Draft，须待开发者确认后按 TDD 与固定预算压测流程实施；验收通过前不得修改 `openspec/specs/`。
