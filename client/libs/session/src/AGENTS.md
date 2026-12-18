# AGENTS.md (`client/libs/session/src/`)

Windows 客户端会话实现。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `AGENTS.md` | 文件 | 目录索引与职责 |
| `session.cpp` | 文件 | 认证、心跳、名单版本与房间请求的独立关联和超时 |
| `client.cpp` | 文件 | 异步 WinHTTP 升级、分片收发、命令轮询和交付结构化结果 |
