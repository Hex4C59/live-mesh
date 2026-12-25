# AGENTS.md (`openspec/changes/archive/2026-12-25-add-real-media-authorization/`)

LiveMesh 对接 StreamRelay 访问控制的真实媒体授权、就绪确认、撤权与客户端凭据脱敏变更归档（AC-119～AC-130，2026-12-25 验收）。

## 归档说明

- 现行规格已同步至 `openspec/specs/real-media-authorization/`。
- 验证与双项目联调证据保留在 `tasks.md`（本地联调脚本 `test-results/real_media_auth_demo.py`）。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `.openspec.yaml` | 文件 | OpenSpec 变更元数据 |
| `proposal.md` | 文件 | 背景、范围、非目标、验收编号与实施状态（`AC-119`–`AC-130`） |
| `design.md` | 文件 | 适配器票据与就绪轮询、撤权粒度、客户端 access 透传与脱敏设计 |
| `tasks.md` | 文件 | TDD 实施任务、验证记录与 2026-12-25 双项目联调记录 |
| `specs/real-media-authorization/spec.md` | 文件 | 本次新增规格增量 |

## 模块约束

- 历史归档记录，后续行为调整需新建 OpenSpec 变更。
