# AGENTS.md (`server/internal/observability/`)

本目录实现 LiveMesh M4 统一可观测性基础设施：Prometheus 指标注册表、OpenTelemetry 分布式追踪与 W3C `traceparent` 跨进程传播、`slog` 日志追踪关联以及仅限回环的诊断 HTTP 服务（`/metrics`、`/healthz`、`/debug/pprof/*`）。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `AGENTS.md` | 文件 | 目录索引与维护约定 |
| `metrics.go` | 文件 | 独立 Prometheus Registry 与 `livemesh_*` 低基数业务/集群/控制存储指标 |
| `tracing.go` | 文件 | OpenTelemetry TracerProvider 装配、W3C `traceparent` 注入/提取与 `slog` 关联字段辅助函数 |
| `admin.go` | 文件 | 仅限回环地址的诊断 HTTP 处理器与监听器（`/metrics`、`/healthz`、`/debug/pprof/*`） |
| `observability_test.go` | 文件 | 覆盖 `AC-87`（指标脱敏）、`AC-88`（链路与日志关联）、`AC-89`（告警规则校验）与 `AC-90`（回环安全边界与 pprof）的单元测试 |

## 模块约束

- 严禁在 Prometheus 指标标签、Trace Span 属性或诊断响应中写入 `user_id`、`session_id`、登录凭据、连接串或私有媒体接入值。
- 诊断监听地址必须严格限制为回环地址（`127.0.0.1` / `::1` / `localhost`），默认不开启。
