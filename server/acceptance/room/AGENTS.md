# AGENTS.md (`server/acceptance/room/`)

房间成员、资料查询、缓存与启动快照的黑盒验收（`sessiontest` / `cachetest && sessiontest`）。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `AGENTS.md` | 文件 | 目录索引与维护约定 |
| `room_test.go` | 文件 | 驱动两个独立 Windows 客户端，核对成员变更、异常退出、重登及受控对端下的回复关联与超时 |
| `query_session_test.go` | 文件 | Windows 查询、进退房与启动快照隔离的进程测试 |
| `profile_session_test.go` | 文件 | 非默认标题、启动拒绝、运行期数据库中断与两端重启 |
| `cache_session_test.go` | 文件 | 两个 Windows 进程核验冷查、控制命令、重启、弹幕、点赞与查榜隔离和故障停机 |
