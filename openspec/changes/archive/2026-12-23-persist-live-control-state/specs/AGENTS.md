# AGENTS.md (`openspec/changes/archive/2026-12-23-persist-live-control-state/specs/`)

本目录保存 M2.6b 的规格增量。原场景沿用既有编号，新增场景从 AC-43 起。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `AGENTS.md` | 文件 | 目录索引与职责 |
| [`live-control-persistence/`](live-control-persistence/AGENTS.md) | 目录 | 定义业务提交、命令核对、调用意图与恢复前的启动检查，详见其内部 AGENTS.md |
| [`live-lifecycle/`](live-lifecycle/AGENTS.md) | 目录 | 持久场次号、重复开播与关播受理，详见其内部 AGENTS.md |
| [`media-authorization/`](media-authorization/AGENTS.md) | 目录 | 观看准入、换发与事务失败，详见其内部 AGENTS.md |
| [`mic-seats/`](mic-seats/AGENTS.md) | 目录 | 麦位审批提交与离房清理，详见其内部 AGENTS.md |
| [`room-profile/`](room-profile/AGENTS.md) | 目录 | 启动资料与控制记录的重启边界，详见其内部 AGENTS.md |
| [`room-profile-query/`](room-profile-query/AGENTS.md) | 目录 | 资料读取与控制写入的故障隔离，详见其内部 AGENTS.md |
| [`live-chat/`](live-chat/AGENTS.md) | 目录 | 依赖故障下的弹幕和关播，详见其内部 AGENTS.md |
| [`live-interaction-rank/`](live-interaction-rank/AGENTS.md) | 目录 | 个人榜跨进程场次隔离，详见其内部 AGENTS.md |
| [`live-heat-rank/`](live-heat-rank/AGENTS.md) | 目录 | 热度榜跨进程场次隔离，详见其内部 AGENTS.md |
| [`room-control-recovery/`](room-control-recovery/AGENTS.md) | 目录 | 重启时会话与业务记录的边界，详见其内部 AGENTS.md |
