# AGENTS.md (`openspec/changes/archive/2026-12-26-add-client-rtp-framing/`)

Windows 客户端 C4.1 RTP 分包与组帧变更归档（AC-142～AC-148，2026-12-26 验收）。

## 归档说明

- 现行规格已同步至 `openspec/specs/client-rtp-framing/`。
- 单元测试证据保留在 `tasks.md`（`client/tests/rtp_media_test.cpp`）。
- 本变更仅覆盖客户端协议库；与 StreamRelay 的真实 UDP 联调归 C4.2。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `AGENTS.md` | 文件 | 目录索引与维护约定 |
| `proposal.md` | 文件 | 背景、范围、非目标、已确认事项与验收编号 `AC-142`–`AC-148` |
| `design.md` | 文件 | 负载格式、打包/组帧状态机、接口与验证设计 |
| `tasks.md` | 文件 | 实施任务、验证记录与未验证项 |
| [`specs/`](specs/AGENTS.md) | 目录 | 本次新增的客户端 RTP 组帧规格增量，详见其内部 AGENTS.md |

## 模块约束

- 历史归档记录，后续行为调整需新建 OpenSpec 变更。
