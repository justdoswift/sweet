# Harness versions

Versions without a suffix are stable releases. Experimental or pre-release
versions carry an explicit suffix such as `-beta`. Both stable versions below
stay in the tree and can be selected at any time with `--harness-version`
(or `SWEET_HARNESS_VERSION`).

## 0.0.6-beta (experimental syntax-guard candidate, opt-in)

- Select: `sweet --harness-version=0.0.6-beta` (legacy alias: `--plan-variant=f6`).
- Prompt adds a short codemode JavaScript hygiene section (escape literal
  backticks/interpolation; prefer edit/write for Markdown).
- Before codemode runs, validates JS syntax with Bun.Transpiler (fallback
  AsyncFunction), blocks invalid scripts with a precise original line/column
  and source line, then applies the normal timeout injection only to valid
  scripts. Default remains stable 0.0.2.

## 0.0.1 (preserved, rollback target)

- Select: `sweet --harness-version=0.0.1` (legacy alias: `--plan-variant=f`).
- Prompt: Plan F (`extensions/plan-f.ts`).
- Tool layer: original setup-budget behavior; an unset/empty fraction env is
  parsed as 0, so setup-budget errors can occur.
- Evaluated clean inline 3+3: 18/18 pass, 0 timeout errors, 6 setup-budget
  errors; average wall 104.1s, average agent total 408.9s.

## 0.0.2 (current default)

- Select: default, or `sweet --harness-version=0.0.2` (legacy alias:
  `--plan-variant=f2`).
- Prompt: Plan F (`extensions/plan-f2.ts`, same Plan F reasoning text).
- Tool layer: E1 fix — empty/unset fraction envs use the intended defaults
  (setup budget 0.25, reserve 0.2), eliminating setup-budget errors.
- Evaluated clean inline 3+3: 18/18 pass, 0 timeout errors, 0 setup-budget
  errors; average wall 78.8s, average agent total 310.6s.

## Shared infrastructure

`extensions/sweet-codemode-timeout.ts` injects a finite 120s `timeout_ms` into
codemode scripts and applies to both stable versions. Old Plan D/E/G prompts
are archived independently under `harness/archive/` and are not loaded.

