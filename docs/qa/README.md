# LiveMesh 学习讲解与问答

**继续上次学习：** 打开[学习进度与续学书签](progress.md)。

从完整讲解读起，或直接跳到当时的回答。讲解、原答和纠正均默认展开。

## 专题讲解

| 主题 | 从这里开始 | 重点 |
| --- | --- | --- |
| 工程目录 | [从旧目录找到后台、客户端与共享协议](project-layout.md#新旧目录对照) | [目录名能看出什么](project-layout.md#为什么只看目录名很难猜到用途) · [跟着一次开播请求走](project-layout.md#跟着一次开播请求走) |
| 业务信令 | [为什么先验证 Go 与 C++ 的 Protobuf 互通？](signaling.md#方案讲解) | 进房流程、消息结构、离线交换、八个验收场景及后续用途 |
| 业务信令 · 代码审查 | [怎样读 signaling.proto？](signaling.md#第一次代码审查) | 对照一条真实测试请求，区分字段编号、实际值与接收条件 |
| C++ 基础语法 | [从一个变量到解码函数](signaling-codec.md#从一个变量到解码函数) | [零字节与长度](signaling-codec.md#为什么零字节有时会截断内容) · [复制和引用](signaling-codec.md#复制和引用相差一个符号) · [函数怎样传值](signaling-codec.md#从声明到调用) |
| C++ 枚举 | [为什么用 enum class 表示解码错误？](signaling-codec.md#为什么用-enum-class-表示解码错误) | [类型和变量](signaling-codec.md#定义类型和创建变量是两步) · [作用域与类型检查](signaling-codec.md#class-和两个冒号分别带来了什么) · [版本错误](signaling-codec.md#从收到的版本号走到错误类型) |
| C++ 类型别名 | [using 给谁起了名字？](signaling-codec.md#using-给谁起了名字) | 类型别名与对象引用 · [为什么把返回类型叫作 JoinedResult](signaling-codec.md#为什么把返回类型叫作-joinedresult) |
| C++ std::variant | [变量的类型和当前存放的值](signaling-codec.md#变量的类型和当前存放的值) | [解码函数怎样返回消息或错误](signaling-codec.md#解码函数怎样返回消息或错误) · [怎样判断和读取当前的值](signaling-codec.md#怎样判断和读取当前的值) |
| C++ 返回引用 | [返回引用时需要变量接收吗？](signaling-codec.md#返回引用时需要变量接收吗) | 引用初始化、忽略返回结果和运行时异常 |
| C++ 指针 | [指针里存的是什么？](signaling-codec.md#指针里存的是什么) | [指针自己的地址和它保存的地址](signaling-codec.md#指针自己的地址和它保存的地址) · [get_if 怎样表示没有找到](signaling-codec.md#get_if-怎样表示没有找到) |
| C++ 信令 · 代码审查 | [怎样读 codec.hpp？](signaling-codec.md) | [命名空间](signaling-codec.md#cm-和-signaling-各是什么意思) · [解码结果](signaling-codec.md#joinedresult-怎样表示两种结果) · [oneof 与 variant](signaling-codec.md#把-oneof-和-variant-放在一起看) · [新版接口能保证什么](signaling-codec.md#续审新版接口能保证什么) |
| 开发流程 | [怎样审查一份 OpenSpec 变更？](spec-review.md) | 四份文档的阅读顺序，用 AC-05 逐步核对需求、设计和任务 |

## 我的回答与纠正

| 编号 | 问题 | 复习重点 |
| --- | --- | --- |
| Q01 | [Protobuf 在“翻译”什么？](signaling.md#q01-protobuf-在翻译什么) | 对象、字节与网络传输 |
| Q02 | [Envelope 相当于数据包的包头吗？](signaling.md#q02-envelope-和包头有什么关系) | 公共字段、载荷与字节布局 |
| Q03 | [房间号在哪里赋值？](signaling.md#q03-字段编号与房间号) | 字段编号、运行时赋值、响应复制 |
| Q04 | [只有一个消息对象，为什么还有分支？](signaling.md#q04-一个对象怎么会有分支) | [进房后发送弹幕](signaling.md#复答进房后发送弹幕) · [发言资格](signaling.md#谁来检查发言资格) · [禁言前后](signaling.md#禁言前后发送同一句弹幕) · [解除禁言](signaling.md#解除禁言后什么变了) · [oneof 记录了什么](signaling.md#oneof-记录了什么) |
| Q05 | [Protobuf 能解析，为什么还要校验？](signaling.md#q05-解析之后还要校验什么) | 字节格式、业务规则、请求与响应的对应关系 |
| C++ 引用练习 | [三个名字对应几个整数对象？](signaling-codec.md#引用练习里有几个整数对象) | 值复制、引用绑定与[const 限制了谁](signaling-codec.md#const-限制了谁) |
| C++ 枚举练习 | [为什么不能直接给枚举变量赋整数？](signaling-codec.md#枚举练习里为什么不能直接赋整数) | 枚举类型与枚举值 · [两种枚举的值都对应 1 可以互相赋值吗？](signaling-codec.md#两种枚举的值都对应-1-可以互相赋值吗) |
| C++ 类型别名练习 | [State 和 UserState 是同一个类型，修改 b 会影响 a 吗？](signaling-codec.md#类型别名练习里的两个变量) | 类型别名、独立对象和值复制 |
| C++ std::variant 练习 | [复制后，把 a 里的整数换成 Muted，b 会变吗？](signaling-codec.md#复制-variant-后再替换其中一个值) | 对象的类型、当前保存的值与复制 |
| C++ 解码结果练习 | [结果里存着错误，还能取出信封吗？](signaling-codec.md#判断和读取解码结果的练习) | 候选类型与当前类型 · [巩固练习中哪些调用能通过编译？](signaling-codec.md#巩固练习中哪些调用能通过编译) |
| C++ 编译与运行练习 | [把整数换成 Online，三次调用会发生什么？](signaling-codec.md#把当前值改为-online-再判断三次调用) | 对照相同候选类型下的两次赋值 |
| C++ 指针练习 | [执行 p = &b 后，哪个地址变了？](signaling-codec.md#指针改指向时什么发生了变化) | 逐行对照 `&p`、`p` 和 `*p` |
| C++ get_if 练习 | [找不到用户状态时，q 保存什么？](signaling-codec.md#get_if-找不到对象时指针里有什么) | 空指针与[给 q 赋值和给它指向的对象赋值](signaling-codec.md#给-q-赋值和给它指向的对象赋值) |

同一问题的复答按日期放在原题下，方便对比前后的理解。需要复习完整示例时，可查阅 [Protobuf 学习笔记](../protobuf-notes.md)。
