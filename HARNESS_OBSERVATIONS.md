# Harness 改动观察清单

用于记录 Sweet harness 改动，并在后续统计分析与优化时逐项对比改动前后的真实会话数据。

## 规则

- 涉及工具层、系统提示/guidance、超时/预算、后台执行等会改变 agent 行为的 harness 改动，完成后立即登记一条观察项。
- 每条至少包含：日期、改动文件/版本或提交、观察指标、固定统计口径、改动前基线、改动后结果。
- 后续统计分析使用同一模型、同一统计脚本和同一时间窗口口径，输出原始数据与对比图，并把结果回填到对应观察项。
- 未发版或样本不足时标记为“待观察”；有足够改动后样本再比较，不得删除基线或用不可比样本下结论。
- 除主指标外同时核对护栏：任务成功/失败/未完成、操作失败分类、请求/成本不异常上升。

## 观察项

### OBS-001 · bash 后台执行，减少 codemode 内阻塞式轮询

- **状态**：待观察（代码已改，未发布，尚无改动后上线样本）
- **登记日期**：2026-12-22
- **改动位置**：
  - `sweet/harness/extensions/sweet-tools.ts`：`bash` 新增可选 `background: true`，后台启动命令并立即返回 `pid`、`log_path`、`status_path`、`running`；命令结束后状态文件写入真实 `exit_code`；默认前台行为不变；提示引导长任务后台执行、并行任务一起检查、避免 `sleep`/轮询循环。
  - `sweet/harness/extensions/sweet-progress.ts`：系统提示加入 `tools.bash({command, background: true})` 的后台执行与一次性检查用法。
- **改动前基线**（2026-12-22 首次统计分析，数据窗口 2026-12-21 15:03:28 至 2026-12-22 17:37:28 +08:00，Sweet 0.0.50–0.0.54）：
  - 有效会话 67，任务 185（成功 177、未完成 8），请求 2,542，操作调用 7,428。
  - `codemode` 调用 2,341 次，累计 13,912.9s（占叶子操作耗时约 23.0%）；扫描到非空 trace 中 `codemode` 2,270 次，耗时 p50 384ms、p90 18.8s、p95 21.4s、max 280.1s。
  - 脚本内容命中 `sleep`/等待轮询模式的 `codemode` 调用 381 次，累计 6,674.9s，平均 17.5s；最慢样本为 Jenkins 状态轮询（95–280s）。
  - 请求 2,431 次，延迟 p50 12.4s、p90 35.1s、p95 50.2s、p99 90.4s；`codemode` 需关注失败 6 次、试错失败 48 次、操作中断 4 次。
  - 基线数据来源：`~/.local/share/sweet/logs/summary.jsonl` 与同目录非空 trace 的只读扫描脚本。
- **观察指标（固定口径）**：
  - 主指标：`codemode` 中含 `sleep`/轮询模式的调用次数、占比、总耗时；`codemode` 耗时 p50/p90/p95/max；后台 `bash` 调用次数与占比。
  - 护栏：任务成功/失败/未完成数；需关注失败、试错失败、中断分类计数；请求数与请求延迟分位；成本与模型不变条件下的对比。
- **对比方法**：改动版本实际启用后的会话（以运行版本/构建安装时间为界）对比改动前基线；优先取等量级调用或相近任务负载，并用同一扫描脚本、字段与时间窗口口径输出原始数据。需要关注后台任务是否正确回收、状态文件是否可读、失败与成本是否异常。
- **改动后结果**：待观察（待发布并采集上线后样本后回填）。


### OBS-002 · edit 锚点失败提示：首差异诊断与先读后改

- **状态**：待观察（代码已改，未发布，尚无改动后上线样本）
- **登记日期**：2026-12-22
- **改动位置**：
  - `sweet/harness/extensions/sweet-tools.ts`：`editFailureHint` 在原有最近行/重复位置提示上，补充 `oldText` 对应行 vs 当前文件行的首个差异字符与列、可见空白/转义、缩进 tab/space 计数、多行锚点逐行对齐后的首个不匹配行，并给出精确的 `tools.read({path, offset, limit})` 读取范围；重叠编辑补充可执行提示；`edit` 工具描述强调先读当前内容、原样复制缩进与 JS/string 转义。
  - `sweet/harness_edit_hints_test.go`：新增缩进不匹配、多行后文不匹配、重叠编辑用例，并覆盖首差异列与读取范围。
  - 不改 edit 匹配/写入语义，不做自动模糊修正，仍由模型按精确锚点重试。
- **改动前基线**（2026-12-22 首次统计分析，窗口 2026-12-21 15:03:28 至 2026-12-22 17:37:28 +08:00，Sweet 0.0.50–0.0.54）：
  - 67 有效会话、2,341 次 `codemode` 调用；`codemode` 试错 48 次（`script_error`）。
  - trace 扫描到 edit 相关 `codemode` 错误 10 次：`Could not find edits[i]` 5 次、`Could not find the exact text` 3 次、重叠编辑 1 次、参数校验 1 次；即锚点类不匹配 8 次、重叠 1 次。
  - 原因样本：缩进/空白差异（部分行归一化后 100% 匹配仍找不到）、多行锚点后文漂移、JS/string 转义错误（如反引号被多转义）、旧内容已不在当前文件。
- **观察指标（固定口径）**：
  - 主指标：edit 相关 `codemode` 失败次数/错误分类（锚点未找到、重复、重叠、校验）、每 1,000 次 `codemode` 或 edit 调用的失败率；首次失败后是否一次重试成功（按同一 trace 的后续 edit 工具事件统计）。
  - 护栏：任务成功/失败/未完成、总体 `script_error`/试错数不上升、请求数与成本不异常增加；edit 写入结果仍精确，无文件内容被静默误改。
- **对比方法**：改动版本上线后取与基线同口径的会话/trace，使用同一只读扫描脚本按错误类型统计并人工抽查失败样本；样本不足时保持“待观察”。
- **改动后结果**：待观察（待发布并采集上线后样本后回填）。

### OBS-003 · 迭代测试与重复全量测试规范

- **状态**：待观察（代码已改，未发布，尚无改动后上线样本）
- **登记日期**：2026-12-22
- **改动位置**：
  - `sweet/harness/extensions/sweet-progress.ts`：`STOPPING_GUIDANCE` 新增规则：每次编辑不要重复全量测试；迭代只跑受影响包/测试（Go 示例 `go test ./pkg -run TestName`，迭代时不加 `-count=1` 以复用测试缓存）；最终树只跑一次全量测试；格式化、文档、git-status 等无关改动后不重跑未变化的全量测试/构建。
  - `sweet/harness/extensions/sweet-tools.ts`：`bash` promptGuidelines 添加相同验证规范。
  - `sweet/performance_guidance_test.go`：补充提示规范回归断言。
- **改动前基线**（同 OBS-001 窗口 2026-12-21 15:03:28 至 2026-12-22 17:37:28 +08:00，67 会话，模型以 openkodo/deepseek-v4.1-flash-1214 为主）：
  - 首次分析扫描到同一仓库/任务中多次 `go test ./...`，其中 novelmaker 的 `go test -count=1 ./...` 4 次、每次约 95–106s，合计约 400s 级；还有 Gexi/Sweet/justwrite 等仓库迭代中的重复全量测试。
  - 这些重跑多发生在编辑后用 `-count=1` 或全量 `go test ./...` 验证，格式化和状态检查后也会重复。
- **观察指标（固定口径）**：
  - 主指标：同一任务内 `go test ./...`（尤其带 `-count=1`）的次数与累计耗时；全量测试/构建耗时占叶子操作耗时比例；相邻无代码改动的重复验证次数。
  - 护栏：最终任务成功/失败/未完成不恶化；真实失败仍被修复；不把缓存复用当作跳过必要验证（改动包必须有验证）；编辑后全量测试仍至少在最终树跑一次。
- **对比方法**：新版本上线后按同一 trace 扫描 `tool_execution_start`（toolName=bash）统计命令模式、任务成功与耗时，取等量级任务与基线对比；回填原始数据。
- **改动后结果**：待观察（待发布并采集上线后样本后回填）。

### OBS-004 · 请求断连自动重试的恢复统计

- **状态**：待观察（代码已改，未发布，尚无改动后上线样本）
- **登记日期**：2026-12-22
- **改动位置**：
  - `cmd/sweet/trace_ops.go`、`cmd/sweet/trace.go`：trace 记录失败 request/turn 的待重试状态；收到 `auto_retry_end(success=true)` 时把本轮失败从 `failures`、`failure_kinds`、`failure_samples`、`last_error` 扣除并转入 `recovered`；重试耗尽（success=false）、中断或无重试结束的失败保持计数；`agent_settled`/新 turn 清理悬挂状态。原始 trace 事件仍保留失败 attempt，不篡改原始记录。
  - `cmd/sweet/trace_ops_test.go`：新增成功恢复与重试失败两组测试。
  - 不改 Pi 重试策略/模型调用，不改任务成功语义。
- **改动前基线**（同 OBS-001 窗口）：
  - trace 中 5 次 OpenKodo ECONNRESET 断连均触发 `auto_retry_start attempt=1 maxAttempts=3 delayMs=2000`，随后 `auto_retry_end success=true`，全部在 2s 后恢复；另有 1 次 `This model is unavailable right now` 未触发自动重试。
  - 但旧统计把这些已恢复 attempt 与最终失败一起计入 `failures`/`failure_kinds.provider_error`（统计汇总中需关注失败 6 次，实际持续需关注仅 1 次），造成误报。
- **观察指标（固定口径）**：
  - 主指标：`operations[request/*]` 与 `turn/turn` 的 `failures`、`recovered`、`failure_kinds`；需关注 provider_error 数量与误报率（按 `auto_retry_end(success=true)` 对照）；请求重试次数与恢复率；统计页需关注条目的最终失败数。
  - 护栏：任务成功/失败/未完成、总请求数、成本、请求耗时分布不因统计变化失真；原始 trace 仍可回查每次失败 attempt；非重试失败、重试耗尽、中断仍保留计数。
- **对比方法**：上线后对同口径 trace 用 `auto_retry_start/end` 与 summary 操作字段核对：已恢复失败应计入 `recovered` 而非 `failures`，最终失败保持 `failures`；比较统计需关注数与真实最终失败数。
- **改动后结果**：待观察（待发布并采集上线后样本后回填）。
