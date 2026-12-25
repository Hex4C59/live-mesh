# AGENTS.md (`openspec/changes/archive/2026-12-26-retry-failed-media-revocations/`)

LiveMesh 适配器失败票据撤权记录与重试变更归档（AC-133 修订，AC-136～AC-141，2026-12-26 验收）。

## 归档说明

- 现行规格已同步至 `openspec/specs/real-media-authorization/` 与 `openspec/specs/streamrelay-rtc-mic/`。
- 单元与双项目真实进程联调证据保留在 `tasks.md`（`rtc_it` 标签 `server/acceptance/media/rtc_revoke_retry_it_test.go`）。
- 对端 StreamRelay 归档：`openspec/changes/archive/2026-12-26-harden-rtc-session-reliability/`。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `AGENTS.md` | 文件 | 目录索引与维护约定 |
| `proposal.md` | 文件 | 背景、范围、非目标、已确认事项与验收编号 `AC-133`、`AC-136`–`AC-141` |
| `design.md` | 文件 | 批量尝试、待重试表、定时调度与隔离设计 |
| `tasks.md` | 文件 | 实施任务、验证记录与未验证项 |
| `specs/real-media-authorization/spec.md` | 文件 | 真实撤权批量尝试与失败票据重试规格增量 |
| `specs/streamrelay-rtc-mic/spec.md` | 文件 | RTC 麦位撤权结果规格增量 |

## 模块约束

- 历史归档记录，后续行为调整需新建 OpenSpec 变更。
