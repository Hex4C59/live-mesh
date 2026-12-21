# AGENTS.md (`openspec/changes/archive/2026-12-21-add-client-session-recovery/`)

本目录管理 M2.6a 客户端断线恢复提案，限定后台进程持续运行。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `AGENTS.md` | 文件 | 目录索引与职责 |
| [`.openspec.yaml`](.openspec.yaml) | 文件 | 变更日期与工作流 |
| [`proposal.md`](proposal.md) | 文件 | 客户端断线恢复的目标、已确认方案和范围边界 |
| [`specs/`](specs/AGENTS.md) | 目录 | 恢复行为与会话契约增量，详见其内部 AGENTS.md |
| [`design.md`](design.md) | 文件 | 认证接管、事件顺序、恢复协议、窗口边界与迁移验证 |
| [`tasks.md`](tasks.md) | 文件 | 分阶段 TDD 任务、双端回归、证据与归档条件 |
