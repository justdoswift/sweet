# piped-repl

When stdin is not a terminal, `sweet` runs the plain line REPL: prints `sweet <version>`, then one line per prompt.

## Sub-features

- `piped-repl`: `printf 'second line\n' | sweet --pi <fake-pi> --no-harness --no-session` → banner `sweet 0.0.85`, then `VERIFY-ECHO: second line`, exit 0.

## How to get to it (user POV)

- Pipe a line into `sweet`, e.g. `echo "second line" | sweet`.

## Driving it with control-sweet

Preconditions: `launch` succeeded.

- Run: `.agents/skills/verify-sweet/control-sweet.py drive piped-repl`
- Observe: `PASS piped-repl`; evidence at `/tmp/sweet-verify/evidence/$RUN_ID/piped-repl.txt` shows the `sweet <version>` banner and the echoed reply.

## Gotchas

- The REPL prints a resume hint (`To resume this session:`) from `get_state`; ignore it.
- Without `--no-session` the resume hint can reference a real session file; keep the flag.
