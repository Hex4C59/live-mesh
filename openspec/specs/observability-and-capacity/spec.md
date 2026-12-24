# observability-and-capacity Specification

## Purpose

定义 LiveMesh M4 统一可观测性（低基数 Prometheus 指标、OpenTelemetry 跨进程追踪、告警规则与隔离诊断端口 pprof）、外部协议自研 Go 压测工具，以及前置 SLO 预算、pprof 单变量调优与固定环境容量评估报告的现行规范（AC-87～AC-96）。

## Requirements

### Requirement: 统一可观测性指标、链路追踪与告警验证

Go 业务后台 SHALL 提供独立的 Prometheus 指标注册表、OpenTelemetry 分布式追踪以及可离线校验的告警规则。一次关键控制操作（如 `StartLive` 及跨网关转发）SHALL 能从 Prometheus 指标定位到 Trace，再按 `trace_id`/`span_id` 与既有 `request_id`/`command_id`/`instance_id`/`owner_epoch` 关联至网关、房间 Actor、持久化存储与媒体适配器日志。所有指标标签、Trace 属性与日志 MUST 严格遵守低基数与脱敏约束，严禁包含用户凭据、完整会话号、连接串或私有媒体接入值。

#### Scenario: AC-87 Prometheus 低基数指标暴露与脱敏约束

- **GIVEN** 服务端通过 `-metrics-listen 127.0.0.1:<port>` 启动并处理连接、开关播、互动与租约事件
- **WHEN** 抓取 `/metrics` 输出的 Prometheus 文本指标
- **THEN** 输出包含活跃连接数、业务消息出口字节数、控制命令计数与耗时直方图、互动受理/限流/降级/丢弃计数、降级档位、慢消费者断开数及集群租约/转发指标；且所有指标标签中不包含 `user_id`、`session_id`、登录凭据、数据库/Redis/NATS 连接串或私有媒体接入值

#### Scenario: AC-88 端到端 OpenTelemetry 追踪与日志关联

- **GIVEN** 多实例或单实例服务端启用 OpenTelemetry 追踪导出器（如测试内存导出器或 OTLP）
- **WHEN** 客户端发起一次 `StartLive`（含非 Owner 网关经 NATS 转发至 Owner 的场景）
- **THEN** 导出的 Trace 包含同一 `trace_id` 下的父子 Span 链路（`gateway` → `nats/cluster` → `room` → `controlstore` / `adapter`），且对应环节的结构化 JSON 日志均包含一致的 `trace_id`、`span_id`、`request_id`、`command_id` 与 `owner_epoch`

#### Scenario: AC-89 Prometheus 告警规则与触发条件验证

- **GIVEN** 仓库维护 `deploy/observability/alerts.yml` 告警规则文件
- **WHEN** 对告警规则执行语法解析与模拟指标评估单测
- **THEN** 规则完整覆盖高控制错误率、控制 P99 超预算、热点房间持续降级与房间租约丢失/自裁四类故障场景，PromQL 表达式合法且在模拟故障指标下准确触发

#### Scenario: AC-90 隔离诊断端口与 pprof 剖析安全边界

- **GIVEN** 服务端配置 `-metrics-listen` 参数
- **WHEN** 分别传入回环地址与非回环地址（或留空默认启动）
- **THEN** 留空时不开启诊断端口且不影响既有单/多实例行为；传入非回环地址时启动直接拒绝；传入回环地址时仅在独立诊断端口提供 `/metrics`、`/healthz` 与 `/debug/pprof/*`，不占用业务 WebSocket 端口

### Requirement: 外部协议自研 Go 压测工具与多场景验证

项目 SHALL 提供自研 Go 压测工具（`server/cmd/loadgen/`），仅通过外部二进制 WebSocket + Protobuf v1 协议向网关施压，不得绕过网络协议直接调用内部房间包。压测工具 SHALL 在施压期间同步记录自身资源占用，保留服务端全部限流与降级保护机制，支持对比多房间均匀流量与单热点房间，并覆盖阶梯建连、互动突发、慢消费者、重连风暴、持续稳态与故障注入场景。

#### Scenario: AC-91 外部协议压测与压测机自身资源采集

- **GIVEN** 服务端在回环环境启动，压测工具仅通过二进制 WebSocket + Protobuf v1 协议建立连接并发送业务信令
- **WHEN** 运行任意压测场景并导出结果摘要
- **THEN** 输出包含目标吞吐与实际吞吐、并发连接数、P50/P95/P99 延迟、超时与拒绝率、降级计数、业务消息出口带宽以及压测机自身的 CPU、内存与 Goroutine 采样曲线

#### Scenario: AC-92 阶梯建连与多房间均匀/单热点对比压测

- **GIVEN** 先行约定了成功率、P99 延迟、恢复时间与内存预算
- **WHEN** 按阶梯逐级提升并发连接数，并在相同总流量下分别运行“多房间均匀分布”与“单热点房间”压测
- **THEN** 保留入房限速与热点保护触发点，准确输出各档位的延迟、吞吐、拒绝率、出口带宽对比及首次失守预算的指标

#### Scenario: AC-93 互动突发、慢消费者隔离与重连风暴压测

- **GIVEN** 房间处于活动直播状态且存在在线观众
- **WHEN** 依次执行互动突发、混合慢消费者读取延迟与批量断线重连风暴三类压测
- **THEN** 互动突发按设计触发 `DegradationChanged` 且关键控制探测仍在预算内；慢消费者被独立隔离或断开而不拖累正常观众 P99；重连风暴触发限流建议并在可测时间内完成快照/补发恢复

#### Scenario: AC-94 持续稳态与多实例故障注入压测

- **GIVEN** 至少两个 LiveMesh 实例在稳态业务负载下运行
- **WHEN** 在持续稳态期间强制终止当前房间 Owner 实例
- **THEN** 压测工具与服务端日志完整记录接管耗时、期间错误峰、事件缺口与接管后的稳态恢复情况，且无重复活动场次

### Requirement: 基于 pprof 的单变量性能调优与固定环境容量报告

项目 SHALL 基于固定环境下的基准压测与 `pprof` 剖析结果定位首个真实性能瓶颈，仅调整一项参数或热路径实现并按完全相同的负载参数复测对比，最终产出包含完整软硬件环境、实测数据与首次失守指标的容量评估报告。

#### Scenario: AC-95 pprof 单变量瓶颈定位与同负载复测对比

- **GIVEN** 基准压测已识别出首个触及或接近 SLO 预算的瓶颈点，并采集了 CPU、Heap、Mutex 与 Block `pprof` 剖析文件
- **WHEN** 针对定位出的首个瓶颈仅调整一项参数或热路径代码，并按原负载配置复测
- **THEN** 报告中清晰给出瓶颈证据、单变量变更内容以及调优前后在同一负载下的吞吐、P50/P95/P99、资源占用与首次失守指标对比

#### Scenario: AC-96 固定环境容量评估报告与零虚标基线

- **GIVEN** 全场景压测与单变量调优复测已完成
- **WHEN** 审阅生成的 `docs/m4-capacity-report.md`
- **THEN** 报告完整记录 Git 版本、机器规格、网络条件、房间分布、预热与持续时长、目标与实际吞吐、并发连接、P50/P95/P99、超时与拒绝率、降级量、资源曲线与恢复时间，分别给出满足预算的最高持续连接数、互动吞吐与业务消息出口带宽，并明确列出首次失守指标；无任何缺乏实测支撑的并发宣称
