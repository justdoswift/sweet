# Todo

## bash 递归 grep 扫大目录超时（2026-12-29）

- 现象：在 Sweet 会话里执行 `grep -rl "sweet-analysis" ~/Documents/coolweb ~/worktrees ~/.sweet`，递归扫描了所有仓库（含 `node_modules`、`build`、`.git`、`jobs` 等大目录），跑满 300 秒被默认超时杀掉，界面长时间显示「正在运行 bash」。
- 原因：命令没有限定目录和排除项，扫描范围过大；同时本机有 `mygo build -upload`、VMPal 虚拟机等占用 CPU，进一步拖慢。
- 影响：单次 bash 卡满 300 秒，浪费上下文与时间。
- 建议：查文件时只针对具体文件或目录，并排除 `node_modules`、`.git`、`build`、`jobs`；需要全盘搜索时先限定范围或加 `--exclude-dir`。
