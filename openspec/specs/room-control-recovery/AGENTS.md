# AGENTS.md (`openspec/specs/room-control-recovery/`)

本目录保存已验收的单进程客户端断线回房和公开状态恢复约定。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `AGENTS.md` | 文件 | 目录索引与能力边界 |
| [`spec.md`](spec.md) | 文件 | AC-23 至 AC-42，自动回房、公开事件补发、快照衔接与权限隔离 |

## 模块约束

- 恢复认证见[会话规格](../websocket-session/spec.md)。本能力仅在原后台进程仍存活时恢复连接。
