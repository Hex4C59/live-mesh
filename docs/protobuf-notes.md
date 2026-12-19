# LiveMesh · Protobuf 学习笔记

**Protobuf（Protocol Buffers）让 C++ 和 Go 按同一份约定读写消息。** 两端共同维护一份 `.proto` 定义，各自用生成的代码把对象转换成字节，再从字节还原出字段。

[为什么需要序列化](#为什么需要序列化) · [读懂消息定义](#读懂消息定义) · [两端怎样收发](#两端怎样收发) · [拆开这条消息](#拆开这条消息) · [与 JSON 比较](#与-json-比较) · [协议怎样升级](#协议怎样升级) · [复习题](#复习题)

> 本文用 Alice 进入 8888 号直播间演示编码。示例字段只为教学设计。Go 与 C++ 离线互通已验收，实际约定见[现行规格](../openspec/specs/signaling/spec.md)和[业务信令定义](../shared/protobuf/client/v1/signaling.proto)。

## 为什么需要序列化

假设 C++ 客户端把用户编号、房间编号和昵称放进一个结构体。直接发送结构体的内存会遇到两个问题。

- `std::string` 可能保存指向字符数据的指针。把指针的数值发给另一台机器，对方依然拿不到昵称。
- C++ 与 Go 对字段的内存布局、对齐和填充可能不同。双方还需要约定整数怎样排列成字节。

**序列化**把字段值按约定写成字节。**反序列化**按相同的约定读取字节，在接收方创建本地对象。你在 [RTP 包头实现](../client/libs/protocol/src/rtp.cpp)中见过同样的过程。RTP 包头布局由媒体协议规定，业务消息的字段则可以由项目用 Protobuf 定义。

| 一次进房请求涉及什么 | 在 LiveMesh 中的职责 |
| --- | --- |
| Protobuf | 定义消息字段、编码和解码规则 |
| WebSocket | 双向传输消息。设计稿约定每条二进制消息承载一个 `Envelope` |
| TCP | 提供可靠、有序的字节流。直接使用 TCP 时还需自行约定消息边界 |
| gRPC | 提供远程方法调用机制。使用 Protobuf 编码 WebSocket 消息无需引入 gRPC |

直播间申请、弹幕和点赞属于业务信令。音视频由客户端直连外部媒体服务，沿用相应的媒体传输协议。

## 读懂消息定义

假设教学文件叫 `room.proto`。

```protobuf
syntax = "proto3";

package livemesh.example.v1;
option go_package = "github.com/Hex4C59/live-mesh/generated/go/example/v1";

message JoinRoomRequest {
  uint64 user_id = 1;
  uint64 room_id = 2;
  string nickname = 3;
}
```

- `syntax` 选择语法版本。`package` 区分同名消息，在 C++ 中对应命名空间。`go_package` 指定生成代码的 Go 导入路径，详见 [Go 代码生成指南](https://protobuf.dev/reference/go/go-generated/)。
- `message` 声明消息类型。两个编号使用无符号整数，昵称使用 UTF-8 字符串。
- **`room_id = 2` 中的 2 是字段编号。** 本次进入的房间是 8888。接收方根据编号 2 找到定义，再把读出的值填进 `room_id`。

`protoc` 读取定义，C++ 生成器输出 `room.pb.h` 和 `room.pb.cc`，Go 插件 `protoc-gen-go` 输出 `room.pb.go`。修改字段后应重新生成两端代码。各端还需要相应的 Protobuf 运行库。

## 两端怎样收发

下面仅演示一条裸消息的编解码，省略网络收发和外层 `Envelope`。完整信令用 `oneof payload` 区分进房、心跳等消息。单看一串 Protobuf 字节，无法可靠判断它属于哪个消息类型。

### C++ 发送端

```cpp
#include "room.pb.h"
#include <string>

bool encode_join(std::string& data) {
    livemesh::example::v1::JoinRoomRequest request;
    request.set_user_id(10001);
    request.set_room_id(8888);
    request.set_nickname("Alice");
    return request.SerializeToString(&data);
}
```

返回值告诉调用方序列化是否成功。成功后按 `data.data()` 和 `data.size()` 发送二进制消息。字节中可能出现零值，用 `strlen` 计算长度会提前截断。

### Go 接收端

```go
package example

import (
    pb "github.com/Hex4C59/live-mesh/generated/go/example/v1"
    "google.golang.org/protobuf/proto"
)

func decodeJoin(data []byte) (*pb.JoinRoomRequest, error) {
    var req pb.JoinRoomRequest
    if err := proto.Unmarshal(data, &req); err != nil {
        return nil, err
    }
    return &req, nil
}
```

成功后，`req.GetRoomId()` 得到 `8888`。解码失败就返回错误，避免用不完整的消息进入业务流程。**解码成功也要检查业务权限。** 正式方案从已认证会话识别用户，不能凭客户端填写的 `user_id` 授权。若外层已经携带房间编号，内层无需重复声明。

## 拆开这条消息

这组字段值的一种合法编码共 **13 字节**。每两位十六进制数代表一个字节。

```text
08 91 4E   10 B8 45   1A 05 41 6C 69 63 65
└─用户号─┘  └─房间号─┘  └──────昵称────────┘
```

| 字段 | 标签 | 值的编码 | 怎样读 |
| --- | --- | --- | --- |
| `user_id` | `08` | `91 4E` | 编号 1，变长整数 10001 |
| `room_id` | `10` | `B8 45` | 编号 2，变长整数 8888 |
| `nickname` | `1A` | `05 41 6C 69 63 65` | 编号 3，先读长度 5，再读 5 个 UTF-8 字节得到 Alice |

**为什么房间号前面是 `10`？** 标签的计算式为 `(字段编号 << 3) | 线类型`。本例中变长整数的线类型为 0，长度前缀字段为 2。房间号的标签就是 `(2 << 3) | 0 = 16`，写成十六进制是 `0x10`。

**怎样从 `B8 45` 算回 8888？** Varint 每个字节的最高位表示是否还要继续读，低 7 位保存数值，低位组先发。

1. `0xB8` 的最高位为 1，继续读取。去掉最高位后得到 `0x38`，即 56。
2. `0x45` 的最高位为 0，读到这里结束。这组的值是 69，向左移 7 位。
3. 合并两组得到 `56 + 69 × 128 = 8888`。

字符串的长度按字节计算。例如“直播”有两个汉字，UTF-8 占 6 字节，长度前缀为 `06`。完整规则见 [Protobuf 二进制编码指南](https://protobuf.dev/programming-guides/encoding/)。

## 与 JSON 比较

把相同字段写成紧凑 JSON，按 UTF-8 计数，不含末尾换行。

```json
{"user_id":10001,"room_id":8888,"nickname":"Alice"}
```

| 取舍 | JSON | Protobuf |
| --- | --- | --- |
| 本例消息体 | 51 字节 | 13 字节 |
| 排查问题 | 可直接阅读字段名和值 | 通常需要消息定义和解码工具 |
| 两端协作 | 可手写类型，另行约定字段和校验 | 共享定义并生成类型，需维护生成工具和运行库 |

本例少了 38 字节，主要因为省去了字段名、标点和数字的文本表示。若消息含很长的弹幕正文，正文仍要传输，节省的比例会变化。评估直播间广播流量时，还要计入外层消息、批量发送、压缩和网络开销。

LiveMesh 选择 Protobuf 的主要收益是 C++ 客户端、Go 后台和未来的压测工具能复用同一份字段定义。是否能显著降低带宽和 CPU 开销，还需用真实消息分布验证。

## 协议怎样升级

沿用上面的消息，新版可以增加 `string client_version = 4;`。旧版解码器可以跳过不认识的字段 4。旧客户端没发送它时，新版读取这个普通 proto3 字符串会得到空字符串。

如果新版服务端又要求版本号必填，旧客户端仍可能被业务层拒绝。**二进制兼容和业务兼容需要分别验证。**

- 已发布字段保留原编号。若将来删除 `nickname`，在消息内用 `reserved 3;` 和 `reserved "nickname";` 保留旧编号和名称，防止误用。
- 需要区分“未发送”和“明确发送空字符串”时，可用 `optional string client_version = 4;` 并检查字段是否存在。
- 跨语言互读时，两端轮流编码、解码并核对字段值。字段的编码顺序可能不同，不能只比较整段字节是否相等。

更多兼容规则见 [proto3 语言指南](https://protobuf.dev/programming-guides/proto3/)。

## 复习题

<details>
<summary>1. 为什么接收方知道 0x10 后面的值是房间号？</summary>

把标签右移 3 位得到字段编号 2。双方共享的消息定义把编号 2 映射到 `room_id`。标签本身不包含字段名。
</details>

<details>
<summary>2. 如果昵称改成“直播”，本例消息体占多少字节？</summary>

14 字节。前两个字段共 6 字节，昵称占 1 字节标签、1 字节长度和 6 字节正文。
</details>

<details>
<summary>3. 如何验证新版服务端仍能接收旧客户端的请求？</summary>

保留一份旧客户端编码的样例。先检查新版能读出原字段，再验证缺失新增字段时仍能按约定处理进房请求。最后单独验证无权限用户仍会被拒绝。
</details>
