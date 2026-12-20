# AGENTS.md (`server/internal/interaction/`)

本目录负责单进程内的实时弹幕、点赞和本场互动榜、场次热度榜的计分入口。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `AGENTS.md` | 文件 | 目录索引与维护约定 |
| [`chat_test.go`](chat_test.go) | 文件 | 文本边界、并发重放、滑动窗口及满队列重试测试 |
| [`chat.go`](chat.go) | 文件 | 弹幕入口与单行正文校验 |
| [`batch_test.go`](batch_test.go) | 文件 | 可控时钟验证三种合批边界、分轮续发及成员和场次切换 |
| [`batch.go`](batch.go) | 文件 | 按场次合批、按订阅分轮投递、收件资格过滤、记录到期、关榜与停机回收 |
| [`likes_test.go`](likes_test.go) | 文件 | 点赞并发去重、独立滑动窗口与满载重试 |
| [`hub.go`](hub.go) | 文件 | 同步捕获进房总赞与保护档位，管理互动资格、去重限流、点赞贡献、按档准入、有界受理、榜单绑定与查榜授权 |
| [`rank_test.go`](rank_test.go) | 文件 | 分钟边界、场次绑定、双榜计分来源与查询资格 |
| [`ingress.go`](ingress.go) | 文件 | 受理事件的有界队列、入队时间、积压统计及跨场清理 |
| [`protection_test.go`](protection_test.go) | 文件 | 公共入口阻塞、档位切换、互动优先顺序与跨场清理 |
| [`protection.go`](protection.go) | 文件 | 本场入口采样、分级限制、逐级恢复与订阅通知 |
| [`protection_redis_test.go`](protection_redis_test.go) | 文件 | 用真实隔离 Redis 核对拥堵、恢复、重放及漏批对双榜的影响 |
| [`pressure_fixture.go`](pressure_fixture.go) | 文件 | 组合测试专用的公共消费阻塞、固定观察档位与低水位时刻读取 |

## 模块约束

- 资格由房间发布。受理不占房间命令队列，广播不得等待连接写入。
