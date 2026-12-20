# AGENTS.md (`server/internal/interaction/`)

本目录负责单进程内的实时弹幕与点赞。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `AGENTS.md` | 文件 | 目录索引与维护约定 |
| [`chat_test.go`](chat_test.go) | 文件 | 文本边界、并发重放、滑动窗口及满队列重试测试 |
| [`chat.go`](chat.go) | 文件 | 弹幕入口与单行正文校验 |
| [`batch_test.go`](batch_test.go) | 文件 | 可控时钟验证三种合批边界及成员和场次切换 |
| [`batch.go`](batch.go) | 文件 | 按场次合批、收件资格过滤、记录到期与停机回收 |
| [`likes_test.go`](likes_test.go) | 文件 | 点赞并发去重、独立滑动窗口与满载重试 |
| [`hub.go`](hub.go) | 文件 | 互动资格、去重限流、点赞贡献与有界受理 |

## 模块约束

- 资格由房间发布。受理不占房间命令队列，广播不得等待连接写入。
