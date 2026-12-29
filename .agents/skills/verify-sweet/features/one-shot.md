# one-shot

`sweet "<prompt>"` starts Pi, sends one prompt over JSONL RPC, prints streamed assistant text, and exits 0.

## Sub-features

- `one-shot`: `sweet --pi <fake-pi> --no-harness --no-session "hello verify"` → stdout `VERIFY-ECHO: hello verify`, exit 0.

## How to get to it (user POV)

- Run `sweet "hello verify"` from a shell (non-TTY stdin is fine; the prompt argument takes the one-shot path).

## Driving it with control-sweet

Preconditions: `launch` succeeded; fake Pi exists at `/tmp/sweet-verify/runs/$RUN_ID/fake-pi`.

- Run: `.agents/skills/verify-sweet/control-sweet.py drive one-shot`
- Observe: `PASS one-shot: VERIFY-ECHO: hello verify`; evidence at `/tmp/sweet-verify/evidence/$RUN_ID/one-shot.txt` (command, exit code, stdout, stderr).
- Side effect check: `/tmp/sweet-verify/runs/$RUN_ID/fake-pi-one-shot.log` contains the `prompt` RPC with `message: "hello verify"`.

## Gotchas

- Without `--no-harness`, `sweet` appends harness extension args; the fake Pi ignores them, but keep the flag for a clean command line.
- `--no-session` avoids writing to a real session store.
