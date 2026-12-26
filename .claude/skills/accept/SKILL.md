---
name: accept
description: 验收 LiveMesh 的一个任务并在本地提交、快进合入 main、清理对应开发分支，不推送。
disable-model-invocation: true
argument-hint: "[OpenSpec 变更名或任务名]"
---

# 验收并完成 LiveMesh 本地收尾

任务：$ARGUMENTS

仅在开发者显式调用 `/accept` 时执行。从仓库根目录读取 `AGENTS.md` 和 `docs/development.md`，按开发制度中“`/accept` 本地收尾”逐步执行。命令只授权已验收任务的本地提交、快进合入本地 `main`、删除已合并的对应本地开发分支；不推送、不部署、不删除工作树。任务不明确时先询问，检查或 Git 操作失败时按开发制度停止并报告。
