# 第二次代码审查 · C++ 信令编解码接口

[学习索引](README.md) · [上一节的消息定义](signaling.md#第一次代码审查) · [本节源码 codec.hpp](../../client/libs/signaling/include/livemesh/signaling/codec.hpp)

2026-12-18 · 小林发出进房请求。假如后台回写了「晚间直播」，客户端应该能读到标题。假如这条响应最后少了一个字节，客户端应该知道哪里出了问题。**同一个 C++ 函数怎样把这两种结果交给调用方？**

第一次接触这些写法时，先读[从一个变量到解码函数](#从一个变量到解码函数)。熟悉语法后，可以直接看[项目里的两个函数](#先从两行函数声明读起)和[接口能保证什么](#续审新版接口能保证什么)。

## 从一个变量到解码函数

> 其实我对你之前说的基础语法没听明白，你给我重新讲解一下，你之前的讲解方式只说了它是做什么的，没说是什么，为什么

这节围绕 [codec.hpp](../../client/libs/signaling/include/livemesh/signaling/codec.hpp) 的一行声明展开。下面先用短例子单独观察每个符号，最后再读整行。例子中的 `"ABC"` 只用来演示 C++ 语法，实际传给解码器的是序列化后的响应字节。

```cpp
JoinedResult DecodeJoined(const std::string& data);
```

### 把一个值存下来

假设小林点开 8888 号房间。程序接下来要把这个编号交给编码函数，先用一个名字记住它。

```cpp
int room_id = 8888;
```

- `int` 是一种整数**类型**。类型规定值怎样表示、可以做哪些运算。编译器看到两个整数相加，就能按整数运算处理。
- `room_id` 是我们给这个整数对象取的名字。程序运行到这里，会创建一个存放值的对象。后面可以用变量名 `room_id` 读写这个值。
- `= 8888` 在声明时给它初始值，叫**初始化**。以后单独写 `room_id = 9999;`，就是给已有对象**赋值**。
- `;` 标记这条声明结束。

这里的 `int` 足以演示 8888。项目要保留 `9007199254740993` 这样的大房间号，所以实际接口用 `std::uint64_t`，即无符号 64 位整数。

### 为什么有 std 和两个冒号

```cpp
std::string bytes = "ABC";
```

这一行仍是「类型、名字、初始值」。`bytes` 是变量名，完整类型名是 `std::string`。

**类**是 C++ 中定义类型的一种方式。它可以把数据和操作这些数据的函数组织到一起。`std::string` 是标准库提供的字符串类类型。变量 `bytes` 对应一个具体的字符串对象，里面有三个字符。写 `bytes.size()`，就是通过点号找到这个对象的成员函数 `size`，用圆括号调用它，得到长度 3。

**命名空间**用来组织名字。不同库可以各自定义同名的类型或函数。`std` 是 C++ 标准库使用的命名空间，`::` 指明去哪个作用域查找名字。比较下面两种写法。

| 写法 | 怎样读 |
| --- | --- |
| `std::string` | 在 `std` 里找名为 `string` 的类型 |
| `livemesh::signaling::DecodeJoined` | 在 `livemesh` 下的 `signaling` 里找名为 `DecodeJoined` 的函数 |

头文件中的 `namespace livemesh::signaling { ... }` 在这层命名空间里声明名字。调用处写出完整名字，编译器就知道要用哪个函数。

### 为什么零字节有时会截断内容

在这个例子里，一个 `char` 占一个字节。`'\0'` 表示数值为 0 的字符，和表示数字的字符 `'0'` 不同。C++ 会在字符串字面量末尾再加一个零字符，所以 `"A\0B"` 对应下面四个位置。

```text
下标        0     1     2     3
内容       'A'   '\0'  'B'   '\0'
                 手写的       自动附加的
```

```cpp
std::string a("A\0B");
std::string b("A\0B", 3);
```

圆括号给出创建对象时要用的参数。第一行只给出字符序列的起点，所选的构造函数按 C 字符串约定寻找第一个零字符，所以 `a.size()` 为 1。第二行还明确给出要取的长度 3，所以 `b.size()` 为 3，`b[2]` 仍然是 `'B'`。下标从 0 开始。

关键在于**创建和读取对象时，长度从哪里来**。`std::string` 能记录自身长度，已存入的零字节也计入长度。项目的编码函数直接返回 Protobuf 生成的 `std::string`。后续读写要保留这个长度，否则按 C 字符串重新测长仍可能截断内容。

### 复制和引用相差一个符号

先看一个会产生可观察差异的例子。

```cpp
std::string bytes = "ABC";
std::string copy = bytes;
std::string& alias = bytes;

copy[0] = 'X';
alias[1] = 'Y';
```

第二行创建另一个独立的字符串对象，初值来自 `bytes`。第三行声明**引用**，让 `alias` 成为原对象的另一个名字。这里总共有两个字符串对象。

| 执行完哪一步 | 通过 bytes 读 | 通过 copy 读 | 通过 alias 读 |
| --- | --- | --- | --- |
| 三行声明 | ABC | ABC | ABC |
| `copy[0] = 'X';` | ABC | XBC | ABC |
| `alias[1] = 'Y';` | AYC | XBC | AYC |

解码器只需要读取输入。再加一个 `const`，可以让编译器拦住误写。

```cpp
const std::string& data = bytes;
// data[0] = 'Z';  // 取消注释后，编译器会拒绝通过 data 写入
bytes[0] = 'Z';     // 原变量仍允许修改
```

此时通过 `data` 也能读到 `"ZYC"`。`const` 限制的是通过 `data` 可以执行的操作。引用仍然指向原对象，原对象要在使用引用时保持有效。

### 从声明到调用

**函数**是一段可以通过名字调用的代码。把「这段数据有多少字节」写成一个小函数，就能看清参数和返回值怎样传递。

```cpp
// 声明，说明怎样调用
std::size_t ByteCount(const std::string& data);

// 定义，给出执行步骤
std::size_t ByteCount(const std::string& data) {
    return data.size();
}
```

这里的 `std::size_t` 是用于表示大小的无符号整数类型，由 `<cstddef>` 提供。函数名前写的是返回类型，圆括号里写的是参数声明。把下面两行放在调用者的函数体里，就会实际执行一次调用。

```cpp
std::string bytes("A\0B", 3);
std::size_t count = ByteCount(bytes);
```

1. 调用者提供实际对象 `bytes`。函数参数 `data` 在这次调用中绑定到它，两个名字指向同一个字符串。
2. `data.size()` 得到 3。`return` 结束这次调用，把 3 交还给调用处。
3. 调用者用 3 初始化变量 `count`。如果写成 `auto count = ByteCount(bytes);`，编译器也能从右边推断出类型。

把参数改为 `std::string data`，传入已有变量 `bytes` 时会为形参创建独立副本。改为 `std::string& data`，函数可以通过形参改写调用者的对象。用 `const std::string& data` 就能直接读取已有的字符串，同时禁止通过形参改写它。这个选择省去的是传参时的一份复制，解码仍然需要创建消息对象。

项目把函数声明放进 `codec.hpp`，让调用方在编译时知道传什么、会得到什么。实现放进 `codec.cpp`。调用方和实现可以分别编译，再通过链接把调用和实现接起来。`#include` 让当前编译单元看到头文件的内容，`#pragma once` 避免这份头文件在同一个编译单元中被重复处理。

### 从一个数字换成解码结果

现在只改函数名和返回类型，对照着读。

```cpp
std::size_t  ByteCount   (const std::string& data);
JoinedResult DecodeJoined(const std::string& data);
```

数长度可以返回一个整数。解码成功时，调用方需要读取标题和两个 ID。解码失败时，调用方需要知道具体原因。单独一个真假值只能告诉调用方是否成功。于是头文件用下面两行描述结果。

```cpp
enum class DecodeError { MalformedMessage, UnsupportedVersion, InvalidEnvelope, UnexpectedPayload };
using JoinedResult = std::variant<livemesh::client::v1::Envelope, DecodeError>;
```

- **枚举**给一组值起名字。`enum class` 定义一个有作用域的枚举类型，`DecodeError` 是类型名，`DecodeError::UnsupportedVersion` 是其中一个值。读代码的人可以直接看到原因，无需记忆数字和错误的对应关系。
- **模板**允许用指定的类型生成具体类型。`std::variant` 是标准库的类模板。在这里，尖括号内列出两个候选类型，整个 `std::variant<...>` 才是本项目使用的具体类型。这两个候选类型是完整信封和错误枚举。
- **类型别名**给已有类型一个短名字。`using JoinedResult = ...;` 中的等号用来给类型命名。这里没有创建结果对象。执行 `auto result = livemesh::signaling::DecodeJoined(bytes);` 时，才会用函数的返回值初始化变量 `result`。

连起来读，`DecodeJoined` 通过只读引用接收响应字节，返回一个 `JoinedResult`。这次调用正常返回时，里面是校验通过的信封，或者一个具体的解码错误。下面接着看项目里的两个函数和取值示例。

## 为什么用 enum class 表示解码错误

前一节已经能读懂 `DecodeJoined(const std::string& data)` 的参数。现在看返回值中的一种可能。假如客户端收到的是版本 2 的消息，而当前只支持版本 1，应该怎样告诉调用方失败原因？

### 先给错误一个名字

假设我们约定用整数表示解码失败的原因。下面两行是教学例子，数字由我们临时约定。

```cpp
int error = 2;
int room_id = 8888;
```

只看第一行，很难知道 2 代表哪个错误。如果写成 `error = room_id;`，编译器也会接受。对编译器来说，两边都是 `int`。变量名能提醒读代码的人，却不会改变类型检查规则。

可以先给这个数字起名。

```cpp
const int InvalidEnvelope = 2;
int error = InvalidEnvelope;
```

现在能看出这个错误表示信封无效了。但 `error` 仍然是 `int`，依旧能被赋成一个房间号。我们希望编译器也能区分“解码错误”和“普通整数”。这就有了定义一个新类型的理由。

### 定义类型和创建变量是两步

下面是 [codec.hpp](../../client/libs/signaling/include/livemesh/signaling/codec.hpp) 中的定义，按行展开以便阅读。

```cpp
enum class DecodeError {
    MalformedMessage,
    UnsupportedVersion,
    InvalidEnvelope,
    UnexpectedPayload
};
```

**枚举**是通过列出一组有名字的值来定义的类型。`enum class` 是 C++ 定义有作用域枚举的写法。`DecodeError` 是我们取的类型名。花括号里的四个名字称为枚举项，逗号把它们分开，最后的分号结束类型定义。定义写完时，还没有创建名叫 `error` 的变量。

以下示例假设和项目实现一样，在 `livemesh::signaling` 命名空间内使用这个类型。

```cpp
int         room_id = 8888;
DecodeError error   = DecodeError::UnsupportedVersion;
```

| 声明中的位置 | 第一行 | 第二行 |
| --- | --- | --- |
| 变量的类型 | `int` | `DecodeError` |
| 变量的名字 | `room_id` | `error` |
| 初始值 | `8888` | `DecodeError::UnsupportedVersion` |

和上一节的整数变量一样，`error` 可以改成同类型的另一个值。每次读取这个变量，得到的都是它当前保存的那个值。

### class 和两个冒号分别带来了什么

这里的 `class` 和 `enum` 连起来读。每个枚举项的名字属于这个枚举的作用域。`DecodeError::UnsupportedVersion` 读作“在 DecodeError 中查找 UnsupportedVersion”。如果另一个类型也有同名选项，前缀可以说明具体指哪一个。

普通的 `enum` 也能定义枚举。这里选用 `enum class`，还有一个好处是枚举值不会自动变成普通整数。看下面几行，其中每条注释掉的语句都应单独判断。

```cpp
error = DecodeError::InvalidEnvelope;     // 可以，同一种枚举类型
// error = room_id;                      // 错误，不能直接把 int 赋给 DecodeError
// int number = error;                   // 错误，不能隐式把 DecodeError 变成 int
bool invalid = (error == DecodeError::InvalidEnvelope);
```

最后一行的 `==` 比较左右两边的值是否相等。这次结果为 `true`，用来初始化布尔变量 `invalid`。对比上一行有效代码里的 `=`，那一步才会修改已有变量 `error`。

### 从收到的版本号走到错误类型

在 [codec.cpp](../../client/libs/signaling/src/codec.cpp) 中可以找到下面这行。

```cpp
if (response.version() != 1) return DecodeError::UnsupportedVersion;
```

1. `response.version()` 取出对方填写的业务版本号。假设读到 2。
2. `!=` 表示不相等。`2 != 1` 成立，`if` 后面的语句会执行。
3. `return` 结束本次调用。函数的返回类型是 `JoinedResult`，这次它装着错误值 `DecodeError::UnsupportedVersion`。枚举负责给错误命名，决定哪种情况算错误的是上面的判断代码。

| 解码器发现的问题 | 返回结果中存放的枚举值 |
| --- | --- |
| 无法完整解析字节 | `DecodeError::MalformedMessage` |
| 版本不为 1 | `DecodeError::UnsupportedVersion` |
| 请求编号为空或房间编号为零 | `DecodeError::InvalidEnvelope` |
| 载荷没有选中进房响应 `joined` | `DecodeError::UnexpectedPayload` |

有三种名称或数字容易混淆。版本号 2 来自收到的消息。枚举值 `DecodeError::UnsupportedVersion` 由本地 C++ 代码选出。测试日志中的 `UNSUPPORTED_VERSION` 则由[辅助程序](../../client/tests/signaling_interop.cpp)把枚举值转换为文字后输出。客户端判断版本时无需记忆枚举底层的整数编号。

读下一行时可以分两步。先看 [using 给谁起了名字](#using-给谁起了名字)，再看 [JoinedResult 怎样表示两种结果](#joinedresult-怎样表示两种结果)。

## using 给谁起了名字

**问题**　两个独立定义的枚举不能直接互相赋值。假如只是给同一个枚举多取一个名字，赋值时会发生什么？

```cpp
enum class UserState { Offline, Online, Muted };
using State = UserState;

UserState a = UserState::Online;
State b = UserState::Muted;
a = b;
```

这里的 `using State = UserState;` 是**类型别名声明**。从右往左读，已有类型叫 `UserState`，现在也可以写作 `State`。这一行没有创建新类型，也没有创建变量。读后面的代码时，试着把类型名 `State` 换回 `UserState`。

```cpp
UserState a = UserState::Online;
UserState b = UserState::Muted;
a = b;
```

这就能看出 `a = b;` 为什么可以通过编译。两个变量类型相同，赋值后两个对象的值都是 `Muted`。如果接着写 `b = UserState::Offline;`，只有 `b` 会变，`a` 仍然是 `Muted`。

| 写法 | 给谁起名字 | 可以怎样使用 |
| --- | --- | --- |
| `using State = UserState;` | 给类型 `UserState` 起别名 | 可以用 `State` 声明许多不同的变量 |
| `UserState& c = a;` | 给具体对象 `a` 起另一个名字 | 通过 `c` 赋值会改动 `a` |

### 为什么把返回类型叫作 JoinedResult

把 [codec.hpp](../../client/libs/signaling/include/livemesh/signaling/codec.hpp) 里的类型别名展开，函数声明可以写成这样。

```cpp
std::variant<livemesh::client::v1::Envelope, DecodeError>
DecodeJoined(const std::string& data);
```

从 `std::variant` 到最后一个 `>` 合在一起是一个完整的类型。它表达了这个函数正常返回时的两种结果，校验通过的消息信封或具体的解码错误。项目给这整个类型取了一个名字。

```cpp
using JoinedResult = std::variant<livemesh::client::v1::Envelope, DecodeError>;
JoinedResult DecodeJoined(const std::string& data);
```

两种写法声明的是同一个函数。读到 `JoinedResult` 就知道这是解码 `Joined` 响应的结果。想知道结果里能装什么，再回到别名声明看右边。别名能表达用途，但不会增加类型检查，也不会执行解码。真正区分信封和错误的是 `std::variant`。

## 先从两行函数声明读起

[codec.hpp](../../client/libs/signaling/include/livemesh/signaling/codec.hpp) 声明函数的名字、参数和返回类型。[codec.cpp](../../client/libs/signaling/src/codec.cpp) 写出具体步骤。先看头文件最后两个声明。

```cpp
std::string EncodeJoinRoom(std::string request_id, std::uint64_t room_id, std::string nickname);
JoinedResult DecodeJoined(const std::string& data);
```

读函数声明时，先找到函数名，再向右看参数，最后向左看返回类型。

| 函数 | 调用方传入什么 | 调用方得到什么 |
| --- | --- | --- |
| `EncodeJoinRoom` | 请求编号、房间号、昵称 | 一条完整请求的 Protobuf 二进制字节 |
| `DecodeJoined` | 一条完整响应的二进制字节 | `JoinedResult`，其中存放校验通过的信封或错误类别 |

两次调用中间还有 Go 处理请求并生成响应的步骤。下面两行分别沿着请求和响应的方向读。

```text
请求  C++ 参数 ── EncodeJoinRoom ──► 请求字节 ──► Go 读取 JoinRoom
响应  C++ 结果 ◄── DecodeJoined  ── 响应字节 ◄── Go 构造 Joined
```

M0 的[互通测试](../../server/internal/signaling/interop_test.go)通过临时文件交换字节。两个函数只负责数据转换和相应的检查，调用方负责把字节交给对端。

### 为什么编码结果用 std::string

下面是一条教学调用，参数取自[请求编码单测](../../client/tests/signaling_test.cpp)。

```cpp
const auto request_bytes = livemesh::signaling::EncodeJoinRoom(
    "join-0007", 9007199254740993ULL, "小林");
```

这里有三处 `std::string`。输入的请求编号和昵称承载文本，返回值承载序列化后的整条消息。`std::string` 保存长度，能容纳中间带零字节的二进制数据。需要知道消息有多少字节时，读 `request_bytes.size()`。如果把它当作以零结尾的 C 字符串来测长，就可能在中间提前停下。

请求字符串参数按值传入，函数在实现里可以把自己的那份值移动到生成的消息中。传入已有字符串变量时，按值传参可能发生复制。房间号用 `std::uint64_t`，和协议的 `uint64` 对齐。

解码参数 `const std::string& data` 里的 `&` 表示通过引用读取调用方的字节，`const` 表示函数不会通过这个引用改写它们。这样不用为传参再复制整段输入。解析时仍需构造响应对象。

## JoinedResult 怎样表示两种结果

### 变量的类型和当前存放的值

**问题**　`DecodeJoined` 成功时需要交给调用方一条消息，失败时需要说明原因。函数声明只写了一个返回类型，怎样让它表达这两种可能？

先用已经学过的 `int` 和 `UserState` 看看这个机制。

```cpp
enum class UserState { Offline, Online, Muted };
using Value = std::variant<int, UserState>;

Value x = 42;
x = UserState::Muted;
```

`std::variant` 是 C++ 标准库提供的**类模板**。这里可以把模板理解成一份留有类型空位的定义。填入尖括号里的候选类型后，`std::variant<int, UserState>` 整体就表示一个具体类型。我们用 `using` 给它取了别名 `Value`。

一个这样的对象会记录自己当前存着哪种值。沿着上面两条语句看，`x` 的类型始终是 `Value`。

| 执行完哪一句 | 变量 x 的类型 | 当前存放的值的类型 | 当前的值 |
| --- | --- | --- | --- |
| `Value x = 42;` | `Value` | `int` | `42` |
| `x = UserState::Muted;` | `Value` | `UserState` | `UserState::Muted` |

第二句执行后，原来的整数 42 已被替换。这里没有把 42 转换成用户状态。假如第一句写的是 `int x = 42;`，第二句就无法通过编译。声明 `x` 时用的类型决定了它能接受哪些值。

### 解码函数怎样返回消息或错误

回到头文件第 10 至 11 行。

```cpp
enum class DecodeError { MalformedMessage, UnsupportedVersion, InvalidEnvelope, UnexpectedPayload };
using JoinedResult = std::variant<livemesh::client::v1::Envelope, DecodeError>;
```

`enum class` 定义一组有名字的错误类别。写 `DecodeError::MalformedMessage` 就能指明错误原因。`using` 给右边的类型起了一个短名 `JoinedResult`，没有创建对象。

`std::variant` 让这个函数的返回值可以容纳两种类型。每次正常返回时，调用方只拿到其中一种。解码器在失败时只返回错误，调用方就拿不到解到一半的信封。

对照 [codec.cpp](../../client/libs/signaling/src/codec.cpp)，假设收到的响应能解析，但版本号是 2。解码函数走到版本检查时就返回了。下面两行分别摘自两条不同的执行路径。

```cpp
return DecodeError::UnsupportedVersion;  // 版本检查失败
return response;                         // 所有检查通过
```

函数声明要求返回 `JoinedResult`。第一条路径用一个 `DecodeError` 值构造返回结果，第二条路径用一个 `Envelope` 对象构造返回结果。每次调用只走其中一条返回路径。判断版本是否受支持的是解码函数里的 `if`，`std::variant` 负责保存选中的结果，调用方读取前需要判断里面装着哪一种。

| 拿同一条响应做实验 | `DecodeJoined` 的返回值里装着什么 | 调用方能做什么 |
| --- | --- | --- |
| 响应完整、版本为 1、两个 ID 有效、选中 `joined` | `Envelope` | 读出两个 ID 和标题「晚间直播」 |
| 末尾载荷的长度写明了，实际内容少一个字节 | `DecodeError::MalformedMessage` | 处理错误，不能从这次结果里读标题 |

为什么成功时保留整个 `Envelope`？标题在内层 `Joined` 中，`request_id` 和 `room_id` 在外层信封上。拿到整个信封，调用方才能进一步核对这条响应是否对应小林刚才的请求。

### 怎样判断和读取当前的值

**问题**　知道 `Value` 可以存整数或用户状态，怎样知道某个变量此刻存的是哪一种？读错了会发生什么？

接着看[练习中的两个变量](#复制-variant-后再替换其中一个值)。

```cpp
enum class UserState { Offline, Online, Muted };
using Value = std::variant<int, UserState>;

Value a = 100;
Value b = a;
a = UserState::Muted;
```

先判断类型。把 `std::holds_alternative<UserState>(a)` 读成一句问话，“`a` 里面现在存的是 `UserState` 吗？”尖括号里的 `UserState` 指定要检查的类型，圆括号里的 `a` 指定要检查的对象。函数返回的是布尔值 `bool`，只有 `true`（是）和 `false`（否）两种可能。

```cpp
std::holds_alternative<UserState>(a)  // true
std::holds_alternative<int>(a)        // false
std::holds_alternative<int>(b)        // true
```

这里检查的是类型。`Online` 和 `Muted` 都属于 `UserState`，单靠这个判断还分不出用户处于哪种状态。要知道具体的值，再用 `std::get`。

```cpp
if (std::holds_alternative<UserState>(a)) {
    UserState state = std::get<UserState>(a);
    // state 的值是 UserState::Muted
}
```

`if` 在条件为 `true` 时才执行花括号里的代码。这里 `std::get<UserState>(a)` 返回对内部状态对象的引用，左边的 `UserState state` 让我们复制一份值。读完后，`a` 里仍然有原来的 `Muted`。

如果直接写 `std::get<int>(a)`，编译器知道 `int` 在候选列表里，允许这样写。执行到这里时，`a` 实际存着 `UserState`，因此会抛出 `std::bad_variant_access` 异常，表示按错误的类型访问了这个对象。它不会交出之前的 100，也不会把 `Muted` 转成整数。

在[信令测试](../../client/tests/signaling_test.cpp#L70-L72)里，`next` 是一次新的 `DecodeJoined` 调用返回的结果。下面两行先确认里面是信封，再取信封读房间标题。

```cpp
ASSERT_TRUE(std::holds_alternative<Envelope>(next));
EXPECT_EQ(std::get<Envelope>(next).joined().room_title(), "晚间直播");
```

第一行的 `ASSERT_TRUE` 要求条件为真。如果得到了解码错误，测试会在这一行报告失败并退出当前测试函数。通过这一步后，第二行的 `EXPECT_EQ` 才比较实际标题和预期标题。这样能分清“没有拿到信封”和“拿到了信封，但标题不对”。

### 返回引用时需要变量接收吗

**问题**　声明一个引用时要说明它引用谁。那么，函数返回引用时，调用方也必须声明一个变量来接收吗？

先看一条单独的局部变量声明。

```cpp
int& ref;  // 编译错误，声明了局部引用却没有指定它引用哪个对象
```

用一个只做一件事的函数看看返回引用的过程。

```cpp
int& GetNumber(int& number) {
    return number;
}
```

参数里的 `int&` 让 `number` 引用调用方传来的整数。函数名前的 `int&` 表明它返回对一个整数的引用。这里返回的就是对同一个整数的引用。在调用方写下这几行，看看三次调用有什么区别。

```cpp
int a = 100;
GetNumber(a);           // 忽略返回的引用
int b = GetNumber(a);   // 把当前值复制给独立的整数 b
int& c = GetNumber(a);  // 让 c 也引用 a
```

```text
调用 GetNumber(a) 时     number ──→ a [100]
三次调用结束后                 c ──→ a [100]     b [100]
```

三次调用都能找到要引用的整数。第一次调用没有给它增加名字，后两次调用分别演示了复制值和绑定引用。

回到 [codec.hpp](../../client/libs/signaling/include/livemesh/signaling/codec.hpp) 中的类型，下面把 `livemesh::client::v1::Envelope` 简写成 `Envelope`。

```cpp
JoinedResult result = DecodeError::UnsupportedVersion;
std::get<DecodeError>(result);
```

第二行没有声明名为 `ref` 的局部引用。它调用 `std::get`，后者找到 `result` 内部已经存在的错误对象，返回对它的引用。调用方可以直接忽略这个结果。**引用需要有指向的对象，调用方可以不给这个对象再取名字。**

对于同一个 `result`，分别看下面三种调用。

| 写法 | 编译 | 执行到这一行时 |
| --- | --- | --- |
| `std::get<DecodeError>(result);` | 通过 | 取得对错误对象的引用，随后忽略它 |
| `std::get<Envelope>(result);` | 通过 | 抛出 `std::bad_variant_access` |
| `Envelope& env = std::get<Envelope>(result);` | 通过 | 同样抛出异常，`env` 没有完成初始化 |

编译时，按类型调用 `std::get<T>` 要求 `T` 在候选类型列表中恰好出现一次。`Envelope` 和 `DecodeError` 都满足要求。运行时，`std::get` 还要检查当前保存的是哪一种。这里存着 `DecodeError`，所以请求 `Envelope` 会在函数返回引用之前抛出异常。即使调用方打算忽略返回结果，调用本身仍会执行。

### 指针里存的是什么

**问题**　如果想知道 `a` 里有没有整数，有就读取，没有就走另一条处理路径，怎样用一次调用表达这两种结果？先看指针怎样表示“对象在这里”和“没有找到对象”。

```cpp
int n = 100;
int* p = &n;
*p = 200;
```

`n` 是一个整数对象，在内存中有自己的位置。`&n` 取出它的地址。`p` 是一个指针变量，类型 `int*` 表示它可以指向一个整数。第二行把 `n` 的地址保存在 `p` 中。

```text
执行 int* p = &n; 后      p [ n 的地址 ] ───→ n [ 100 ]
执行 *p = 200; 后         p [ n 的地址 ] ───→ n [ 200 ]
```

第三行的 `*p` 表示通过指针访问它指向的对象，这个动作叫**解引用**。在这个例子里，写入 `*p` 就是在写入 `n`，`p` 保存的地址没有改变。

| 写法 | 符号在这里的含义 |
| --- | --- |
| `int& r = n;` | 声明引用，`r` 是 `n` 的另一个名字 |
| `int* p = &n;` | `*` 用于声明指针，右侧的 `&` 取出 `n` 的地址 |
| `*p = 200;` | `*` 用于解引用，修改所指的整数 |

### 指针自己的地址和它保存的地址

指针也是一个对象，所以它有自己的地址。假设整数 `a` 位于 `0x1000`，指针变量 `p` 位于 `0x2000`。这些地址只用于图解。

```cpp
int a = 100;
int& r = a;
int* p = &a;
```

```text
         p 自己的位置                    a 的位置
            0x2000                       0x1000
        p [ 0x1000 ] ───────────────→ a [ 100 ] ←── r
             ↑                              ↑
         p 保存的地址                 通过 *p 访问的整数
```

| 表达式 | 它回答的问题 | 例子中的结果 |
| --- | --- | --- |
| `&p` | 指针变量自己在哪里？ | `0x2000` |
| `p` | 指针保存着哪个地址？ | `0x1000`，即 `&a` |
| `*p` | 通过这个地址访问到的整数是多少？ | `100` |

假设另有一个整数 `b`。`r = b;` 会把 `b` 的值写进 `a`，因为引用 `r` 已经绑定到了 `a`。`p = &b;` 会改变指针的指向，两个整数的值都不变。此后通过 `*p` 赋值就会修改 `b`。完整过程见[指针改指向的练习](#指针改指向时什么发生了变化)。

指针还可以取空指针值 `nullptr`，表示它没有指向对象。对空指针解引用来读写对象会导致未定义行为，不能指望程序一定会抛出异常。

```cpp
if (p != nullptr) {
    *p = 200;
}
```

在这个例子中，`p` 要么为空，要么指向仍然存在的整数。检查非空后才通过它写入。在更一般的情况下，还要确保被指向的对象仍然存在。

### get_if 怎样表示没有找到

沿用[上一道练习](#把当前值改为-online-再判断三次调用)的初始状态。

```cpp
enum class UserState { Offline, Online, Muted };
using Value = std::variant<int, UserState>;
Value a = UserState::Online;

int* number = std::get_if<int>(&a);
UserState* state = std::get_if<UserState>(&a);
```

`std::get_if` 接收指向整个 `variant` 的指针，所以这里传入 `&a`。尖括号里的类型指定想找什么。类型匹配时返回指向内部对象的指针，当前没有这种对象时返回 `nullptr`。

```text
&a ──────→ a [ 当前类型 UserState │ 当前值 Online ]
                                           ↑
state ─────────────────────────────────────┘
number = nullptr
```

| 请求的类型 | `std::get<T>(a)` | `std::get_if<T>(&a)` |
| --- | --- | --- |
| `int` | 抛出 `std::bad_variant_access` | 返回 `nullptr` |
| `UserState` | 返回对内部状态的引用 | 返回指向内部状态的指针 |
| `double` | 编译失败 | 编译失败 |

区别发生在运行时类型不匹配的情况下。按类型调用这两个函数都要求指定的类型在候选列表中恰好出现一次。

```cpp
if (state != nullptr) {
    *state = UserState::Muted;
}
```

`!=` 表示“不等于”。这里检查 `state` 是否找到了对象，确认后才通过它修改内部的状态。此时 `a` 保存的是 `UserState::Muted`。如果之后给 `a` 赋一个整数，原来的状态对象就不再存在，不能继续通过旧指针访问它。

在[信令测试](../../client/tests/signaling_test.cpp#L50-L54)中，`result` 是解码结果，`want` 是测试预期的错误值。

```cpp
auto* error = std::get_if<DecodeError>(&result);
ASSERT_NE(error, nullptr);
EXPECT_EQ(*error, want);
```

这里的 `auto* error` 让编译器推断出指针类型 `DecodeError*`。测试先查找错误对象，再要求指针非空，最后比较实际错误值和预期值。如果拿到的是成功的信封，`error` 为空，`ASSERT_NE` 会报告失败并退出当前测试辅助函数，后面的解引用就不会发生。

### 调用方如何取值

下面把[客户端单测](../../client/tests/signaling_test.cpp)和[互通辅助程序](../../client/tests/signaling_interop.cpp)里的取值方式合在一起。假设 `response_bytes` 已经装有 Go 发来的字节。

```cpp
using livemesh::client::v1::Envelope;
using livemesh::signaling::DecodeError;

const auto result = livemesh::signaling::DecodeJoined(response_bytes);
if (const auto* env = std::get_if<Envelope>(&result)) {
    // env 指向 result 内的信封，可以读 env->joined().room_title()
} else {
    const auto error = std::get<DecodeError>(result);
    // 这里可以根据 error 区分具体失败原因
}
```

**为什么又出现了一个 `&`？** 看它写在什么位置。在 `const std::string& data` 中，它跟在类型后面，声明引用。在 `&result` 中，它放在已有变量前面，表示取出这个对象的地址。这里需要地址，因为 `std::get_if` 接收一个指向变体对象的指针。

**指针是什么？** 指针是一种可以存放对象地址的值，也可以是空指针 `nullptr`。这里用它同时表达“找到了信封，信封在这里”和“没有找到信封”两种可能。

1. `std::get_if<Envelope>(&result)` 中的 `<Envelope>` 指定要找的类型。如果当前存放的是信封，函数返回指向它的指针。如果存放的是错误，函数返回 `nullptr`。
2. `const auto* env` 声明一个指向只读对象的指针。`auto` 让编译器推断对象类型，`*` 在这条声明里表示指针。放在 `if` 的圆括号里时，非空指针让程序进入第一个代码块，空指针让程序进入 `else`。
3. `env->joined().room_title()` 中，先通过指针用 `->` 访问它指向的信封，调用 `joined()` 得到响应对象的引用，再用 `.` 调用 `room_title()` 读取标题。使用这个指针时要保证 `result` 还在，里面的信封也没有被替换。

### 四类错误怎么区分

[解码实现](../../client/libs/signaling/src/codec.cpp)按下表顺序检查，遇到第一项失败就返回。

| 顺序 | 检查内容 | 错误类别 |
| --- | --- | --- |
| 1 | 二进制数据能否完整解析 | `MalformedMessage` |
| 2 | 版本是否为 1 | `UnsupportedVersion` |
| 3 | 请求编号是否非空、房间号是否非零 | `InvalidEnvelope` |
| 4 | 载荷是否选中了 `joined` | `UnexpectedPayload` |

留意第 3 项的范围。函数只有响应字节这一个参数，手里没有原请求。它能检查响应带了两个有效 ID。至于两个 ID 是否与原请求相同，由持有原请求信息的[互通辅助程序](../../client/tests/signaling_interop.cpp)比较。因而 `CORRELATION_MISMATCH` 由辅助程序报告，未列入 `DecodeError`。

## 把 oneof 和 variant 放在一起看

| 看哪里 | 要回答的问题 | 本项目的选项 |
| --- | --- | --- |
| [协议定义](../../shared/protobuf/client/v1/signaling.proto)中的 `oneof payload` | 信封里装了什么？ | `join_room`、`joined`，也可能都没选 |
| C++ 函数返回的 `std::variant` | 本次解码交付了什么？ | 通过校验的 `Envelope` 或 `DecodeError` |

假设有人把一条格式正确、版本和两个 ID 都有效的进房**请求**交给 `DecodeJoined`。Protobuf 可以读出 `join_room`。C++ 此处期望的是响应，检查 `has_joined()` 时失败，返回值中就只有 `DecodeError::UnexpectedPayload`。这个例子让我们同时看到两个选择发生的位置。信封内部的选择描述消息内容，函数返回值的选择描述处理结果。

## 回看头文件开头

| 写法 | 在这里起什么作用 |
| --- | --- |
| `#pragma once` | 避免同一个编译单元重复包含这份头文件 |
| `#include "client/v1/signaling.pb.h"` | 引入构建时根据共享协议生成的 C++ 消息类型，包括 `Envelope` |
| `<cstdint>`、`<string>`、`<variant>` | 分别提供这里使用的固定宽度整数、字符串和变体类型 |
| `namespace livemesh::signaling` | 把手写的编解码接口组织在一起。生成类型使用协议包名对应的 `livemesh::client::v1` |

## cm 和 signaling 各是什么意思

**审查时的追问**　2026-12-18

> cm::signaling 你这里还以cm:开头干嘛，还有这个signaling是信号对齐的意思吗？

**解释与纠正**

现在读 `livemesh::signaling::EncodeJoinRoom` 时，可以从右往左看。`EncodeJoinRoom` 是编码进房请求的函数，`signaling` 是它所在的业务信令命名空间，外层的 `livemesh` 对应项目名。中间的两个冒号 `::` 是 C++ 的作用域解析运算符。

**旧前缀的来历**　在 Git 提交 `3ff2c3b` 中，项目名是 CaptionMeet，RTP 库使用了它的首字母缩写 `cm`。信令库最初为了和 RTP 库保持一致也沿用了这个前缀。审查后两个库一起改为 `livemesh`，没有保留旧名别名。

**signaling 在通信里指“信令”。** 客户端用 `JoinRoom` 表达“我想进房”，后台用 `Joined` 回复进房结果。双方用这些消息提出请求、反馈结果或通知状态。英语里“对齐”用 `alignment`，所以“信号对齐”通常写作 `signal alignment`。

在 C++ 中通过 `#include "livemesh/signaling/codec.hpp"` 引入函数声明，构建时链接 `livemesh_signaling`。生成类型 `livemesh::client::v1::Envelope` 的命名空间来自 [signaling.proto](../../shared/protobuf/client/v1/signaling.proto) 的 `package` 声明。这次改名没有改变 Go 收到的 Protobuf 消息格式。

## 续审新版接口能保证什么

2026-12-18 · 这次从调用方的角度读 [codec.hpp](../../client/libs/signaling/include/livemesh/signaling/codec.hpp)。先看一个容易判断错的例子。客户端申请进入 8888 房间，收到一条房间号为 9999 的有效 `Joined` 响应。**解码能成功吗？这条响应能用来确认 8888 的申请吗？**

### 先看函数拿到了哪些信息

```cpp
JoinedResult DecodeJoined(const std::string& data);
```

这个函数只接收响应字节。[实现](../../client/libs/signaling/src/codec.cpp)用局部变量解析本条消息，也没有读取原请求的记录。它能发现房间号为 0，却无法凭 9999 这个数字推断出客户端原本申请的是 8888。

假设原请求是 `join-0007`，目标房间是 8888。下表只改变一项输入，其余字段都符合约定。这里使用小房间号方便阅读。

| 收到的响应 | C++ 解码结果 | 调用方下一步 |
| --- | --- | --- |
| 房间号 8888，选中 `joined` | `Envelope` | 核对请求编号和房间号，两项都匹配 |
| 房间号 0，选中 `joined` | `DecodeError::InvalidEnvelope` | 处理无效信封，不读取标题 |
| 房间号 9999，选中 `joined` | `Envelope` | 与原请求的 8888 对比，报告 `CORRELATION_MISMATCH` |
| 房间号 8888，选中 `join_room` | `DecodeError::UnexpectedPayload` | 收到的是进房申请，无法作为响应交付 |

这解释了为什么 [AC-03](../../openspec/changes/archive/2026-12-19-add-signaling-protobuf/specs/signaling/spec.md) 的关联错误没有出现在头文件的四个枚举值里。实际的 [Go 互通测试](../../server/internal/signaling/interop_test.go) 每次只换错一个 ID。[C++ 辅助程序](../../client/tests/signaling_interop.cpp) 手里同时有原请求的两个 ID 和解码后的响应，能比较两者。在 M0 中，这条路径只验证离线互通。

### 同样是 Envelope，哪里保证了它有效

下面是两种写法的教学对照，假设已经有一份 `response_bytes`。

```cpp
using livemesh::signaling::JoinedResult;

JoinedResult initial{};
const auto decoded = livemesh::signaling::DecodeJoined(response_bytes);
```

`JoinedResult` 是类型别名。第一行变量声明让 `std::variant` 默认构造第一个候选类型 `Envelope`。这时版本为 0，载荷还没选，根本没有调用解码器。即使 `std::get_if<Envelope>(&initial)` 能拿到指针，也只证明它里面装了一个信封。

第二行变量来自 `DecodeJoined`。只有解析、版本、两个 ID 和载荷方向都通过检查，这个函数才会交付信封。当前单测和互通辅助程序都直接使用函数的返回值。读代码时要同时看**变量能装什么**和**谁给它填了值**。

### 编码函数的边界

[编码实现](../../client/libs/signaling/src/codec.cpp)把参数写进信封，再调用 `SerializeAsString()`。例如 `livemesh::signaling::EncodeJoinRoom("join-0007", 0, "小林")` 能产生字节，函数本身没有检查房间号是否为零。[Go 解码器](../../server/internal/signaling/codec.go) 读到的房间号为 0 时会返回 `INVALID_ENVELOPE`。当前规格要求接收端拒绝此类输入。拿到请求字节只说明完成了编码，不能据此判断后台会接受请求。

**本次审查结论**　按 M0 范围，接口、实现和调用方的分工一致。需要留意的是，单独构造的 `JoinedResult` 没有经过解码校验，且单条响应通过校验后仍需与原请求匹配。

## 引用练习里有几个整数对象

**问题**　执行下面的代码后，`a`、`b`、`c` 分别是多少？为什么？一共创建了几个整数对象？

```cpp
int a = 10;
int b = a;
int& c = a;

b = 20;
c = 30;
```

**我的回答**　2026-12-18

> a 是30，b 是 20， c是30，C用了引用，所以C和A其实指向同一块内存区域，修改C等于修改A, B不是引用，修改B不影响A。这段代码创建了两个整数对象，C不是整数对象，C只是整数引用

**解释与纠正**

三个值和对象数量都正确。用 C++ 的术语说，`c` 在声明时绑定到 `a`，成了同一个整数对象的另一个名字。`int b = a;` 则用 `a` 当时的值 10 初始化另一个独立的整数对象。

| 执行到哪里 | 读 a | 读 b | 读 c |
| --- | ---: | ---: | ---: |
| 三行声明完成 | 10 | 10 | 10 |
| `b = 20;` | 10 | 20 | 10 |
| `c = 30;` | 30 | 20 | 30 |

**给同一个对象再加一个只读的名字。** 接着上面的代码写下这几行。

```cpp
const int& d = a;
c = 40;
// d = 50;  // 取消注释会编译失败
```

`d` 也绑定到 `a`。通过 `c` 写入 40 后，通过 `d` 也能读到 40，因为它们访问同一个对象。编译器只禁止通过 `d` 写入。此时依然只有两个整数对象。

这也解释了 [codec.hpp](../../client/libs/signaling/include/livemesh/signaling/codec.hpp) 里的 `DecodeJoined(const std::string& data)`。调用者传入已有的字符串时，函数可以通过 `data` 读取原来的字节。若在函数里误写 `data.clear();`，编译器会拒绝，因为清空字符串需要修改它。

### const 限制了谁

**追问**　逐行判断最后三条赋值语句是否合法。执行 `b = 30;` 后，通过 `c` 能读到多少？

```cpp
int a = 10;
int& b = a;
const int& c = a;

a = 20;
b = 30;
c = 40;  // 这一行使整段代码无法通过编译
```

**我的回答**　2026-12-18

> 1.能执行，a只是正常的整数类型，修改它的值完全是可以的
>
> 2.能执行，执行后C的值是30
>
> 3.不能，因为 const表示引用里的值是不可以被修改的，const限制的是引用对象的值，不是引用本身

**解释与纠正**

三项判断都正确。第 2 题的 30 正好说明第 3 题需要补上“通过哪个名字修改”。这里仅有一个整数对象 `a`，`b` 和 `c` 都绑定到它。`c` 没有单独保存一份整数值。

注释掉最后一行后，执行 `a = 20;`，通过 `c` 读到 20。再执行 `b = 30;`，通过 `c` 就读到 30。**`const int& c = a;` 表示可以通过 `c` 读这个整数，但不能通过 `c` 写这个整数。** 原对象 `a` 仍然可写。

引用的绑定是另一个问题。`b` 和 `c` 一旦初始化，都不能改为绑定其他对象。比如再写 `int x = 50;` 和 `b = x;`，效果是把 50 写入 `a`。以后修改 `x`，`b` 仍然引用 `a`。

回到 [DecodeJoined](../../client/libs/signaling/include/livemesh/signaling/codec.hpp)，`const std::string& data` 同样允许函数调用 `data.size()` 读取长度，同时让编译器拦住 `data.clear()` 这样的写入操作。

## 枚举练习里为什么不能直接赋整数

**问题**　`UserState` 和 `UserState::Online` 各是什么？下面代码结束时，`a`、`b`、`c` 的值分别是什么？最后如果再写 `a = 1;`，能通过编译吗？

```cpp
enum class UserState { Offline, Online, Muted };

UserState a = UserState::Online;
UserState b = a;
UserState& c = a;

b = UserState::Offline;
c = UserState::Muted;
```

**我的回答**　2026-12-18

> 1.是一个类型
>
> 2.枚举类型的一个值
>
> 3.a是Muted, b是Offline, c是Muted
>
> 4.不清楚

**解释与纠正**

前三题都正确。`UserState` 是枚举类型，`UserState::Online` 是这个类型的一个值。`b` 保存独立的副本，`c` 是 `a` 的引用。因此通过 `c` 写入 `Muted` 后，读 `a` 和 `c` 都得到 `Muted`，读 `b` 仍得到 `Offline`。

第 4 题不能通过编译。这个定义没有显式指定数值，三个枚举项依次对应 0、1、2。关键在于**赋值时编译器还要检查类型**。

| 写法 | 等号右侧的类型 | 结果 |
| --- | --- | --- |
| `a = UserState::Online;` | `UserState` | 通过，`a` 和 `c` 都读到 `Online` |
| `a = 1;` | `int` | 编译失败，整数不会自动转换成 `UserState` |

为什么这个限制有用？假设房间号恰好也是 1。若写成 `int room_id = 1;` 再写 `a = room_id;`，就把房间编号当成了用户状态。区分类型能在编译时发现这种误用。

用 g++ 按 C++20 检查上述两种赋值，整数赋值的实际诊断为 `cannot convert 'int' to 'UserState' in assignment`，意思是“赋值时无法将 int 转换成 UserState”。

### 两种枚举的值都对应 1 可以互相赋值吗

**问题**　`Online` 和 `Open` 对应的整数都是 1，最后一行能通过编译吗？为什么？

```cpp
enum class UserState { Offline, Online, Muted };
enum class RoomState { Closed, Open, Paused };

UserState a = UserState::Online;
RoomState b = RoomState::Open;
a = b;
```

**我的回答**　2026-12-18

> 不能编译通过，两者的类型不同

**解释与纠正**

判断正确。两次 `enum class` 分别定义了独立的类型。给 `a` 赋值需要一个 `UserState` 值，C++ 不会自动将 `RoomState` 转换为 `UserState`。用户在线和房间开放描述的是两件事，恰好都用 1 表示也不能混用。接下来可以对照 [using 声明的类型别名](#using-给谁起了名字)。

## 类型别名练习里的两个变量

**问题**　`State` 是新的独立类型吗？`a = b;` 能通过编译吗？执行完后两个变量各是什么值？`using` 这一行创建了对象吗？

```cpp
enum class UserState { Offline, Online, Muted };
using State = UserState;

UserState a = UserState::Online;
State b = State::Muted;

a = b;
b = State::Offline;
```

**我的回答**　2026-12-18

> 1.不是
>
> 2.可以，两个都是同一类型
>
> 3.a是Muted, b是Offline
>
> 4.没有创建对象

**解释与纠正**

四题都正确。`using` 给已有类型取了另一个名字，`State::Muted` 和 `UserState::Muted` 也就指同一个枚举值。创建两个对象的是声明 `a` 和 `b` 的两行。`a = b;` 复制了当时的值 `Muted`。随后只修改 `b`，所以 `a` 保留 `Muted`，`b` 变成 `Offline`。**两个对象可以有相同的类型，各自保存独立的值。**

## 复制 variant 后再替换其中一个值

**问题**　`Value` 是什么？最后一行执行后，`a` 自身是什么类型？`a` 和 `b` 各自保存的值是什么类型、什么内容？`a` 里还保留着 100 吗？

```cpp
enum class UserState { Offline, Online, Muted };
using Value = std::variant<int, UserState>;

Value a = 100;
Value b = a;
a = UserState::Muted;
```

**我的回答**　2026-12-18

> 1.Value是std::variant\<int, UserState>别名，是一个类型
>
> 2.a自身类型是Value
>
> 3.数据类型是UserState, 值是Muted
>
> 4.数据类型是int,值是100
>
> 5.没有保存了，被Muted覆盖了

**解释与纠正**

五题都正确。`Value` 是类型 `std::variant<int, UserState>` 的别名。创建 `b` 时复制了 `a` 当时保存的整数，所以之后两个 `Value` 对象能各自保存不同的内容。

```text
执行 Value b = a; 后         执行 a = UserState::Muted; 后
a [ int       │ 100 ]   →   a [ UserState │ Muted ]
b [ int       │ 100 ]   →   b [ int       │ 100   ]
```

“覆盖”准确表达了旧值已不可读取。具体来说，`a` 内部原来那个 `int` 对象的生命周期结束了，随后创建了一个值为 `Muted` 的 `UserState` 对象。外层的 `a` 始终是同一个 `Value` 对象。

## 判断和读取解码结果的练习

**问题**　前两个判断各返回什么？第三行的 `error` 是什么值？第四行能通过编译吗，运行时会发生什么？

```cpp
using JoinedResult = std::variant<livemesh::client::v1::Envelope, DecodeError>;
JoinedResult result = DecodeError::UnsupportedVersion;

std::holds_alternative<DecodeError>(result);                    // 1
std::holds_alternative<livemesh::client::v1::Envelope>(result); // 2
DecodeError error = std::get<DecodeError>(result);              // 3
std::get<livemesh::client::v1::Envelope>(result);               // 4
```

**我的回答**　2026-12-18

> 1.返回true
>
> 2.返回true
>
> 3.UnsupportedVersion
>
> 4.不能通过，会报错，std::get<>()返回的是一个引用，引用需要有变量来承接的，但是当前没有

**解释与纠正**

第 1、3 题正确。第 4 题也记对了一个细节，在这个例子中 `std::get` 成功时会返回引用。关键在于区分类型允许存什么、对象此刻存着什么，以及调用方怎样使用返回结果。

```text
JoinedResult 的候选类型     Envelope 或 DecodeError
result 当前保存的类型       DecodeError
result 当前保存的值         DecodeError::UnsupportedVersion
```

1. `true`。当前确实存着一个 `DecodeError` 值。
2. `false`。`Envelope` 是可能的结果之一，这次却没有信封。`std::holds_alternative` 检查当前内容。
3. `error` 的值是 `DecodeError::UnsupportedVersion`。这里复制了错误值，`result` 中的内容没有改变。
4. 能通过编译。执行时 `std::get<Envelope>` 找不到当前要取的信封，抛出 `std::bad_variant_access`。给左边加一个接收变量也无法改变这个结果。详见[返回引用时需要变量接收吗](#返回引用时需要变量接收吗)。

### 巩固练习中哪些调用能通过编译

**问题**　每一题都从同一个初始状态独立开始。第 1 题的判断结果是什么？第 2、3 题各自能否通过编译，执行时会发生什么？第 4 题执行后，`a` 内部的整数是多少，为什么？

```cpp
enum class UserState { Offline, Online, Muted };
using Value = std::variant<int, UserState>;
Value a = 100;
```

| 题号 | 单独执行的代码 |
| --- | --- |
| 1 | `std::holds_alternative<UserState>(a);` |
| 2 | `std::get<int>(a);` |
| 3 | `UserState& state = std::get<UserState>(a);` |
| 4 | `int& b = std::get<int>(a);` 随后执行 `b = 200;` |

**我的回答**　2026-12-18

> 1.false
>
> 2.100
>
> 3.不能
>
> 4.200，因为b是它的引用，b=200 这里值改变了，所以a也变了

**解释与纠正**

1. 正确。`a` 当前保存着整数，所以判断它是否保存着 `UserState` 得到 `false`。
2. 能通过编译并正常执行。100 是被引用的整数的值。`std::get<int>(a)` 返回对这个整数的引用，调用方随即忽略了它。这行代码没有打印任何内容，`a` 内部仍保存着 100。
3. 如果“不能”指无法正常取到用户状态，判断正确。这一行**能通过编译，运行时会抛出 `std::bad_variant_access`**。`UserState` 在候选类型中，但 `a` 此时存着 `int`。右边的调用抛出异常，左边的 `state` 没有完成初始化。
4. 正确，结果是 200。更精确地说，`b` 引用的是 `a` 内部那个 `int` 对象。通过 `b` 写入 200 就修改了这个整数，外层 `a` 仍然是 `Value` 类型。

把第 2、3 题和请求 `double` 的情况放在一起。编译时先看请求的类型在候选列表中是否恰好出现一次，运行时再看这个对象此刻存着什么。

| 独立调用 | 编译阶段 | 运行阶段 |
| --- | --- | --- |
| `std::get<int>(a)` | 通过，候选中有 `int` | 成功，当前存着整数 100 |
| `std::get<UserState>(a)` | 通过，候选中有 `UserState` | 抛出异常，当前存着整数 100 |
| `std::get<double>(a)` | 失败，候选中没有 `double` | 没有运行阶段 |

### 把当前值改为 Online 再判断三次调用

**问题**　下面 A、B、C 三行分别独立判断。哪些能通过编译？通过编译的调用在运行时会发生什么？

```cpp
enum class UserState { Offline, Online, Muted };
using Value = std::variant<int, UserState>;
Value a = UserState::Online;

std::get<int>(a);        // A
std::get<UserState>(a);  // B
std::get<double>(a);     // C
```

**我的回答**　2026-12-18

> A:编译通过，运行时抛出异常
>
> B:编译通过，正常运行
>
> C: 编译失败

**解释与纠正**

三项都正确。和上一题相比，候选类型仍是 `int` 和 `UserState`，只改变了当前的值。所以 A、B 依旧能通过编译，两者在运行时的结果却交换了。

- A 请求 `int`。当前存着 `UserState`，运行时抛出 `std::bad_variant_access`。
- B 请求 `UserState`。当前类型匹配，得到对内部状态对象的引用，读到的值为 `UserState::Online`。
- C 请求 `double`。这个类型不在候选列表中，编译失败。

如果 A 的类型不匹配是程序预料中的情况，可以用 [std::get_if 检查并获取指针](#get_if-怎样表示没有找到)。

## 指针改指向时什么发生了变化

**问题**　`p` 是什么类型，初始化时保存什么？第一次通过 `*p` 写入后，`a` 是多少？执行 `p = &b;` 时什么发生了变化？最后 `a`、`b`、`*p` 分别是多少？

```cpp
int a = 10;
int b = 20;
int* p = &a;
*p = 30;
p = &b;
*p = 40;
```

**我的回答**　2026-12-18

> 1.p是指针
>
> 2.p保存的是a的地址
>
> 3.a是30
>
> 4.p的地址变成b的地址
>
> 5.a是30，b是40，\*p是40

**解释与纠正**

第 1 题判断对了，完整类型是 `int*`，即指向整数的指针。第 2、3、5 题都正确。第 4 题说成“`p` **保存的地址**从 `&a` 变成了 `&b`”更准确。`p` 自己的地址写作 `&p`，整个过程中没有变化。

沿用[地址图解](#指针自己的地址和它保存的地址)，假设 `&a` 为 `0x1000`，`&p` 为 `0x2000`，`&b` 为 `0x3000`。

| 执行完这行 | `&p` | `p` 保存的地址 | `*p` | `a` | `b` |
| --- | --- | --- | --- | --- | --- |
| `int* p = &a;` | `0x2000` | `0x1000`（`&a`） | 10 | 10 | 20 |
| `*p = 30;` | `0x2000` | `0x1000`（`&a`） | 30 | 30 | 20 |
| `p = &b;` | `0x2000` | `0x3000`（`&b`） | 20 | 30 | 20 |
| `*p = 40;` | `0x2000` | `0x3000`（`&b`） | 40 | 30 | 40 |

最值得留意的是第三行。此时还没有给 `b` 写入 40，读 `*p` 就已经得到 20 了，因为现在读的是 `b`。看赋值号左边就能分清写入的目标，`p = &b;` 改指向，`*p = 40;` 改所指对象的值。

## get_if 找不到对象时指针里有什么

**问题**　`&a` 表示什么？`p` 指向谁，`q` 保存什么？条件成立吗？执行完 `if` 后 `a` 保存什么？如果此时再执行 `*q = UserState::Muted;` 会发生什么？

```cpp
enum class UserState { Offline, Online, Muted };
using Value = std::variant<int, UserState>;

Value a = 100;
int* p = std::get_if<int>(&a);
UserState* q = std::get_if<UserState>(&a);

if (p != nullptr) {
    *p = 200;
}
```

**我的回答**　2026-12-18

> 1.&a表示a的地址
>
> 2.p只想存放100的这个地址
>
> 3.q保存的是指针，因为get_if返回的是指针
>
> 4.成立，std::get_if\<int>(&a) 能获取到值，是100
>
> 5.200,因为\*p = 200;
>
> 6.q的指针指向一块保存`UserState::Muted`内存区域

**解释与纠正**

1. 正确。`&a` 取的是整个 `Value` 对象的地址，传给 `std::get_if` 用来查找内部对象。
2. 理解正确。`p` 指向 `a` 内部的那个整数对象。它的值一开始是 100，之后会变成 200。
3. 说对了返回类型，还要看返回值。`q` 的类型是 `UserState*`。这次 `a` 里只有整数，找不到 `UserState` 对象，所以 `q` 的值是 `nullptr`。
4. 条件成立。`std::get_if<int>(&a)` 返回指向整数的指针，读 `*p` 才得到 100。即使整数的值是 0，只要找到了这个整数对象，`p != nullptr` 就成立。
5. 正确。`*p = 200;` 修改了 `a` 内部的整数。`a` 当前保存的类型仍然是 `int`。
6. `*q = UserState::Muted;` 能通过编译，但这里 `q` 为空。通过空指针写入会导致**未定义行为**，程序可能崩溃，也没有保证会抛出异常。

```text
执行 if 前     p ───→ a 内部的 int [100]     q = nullptr
执行 if 后     p ───→ a 内部的 int [200]     q = nullptr
```

### 给 q 赋值和给它指向的对象赋值

看等号左边，决定这行代码要写入哪个对象。`UserState::Muted` 是一个枚举值，写出它不会自动为 `q` 找到一个可写的对象。

| 操作 | 写入的目标 | 效果 |
| --- | --- | --- |
| `a = UserState::Muted;` | 整个 `variant` 对象 | 让 `a` 改为保存用户状态 |
| `q = std::get_if<UserState>(&a);` | 指针变量 `q` | 重新查找，把得到的地址或空指针保存到 `q` |
| `*q = UserState::Muted;` | `q` 指向的状态对象 | 要求已有可写的状态对象，修改它的值 |

如果目标只是让 `a` 保存 `Muted`，直接给 `a` 赋值即可。若要练习通过指针修改状态，可以从上面的 `if` 结束处接着写，跳过对空指针的错误写入。

```cpp
a = UserState::Online;              // a 开始保存用户状态，q 仍为空
q = std::get_if<UserState>(&a);     // 重新查找，q 现在指向这个状态
if (q != nullptr) {
    *q = UserState::Muted;          // 通过 q 把 Online 改成 Muted
}
```

`std::get_if` 只在调用时查找一次。给 `a` 换了内容，原来的 `q` 不会自动更新。另外，原来那个整数对象的生命周期已经结束，不能再通过旧的 `p` 读写整数。

[回到学习索引](README.md) · [回顾 oneof](signaling.md#oneof-记录了什么)
