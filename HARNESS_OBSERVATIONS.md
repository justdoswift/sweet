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

- **状态**：待观察（代码已随 0.0.55–0.0.59 发布，待回填上线后样本）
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

- **状态**：待观察（代码已随 0.0.55–0.0.59 发布，待回填上线后样本）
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

- **状态**：待观察（代码已随 0.0.55–0.0.59 发布，待回填上线后样本）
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

- **状态**：待观察（代码已随 0.0.55–0.0.59 发布，待回填上线后样本）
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

### OBS-005 · ego_browser/egolite 批处理与优先 evaluate

- **状态**：待观察（代码已随 0.0.55–0.0.59 发布，待回填上线后样本）
- **登记日期**：2026-12-22
- **改动位置**：
  - `sweet/harness/extensions/ego-browser.ts`：DESCRIPTION 新增 Batching / Evidence 规则：可预测流程合并进单脚本（goto/click/fill/waits/final evaluate），仅下一步依赖未知结果才新开轮次；状态与结果优先 `page.evaluate` 返回精简 JSON/text，只有视觉外观、布局、画布或用户明确需要视觉证明才 screenshot/读 PNG，反对每步截图。promptGuidelines 增加同等约束。
  - `sweet/harness/extensions/sweet-progress.ts`：`BATCHING_GUIDANCE` 增加 browser/egolite 批处理与少截图规则。
  - `sweet/performance_guidance_test.go`：新增工具说明与系统提示回归断言。
- **改动前基线**（2026-12-22 21:02:44 +0800 对 `gitlab` 会话 `3dd4f508…` 的只读快照，会话仍在运行）：
  - 267 次模型请求累计 7082.2s（avg 26.53s）；245 次工具调用；上下文峰值 677,337 tokens；65 万 token 档请求 p50 约 47s。
  - 156 次 egolite 相关调用：130 次脚本含 `screenshot`，129 次 `tools.read` PNG，128 次工具结果返回 image 块；egolite 工具自身累计 676.8s（avg 4.34s、p50 3.95s、p90 7.01s、max 13.0s），主要成本是每次小步骤后附加一次大上下文模型请求。
  - 本地 mock 网页验证：4 轮 stepwise + 3 张截图 = 2.170s、PNG 合计约 111KB；单脚本 batch + evaluate = 1.234s、无截图、输出 178B（两者最终状态/备注/toast 一致）；真实收益还包括省掉多次模型往返。
- **观察指标（固定口径）**：
  - 主指标：egolite 相关调用中 screenshot、read_png/image 返回比例；每个用户任务的 egolite 调用次数与模型请求次数；模型请求耗时、上下文峰值、egolite 工具耗时；最终页面结果正确性。
  - 护栏：任务成功/失败/未完成不恶化；UI 操作与数据结果正确，必要的视觉验证仍保留；不能因少截图导致误操作；失败、重试、输出截断不上升。
- **对比方法**：上线后取同口径会话，使用同一只读脚本扫描 toolCall 参数与 toolResult image 块，并对比模型请求耗时与上下文区间；优先比较相近任务；回填改动后数据。
- **本地 A/B 验证（2026-12-22，openkodo/deepseek-v4.1-flash-1214 via magpie，thinking=high，临时 agent 目录与会话，生产同形态 codemode-only；A=HEAD 旧指引，B=当前新指引；同一本地测试页任务，A/B 各 3 次交替，A-B-A-B-A-B）**：
  - 成功率：A 3/3、B 3/3；两边保存记录均为 `ORD-042 / ab评估`，最终 JSON 均包含正确字段；0 次自动重试、0 个 image 块。
  - 墙钟时间：A 47.74 / 35.47 / 21.24s（中位 35.47s，均值 34.82s）；B 40.01 / 37.33 / 36.51s（中位 37.33s，均值 37.95s）。B 相比 A 中位 +5.2%、均值 +9.0%，本样本未显示加速。
  - 模型请求：A 8/7/6 次（中位 8，模型耗时中位 31.27s）；B 8/7/6 次（中位 7，模型耗时中位 33.37s）；输出 token 均值 A 1630.7 / B 1742.7，reasoning token 均值 A 660 / B 554.3。
  - egolite：A 7/7/6 次，B 8/6/5 次；`page.evaluate` 使用总次数 A 2 / B 5；截图调用、PNG 读取、image 返回两边均 0。真实脚本错误 A 1 次（A2 await 语法错误）、B 2 次（B1 page.locator 不存在、evaluate 变量未定义），均恢复并完成；嵌套与顶层错误事件会各计一次。
  - 结论：本地任务为 DOM 丰富的简单页面，旧 A 也完全未截图，故本轮不能证明截图/读图减少；B 更倾向使用 page.evaluate，但 3 次样本下速度没有改善，正确性无退化。需用视觉/复杂 UI 任务和真实上线样本继续验证，暂不宣称加速。
- **方案因子实验（2026-12-22，同模型/同本地页面/生产同形态 codemode-only，各方案 2 次交替）**：
  - baseline 2/2 成功，墙钟均值 50.90s（40.90 / 60.91），egolite 调用 7/7，evaluate 总计 4，截图/图片 0，顶层错误 1（均恢复）。
  - batch-only 最终状态与最终 JSON 2/2 正确，但 1/2 出现额外空备注保存：宽选择器误填后先保存空备注，再纠正保存 `ab评估`；墙钟均值 40.28s（31.95 / 48.61），egolite 8/8，evaluate 总计 4，顶层错误 1。
  - evidence-only 2/2 成功，墙钟均值 46.62s（59.48 / 33.77），egolite 7/7，evaluate 总计 4，顶层错误 1。
  - combined 2/2 成功且均单次正确保存，墙钟均值 30.78s（32.48 / 29.08），egolite 均值 5.5，evaluate 总计 1，顶层错误 0；组合最优。
- **补充 A/B（baseline vs combined，各 5 次交替，combined 即当前源码版本）**：
  - 成功率：baseline 5/5、combined 5/5 均干净成功且最终 JSON 正确；自动重试均 0；combined 顶层错误 0，baseline 1 次（恢复）。
  - 墙钟：baseline 40.90/60.91/31.59/36.57/35.06s（中位 36.57s，均值 41.00s）；combined 32.48/29.08/30.81/20.12/38.76s（中位 30.81s，均值 30.25s）；中位 -15.7%、均值 -26.2%。
  - 模型请求耗时：baseline 中位 33.85s/均值 35.95s；combined 中位 27.68s/均值 27.35s（中位 -18.2%、均值 -23.9%）；模型请求均值 8.0→7.2，egolite 调用均值 6.4→5.8，evaluate 总 4→6；输出 token 均值 1871.4→1593.6，reasoning token 均值 756.2→588.2。
  - 截图、PNG 读取、image 块两边均 0（本地任务是 DOM 页，未验证视觉截图减少）；样本仍小（n=5），结论需真实线上样本继续观察。
- **改动后结果**：待观察（本地组合方案 A/B 正向：均值墙钟 -26.2%、模型请求均值 -23.9%、错误 1→0；已同步源码，待真实上线样本/视觉任务回填）。

### OBS-006 · DeepSeek 退化回声回复的自动重试与历史清洗

- **状态**：待观察（代码已随 0.0.55–0.0.59 发布，待回填上线后样本）
- **登记日期**：2026-12-23
- **改动位置**：
  - `sweet/harness/extensions/deepseek-reasoning.ts`：
    - 保留原行为：DeepSeek 请求历史删除 `reasoning_content`/`reasoning`/`reasoning_text` 字段。
    - 新增 `message_end` 检测：assistant 消息 `stopReason==="stop"`、无 `toolCall`、正文长度≥30 且正文与 thinking 内容互相前缀/包含（或正文泄漏完整全角竖线 DSML 标记）时，把最终消息改写为 `stopReason:"error"` + 可重试 `errorMessage`，交给 Pi 原生重试（默认 maxRetries=3、baseDelayMs=2000，失败 attempt 由 Pi `_omitRecoveryAttempt` 从下一次模型投影中省略）。
    - `before_provider_request` 历史清洗：对旧会话里已落盘的退化回声回复，重放前把正文替换为中性占位 `(malformed reply omitted)`、剥离 DSML 标签；仍删除 reasoning 字段。
    - 不改变正常回答、工具调用消息、非 DeepSeek 模型与非退化错误消息的行为。
  - `sweet/harness_deepseek_degenerate_test.go`：新增真实 Pi + fake provider 回归测试 `TestDeepSeekExtensionRetriesDegenerateEcho`（首次返回 reasoning 复制成 content 的退化回复，断言自动重试一次、出现 stopReason error、最终收到 done、重试请求不包含英文回声）；现有 `TestDeepSeekExtensionStripsReasoningAndKeepsEffort` 保持通过。
- **改动前基线（2026-12-23 读取真实 Pi session `67c46e20-d35a-41d4-b383-4339d5cf3a72`）**：
  - 用户 steer 消息“这个也要写入bossskill里，优先用这个方式”已送达 Pi（user 消息在 session 中）；assistant 回复 `cc4ec0c7` 的 thinking（约 2293B 英文推理，末尾泄漏 DSML 工具调用闭合标记）与 text 完全相同，stopReason=stop，无 toolCall——即“突然出现一堆英文然后停止”。
  - 后续轮次把这段英文回声回放为 assistant 历史，模型继续旧路线（Grafana 小批量）并忽略用户要求，用户反馈“好像不知道我前面说了啥”。
  - 旧扩展只删除 reasoning 字段，正文回声仍作为历史回放，且退化回复以 stop 正常结束，Pi 原生重试不会触发。
- **观察指标（固定口径）**：
  - 主指标：DeepSeek 会话中“assistant 正文与 thinking 前缀/包含重复（≥30 字符）或正文含 DSML 标记”的退化消息次数；此类回合自动重试比例、重试后成功产出有效答复/工具调用的比例；退化后下一轮模型是否沿用用户最新要求（以 task 成功/失败/用户中断统计）。
  - 护栏：正常回答不被误判/改写；任务成功/失败/未完成不恶化；provider 错误最终失败时错误信息仍可见；自动重试次数不超过 Pi retry 预算；成本 / token / 请求数不因误判显著增加。
- **对比方法**：上线后对同口径 Pi session 扫描 assistant 消息的 thinking/text 相似度与 DSML 标记命中，统计退化次数与重试恢复率，对比改动前后的任务完成率与用户中断率；回填结果。
- **改动后结果**：待观察（待发布并采集上线后样本后回填）。

### OBS-007 · 流截断/畸形 SSE 错误的自动重试

- **状态**：待观察（代码已随 0.0.55–0.0.59 发布，待回填上线后样本）
- **登记日期**：2026-12-23
- **改动位置**：
  - `sweet/harness/extensions/sweet-stream-retry.ts`：`message_end` 时，assistant 消息 `stopReason==="error"` 且 `errorMessage` 命中流截断/畸形帧（`malformed server-sent event JSON`、`malformed newline-delimited JSON`、`stream ended without finish_reason`、`stream ended before message_stop`、`stream ended before a terminal response event`）时，改写为 `Provider returned an error: stream interrupted (<原错误>)`，命中 Pi `isRetryableAssistantError` 正则，交给 Pi 原生自动重试（默认 maxRetries=3、2s 退避，失败 attempt 由 `_omitRecoveryAttempt` 从下次请求投影省略）。aborted、quota/billing、content_filter 和普通 provider 错误不改写。
  - `sweet/harness_stream_retry_test.go`：真实 Pi + fake provider 回归 `TestStreamRetryExtensionRetriesMalformedSSEJSON`（首个请求 SSE 事件 JSON 中途截断，断言自动重试 1 次、错误被改写、最终文本 done、重试请求不重放失败错误）与 `TestStreamRetryExtensionRetriesMissingFinishReason`（无 finish_reason 截断自动重试）。
- **改动前基线（2026-12-23 15:06:39–15:07:21 +08:00，Pi session `01a2a17e-2bd1-71d0-bee2-a71b117ad2b4`、Sweet trace `20261223-145026-54978-tui.jsonl`）**：
  - 网关 usage 记录为 `200/41875ms/out 68/down_bytes 3784`、缺 `stop`；OpenAI SDK 抛 `Error reading response: malformed server-sent event JSON.`；Pi `isRetryableAssistantError` 判 false，未自动重试，需用户手动发“继续”。
  - 本地实测改动前 `TestStreamRetryExtensionRetriesMalformedSSEJSON` 失败：请求数 1（应 2），错误信息未改写；`TestStreamRetryExtensionRetriesMissingFinishReason` 通过（2 次请求），说明无 finish_reason 截断已由 Pi 原生覆盖。
  - 本地实测改动后两条测试均通过：畸形 SSE 请求数 2、错误改写为 `Provider returned an error: stream interrupted (...)`、最终收到 done、重试请求不含失败错误；无 finish_reason 2 次请求成功；现有 `TestDeepSeekExtension*` 通过。
- **观察指标（固定口径）**：
  - 主指标：`operations[request/*]` 与 `turn/turn` 中 `provider_error` 的 `failure_samples.error` 命中上述截断/畸形帧的次数；对应 `auto_retry_start`/`auto_retry_end(success=true)` 恢复率；用户因此手动“继续”的次数（trace task prompt 为“继续”且前一轮 error 为该类）；任务成功/未完成数。
  - 护栏：正常异常（quota/billing、content_filter、context overflow、user_aborted、普通 4xx/工具错误）不得被误判重试；自动重试次数不超过 Pi `retry.maxRetries`；最终失败时错误信息仍可见；请求数/token/成本不因误判显著增加。
- **对比方法**：只读扫描 `~/.local/share/sweet/logs/summary.jsonl` 及对应 trace / Pi session，统计该类 provider_error 次数与 `auto_retry_end` 恢复率，按同模型同口径比较改动前后；未见足够上线后样本前保持待观察。
- **改动后结果**：待观察（待发布并采集上线后样本后回填）。


### OBS-008 · PiG Go harness 替代 Pi TS harness（实验分支）

- **状态**：待观察（实验在 Sweet worktree 分支 pig-harness；未合并、未发布，现有 Sweet/pi 路径未改）
- **登记日期**：2026-12-25
- **改动位置**：
  - Sweet worktree \`~/worktrees/Sweet-pig-harness\` 分支 \`pig-harness\`：
    - \`sweet/harness/sweet-harness/\`：把原 14 个 TS harness 扩展改为一个 PiG Go 扩展（\`sweet_tools.go\` 覆盖 bash/read/edit/write、\`codemode.go\` + \`codemode_check.go\` esbuild 预检/反引号修复/运行时包装、\`session_tree.go\`、\`tools.go\` ego_browser/checklist/workspace_snapshot、\`deepseek.go\`、\`events.go\` 提示/进度/预算/流重试、\`identity.go\`、\`subagents.go\` 提示）。
    - \`sweet/harness/pig-agents/\`：4 个 sweet-* 角色的 agent markdown（适配 Go 版 \`@pi-in-go/pigpen-subagents\`，该移植为 partial：单代理 + /run-chain，无 parallel/workflow/async）。
  - Gexi worktree \`frozen-touch-2\`：\`resources.go\`/\`resources_ui.go\`（资源占用面板新增“内核”列，识别 pi/pig）、\`pi_rpc.go\`（GEXI_SWEET_RUNTIME=pig opt-in + 默认隔离目录/agent/session 目录）、\`sweet_app.go\`（pig 会话目录）、locale 与测试。
  - 隔离运行目录：\`~/.local/share/sweet-pig/\`（pig 0.9.5、两个 Go 扩展、4 个 agent、\`pig-sweet\`/\`sweet-pig\` 包装器；独立 \`PIG_HOME\`/agent 目录，不读写 \`~/.pi\`）。
- **改动前基线（固定口径：隔离 HOME、无模型会话、空闲启动后整棵进程树物理 RSS；2026-12-25，本机 macOS arm64）**：
  - A 当前 Sweet（Go TUI + pi 1.11.0 + 14/17 个 TS harness 扩展）：Sweet 约 23 MB + pi 约 217–219 MB + cua-driver 约 15 MB = 约 255 MB（多次采样 255 MB）。
  - TUI RPC 兼容：Sweet \`--pi pig --no-harness\` 可进入界面；pig \`get_state\` 成功。
- **改动后结果（同口径，单次/少量采样）**：
  - B 新链路（Sweet + pig 0.9.5 + Go sweet-harness + Go pi-subagents）：Sweet 约 23 MB + pig 约 38 MB + Go 扩展子进程约 21 MB = 约 82 MB；相对 A 约 -68%。
  - 注意：pig 首次新 \`PIG_HOME\` 需冷编译 Go 扩展/esbuild 依赖（本机约 90s）；预热后再次启动 RPC 正常（约 0.1s 返回响应，45 MB 空会话）。
  - 功能护栏：\`pig install . --validate-only\` 通过（tools: bash/checklist/edit/ego_browser/read/workspace_snapshot/write；commands: harness/sweet-tree-navigate；handlers: before_agent_start/before_provider_headers/before_provider_request/message_end/tool_call）；Gexi \`go test\` 相关测试通过（资源内核列、离屏渲染、pig 启动参数、agent 目录）；现有 Sweet/pi 未重启、未改动。
- **观察指标（固定口径）**：
  - 主指标：同任务/同模型 A/B 的整棵进程树峰值 RSS、启动到首个 prompt 时间、模型请求耗时、任务成功率/重试次数。
  - 护栏：工具行为等价性（bash 后台/超时/截断/edit hint/codemode 预检/DeepSeek 清洗/流重试）、TUI/App RPC 事件完整性、现有 pi 路径零回归、隔离目录不写 \`~/.pi\`。
- **对比方法**：用同一组任务在隔离 HOME/PIG_HOME 下分别跑 A（现有 Sweet）与 B（pig Go harness），记录 RSS/耗时/trace 与工具结果；样本不足前保持“待观察”。
- **改动后结果**：待观察（仅本地空闲内存 A/B 与注册/单测验证；未做真实模型任务 A/B，未发布）。
