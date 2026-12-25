# AGENTS.md (`server/acceptance/rank/`)

本场互动榜、场次热度榜与热点房间保护的黑盒验收（`cachetest && sessiontest`）。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `AGENTS.md` | 文件 | 目录索引与维护约定 |
| `rank_session_test.go` | 文件 | 隔离 Redis 下 Windows 双榜查询、自然切窗、重名场次、断开恢复、迟到响应与三端进程验证 |
| `hot_room_test.go` | 文件 | Windows 实测停读与受控限流、公共入口降级、双榜恢复、控制耗时和过载停机 |
