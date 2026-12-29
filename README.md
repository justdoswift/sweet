# Sweet

Sweet 是一个独立的终端 coding agent：Go 写的 TUI 通过 JSONL RPC 驱动 Pi，内置自己的 Pi harness 扩展。它从 Gexi 里单独拆出来，有独立的仓库、版本、发布和更新通道；Gexi 只是启动已安装的 `sweet`。

## 安装

```sh
curl -fsSL https://github.com/justdoswift/sweet/releases/latest/download/install.sh | sh
```

Sweet 的模型与配置放在自己的 `~/.sweet/agent/`（`models.json`、`settings.json`、`auth.json`、`sessions/`），与 Pi 的 `~/.pi/agent/` 分开。可用 `SWEET_AGENT_DIR` 覆盖；首次启动时如果 `~/.sweet/agent/` 里缺少这些文件，会从 `~/.pi/agent/` 复制一份作为初始配置。配合 magpie 使用时，安装 Sweet agent 插件即可在 magpie 里给 Sweet 选模型：`magpie plugin add github:justdoswift/sweet-magpie`（插件独立仓库 https://github.com/justdoswift/sweet-magpie，本仓库 `integrations/magpie` 是同一份源码）。

安装位置是 `~/.local/share/sweet/versions/<version>/`，`~/.local/share/sweet/current` 指向当前版本，`~/.local/bin/sweet` 是指向它的快捷方式。请确保 `~/.local/bin` 在 PATH 里。

## 使用

```sh
sweet                 # 当前目录打开 TUI
sweet -c              # 继续当前目录最近的会话
sweet "解释这个仓库"    # 单次提问
sweet --version       # 查看版本
sweet update          # 检查并安装最新版本
sweet update --check  # 只检查有没有新版本
sweet upgrade         # sweet update 的别名
```

Sweet 使用稳定 harness：Sweet 工具层（bash 默认 300 秒超时、超时后保留后台进程、长输出保留头尾并保存完整文件、edit 返回改动行与失败定位提示、read 图片返回路径，并接受常见参数别名）、推理引导提示词（行动前查规则、收尾检查、控制思考 token）、进度/时间预算/排障/清单引导、codemode 语法预检与有限超时、DeepSeek 推理清洗与流截断自动重试，以及 `ego_browser`（egolite）、cua-driver MCP、Sweet 子代理角色和 `/tree` 分支切换等扩展。版本说明见 `sweet/harness/VERSIONS.md`。

更新只替换版本目录并原子切换 `current` 符号链接；正在运行的会话继续用旧版本，重新打开后生效。

工具调用摘要默认隐藏，输入 `/tools` 可在会话中切换显示，并用 `/tools on`、`/tools off` 直接指定；开关会保存在 `~/.local/share/sweet/settings.json`。

上下文占用达到设定百分比时会自动压缩：用 `/autocompact 70` 设置阈值（1–99），`/autocompact off` 关闭；设置会保存在同一份 `settings.json`。

会话中按 `Ctrl+T` 查看用时统计（轮数、步数、LLM 和工具用时、首字延迟、输出速度）。复制图片后在输入框按 `Cmd+V`（或 `Ctrl+V`）即可把图片附到当前提示一起发送。

## 开发

需要 Go、Bun，以及本机已安装的 Pi（默认 `~/.pi/agent/install`，可用 `PI_MANAGED_INSTALL_ROOT` 覆盖）。

```sh
go test ./cmd/sweet ./sweet
./scripts/build.sh                  # 编译 sweet 和同捆的单二进制 pi 到 build/darwin-arm64/bin
./scripts/release.sh                # 在 build/dist 生成 tar.gz、SHA256SUMS、update manifest、install.sh
./scripts/release.sh --upload       # 另外创建一个 draft GitHub release
```

迭代时先跑相关包或定向测试（例如 `go test ./sweet -run TestName`、`go test ./cmd/sweet -run TestName`），全量 `go test ./...` 留到提交/发布前；复用默认 Go 构建缓存，不要每次测试都新建空 `GOCACHE`。

`scripts/build.sh` 会按 Pi 版本、包/锁文件和构建脚本指纹复用 `build/<platform>/bin/pi`，Pi 未变化时跳过重编；需要强制重编时运行 `SWEET_REBUILD_PI=1 ./scripts/build.sh`。`scripts/release.sh` 只在真正发版时运行，普通测试无需重复构建归档或公证。

版本号只有一个来源：`sweet/rpc.go` 里的 `Version`；`CHANGELOG.md` 顶部加同名 `## x.y.z` 小节。详见 `AGENTS.md`。

## 目录

- `cmd/sweet`：CLI 入口、TUI、`sweet update`。
- `sweet`：Pi RPC 客户端、markdown 渲染、内嵌 harness、自更新。
- `scripts`：构建和发布。
