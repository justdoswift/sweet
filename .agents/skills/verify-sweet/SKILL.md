---
name: verify-sweet
description: "Drive the real Sweet binary the way a user does and prove behavior: build it, run a one-shot prompt, the piped REPL, and the TUI in a PTY against a fake Pi, and capture evidence. Use when verifying a change to Sweet's CLI/TUI/RPC, or before claiming a Sweet feature works."
---

# verify-sweet

Sweet is a Go TUI/CLI over Pi's JSONL RPC (`pi --mode rpc`). This skill drives the
real `sweet` binary without needing a model or network: a small fake Pi script
speaks the RPC protocol and echoes every prompt as `VERIFY-ECHO: <message>`.

All commands below are run from the repository root. `control-sweet.py` is the
helper CLI that ships with this skill; every subcommand prints PASS/FAIL and
writes evidence under `/tmp/sweet-verify/evidence/<RUN_ID>/`.

## Launch

```sh
cd ~/Documents/coolweb/Sweet
export RUN_ID=$(date +%Y%m%d-%H%M%S)
.agents/skills/verify-sweet/control-sweet.py doctor
.agents/skills/verify-sweet/control-sweet.py launch
```

`launch` runs `go build -o /tmp/sweet-verify/runs/$RUN_ID/bin/sweet ./cmd/sweet`,
writes the fake Pi to `/tmp/sweet-verify/runs/$RUN_ID/fake-pi`, and prints the
`sweet --version` output. Ready means `doctor` prints READY and `launch` exits 0.
There is no server to keep alive: each `drive` starts and ends its own process.

## Doctor

```sh
.agents/skills/verify-sweet/control-sweet.py doctor
```

Read-only. Answers "is this instance worth driving?": `go` on PATH, source version
readable from `sweet/rpc.go`, built binary present after `launch`, and where the
run/evidence dirs are. Run it first whenever anything looks off.

## Drive

Each feature is one command, run against the binary built by `launch`:

```sh
.agents/skills/verify-sweet/control-sweet.py drive version      # sweet --version
.agents/skills/verify-sweet/control-sweet.py drive one-shot     # sweet --pi fake-pi ... "hello verify"
.agents/skills/verify-sweet/control-sweet.py drive piped-repl   # printf 'second line\n' | sweet --pi fake-pi ...
.agents/skills/verify-sweet/control-sweet.py drive tui          # PTY 100x30: start TUI, type a prompt, Ctrl-C twice
```

- `version` expects exit 0 and stdout starting with `sweet `.
- `one-shot` expects exit 0 and `VERIFY-ECHO: hello verify` on stdout.
- `piped-repl` expects exit 0, the `sweet <version>` banner, and `VERIFY-ECHO: second line`.
- `tui` forks a PTY (100x30), sends `hello tui\r`, then Ctrl-C twice, and expects the
  screen to show the model name `VERIFY-MODEL` and `VERIFY-ECHO: hello tui`.

Every drive passes `--pi <fake-pi> --no-harness --no-session --cwd <run dir>`; the
fake Pi log is written to `/tmp/sweet-verify/runs/$RUN_ID/fake-pi-<feature>.log`.

## Evidence

`drive` writes one text file per feature under `/tmp/sweet-verify/evidence/$RUN_ID/`:
`version.txt`, `one-shot.txt`, `piped-repl.txt`, `tui.txt` — each holds the exact
command, exit code, stdout/stderr (for the TUI: raw byte count and the ANSI-stripped
screen text). Proof standard: the real binary must be driven and the expected user-visible
text must appear; a passing `go test` alone is not proof that the CLI/TUI behaves.
List what exists with:

```sh
.agents/skills/verify-sweet/control-sweet.py evidence
```

## Cleanup

```sh
.agents/skills/verify-sweet/control-sweet.py cleanup
```

Removes `/tmp/sweet-verify/runs/$RUN_ID` (binary, fake Pi, logs). It never removes
`/tmp/sweet-verify/evidence/$RUN_ID` — proof artifacts survive teardown. Every
drive kills only the process it started (the PTY child).

## Helpers

- `.agents/skills/verify-sweet/control-sweet.py` — the helper CLI above (subcommands:
  `doctor`, `launch`, `drive <feature>`, `evidence`, `cleanup`). Executable; invoke it
  as shown. Environment: `RUN_ID` (default timestamp-pid), `SWEET_VERIFY_ROOT`
  (default `/tmp/sweet-verify`).
- The fake Pi is embedded in `control-sweet.py` and materialized by `launch`; it
  answers `get_state`, `get_messages`, `get_commands`, `get_available_models`, and
  `prompt` (echoes `VERIFY-ECHO: <message>` and settles).
