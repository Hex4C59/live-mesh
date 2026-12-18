# AGENTS.md (`client/libs/session/src/`)

Windows 客户端会话实现。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `AGENTS.md` | 文件 | 目录索引与职责 |
| `session.cpp` | 文件 | 认证、业务心跳、超时与请求关联 |
| `client.cpp` | 文件 | 异步 WinHTTP 升级、分片收发与连接生命周期 |
