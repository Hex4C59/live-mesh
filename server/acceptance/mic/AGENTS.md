# AGENTS.md (`server/acceptance/mic/`)

嘉宾麦位、弹幕与点赞的黑盒验收（`sessiontest`）。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `AGENTS.md` | 文件 | 目录索引与维护约定 |
| `mic_test.go` | 文件 | 麦位流程、可见范围、故障与联合演示 |
| `chat_session_test.go` | 文件 | 真实 Windows 三端弹幕、离房、麦位和换场演示 |
| `likes_session_test.go` | 文件 | 真实 Windows 三端点赞、麦位切换、重进初值和按场核对贡献 |
