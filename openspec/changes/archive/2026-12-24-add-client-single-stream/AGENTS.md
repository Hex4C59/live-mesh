# AGENTS.md (`openspec/changes/add-client-single-stream/`)

本目录保存 Windows 客户端 C3（自研单路直播推拉流与音画同步）的 OpenSpec 变更提案、架构设计、实施任务与新增规格（AC-105～AC-112）。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `AGENTS.md` | 文件 | 目录索引与维护约定 |
| `.openspec.yaml` | 文件 | OpenSpec 变更元数据 |
| `proposal.md` | 文件 | C3 范围、边界、验收目标与非目标说明 |
| `design.md` | 文件 | `client/libs/streaming/` 编解码、RTMP/HTTP-FLV、A/V 同步与 StreamRelay 联调设计 |
| `tasks.md` | 文件 | 分步实施清单、TDD 计划与离线/真实 StreamRelay 双轨验收计划 |
| [`specs/`](specs/AGENTS.md) | 目录 | 新增 `client-single-stream` 规格增量（AC-105～AC-112） |

## 模块约束

- 编码前须由开发者确认本提案；技术验证通过后保留活动变更，待开发者正式验收后再执行归档。
