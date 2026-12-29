# version

`sweet --version` prints `sweet <version>` and exits 0. The version comes from `Version` in `sweet/rpc.go`.

## Sub-features

- `version`: `sweet --version` → stdout `sweet 0.0.85` (current source version).

## How to get to it (user POV)

- Run `sweet --version` in any directory.

## Driving it with control-sweet

Preconditions: `control-sweet.py launch` succeeded for this `RUN_ID`.

- Run: `.agents/skills/verify-sweet/control-sweet.py drive version`
- Observe: `PASS version: sweet <version>`; evidence at `/tmp/sweet-verify/evidence/$RUN_ID/version.txt` with exit 0 and the exact stdout.

## Gotchas

- The version is read from `sweet/rpc.go`, not from a git tag; compare against `source version` in `doctor`.
