# AGENTS.md (`server/internal/roomquery/`)

本目录实现独立的公开房间资料读取。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| [`invalidation.go`](invalidation.go) | 文件 | 提交后提高版本下限、发布变更及订阅清除本机旧值 |
| [`invalidation_test.go`](invalidation_test.go) | 文件 | 验证订阅、撤销旧缓存、大版本、迟到回填和陈旧时限 |
| [`process_test.go`](process_test.go) | 文件 | 独立读取进程的冷查屏障和数据库侧计数对照 |
| [`redis.go`](redis.go) | 文件 | 使用公共配置创建查房连接，按版本读写限时共享缓存 |
| [`redis_test.go`](redis_test.go) | 文件 | 在真实 Redis 和 PostgreSQL 验证逐级读取、有效期及统计 |
| [`budget.go`](budget.go) | 文件 | 同时回源上限与滚动一秒的启动次数 |
| [`local.go`](local.go) | 文件 | 有界 LRU、资料版本下限及到期检查 |
| [`reader_test.go`](reader_test.go) | 文件 | 注入时钟及存储故障，核对缓存、合并与回源限额 |
| `AGENTS.md` | 文件 | 目录索引与约束 |
| `reader.go` | 文件 | 按房间号查询，限制等待时间并转换存储错误 |

## 模块约束

- 仅返回资料值。禁止写入房间状态、据此授予业务权限或把启动快照用作故障兜底。
