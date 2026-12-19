# AGENTS.md (`openspec/specs/room-membership/`)

本目录保存开发者已验收的本机房间与成员管理规格。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `AGENTS.md` | 文件 | 目录索引与能力边界 |
| [`spec.md`](spec.md) | 文件 | 准入、角色、可选观众 C、名单同步、离房与会话清理的 7 项要求和 21 个场景 |

## 模块约束

- 成员资格依赖[已认证会话](../websocket-session/spec.md)。登录、进房与开播分别处理。
