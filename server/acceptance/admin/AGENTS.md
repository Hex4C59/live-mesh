# AGENTS.md (`server/acceptance/admin/`)

离线维护命令（`room init/show/rename`）、持久资料与缓存失效的黑盒验收（`dbtest` / `cachetest && dbtest`）。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `AGENTS.md` | 文件 | 目录索引与维护约定 |
| `profile_test.go` | 文件 | 独立管理进程、持久资料、版本和故障 |
| `cache_command_test.go` | 文件 | 在独立维护进程核对提交后失效、无变化和失败告警 |
| `database_test.go` | 文件 | 在独立 PostgreSQL 实例分配隔离测试 schema 并回收 |
| `main_test.go` | 文件 | 子进程自举：测试二进制收到 `room` 参数时调用 `internal/roomadmin`，无需预构建服务端 |
