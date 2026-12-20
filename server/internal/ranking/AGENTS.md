# AGENTS.md (`server/internal/ranking/`)

本目录负责本场个人榜和按自然分钟统计的场次热度榜。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `AGENTS.md` | 文件 | 目录索引与职责 |
| [`board.go`](board.go) | 文件 | 开播标识、当前直播集合、有界合批、重试、续期、封存与差额核对 |
| [`board_test.go`](board_test.go) | 文件 | 固定时钟下的计分合批、阻塞、跨日续期、故障恢复与停机统计 |
| [`redis_test.go`](redis_test.go) | 文件 | 在真实 Redis 中验证排名、重放、存储损坏和过期 |
| [`redis.go`](redis.go) | 文件 | 独立 Redis 客户端、场次键和有界读写 |
| [`store.lua`](store.lua) | 文件 | 在同一场次原子读取、写分、去重和设置过期 |
| [`heat.go`](heat.go) | 文件 | 受理归窗、开播实例计分、热度候选绑定、读取后复核 |
| [`heat_redis_test.go`](heat_redis_test.go) | 文件 | 隔离 Redis 验证热度排序、重启、重放、过期和状态损坏 |
| [`heat_redis.go`](heat_redis.go) | 文件 | 独立连接池、窗口键、候选集合与热度结果验证 |
| [`heat.lua`](heat.lua) | 文件 | 窗口读写、分数和有序批次去重的原子脚本 |
| [`heat_test.go`](heat_test.go) | 文件 | 卡住存储时的直播状态变化、切窗及双榜独立交付测试 |
| [`heat_writer.go`](heat_writer.go) | 文件 | 独立窗口批写、尾批、超时、重试及差额日志 |
