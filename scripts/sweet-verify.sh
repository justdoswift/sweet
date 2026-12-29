#!/usr/bin/env bash
# Verify Sweet after a change: Go tests, the Linux build, the harness
# extensions embedded in that build, and the version stamps.
# Run this before claiming a Sweet/harness change works.
set -euo pipefail
cd "$(dirname "$0")/.."

fail=0
step() { printf '\n== %s ==\n' "$1"; }
ok()   { printf 'ok   %s\n' "$1"; }
bad()  { printf 'FAIL %s\n' "$1"; fail=1; }

step "go test ./sweet ./cmd/sweet"
if go test ./sweet ./cmd/sweet; then ok "go test"; else bad "go test"; fi

step "build linux-amd64"
if GOOS=linux GOARCH=amd64 go build -o build/linux-amd64/bin/sweet ./cmd/sweet; then
  ok "build/linux-amd64/bin/sweet"
else
  bad "go build linux-amd64"
fi

if [ -x build/linux-amd64/bin/sweet ]; then
  step "embedded harness extensions"
  embedded=$(strings build/linux-amd64/bin/sweet)
  missing=""
  for f in sweet/harness/extensions/*.ts; do
    name=$(basename "$f")
    case "$embedded" in
      *"harness/extensions/$name"*) ;;
      *) missing="$missing $name" ;;
    esac
  done
  if [ -z "$missing" ]; then ok "all $(ls sweet/harness/extensions/*.ts | wc -l | tr -d ' ') extensions embedded"; else bad "not embedded:$missing"; fi
fi

step "version stamps"
ver=$(sed -n 's/^const Version = "\([^"]*\)".*/\1/p' sweet/rpc.go | head -1)
cl=$(sed -n 's/^## \([0-9][0-9.]*\).*/\1/p' CHANGELOG.md | head -1)
if [ -n "$ver" ] && [ "$ver" = "$cl" ]; then ok "sweet/rpc.go Version $ver matches CHANGELOG top"; else bad "sweet/rpc.go Version '$ver' vs CHANGELOG top '$cl'"; fi
hver=$(sed -n 's/^const HarnessVersion = "\([^"]*\)".*/\1/p' sweet/harness.go | head -1)
hv=$(sed -n 's/^## \([0-9][0-9.]*\) (current stable).*/\1/p' sweet/harness/VERSIONS.md | head -1)
if [ -n "$hver" ] && [ "$hver" = "$hv" ]; then ok "HarnessVersion $hver matches VERSIONS.md"; else bad "HarnessVersion '$hver' vs VERSIONS.md '$hv'"; fi

step "verify-sweet skill drives"
if [ -x .agents/skills/verify-sweet/control-sweet.py ]; then
  export RUN_ID="sweet-verify-$(date +%Y%m%d-%H%M%S)"
  if .agents/skills/verify-sweet/control-sweet.py doctor >/dev/null && .agents/skills/verify-sweet/control-sweet.py launch >/dev/null; then
    for feat in version one-shot piped-repl tui; do
      if .agents/skills/verify-sweet/control-sweet.py drive "$feat" >/dev/null; then ok "drive $feat"; else bad "drive $feat"; fi
    done
    .agents/skills/verify-sweet/control-sweet.py cleanup >/dev/null
  else
    bad "verify-sweet launch"
  fi
else
  printf 'skip verify-sweet (not present)\n'
fi

echo
if [ "$fail" = 0 ]; then echo "sweet-verify: PASS"; else echo "sweet-verify: FAIL"; fi
exit "$fail"
