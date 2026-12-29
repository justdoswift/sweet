# Sweet verification map

Maintained source for verifying Sweet's user-facing behavior. Read this index first,
then use the matching feature file as the recipe.

## Baseline preconditions

- Run from the Sweet repo root.
- `export RUN_ID=$(date +%Y%m%d-%H%M%S)`; all state lives in `/tmp/sweet-verify/runs/$RUN_ID`.
- Build once with `.agents/skills/verify-sweet/control-sweet.py launch`.
- Never drive a real `sweet` against the user's `~/.local/share/sweet` or real Pi: all drives use
  `--pi <fake-pi> --no-harness --no-session --cwd <run dir>`.

## Driving conventions

- Every feature is driven by `control-sweet.py drive <feature>`, which prints PASS/FAIL.
- A feature passes only when the real binary shows the expected user-visible text.
- Evidence goes to `/tmp/sweet-verify/evidence/$RUN_ID/<feature>.txt` and survives cleanup.
- Cleanup removes `/tmp/sweet-verify/runs/$RUN_ID` only.

## Features

- [version](version.md) — `sweet --version` prints the version from `sweet/rpc.go`.
- [one-shot](one-shot.md) — `sweet "<prompt>"` runs one turn and prints the reply.
- [piped-repl](piped-repl.md) — piping lines into `sweet` gives the plain line REPL.
- [tui](tui.md) — on a TTY, `sweet` opens the full-screen TUI and streams the reply.
