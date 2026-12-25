# LiveMesh 的后台、客户端与共享协议

[返回学习索引](README.md) · [业务信令讲解](signaling.md#方案讲解) · [构建与运行](../../README.md)

## 新旧目录对照

2026-12-19 · 后台已迁入 `server/`，与 `client/` 并列。原问题中的路径已改为相对仓库根目录的写法，便于对照旧提交和历史验收记录。

> ```text
> internal/
> gen/
> cmd/
> proto/
> ```
>
> 这四个文件夹是做什么的

| 迁移前 | 现在从哪里看 | 用途 |
| --- | --- | --- |
| `cmd/livemesh/` | [server/main.go](../../server/main.go) | 进程入口：分发 `room` 维护命令，其余交给 `server/internal/startup/` 装配并启动后台；黑盒验收测试在 `server/acceptance/` |
| `internal/` | [server/internal/](../../server/internal/) | 后台使用的连接、房间、信令和适配器 |
| `proto/` | [shared/protobuf/](../../shared/protobuf/) | Go 和 C++ 共用的协议定义 |
| `gen/go/` | [generated/go/](../../generated/go/) | 由协议生成的 Go 源码 |

Windows 客户端仍在 [client/](../../client/)。从仓库根目录构建后台使用 `go build -o ./out/livemesh.exe ./server`。完整运行步骤见[项目首页](../../README.md#本机会话演示)。

2026-12-25 目录调整：后台入口仍是 `server/main.go`，具体装配移到 [server/internal/startup/](../../server/internal/startup/)，离线维护命令在 [server/internal/roomadmin/](../../server/internal/roomadmin/)，黑盒进程验收测试按被测能力放在 [server/acceptance/](../../server/acceptance/)，压测工具在 [server/loadgen/](../../server/loadgen/)。

## 为什么只看目录名很难猜到用途

> 主要是你这些文件夹的名字和你给的实际含义，有点对不上啊，如果你不解释我是不了解的

旧布局把程序入口、包的可见范围、协议格式和代码生成方式并列放在顶层。单看这些名字，很难知道后台从哪里启动。现在先选 `server/` 或 `client/`，再看里面的模块。

| 旧目录名 | 名字本身告诉我们什么 | 放在 LiveMesh 里怎么读 |
| --- | --- | --- |
| `cmd` | `command` 的缩写，Go 工程常按可执行程序分目录 | `server/main.go` 是启动后台的入口。用户输入的 `start` 则由 [C++ 控制台](../../client/src/console.cpp) 读取 |
| `internal` | 内部使用，说明哪些 Go 包可以导入这里的代码 | 继续看下一层才知道业务职责。比如 `room/` 管房间和场次，`gateway/` 管连接和会话 |
| `proto` | 取自 Protobuf 消息定义文件的扩展名 `.proto` | `signaling.proto` 说明这里定义的是客户端与后台交换的业务信令 |
| `gen` | `generated` 的缩写，说明源码由工具生成 | `generated/go/` 表明生成的是 Go 代码。后面的 `client/v1` 指客户端信令的版本 |

举个具体例子。要查“为什么观众不能开播”，先找管理房间的 [server/internal/room/](../../server/internal/room/)，再看 [actor.go](../../server/internal/room/actor.go) 里的 `p.User != owner`。判断不通过时返回 `HOST_REQUIRED`。如果只看到 `internal` 就把它理解成“核心业务”，以后读别的 Go 项目便容易猜错，因为内部工具包也可以放在这里。

命名时优先写清用途。`generated/` 直接表明代码由工具生成，`shared/protobuf/` 则说明里面的定义供两端共用。`internal/` 保留了 Go 的导入限制。

## 第一组　消息怎么定义和生成

**[shared/protobuf/](../../shared/protobuf/client/v1/signaling.proto) 保存人写的 Protobuf 消息定义。** 两端共用这份约定。例如在信封的 `oneof payload` 里，有一行 `StartLive start_live = 40;`。这里的 40 是字段编号。选中这个分支，接收方就能识别开播请求。

为什么 `message StartLive {}` 里面没有字段？开播这个动作已经由分支表达。房间号、会话号、请求号都在外层 `Envelope` 里。后台可以根据会话查到用户身份，再根据房间记录判断权限。客户端无需重复填写这些信息，也不需要声明自己是主播。

**[generated/go/](../../generated/go/client/v1/signaling.pb.go) 保存工具生成的源码。** 当前这里存放 Go 的消息类型和访问方法，例如 `Envelope`、`StartLive` 和 `GetStartLive()`。Go 代码结合 Protobuf 运行库就能把收到的字节解析成对象。路径里的 `client/v1` 指第一版客户端信令，Go 后台也要读写这套消息。

```text
shared/protobuf/client/v1/signaling.proto
    ├── protoc 配合 Go 插件 → generated/go/client/v1/signaling.pb.go → 编入 Go 后台
    └── CMake 调用 protoc  → client/build/ 下的 C++ 源码和头文件 → 编入客户端
```

这是构建时的关系。两端各自编译自己语言的类型，运行时通过 WebSocket 交换序列化后的字节。修改协议字段时，先改 `.proto`，再按 [Go 类型生成步骤](../../README.md#重生成-go-类型)更新 Go 文件，重新构建客户端时由 [CMake](../../client/libs/signaling/CMakeLists.txt) 生成 C++ 文件。手改生成文件的内容会在下次生成时丢失。

## 第二组　后台怎么启动和处理请求

**[server/](../../server/) 包含 Go 后台的入口与实现。** [main.go](../../server/main.go) 里的 `main()` 只负责分发：`room` 参数交给 `internal/roomadmin`，其余交给 [internal/startup/](../../server/internal/startup/) 读取监听地址、测试凭据和模拟模式，创建网关并启动服务，也处理停机。启动完成后，同一个进程可以连续处理很多条请求。

**[server/internal/](../../server/internal/) 存放 Go 后台自己使用的实现。** Go 将导入范围限定在 `internal/` 的父目录这棵树内。现在 [server/main.go](../../server/main.go) 可以导入 `server/internal/gateway`。将来若在 `server/` 外编写压测工具，它可以使用 `generated/go/` 的信令类型，通过网络访问后台，但不能直接调用房间内部代码。

| 模块 | 它回答的问题 | 当前例子 |
| --- | --- | --- |
| [gateway](../../server/internal/gateway/session.go) | 这条消息来自哪条连接，属于哪个登录用户？ | 检查会话归属，将请求转交房间，把回复发给对应连接 |
| [signaling](../../server/internal/signaling/codec.go) | 收到的字节能否按协议读成一条允许的请求？ | 解析信封，检查版本、请求号和载荷方向 |
| [room](../../server/internal/room/actor.go) | 这个用户现在能否操作这个房间？ | 检查成员和主播身份，再由 [live.go](../../server/internal/room/live.go) 创建或复用场次 |
| [adapters](../../server/internal/adapters/mock.go) | 本机演示如何获得发布和撤权结果？ | 模拟发放接入、确认就绪或撤权，供房间更新业务状态 |

## 跟着一次开播请求走

假设 A 和 B 已经进了房间 1001，后台进程也已启动。

1. A 在 Windows 客户端输入 `start`。[C++ 会话层](../../client/libs/session/src/session.cpp) 选中 `start_live` 分支，填好信封并序列化。
2. Go 网关收到字节，调用 `signaling.DecodeRequest`，用生成的 Go 类型解析出请求。网关核对会话，把它交给房间。
3. 房间核对 A 仍在房内且是主播。如果这是首次开播，就分配场次 L1 和开播操作 P1，先回复 A，再向两人公布准备中。
4. 模拟器返回接入信息，只有原申请者 A 收到。等房间核对就绪通知确实属于 L1，A 和 B 才会看到直播中。

如果 B 也发出格式正确的开播请求，前面的解析同样能通过。房间查到 B 是观众，返回 `HOST_REQUIRED`。这正好说明为什么需要分别定义消息和实现业务规则。

## 看代码时从哪里开始

想了解启动流程就从 [main.go](../../server/main.go) 进入 [internal/startup/](../../server/internal/startup/)。想知道谁可以开播就读 [actor.go](../../server/internal/room/actor.go)，再读 [live.go](../../server/internal/room/live.go)。想看消息能携带哪些字段就读 [signaling.proto](../../shared/protobuf/client/v1/signaling.proto)。需要核对工具具体生成了哪个 Go 类型或方法时，再查 `generated/go/`。
