# AGENTS.md (`.claude/skills/accept/`)

提供 LiveMesh 手动验收和本地 Git 收尾的入口。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `AGENTS.md` | 文件 | 本技能的维护约定 |
| [`SKILL.md`](SKILL.md) | 文件 | `/accept` 命令入口，转交项目开发制度执行 |

## 模块约束

- 保持仅供开发者显式调用，不添加关键词触发或推送行为。
- 本地收尾条件以[开发制度](../../../docs/development.md#accept-本地收尾)为准。
