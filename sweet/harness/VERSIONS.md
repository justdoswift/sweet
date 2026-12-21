# Harness version

## 0.0.3 (current stable)

- Prompt: Plan F reasoning guidance (`extensions/plan-f.ts`).
- Tool layer: Sweet bash/read/edit/write tools with E1 setup-budget defaults.
- Before every codemode call: JavaScript syntax preflight with precise original
  line/column/source diagnostics; unescaped template-string backticks and
  literal interpolation markers are safely repaired only when the repaired
  script parses cleanly, and undeclared simple ${...} placeholders inside
  template strings are escaped before evaluation; otherwise the invalid script
  is blocked without running any tool. Syntax guidance is always included in the
  prompt.
- Timeouts: codemode default 330s (or SWEET_BASH_TIMEOUT + 30s); nested bash
  timeout returns a soft structured result so the script can continue.

## Archived experiments

All previous experimental harness variants and inactive configs were moved out
of main and preserved on the `archive/harness-experiments` branch at commit
`8247a77` (the state before cleanup). That branch records:

- harness versions `0.0.1` (rollback), `0.0.2` selection and `0.0.6-beta` syntax-guard candidate;
- `--harness-version`, `--plan-variant`, `--plan-d` flags and their environment switches;
- archived Plan D/E/G prompts and the legacy Plan F candidate files.

Main keeps only the stable harness and this document.
