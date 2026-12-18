# signaling Specification

## Purpose

LiveMesh 的 Windows 客户端和 Go 后台需要从同一份 Protobuf 业务信封中还原消息类型、请求关联标识、房间编号和中文文本。通过离线交换进房请求与响应，双方可以在接入网络前验证字段兼容性和拒绝条件。

## Requirements

### Requirement: 双向读取业务信封

双方 SHALL 以一条原始二进制 `Envelope` 为输入单位，按版本、载荷分支与字段值判定互通。请求为 `JoinRoom`，响应为 `Joined`。文本使用 UTF-8，房间编号保留无符号 64 位精度。

#### Scenario: AC-01 Go 读取 C++ 发出的请求

- **GIVEN** C++ 构造版本 1 的 `JoinRoom`，请求 ID 为 `join-0007`，房间 ID 为 `9007199254740993`，昵称为「小林」
- **WHEN** Go 读取 C++ 本次编码的二进制消息
- **THEN** Go 识别版本 1 和 `JoinRoom`，逐字段读回上述请求 ID、房间 ID 和昵称

#### Scenario: AC-02 C++ 读取 Go 发出的响应

- **GIVEN** Go 已解码 AC-01 的请求
- **WHEN** Go 从该请求复制两个 ID，生成版本 1 的 `Joined`，房间标题为「晚间直播」，由 C++ 读取本次编码结果
- **THEN** C++ 识别版本 1 和 `Joined`，读回「晚间直播」，且两个 ID 均与原请求一致

### Requirement: 请求与响应关联

离线验收 SHALL 按 `request_id` 和 `room_id` 同时匹配本轮请求与响应。关联检查独立于单条消息的解码，不要求维护线上会话。

#### Scenario: AC-03 区分不同请求并发现串包

- **GIVEN** 第二组合法请求使用 `join-0008` 和房间 `8888`
- **WHEN** 重复双向交换并分别核对两组响应，再仅替换其中一个响应的请求 ID 或房间 ID 为另一组的值
- **THEN** 两组原始响应均匹配各自的请求，两种替换均报告 `CORRELATION_MISMATCH`，不得判定互通成功

### Requirement: 兼容新增字段

版本 1 中含有已知载荷的消息 SHALL 允许额外的合法未知普通字段。接收方须保留已知字段的语义。

#### Scenario: AC-04 两端跳过未知普通字段

- **GIVEN** 分别在有效请求与响应的信封末尾加入未定义的字段 100，类型为 varint，值为 7
- **WHEN** Go 读取扩展请求，C++ 读取扩展响应
- **THEN** 两端均成功，版本、分支、两个 ID 和已知文本分别与未扩展消息一致

### Requirement: 拒绝不支持的信令版本

双方 SHALL 仅接受 `version = 1`。遇到不支持的版本，返回 `UNSUPPORTED_VERSION`，不交付消息或发出成功响应。

#### Scenario: AC-05 区分新版本和新增字段

- **GIVEN** 请求和响应的二进制结构合法，分别以版本 2、显式 0 和省略版本作为输入
- **WHEN** Go 与 C++ 分别读取各自方向的样例
- **THEN** 每一例均返回 `UNSUPPORTED_VERSION`，不得按版本 1 继续处理

### Requirement: 拒绝损坏的二进制数据

双方 SHALL 对无法完整解析的 Protobuf 数据返回 `MALFORMED_MESSAGE`。解析失败时不得交付部分字段。

#### Scenario: AC-06 截断长度限定字段

- **GIVEN** 请求和响应中最后一个字段为有内容的长度限定载荷，长度前缀完整
- **WHEN** 移除载荷末尾一个字节后分别交给 Go 与 C++ 读取
- **THEN** 两端均返回 `MALFORMED_MESSAGE`，随后读取完整样例仍能成功

### Requirement: 校验信封完整性

双方 SHALL 在解析成功后依次检查版本、关联字段、预期载荷。缺少有效关联字段或载荷的信封不得交付，失败时只报告最先命中的错误类别。

#### Scenario: AC-07 缺少关联字段

- **GIVEN** 版本 1 的请求或响应有正确载荷
- **WHEN** 接收方读到空或缺失的请求 ID，或为零或缺失的房间 ID
- **THEN** Go 与 C++ 对各自方向的所有样例返回 `INVALID_ENVELOPE`

#### Scenario: AC-08 缺少可识别的预期载荷

- **GIVEN** 版本 1 和两个 ID 均有效
- **WHEN** 信封无载荷、只带未知载荷字段，或 Go 收到 `Joined`、C++ 收到 `JoinRoom`
- **THEN** 两端各自拒绝不符合方向的输入，返回 `UNEXPECTED_PAYLOAD`，不把未知字段解释成进房消息
