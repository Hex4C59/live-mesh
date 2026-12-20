# AGENTS.md (`server/internal/redisconfig/`)

独立 Redis 客户端的公共配置与脱敏。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `AGENTS.md` | 文件 | 目录索引与职责 |
| [`config_test.go`](config_test.go) | 文件 | 无效配置、日志和独立连接池测试 |
| [`config.go`](config.go) | 文件 | 校验 URL 与命名空间，按用途创建独立、限时的连接池 |
