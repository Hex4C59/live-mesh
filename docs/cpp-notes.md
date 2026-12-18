# LiveMesh · C++ 语法学习笔记

按项目里遇到的问题查阅。第一组例子来自旧练习的 [SFU 转发函数](#怎样读懂函数) 和 [转发测试](#怎样从测试读出需求)。复习时先读代码，试着用一句话说出它做了什么，再展开文末的答案。

## 快速查找

| 看到的写法 | 想弄懂的问题 |
| --- | --- |
| `[[nodiscard]]`、`/*ready*/`、`noexcept`、`return {};` | [怎样读懂函数](#怎样读懂函数) |
| `#include`、`#pragma once`、`inline` | [为什么函数能写在头文件里](#为什么函数能写在头文件里) |
| `namespace`、`::`、`using` | [名字从哪里来](#名字从哪里来) |
| `constexpr`、`const`、`std::bitset`、`0b` | [怎样读懂席位集合](#怎样读懂席位集合) |
| `TEST`、`EXPECT_EQ`、`EXPECT_TRUE` | [怎样从测试读出需求](#怎样从测试读出需求) |
| 想检查自己是否理解 | [复习题](#复习题) |

## 怎样读懂函数

下面是写第一组测试时用的**占位实现**。它总是返回空集合，方便确认哪些测试能发现转发逻辑缺失。

```cpp
[[nodiscard]] inline SeatMask forward_targets(
    SeatMask /*ready*/, std::size_t /*sender*/) noexcept {
    return {};
}
```

先找函数名 `forward_targets`。往左看，它返回一个 `SeatMask`。往右看，调用者要传入一个席位集合和一个发送者编号。最后再看修饰它的语法。

| 写法 | 在这里怎么理解 |
| --- | --- |
| `[[nodiscard]]` | C++17 属性。直接丢弃调用结果时，编译器通常会发出警告。项目启用了 `-Werror`，这类警告会导致构建失败。 |
| `inline` | 让这份函数定义可以随头文件出现在多个编译单元中，具体条件见下一节。 |
| `SeatMask /*ready*/` | 注释保留了参数的用途。编译器看到的是一个没有名字的按值参数，调用时仍然必须传入它。 |
| `std::size_t /*sender*/` | 第二个参数也是未命名参数。`std::size_t` 是无符号整数类型，可用于索引。它能表示 4，但四个席位的合法编号只有 0 到 3。 |
| `noexcept` | 如果异常逃出这个函数，程序会调用 `std::terminate`。例如将来使用可能抛出越界异常的 `bitset::test` 时，要先检查编号。 |
| `return {};` | 用空的花括号列表初始化返回值。这里的返回类型是 `SeatMask`，结果为 `0000`。换成其他返回类型时，含义取决于该类型的初始化规则。 |

### 直接丢弃和使用返回值有什么区别

下面两行分别展示两种调用方式，假设 `ready` 和 `sender` 已经定义。

```cpp
forward_targets(ready, sender);                     // 结果被丢弃，通常会收到警告
const bool nobody = forward_targets(ready, sender).none();  // 用结果判断是否无人接收
```

第二行先得到一个临时的席位集合，再用点号调用它的成员函数 `none()`。变量 `nobody` 保存判断结果。即使没有单独保存集合，也已经使用了返回值。

### 参数名什么时候该写回来

占位函数还用不到参数。省略名字能避免项目的未使用参数警告。正式计算时要写成 `SeatMask ready, std::size_t sender`，函数体才能通过这两个名字读取参数。调用者的写法始终是 `forward_targets(all, 0)`。

## 为什么函数能写在头文件里

一个 `.cpp` 文件经过预处理，连同它包含进来的头文件内容，形成一个编译单元。理解下面三行时，先分清是在讨论一个编译单元，还是多个编译单元。

| 写法 | 解决的问题 |
| --- | --- |
| `#include "sfu/forwarding.hpp"` | 让当前源文件能看到这个头文件里的声明和定义。测试目标的包含目录里有 `src/`，所以能从 `sfu/` 开始写路径。 |
| `#pragma once` | 告诉支持该指令的编译器，在同一个编译单元中只处理这个头文件一次。其他 `.cpp` 仍会各自包含它。 |
| `inline` | 对这里具有外部链接的函数，C++ 允许它在不同编译单元中有符合单一定义规则（ODR）的相同定义。把定义放在同一个头文件里有助于保持一致。 |

**容易混淆的地方**　编译器会自行决定是否把函数体展开到调用位置。`inline` 不能保证省去函数调用，也不保证运行得更快。

项目里还有另一种组织方式。[rtp.hpp](../client/libs/protocol/include/livemesh/protocol/rtp.hpp) 声明函数，[rtp.cpp](../client/libs/protocol/src/rtp.cpp) 提供一份定义。这样修改函数体时，通常只需重新编译对应的实现文件并重新链接。修改头文件中的函数体，则可能让多个包含它的文件重新编译。

## 名字从哪里来

当前客户端用 `livemesh::protocol` 和 `livemesh::signaling` 组织两个库的接口，见[信令接口讲解](qa/signaling-codec.md#cm-和-signaling-各是什么意思)。下面的四席位练习沿用归档时的历史名称。

```cpp
// forwarding.hpp
namespace cm::sfu {
inline constexpr std::size_t kSeatCount = 4;
using SeatMask = std::bitset<kSeatCount>;
}
```

`namespace cm::sfu` 表示在 `cm` 内部的 `sfu` 命名空间。用作用域解析符 `::` 可以写出完整名称 `cm::sfu::SeatMask`。

```cpp
// sfu_forwarding_test.cpp
namespace {
using cm::sfu::SeatMask;
using cm::sfu::forward_targets;
// 测试写在这里
}
```

- **带等号的 `using`** 为类型起别名。`SeatMask` 和 `std::bitset<4>` 在这里是同一种类型。
- **不带等号的这两条 `using` 声明** 把已有名称引入当前作用域，后面的测试可以省略 `cm::sfu::` 前缀。
- **匿名命名空间** `namespace { ... }` 让其中定义的辅助函数等只在当前编译单元内使用。两个测试文件可以各自定义同名辅助函数，不会因此在链接时冲突。

## 怎样读懂席位集合

```cpp
inline constexpr std::size_t kSeatCount = 4;
using SeatMask = std::bitset<kSeatCount>;
const SeatMask all{0b1111};
```

- `constexpr` 要求这里的席位数能在编译期确定，正好可以用作 `std::bitset<N>` 的模板实参。`inline` 在这里修饰变量，允许多个编译单元通过头文件共享这个常量。
- `const` 表示初始化后不能修改 `all`。一般情况下，`const` 对象的初始值也可以来自运行时。
- `0b` 是二进制整数前缀。`0b1111` 和十进制的 `15` 数值相同。花括号把这个数用于初始化四位集合。
- `std::bitset<4>` 的长度固定。它让四个席位的状态一目了然，代价是不能在运行时直接把同一对象扩展成六个席位。

**读位集合时，从右边的第 0 位开始。** 输入的 1 表示该成员已准备好收发，输出的 1 表示应向该成员转发。

| 从左往右读 | D | C | B | A |
| --- | --- | --- | --- | --- |
| 席位编号 | 3 | 2 | 1 | 0 |
| 输入 `1101` | 1 | 1 | 0 | 1 |
| C 发送时的预期输出 `1001` | 1 | 0 | 0 | 1 |

B 已经离会，C 是发送者，因此只有 A 和 D 收到。下面三个成员函数都返回 `bool`。

| 位集合 | `.none()` 全为 0 | `.any()` 至少一个 1 | `.all()` 全为 1 |
| --- | --- | --- | --- |
| `0000` | true | false | false |
| `1001` | false | true | false |
| `1111` | false | true | true |

## 怎样从测试读出需求

`TEST`、`EXPECT_EQ` 和 `EXPECT_TRUE` 都是 GoogleTest 提供的宏，来自 `#include <gtest/gtest.h>`。下面把项目中一条断言拆开，方便看清每一步。

```cpp
TEST(SfuForwarding, SkipsDepartedReceivers) {
    const SeatMask ready{0b1101};                   // 准备场景
    const SeatMask actual = forward_targets(ready, 2);  // 执行函数
    EXPECT_EQ(actual, SeatMask{0b1001});           // 验证结果
}
```

- **测试套件** `SfuForwarding` 把转发相关的场景归在一起。
- **测试用例** `SkipsDepartedReceivers` 描述一个具体场景，验证离会者不会收到数据。
- **断言** `EXPECT_EQ` 比较两个值是否相等。`EXPECT_TRUE` 检查表达式是否为真。一个用例可以有多条断言，某一条 `EXPECT_*` 失败后，后续断言仍可继续执行。

阅读测试时，先遮住预期值，自己算一遍。这里的占位函数实际返回 `0000`，预期却是 `1001`，所以这条断言应当失败。反过来，测试非法来源时，空集合刚好符合预期。**只有拒绝非法来源的测试通过，还无法证明合法来源能正常转发。**

历史结果与测试范围变化见[旧练习的测试记录](baseline.md#旧练习的测试记录)。

## 复习题

1. 输入是 `0b1011`，发送者编号为 1。哪些人应该收到？用四位二进制怎样表示？
2. `forward_targets(all, 0).none()` 使用了返回值吗？如果把整行改成 `forward_targets(all, 0);` 呢？
3. 头文件有 `#pragma once`，两个 `.cpp` 都包含它。为什么这里的函数定义还要写 `inline`？
4. 为什么 `SeatMask /*ready*/` 仍然要求调用者传参？

<details>
<summary>展开核对答案</summary>

1. A、B、D 在线，排除发送者 B，剩下 D 和 A，写作 `1001`。
2. 第一种写法用返回的集合调用了 `none()`。第二种直接丢弃集合，通常会触发 `[[nodiscard]]` 警告。
3. `#pragma once` 只处理一个编译单元内部的重复包含。两个编译单元仍各有一份函数定义，`inline` 允许满足 ODR 的这些定义共存。
4. 注释只隐藏了名字，参数类型 `SeatMask` 仍然存在，而且没有默认实参。

</details>

## 后续记录模板

每次遇到新语法，保留最小的项目例子，补充到顶部索引。已经记录过的语法可以在原小节追加新场景。

- **代码位置**　链接到源文件，写出当时没看懂的那一行。
- **我的理解**　用自己的话解释这行代码的输入、作用和结果。
- **为什么这样写**　说明项目需要它解决什么问题，改掉后会发生什么。
- **边界与自测**　换一个输入或删掉一个关键字，先预测结果，再记录验证情况。
