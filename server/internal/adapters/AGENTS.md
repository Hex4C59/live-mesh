# AGENTS.md (`server/internal/adapters/`)

本目录实现媒体适配器：默认的进程内媒体模拟器，以及仅用于隔离单路互通联调的 `StreamRelay` 适配器，接收房间业务操作并返回结果。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `AGENTS.md` | 文件 | 目录索引与约束 |
| [`mock_test.go`](mock_test.go) | 文件 | 验证RTC 能力、连麦授权、两种地址、代次换发、撤销先到、接入与就绪的顺序、未决操作隔离及停机取消 |
| [`mock.go`](mock.go) | 文件 | 本机模拟发布、观看与嘉宾连麦接入、换发、就绪和撤权，可选扣留指定结果 |
| [`streamrelay.go`](streamrelay.go) | 文件 | 隔离单路 StreamRelay 适配器：派生 RTMP 推流与 HTTP-FLV 拉流基础地址、发出发布/观看授权与就绪事件；上游 v1 无原生媒体鉴权/撤权与 RTC，撤权回 `RevokeDenied`、麦位回 `MicDenied` |
| [`streamrelay_test.go`](streamrelay_test.go) | 文件 | 验证 `StreamRelay` 适配器的单路地址派生、授权/就绪顺序及撤权/RTC 能力边界（AC-112） |

## 模块约束

- `mock.go` 仅模拟发布、观看与嘉宾连麦接入、换发、就绪和撤权，不部署、代理或转发真实媒体。等待中的操作不能阻塞后续请求。事件投递须响应取消，停机不依赖剩余结果到达。
- `streamrelay.go` 只允许业务层通过 `room.Media` 接口和外部基础 URL 与其交互；不得依赖 StreamRelay 内部流键规则、节点拓扑或源码，也不宣称已具备上游主动撤流能力。
