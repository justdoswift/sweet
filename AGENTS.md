用中文回答。

# Sweet

Sweet 是独立于 Gexi 的终端 coding agent，版本、发布、更新都只归 Sweet 自己管；不要再把 Sweet 的源码或构建产物塞回 Gexi，Gexi 只负责启动已安装的 `sweet`。

## 版本与发布

- 版本号只有一个来源：`sweet/rpc.go` 的 `Version`。每次发版改这里，并在 `CHANGELOG.md` 顶部加同名 `## x.y.z` 小节；每条一行 `-`，只写用户能感知的变化。版本号只从 main 上已推送的最大版本号往后加，不再考虑未合入 main 的本地分支及其 Release 提交。
- 提交 `Release x.y.z` 后运行 `scripts/release.sh --upload`，会上传 tar.gz、install.sh、SHA256SUMS、update manifest 并创建 `vx.y.z` 的 draft release。核对 `gh release view vx.y.z -R justdoswift/sweet` 的资产齐全、正文只有当前版本这一节后，再执行 `gh release edit vx.y.z -R justdoswift/sweet --draft=false` 转正式发布。
- Sweet 的更新通道是 `justdoswift/sweet` 的 Releases；`sweet update` 从 latest manifest 下载、核对 size 和 sha256 后原子切换版本。不要改回从 Gexi 的 release 下载。
- 发布窗口：不自动发布，用户明确同意后才 upload 或把 draft 转正式。
- 用户说「发布」时，默认提交改动、push 到远程并合回 main 分支，再执行 release 上传与转正式。

## 开发与测试

- 用户数据隔离：测试一律把 `HOME`、`SWEET_INSTALL_ROOT`、`SWEET_BIN_DIR`、`SWEET_UPDATE_MANIFEST` 指到临时目录或本地 httptest，不能碰真实的 `~/.local/share/sweet`、`~/.local/bin`、`~/.pi` 配置；测试 Pi 时用临时 `PI_CODING_AGENT_DIR` 和 `SWEET_HARNESS_DIR`。
- 修改 TUI 后先在本地验证，并让用户实际打开确认；不要在用户未同意时启动可见窗口或发布。
- 迭代时优先跑相关包或定向测试（如 `go test ./sweet -run TestName`、`go test ./cmd/sweet -run TestName`）；只在提交或发布前跑全量 `go test ./...`。复用默认 Go 构建缓存，不要每次测试都新建空 `GOCACHE`。
- `scripts/build.sh` 会从本机 Pi 安装目录编译单二进制 `pi`，和 `sweet` 一起放进 `build/<platform>/bin`；Pi 版本/文件指纹未变化时复用已有 `pi`，强制重编用 `SWEET_REBUILD_PI=1 ./scripts/build.sh`。
- 不要为普通测试或每次小改动重复跑完整发布归档/公证流程；`scripts/release.sh` 只在真正发版时运行。
