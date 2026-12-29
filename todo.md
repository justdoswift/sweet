# Todo

## bash 递归 grep 扫大目录超时（2026-12-29）— 已修复

- 现象：在 Sweet 会话里执行 `grep -rl "sweet-analysis" ~/Documents/coolweb ~/worktrees ~/.sweet`，递归扫描了所有仓库（含 `node_modules`、`build`、`.git`、`jobs` 等大目录），跑满 300 秒被默认超时杀掉，界面长时间显示「正在运行 bash」。
- 原因：命令没有限定目录和排除项，扫描范围过大；同时本机有 `mygo build -upload`、VMPal 虚拟机等占用 CPU，进一步拖慢。
- 影响：单次 bash 卡满 300 秒，浪费上下文与时间。
- 修复（2026-12-29）：
  1. 递归搜索（grep -r/-R、rg、ag、ack、find、fd、tree、du、ls -R）与 git 历史搜索（git grep、git log -S/-G/--pickaxe/--all）默认 10 秒上限（`SWEET_SEARCH_TIMEOUT` 可调），到点打断而不是等满 300 秒；超时提示改用 `tools.search`、缩小路径、排除 node_modules/.git/build/jobs、git 历史加路径/版本范围；都压不到 10 秒内就告诉用户并询问是否接受长时间检索。
  2. 新增 `search` 工具（ripgrep 后端，缺 rg 时回退 Node 遍历；默认尊重 .gitignore、跳过隐藏文件与 node_modules/.git/build/jobs；支持 glob/ignoreCase/literal/filesOnly/maxResults）。
  3. 网络/安装命令（curl/wget、git clone/fetch/pull/push、npm/pnpm/yarn/pip/brew/cargo/go get|install|mod download、uv 等）未显式传 timeout 时首探 30 秒（`SWEET_NETWORK_TIMEOUT`），显式 timeout 最高 600 秒（`SWEET_NETWORK_MAX_TIMEOUT`）；超时后要求按已下载量估算速度与总时长，预测超过 10 分钟就告警用户并换方式，否则用显式 timeout 或 background 继续。
- 分析（Sweet 真实会话日志）：递归搜索 359 次共 1311s（最长 300s×2、163s）；网络/安装 43 次共 614s（最长 191s、90s、87s）；git 历史搜索 47 次共 83s（最长 60s）；长 sleep 轮询 45 次（均来自实验脚本）按要求忽略。
- 测试：`sweet/harness_search_timeout_test.go`、`sweet/harness_search_tool_test.go`、`sweet/harness_network_timeout_test.go`。
