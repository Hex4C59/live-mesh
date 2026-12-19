# AGENTS.md (`openspec/specs/media-authorization/`)

本目录保存已验收的本机模拟授权与撤权规格。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `AGENTS.md` | 文件 | 目录索引与维护约定 |
| [`spec.md`](spec.md) | 文件 | 发布与观看的权限、私发、重连换发和撤权查询，共 7 项要求和 21 个场景 |

## 模块约束

- 观看资格只在[对应场次](../live-lifecycle/spec.md)内有效。模拟接入与真实媒体验证分开记录。
