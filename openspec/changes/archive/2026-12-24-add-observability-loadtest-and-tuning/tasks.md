# Implementation Tasks (M4: 可观测性、容量评估与性能调优)

> 状态：已实现、完成基准压测与 `pprof` 单变量调优复测并产出容量报告，待开发者最终验收。

## 1. 可观测性基础设施（Prometheus + OpenTelemetry + 告警 + pprof）（TDD）

- [x] 1.1 在 `go.mod` 引入 Prometheus（`client_golang v1.25.0`）与 OpenTelemetry（`otel v1.48.0`、`sdk v1.48.0`、`otlptracehttp v1.48.0`）依赖并完成 `go mod tidy`。
- [x] 1.2 新建 `server/internal/observability/`（含 `AGENTS.md`），单元测试全部通过（`0.169s`）：
  - `TestMetricsExpositionAndLowCardinalityAC87`：PASS
  - `TestTracingPropagationAndLogCorrelationAC88`：PASS
  - `TestPrometheusAlertRulesAC89`：PASS
  - `TestAdminLoopbackBoundaryAndPprofAC90`：PASS
- [x] 1.3 在 `gateway`、`cluster` 与 `server/main.go` 接入 Prometheus 指标埋点、W3C `traceparent` 跨 NATS 传播、日志 `trace_id`/`span_id` 关联与仅限回环的 `-metrics-listen` 诊断端口。
- [x] 1.4 编写 `deploy/observability/alerts.yml`（含 `AGENTS.md`）并通过规则解析与指标存在性单测（`AC-89`）。
- [x] 1.5 在真实双实例测试 `TestM4ObservabilityAndLoadBenchmarkAC87toAC95` 中验证 `/healthz`、`/metrics` 脱敏与故障切换后状态同步。

## 2. 自研 Go 压测工具（`server/cmd/loadgen/`）（TDD）

- [x] 2.1 在 `server/main.go` 与 `gateway/server.go` 接入仅回环生效的 `-loadtest-users` 参数（默认 0 关闭），保持 M1–M3 100% 兼容。
- [x] 2.2 新建 `server/cmd/loadgen/`（含 `AGENTS.md`），实现基于外部二进制 WebSocket + Protobuf v1 协议的压测引擎、延迟分位统计、出口带宽与压测机自身资源采样（`TestLatencyPercentilesAndSLOBudgetAC91AC96` PASS）。
- [x] 2.3 实现并实测 `step-connect`、`interaction-burst`、`slow-consumer`、`reconnect-storm`、`steady-fault` 全场景（`AC-91`–`AC-94`）。

## 3. 固定环境基准压测、`pprof` 单变量调优与容量报告

- [x] 3.1 执行固定环境基准压测与 5s `pprof` CPU/Heap 剖析，定位 Top 1 内存分配热点 `proto.MarshalOptions.marshal`（`3,073.23 kB`，占 `12.75%`）。
- [x] 3.2 实施单变量优化（`gateway/outbox.go` 每连接写入协程复用 `marshalBuf` + `MarshalAppend`），按原负载复测：总 `alloc_space` 下降 **24.8%**（`24,105.47 kB -> 18,122.69 kB`）、5s CPU 采样下降 **43.3%**（`300ms -> 170ms`）、`step-connect` P99 下降 **8.7%**（`4.14ms -> 3.78ms`），`proto.Marshal` 跌出 Top 12（`AC-95`）。
- [x] 3.3 编写《M4 容量评估与单变量性能调优报告》（`docs/m4-capacity-report.md`）并索引至 `docs/AGENTS.md`（`AC-96`）。

## 4. 全量回归与验收

- [x] 4.1 全量回归验证通过：
  - `go test -mod=mod -race ./...`：全包 PASS（`gateway` `6.627s`）
  - `go test -mod=mod -tags=sessiontest -count=1 -timeout 180s -v -run '^TestM4ObservabilityAndLoadBenchmarkAC87toAC95$' ./server`：PASS（`21.68s`）
  - `ctest --test-dir client/build --output-on-failure`：97/97 PASS
  - `.\.agents\node_modules\.bin\openspec.cmd validate --all --strict`：18/18 PASS
- [x] 4.2 已汇总完整验证记录与容量报告，待开发者确认验收后归档提案。
