# Harness version

## 0.0.3 (current stable)

- Tool layer (`sweet-tools.ts`): Sweet bash/read/edit/write tools with 300s default
  bash timeout, detached background execution (`background: true` returns pid,
  log and status paths), long-output head/tail truncation with the full output
  saved, argument aliases, edit diff output and failure hints, and run/setup
  time budgets.
- Codemode (`sweet-codemode-timeout.ts`): default 330s finite timeout (or
  `SWEET_BASH_TIMEOUT + 30s`), JavaScript syntax preflight with original
  line/column/source diagnostics, safe repair of unescaped template backticks
  and literal interpolation markers, and soft nested-bash timeouts.
- Guidance (`sweet-reasoning.ts`, `sweet-progress.ts`,
  `sweet-problem-solving.ts`, `sweet-checklist.ts`): reasoning guidance,
  progress updates (only after meaningful progress, not after every step) and
  time-budget reminders, evidence-driven problem solving with the
  `workspace_snapshot` tool, and the `checklist` tool.
- Recovery (`deepseek-reasoning.ts`, `sweet-stream-retry.ts`): strip replayed
  DeepSeek reasoning, retry degenerate reasoning echoes, clean malformed old
  replies, and retry truncated or malformed provider streams.
- Integrations: `ego-browser.ts` (`ego_browser` tool),
  `computer-use.ts` (cua-driver MCP registration and guidance),
  `subagents.ts` (Sweet runtime subagent roles), `session-tree.ts`
  (`sweet-tree-navigate` command for `/tree`), `sweet-identity.ts`
  (Sweet User-Agent), and `sweet-harness.ts` (`/harness` command).

## Removed

- `fusion.ts` and `open-artifacts.ts` were removed from the stable harness.
- `plan-f.ts` was renamed to `sweet-reasoning.ts`; its prompt section is now
  `sweet_reasoning` ("Reasoning guidance").

## Archived experiments

All previous experimental harness variants and inactive configs were moved out
of main and preserved on the `archive/harness-experiments` branch at commit
`8247a77` (the state before cleanup). That branch records:

- harness versions `0.0.1` (rollback), `0.0.2` selection and `0.0.6-beta` syntax-guard candidate;
- `--harness-version`, `--plan-variant`, `--plan-d` flags and their environment switches;
- archived Plan D/E/G prompts and earlier plan candidates.

Main keeps only the stable harness and this document.
