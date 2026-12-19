# AGENTS.md (`server/internal/testdb/`)

本目录为 dbtest 和 sessiontest 分配独立 PostgreSQL 测试环境。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `AGENTS.md` | 文件 | 目录索引与维护约定 |
| `database.go` | 文件 | 为每个用例分配唯一测试 schema，限时连接及清理 |

## 模块约束

- 只创建和清理测试自己持有的 schema，不连接日常演示库。
