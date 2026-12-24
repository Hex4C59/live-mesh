# Technical Design: M4 可观测性、容量评估与性能调优

## 1. 架构总览

```mermaid
flowchart LR
    LG["loadgen (Go 压测工具)\nWS + Protobuf v1"] -->|WebSocket| GW1["LiveMesh Instance I1"]
    LG -->|WebSocket| GW2["LiveMesh Instance I2"]
    GW1 <-->|NATS + W3C traceparent| GW2
    GW1 --> PG["PostgreSQL"]
    GW1 --> RD["Redis"]
    GW1 -.->|Loopback /metrics /pprof| OBS["Prometheus / pprof / OTel"]
    GW2 -.->|Loopback /metrics /pprof| OBS
```

## 2. 可观测性设计（`server/internal/observability/`）

### 2.1 Prometheus 指标目录（低基数约束）

使用独立 `prometheus.NewRegistry()`（含 Go runtime / process collector），所有指标统一前缀 `livemesh_`：

| 指标名 | 类型 | 标签（严格低基数） | 含义 |
| :--- | :--- | :--- | :--- |
| `livemesh_ws_connections_active` | Gauge | `instance_id` | 当前活跃 WebSocket 连接数 |
| `livemesh_ws_bytes_sent_total` | Counter | `instance_id`, `channel` (`control`/`chat`/`like`/`other`) | 业务消息出口总字节数（用于核算出口带宽） |
| `livemesh_control_requests_total` | Counter | `instance_id`, `action`, `result` (`ok`/`rejected`/`error`/`timeout`) | 控制命令总数与结果分布 |
| `livemesh_control_duration_seconds` | Histogram | `instance_id`, `action` | 控制命令端到端处理耗时（桶：`1ms..5s`） |
| `livemesh_interaction_events_total` | Counter | `instance_id`, `kind` (`chat`/`like`), `result` (`accepted`/`rate_limited`/`degraded`/`dropped`) | 互动受理、限流、降级与丢弃计数 |
| `livemesh_degradation_level` | Gauge | `instance_id` | 当前热点房间降级档位（0..3） |
| `livemesh_degradation_transitions_total` | Counter | `instance_id`, `direction` (`up`/`down`) | 降级档位切换次数 |
| `livemesh_slow_consumer_disconnects_total` | Counter | `instance_id`, `reason` | 慢消费者断开计数 |
| `livemesh_cluster_owner_epoch` | Gauge | `instance_id` | 当前持有的房间租约代次（非 Owner 为 0） |
| `livemesh_cluster_lease_events_total` | Counter | `instance_id`, `event` (`acquired`/`renew_failed`/`fenced`/`takeover`/`reaped_gateway`) | 租约获取、续租失败、自裁与回收计数 |
| `livemesh_cluster_forward_duration_seconds` | Histogram | `instance_id`, `action`, `result` | NATS 跨网关命令转发耗时 |
| `livemesh_controlstore_tx_duration_seconds` | Histogram | `instance_id`, `op`, `result` | PostgreSQL 控制事务耗时 |

### 2.2 OpenTelemetry 追踪与日志关联

- **Tracer 装配**：
  - 默认（无 `-otel-endpoint` 且未开启追踪）使用零开销 Noop Tracer；
  - 支持 `-otel-mode=stdout|memory|otlp`（测试中使用 `memory` 导出器做内存 Span 断言；本地联调支持 `otlp` HTTP 导出器或 `stdout`）。
- **跨进程传播**：
  - 在 `cluster.CommandRequest`（NATS 转发信封）增加可选字段 `TraceParent string`（W3C `traceparent` 格式）。
  - 入口网关收到 `StartLive` / `StopLive` / `JoinRoom` 等关键控制命令时创建 Root Span（`gateway.handle_command`），经 NATS 转发时注入 `TraceParent`；Owner 实例提取父 Context 并依次创建 `room.actor_exec`、`controlstore.tx`、`media.adapter_call` 子 Span。
- **日志联动**：
  - 提供 `observability.LogFields(ctx)` 辅助函数：当 `ctx` 包含有效 SpanContext 时，在 `slog` 结构化日志中追加 `trace_id` 与 `span_id`，与现有 `request_id`、`command_id`、`instance_id`、`owner_epoch` 一并输出。
  - 实现“指标告警 → 对应 `trace_id` → 串联 WS 网关、NATS、Room Actor、ControlStore 与媒体适配器日志”的完整排障链路。

### 2.3 隔离诊断端口与 `pprof`

- 新增 `-metrics-listen`（默认 `""` 关闭；仅允许回环地址 `127.0.0.1:<port>`，拒绝非回环绑定）。
- 挂载独立 `http.ServeMux`：
  - `GET /metrics`：Prometheus exposition format
  - `GET /healthz`：JSON 健康状态（`instance_id`、`is_owner`、`owner_epoch`、`active_connections`）
  - `GET /debug/pprof/*`：标准 `net/http/pprof`（CPU、heap、allocs、goroutine、mutex、block）

### 2.4 Prometheus 告警规则（`deploy/observability/alerts.yml`）

定义 4 条核心 SLO 告警规则：
1. `LiveMeshHighControlErrorRate`：5 分钟内控制命令 `error` 占比 `> 1%`
2. `LiveMeshControlLatencyP99High`：控制命令 P99 耗时持续 2 分钟 `> 100ms`
3. `LiveMeshHotRoomDegradationSustained`：热点房间降级档位 `>= 2` 持续超过 3 分钟
4. `LiveMeshLeaseLossOrFailoverSpike`：5 分钟内出现租约 `renew_failed` 或 `fenced` 事件

## 3. 自研 Go 压测工具（`server/cmd/loadgen/`）

### 3.1 外部协议与多房间压测支持

- `loadgen` 仅依赖 `generated/go/client/v1`、`github.com/coder/websocket` 与 `google.golang.org/protobuf`，严格按真实二进制 WebSocket + Protobuf v1 协议运行。
- **压测专用服务端开关（仅回环生效、默认关闭）**：
  - `-loadtest-users N`（默认 `0`）：为 `V0001..V<N>` 注册确定性测试凭据，免除手工配置上千条环境变量。
  - `-extra-rooms M`（默认 `0`）：在内存预设 `1002..(1001+M)` 附加压测房间（使用独立内存控制状态或轻量路由），用于对比“多房间均匀流量”与“单热点房间 `1001`”。

### 3.2 六类压测场景

1. `step-connect`：阶梯建连与进房（如 50 → 100 → 200 → 400 并发连接），测量建连/进房 P50/P95/P99、限流触发点与内存增长曲线。
2. `uniform-vs-hot`：相同总连接数与互动速率下，对比 10 房间均匀分布 vs. 单热点房间 `1001` 的延迟、吞吐、降级量与出口带宽。
3. `interaction-burst`：在活动场次中发起突发弹幕/点赞流量，验证 `DegradationChanged` 正常逐档触发与恢复，同时伴随周期性控制探测（`Ping`/`GetRoom`/`StopLive`）确认控制面不失守。
4. `slow-consumer`：将指定比例（如 10%）的模拟观众设为慢读取（人为延迟 `Read`），验证慢连接被隔离/断开，且其余 90% 正常观众的广播 P99 不受拖累。
5. `reconnect-storm`：在稳态下同时断开一批观众连接并触发集中重连/`Resume`，验证网关入房/握手限速（`RATE_LIMITED` + 重试建议）与总恢复耗时。
6. `steady-fault`：双实例稳态负载下强杀 Owner 实例，验证接管耗时、事件缺口、错误峰与恢复后持续稳态。

### 3.3 指标采集与报告输出

- 实时采样客户端延迟直方图（HDR/排序精确分位 P50/P95/P99）、目标/实际吞吐、成功/超时/拒绝/降级计数、接收消息字节率（出口带宽），并每 1 秒采样 `loadgen` 自身 `runtime.MemStats`、Goroutine 数与进程 CPU 占用。
- 输出结构化 JSON 摘要与 Markdown 表格片段，直接汇总至 `docs/m4-capacity-report.md`。

## 4. 前置 SLO 预算与 `pprof` 单变量调优流程

### 4.1 压测前置 SLO 预算（压测前固定）

| 指标 | 预算上限 | 说明 |
| :--- | :--- | :--- |
| 控制命令成功率（非限流） | `>= 99.9%` | `Connect` / `JoinRoom` / `StartLive` / `StopLive` |
| 控制命令 P99 延迟 | `<= 100 ms` | 稳态及互动突发下均须满足 |
| 互动受理 P99 延迟 | `<= 200 ms` | 未触发降级拒绝前的正常受理回执 |
| 多实例 Owner 接管时间 | `<= 2.0 s` | 租约配置 `lease-ttl=1.2s` 下的故障注入实测 |
| 服务端进程内存（单实例） | `<= 512 MiB` | 持续稳态下无持续泄漏 |

### 4.2 单变量调优闭环

1. 在固定硬件与回环环境下跑通基线压测，找到首个触及 SLO 预算的负载档位并采集 `pprof`（CPU 30s、heap、allocs、mutex、block）。
2. 分析火焰图与热点函数，明确指出 **#1 瓶颈**（如广播路径重复 Protobuf 序列化、锁竞争、或写缓冲分配）。
3. **仅调整一项参数或热路径代码**，保留所有限流/降级规则与其余配置不变。
4. 按**完全相同的负载参数**复测，对比调优前后的 P50/P95/P99、吞吐、CPU/内存与首次失守档位，写入 `docs/m4-capacity-report.md`。
