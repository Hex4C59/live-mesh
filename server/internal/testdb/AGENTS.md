# AGENTS.md (`server/internal/testdb/`)

本目录为数据库、进程及缓存测试提供隔离的 PostgreSQL 与 Redis 环境。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `AGENTS.md` | 文件 | 目录索引与维护约定 |
| [`redis.go`](redis.go) | 文件 | 为 cachetest 分配独立的 Redis 键和通道前缀，仅清理本例键 |
| [`redis_test.go`](redis_test.go) | 文件 | 验证不同测试命名空间的隔离与回收 |
| `database.go` | 文件 | 为数据库、会话、缓存与 `rtc_it` 联调用例分配唯一测试 schema，限时连接及清理 |

## 模块约束

- 只创建和清理测试自己持有的 schema 和缓存键，不连接日常演示库。
