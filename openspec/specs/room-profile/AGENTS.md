# AGENTS.md (`openspec/specs/room-profile/`)

本目录保存已验收的 PostgreSQL 房间资料规格。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `AGENTS.md` | 文件 | 目录索引与维护约定 |
| [`spec.md`](spec.md) | 文件 | 显式初始化和查询、离线改名、启动检查与重启边界，共 4 项要求和 13 个场景 |

## 模块约束

- 资料版本和[成员名单版本](../room-membership/spec.md)分别维护。进房、成员视图和业务权限使用启动快照，停服改名在下次启动生效。[独立查询](../room-profile-query/spec.md)可读取后续已提交的资料。
