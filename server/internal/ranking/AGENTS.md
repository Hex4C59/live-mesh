# AGENTS.md (`server/internal/ranking/`)

本目录负责单场直播互动计分与榜单查询。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `AGENTS.md` | 文件 | 目录索引与职责 |
| [`board.go`](board.go) | 文件 | 开播标识、有界合批、重试、续期、封存与差额核对 |
| [`board_test.go`](board_test.go) | 文件 | 固定时钟下的计分合批、阻塞、跨日续期、故障恢复与停机统计 |
| [`redis_test.go`](redis_test.go) | 文件 | 在真实 Redis 中验证排名、重放、存储损坏和过期 |
| [`redis.go`](redis.go) | 文件 | 独立 Redis 客户端、场次键和有界读写 |
| [`store.lua`](store.lua) | 文件 | 在同一场次原子读取、写分、去重和设置过期 |
