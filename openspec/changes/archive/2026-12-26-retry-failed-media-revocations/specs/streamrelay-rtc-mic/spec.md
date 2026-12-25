# Spec Delta: streamrelay-rtc-mic

## MODIFIED Requirements

### Requirement: 下麦与关播撤权结果

`RevokeMic` SHALL 撤销该麦位的两枚 RTC 票据并按上游实际结果回报 `Revoked` 或 `RevokeDenied`；两张票据 MUST 都被尝试，单张失败 MUST NOT 跳过另一张并 MUST 记入待重试记录。`RevokeLive` SHALL 额外撤销该场次全部活动 RTC 票据并遵循同样的全部尝试与失败重试规则。重复撤销同一麦位 MUST 在全部票据确认后幂等回报 `Revoked`，仍有待重试票据时 MUST 回报 `RevokeDenied`。上游撤销失败不得伪造 `Revoked`。

#### Scenario: AC-133 下麦与关播撤权
- **GIVEN** 麦位已获批且两枚 RTC 票据处于活动状态
- **WHEN** 观众下麦；另一次重新获批后主播关播；再注入一次上游撤销失败
- **THEN** 下麦尝试并撤销两枚票据后回报 `Revoked`；关播尝试并撤销同场次全部 RTC 票据；上游撤销失败时其余票据仍被尝试，整体回报 `RevokeDenied`，失败票据进入重试且不伪造成功
