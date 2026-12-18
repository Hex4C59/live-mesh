# Proposal

## Why

[路线图 M0](../../../../ROADMAP.md) 要求在接入 WebSocket 前证明 Go 后台和 Windows MinGW C++ 客户端可以互读业务信令。提案时工程只有启动骨架和 RTP 包头测试，两端还没有共同的业务消息定义。

## What Changes

- **已选样例**　C++ 写出 `JoinRoom`，Go 读取后按原请求生成 `Joined`，C++ 读取并核对请求 ID、房间 ID 和中文文本。整条链路离线运行。
- **验收范围**　两端实际交换本次生成的 Protobuf 二进制数据。覆盖合法未知字段、未知版本、截断消息和不完整信封，明确拒绝时可观察的错误类别。
- **非目标**　本次不实现进房、鉴权、成员状态、网络收发或媒体接入。测试响应由固定数据生成，不代表业务成功。两个启动入口保持现状。
- **已确认实施**　2026-12-18 开发者确认本提案、[v1 字段表与工具链方案](design.md)、[AC-01 至 AC-08](specs/signaling/spec.md)和 [TDD 任务](tasks.md)。交付后另行验收。

## Capabilities

### New Capabilities

- `signaling`: 定义客户端与 Go 后台间的业务信封、进房请求与响应的二进制互读及兼容性规则。

### Modified Capabilities

## Impact

- 计划在仓库内共享一份 `.proto`，为 Go 增加生成类型与运行库，为客户端增加独立信令库、构建时生成与 GoogleTest 覆盖。跨语言测试单独运行，保留两端独立构建能力。
- 这是第一份业务信令规格，无已发布格式要迁移。现有 RTP 库和外部媒体服务接口保持不变。
