# Sweet

Sweet 是一个独立的终端 coding agent：Go 写的 TUI 通过 JSONL RPC 驱动 Pi，内置自己的 Pi harness 扩展。它从 Gexi 里单独拆出来，有独立的仓库、版本、发布和更新通道；Gexi 只是启动已安装的 `sweet`。

## 安装

```sh
curl -fsSL https://github.com/justdoswift/sweet/releases/latest/download/install.sh | sh
```

安装位置是 `~/.local/share/sweet/versions/<version>/`，`~/.local/share/sweet/current` 指向当前版本，`~/.local/bin/sweet` 是指向它的快捷方式。请确保 `~/.local/bin` 在 PATH 里。

## 使用

```sh
sweet                 # 当前目录打开 TUI
sweet -c              # 继续当前目录最近的会话
sweet "解释这个仓库"    # 单次提问
sweet --version       # 查看版本
sweet --plan-d=false  # 使用原始工具层（回到 Plan A）
sweet --harness-version=0.0.1 # 切换回保留的 0.0.1（当前默认 0.0.2）
sweet --fusion        # 使用 Fusion 编排模式
sweet update          # 检查并安装最新版本
sweet update --check  # 只检查有没有新版本
sweet upgrade         # sweet update 的别名
```

默认使用 0.0.2 harness：Sweet 工具层（bash 默认 300 秒超时、超时后保留后台进程、长输出保留头尾并保存完整文件、edit 返回改动行、read 图片返回路径，并接受常见参数别名）加上 Plan F 提示词（行动前查规则、收尾检查、控制思考 token），并包含 E1 setup 预算修复。版本号不加后缀即稳定版，实验版才加 `-beta`。`--harness-version=0.0.1` 可随时切回保留的 0.0.1（旧 setup 预算行为）；`sweet/harness/VERSIONS.md` 记录两版差异与回滚说明。Plan D/E/G 旧提示词已归档到 `sweet/harness/archive/`，不再加载。`--plan-d=false` 回到旧工具层。

更新只替换版本目录并原子切换 `current` 符号链接；正在运行的会话继续用旧版本，重新打开后生效。

工具调用摘要默认隐藏，输入 `/tools` 可在会话中切换显示，并用 `/tools on`、`/tools off` 直接指定；开关会保存在 `~/.local/share/sweet/settings.json`。

会话中按 `Ctrl+T` 查看用时统计（轮数、步数、LLM 和工具用时、首字延迟、输出速度）。复制图片后在输入框按 `Cmd+V`（或 `Ctrl+V`）即可把图片附到当前提示一起发送。

## 开发

需要 Go、Bun，以及本机已安装的 Pi（默认 `~/.pi/agent/install`，可用 `PI_MANAGED_INSTALL_ROOT` 覆盖）。

```sh
go test ./cmd/sweet ./sweet
./scripts/build.sh                  # 编译 sweet 和同捆的单二进制 pi 到 build/darwin-arm64/bin
./scripts/release.sh                # 在 build/dist 生成 tar.gz、SHA256SUMS、update manifest、install.sh
./scripts/release.sh --upload       # 另外创建一个 draft GitHub release
```

版本号只有一个来源：`sweet/rpc.go` 里的 `Version`；`CHANGELOG.md` 顶部加同名 `## x.y.z` 小节。详见 `AGENTS.md`。

## 目录

- `cmd/sweet`：CLI 入口、TUI、`sweet update`。
- `sweet`：Pi RPC 客户端、markdown 渲染、内嵌 harness、自更新。
- `scripts`：构建和发布。
