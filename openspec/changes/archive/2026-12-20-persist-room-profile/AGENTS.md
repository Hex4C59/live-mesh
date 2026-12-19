# AGENTS.md (`openspec/changes/archive/2026-12-20-persist-room-profile/`)

本目录归档 M2.1 已验收的房间资料持久化变更。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `AGENTS.md` | 文件 | 目录索引与维护约定 |
| `.openspec.yaml` | 文件 | 变更日期与工作流 |
| [`proposal.md`](proposal.md) | 文件 | 已选方向、目标、影响和确认范围 |
| [`specs/`](specs/AGENTS.md) | 目录 | 三份规格增量与验收场景，详见其内部 AGENTS.md |
| [`design.md`](design.md) | 文件 | 离线命令、版本冲突、启动装配、存储故障与迁移 |
| [`tasks.md`](tasks.md) | 文件 | 按验收编号记录 TDD、双端重启演示与工程回归结果 |

## 模块约束

- 先读提案和场景，再核对设计及验证计划。只保留房间资料，重启后的业务状态恢复另行验收。
