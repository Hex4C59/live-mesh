# Change Proposal: M4 可观测性、容量评估与性能调优 (`add-observability-loadtest-and-tuning`)

## 1. 背景与目标

M1–M3 已完成 LiveMesh 单机业务闭环、缓存与热点保护、控制状态持久化、单实例重启恢复与多实例业务路由/故障接管。当前系统已有基础结构化 JSON 日志（`slog`）与连接/入口摘要日志，但尚未具备：

1. **统一可观测性闭环**：缺少 Prometheus 指标暴露、OpenTelemetry 跨进程分布式追踪（跨 WS 网关 → NATS → Room Actor → ControlStore / 媒体适配器）以及可验证的告警规则，无法从告警指标直接定位到 Trace 与对应结构化日志。
2. **协议级自研压测能力**：缺少通过真实外部 WebSocket + Protobuf v1 协议运行的 Go 压测工具，无法在固定环境下量化系统在多房间均匀流量与单热点房间下的真实吞吐、P50/P95/P99、降级触发点、故障恢复时间与消息出口带宽。
3. **证据驱动的性能调优**：缺少基于 `pprof`（CPU / Heap / Mutex / Block）定位首个真实瓶颈、单变量调整参数或热路径并按原负载复测的容量评估报告。

本提案交付 M4 全部能力：
- 整合 Prometheus 指标、OpenTelemetry Trace、结构化日志关联与告警规则，并通过隔离的回环诊断端口提供 `/metrics`、`/healthz` 与 `/debug/pprof/*`。
- 交付自研 Go 压测工具（`server/cmd/loadgen/`），覆盖阶梯建连、多房间均匀 vs. 单热点对比、互动突发、慢消费者、重连风暴、持续稳态与故障注入六类场景，同步采集压测机自身资源。
- 先约定 SLO 预算，再逐级加压与 `pprof` 单变量调优，产出固定环境下的《M4 容量评估与调优报告》（`docs/m4-capacity-report.md`）。

## 2. 范围边界（In Scope / Out of Scope）

### In Scope
- **可观测性基础设施（`server/internal/observability/`）**：
  - Prometheus 指标注册表（独立 `prometheus.NewRegistry()`，避免全局污染与高基数标签泄露）与 HTTP `/metrics`、`/healthz`、`/debug/pprof/*` 诊断服务（仅回环监听，通过 `-metrics-listen` 显式开启，默认关闭）。
  - OpenTelemetry Tracing（`go.opentelemetry.io/otel` + `sdk/trace` + W3C `TraceContext` 跨 NATS 传播），在 `slog` 日志中自动关联 `trace_id`、`span_id` 及已有 `request_id`、`command_id`、`instance_id`、`owner_epoch`。
  - Prometheus 告警规则文件（`deploy/observability/alerts.yml`）及规则表达式/阈值单测。
- **自研 Go 压测工具（`server/cmd/loadgen/`）**：
  - 仅通过外部二进制 WebSocket + Protobuf v1 协议连接网关，不绕过网络栈调用内部房间包。
  - 为服务端增加仅限回环压测使用的可选参数（`-loadtest-users N`、`-extra-rooms M`，默认 `0` 关闭，不影响既有 M1–M3 行为），支持多房间均匀分布与单热点房间对比。
  - 采集目标/实际吞吐、并发连接数、P50/P95/P99 延迟、超时与拒绝率、降级计数、业务消息出口带宽、故障恢复时间以及压测机自身 CPU/内存/协程数。
- **固定环境压测、`pprof` 单变量调优与容量报告（`docs/m4-capacity-report.md`）**：
  - 明确前置 SLO 预算并逐级加压，记录首次失守指标。
  - 针对 `pprof` 定位的首个瓶颈仅调整一项参数或热路径实现，按原负载复测并对比前后数据。

### Out of Scope
- 外部真实媒体服务器（StreamRelay）推拉流压测与真实音视频首帧测试（按 `ROADMAP.md` 归属独立媒体联调工作线）。
- 生产级 Prometheus / Grafana / Jaeger 容器编排部署与公网 TLS 认证（本提案提供标准 `/metrics`、OTLP 导出接口与 `alerts.yml` 规则文件，在本地可控环境完成端到端闭环验证）。
- 修改客户端外部 Protobuf v1 信令协议字段（压测与可观测性完全兼容既有 v1 协议，Windows C++ 客户端无需协议破坏性变更）。

## 3. 核心不变量与安全约束

1. **低基数与零敏感泄露**：Prometheus 指标标签严禁包含 `user_id`、`session_id`、`request_id`、`command_id`、凭据、连接串或私有媒体接入值；Trace Span 属性与结构化日志同样遵守严格脱敏边界。
2. **默认零侵入**：未启用 `-metrics-listen`、`-otel-endpoint`、`-loadtest-users`、`-extra-rooms` 时，单实例与 M3 多实例行为与历史回归 100% 保持兼容。
3. **保留限流与降级保护**：压测过程中严禁为了“刷高数字”临时关闭入房限速、互动限流、热点降级或慢连接保护；必须如实记录各档降级触发点与拒绝量。
4. **实测为准，禁止虚标**：无实测数据前不宣称支持特定并发规模；报告中必须同时给出满足预算的最高持续指标与首次失守指标。

## 4. 变更影响评估

- **Go 依赖（`go.mod`）**：新增 `github.com/prometheus/client_golang`、`go.opentelemetry.io/otel`、`go.opentelemetry.io/otel/sdk`、`go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp`（及最小子包）。
- **服务端包**：新增 `server/internal/observability/`、`server/cmd/loadgen/`；微调 `server/internal/{gateway,room,cluster,controlstore,interaction}` 埋点与 `server/main.go` 诊断端口/压测模式装配。
- **运维配置与文档**：新增 `deploy/observability/alerts.yml`、`docs/m4-capacity-report.md`。
- **客户端**：无破坏性变更，保留 CTest 97/97 全量回归。
