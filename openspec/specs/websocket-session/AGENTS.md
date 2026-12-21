# AGENTS.md (`openspec/specs/websocket-session/`)

本目录保存 Windows 客户端与 Go 后台已验收的本机 WebSocket 会话约定。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `AGENTS.md` | 文件 | 目录索引与能力边界 |
| [`spec.md`](spec.md) | 文件 | 登录、身份独占、凭据换发与接管、心跳关联、断开回收、消息边界、房间资料启动检查与进程诊断 |

## 模块约束

- 本规格只覆盖单进程后台和本机测试身份。在线会话可以独立于房间存在。离线进房消息约定见 [signaling](../signaling/spec.md)。
