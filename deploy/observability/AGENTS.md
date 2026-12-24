# AGENTS.md (`deploy/observability/`)

本目录保存 LiveMesh M4 可观测性告警规则配置。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `AGENTS.md` | 文件 | 目录索引与维护约定 |
| `alerts.yml` | 文件 | Prometheus SLO 告警规则（控制错误率、控制 P99、热点持续降级、租约失租/自裁） |

## 模块约束

- 告警规则表达式中引用的指标名与标签必须与 `server/internal/observability/` 保持严格一致，且受单元测试校验（`AC-89`）。
