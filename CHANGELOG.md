# Changelog

## 0.0.1

- 从 Gexi 拆出为独立项目，版本和发布与 Gexi 分开。
- 新增 `sweet update` 和 `sweet update --check`：从 Sweet 自己的发布通道下载、校验并原子切换版本。
- 思考过程只显示一行 `thinking …` 和完成后的 token 数，不显示思考正文。
- 输入框的 Thinking 状态右侧显示实时计时。
- 新增会话用时统计：每轮结束显示用时摘要，Ctrl+T 打开统计面板（轮数、步数、LLM 和工具用时、首字延迟、输出速度）。
- 支持把剪贴板里的图片粘贴到输入框：Cmd+V 在支持的终端里粘贴，Ctrl+V 作兜底；图片随提示一起发给 Pi。
