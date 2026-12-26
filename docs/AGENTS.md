# AGENTS.md (`docs/`)

本目录记录 LiveMesh 的开发制度、版本范围、技术方案、验收步骤和学习笔记。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `AGENTS.md` | 文件 | 文档索引与维护约定 |
| [`qa/`](qa/README.md) | 目录 | 专题完整讲解、学习问答、开发者原答和纠正，详见其内部 AGENTS.md |
| [`baseline.md`](baseline.md) | 文件 | 工程迁移后的构建基线、复核步骤、已知警告及历史测试范围 |
| [`development.md`](development.md) | 文件 | OpenSpec 规格管理、闭环切片、分层 TDD、验收归档及 `/accept` 本地 Git 收尾 |
| [`m2-joint-acceptance.md`](m2-joint-acceptance.md) | 文件 | M2.1–M2.6c 联合验收汇总、三次重启演练证据与 M3 准入边界 |
| [`m4-capacity-report.md`](m4-capacity-report.md) | 文件 | M4 固定环境容量评估、基准与 `pprof` 单变量调优前后对比报告（`AC-95`–`AC-96`） |
| [`cpp-notes.md`](cpp-notes.md) | 文件 | 按项目实例整理 C++ 语法、常见误解和复习题 |
| [`protobuf-notes.md`](protobuf-notes.md) | 文件 | 用进房消息讲解 Protobuf、C++ 与 Go 编解码、字段兼容和复习题 |

## 模块约束

- 区分待讨论的建议和开发者已确认的规格。需求、验收场景或关键设计变化时，同步更新相应记录。
- 根据[开发制度](development.md)分别记录技术验证与人工验收。Agent 可依据实测证据记录 `Verified`，仅在开发者明确验收后记录 `Accepted`。注明实际范围和未验证项，模拟结果与真实联调分开记录。
