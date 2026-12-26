# AGENTS.md (`openspec/changes/archive/2026-12-26-add-host-rtc-subscription-access/`)

主播 RTC 订阅凭据交付与隔离变更归档（C4.2 前置，AC-149～AC-153，2026-12-26 验收）。

## 归档说明

- 现行规格已同步至 `openspec/specs/rtc-subscription-access/`，并修订 `openspec/specs/streamrelay-rtc-mic/`（`AC-132`、`AC-135`）与 `openspec/specs/mic-seats/`（`AC-12`）。
- 验证证据保留在 `tasks.md`；真实 StreamRelay 联调记录见 `tasks.md` 的「双项目联调」。
- 本变更仅覆盖凭据和会话信令；Windows 双端 RTC 音视频收发与资源释放归 C4.2。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `AGENTS.md` | 文件 | 目录索引与归档说明 |
| `proposal.md` | 文件 | 背景、范围、非目标、已确认事项与验收编号 `AC-149`–`AC-153` |
| `design.md` | 文件 | 一人一票、协议字段、房间私发、客户端校验与释放设计 |
| `tasks.md` | 文件 | 实施任务、验证记录与未验证项 |
| [`specs/`](specs/AGENTS.md) | 目录 | 新增主播订阅能力（`AC-149`–`AC-153`）及 `AC-12`、`AC-132`、`AC-135` 规格增量，详见其内部 AGENTS.md |

## 模块约束

- 历史归档记录，后续行为调整需新建 OpenSpec 变更。
