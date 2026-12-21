#!/usr/bin/env bash
# Build Sweet and the single-binary Pi it ships with into build/<os>-<arch>/bin.
set -euo pipefail
cd "$(dirname "$0")/.."

arch=$(uname -m)
[ "$arch" = "aarch64" ] && arch=arm64
platform="darwin-$arch"
root=$(pwd)
build_dir="${SWEET_BUILD_DIR:-build}"
case "$build_dir" in
  /*) ;;
  *) build_dir="$root/$build_dir" ;;
esac
out="$build_dir/$platform/bin"
mkdir -p "$out"

# --- Pi ---
pi_root="${PI_MANAGED_INSTALL_ROOT:-$HOME/.pi/agent/install}"
ver=$(cat "$pi_root/current-version" 2>/dev/null || true)
pkg="$pi_root/releases/$ver/node_modules/@earendil-works/pi-coding-agent"
if [ -z "$ver" ] || [ ! -d "$pkg/dist" ]; then
  echo "build: Pi package not found under $pi_root (set PI_MANAGED_INSTALL_ROOT)" >&2
  exit 1
fi
if ! command -v bun >/dev/null; then
  echo "build: bun is needed to compile Pi into a single binary" >&2
  exit 1
fi

stage=""
tmp_pi="$out/pi.tmp.$$"
tmp_stamp="$out/.pi-build-fingerprint.tmp.$$"
cleanup() {
  [ -n "$stage" ] && rm -rf "$stage"
  rm -f "$tmp_pi" "$tmp_stamp"
}
trap cleanup EXIT

hash_file() {
  if [ -f "$1" ]; then shasum -a 256 "$1" | awk '{print $1}'; else echo missing; fi
}
pi_schema=1
pi_fingerprint=$(printf '%s
' \
  "$pi_schema" "$ver" "$arch" \
  "$(hash_file "$pkg/package.json")" \
  "$(hash_file "$pkg/dist/bun/cli.js")" \
  "$(hash_file "$pi_root/releases/$ver/package-lock.json")" \
  | shasum -a 256 | awk '{print $1}')

if [ "${SWEET_REBUILD_PI:-0}" != "1" ] \
  && [ -x "$out/pi" ] \
  && [ -f "$out/.pi-build-fingerprint" ] \
  && [ "$(cat "$out/.pi-build-fingerprint")" = "$pi_fingerprint" ]; then
  echo "build: reusing cached pi $ver -> $out/pi (set SWEET_REBUILD_PI=1 to rebuild)"
else
  stage=$(mktemp -d)
  mkdir -p "$stage/package/src/extensions/codemode" "$stage/package/src/utils"
  cp -R "$pkg/dist" "$stage/package/dist"
  cp "$pkg/package.json" "$stage/package/package.json"
  ln -s "$pi_root/releases/$ver/node_modules" "$stage/node_modules"
  python3 - "$stage/package/dist/config.js" "$pkg/package.json" <<'PY'
import json, sys
cfg, pkg = sys.argv[1], sys.argv[2]
ver = json.load(open(pkg))["version"]
s = open(cfg).read()
old = 'export const VERSION = pkg.version || "0.0.0";'
if old not in s:
    raise SystemExit("build: VERSION line moved in Pi's config.js")
open(cfg, "w").write(s.replace(old, f'export const VERSION = "{ver}";'))
PY
  # Pi resolves these two worker entrypoints by their source paths inside the
  # compiled binary.
  printf 'import "@earendil-works/pi-codemode/worker";\n' > "$stage/package/src/extensions/codemode/worker.ts"
  printf 'import "../../dist/utils/image-resize-worker.js";\n' > "$stage/package/src/utils/image-resize-worker.ts"
  ( cd "$stage/package" && bun build --compile \
      --outfile "$tmp_pi" \
      dist/bun/cli.js \
      src/utils/image-resize-worker.ts \
      src/extensions/codemode/worker.ts )
  chmod +x "$tmp_pi"
  mv "$tmp_pi" "$out/pi"
  printf '%s\n' "$pi_fingerprint" > "$tmp_stamp"
  mv "$tmp_stamp" "$out/.pi-build-fingerprint"
  echo "build: compiled pi $ver -> $out/pi"
fi

# --- Sweet ---
go build -o "$out/sweet" ./cmd/sweet
chmod +x "$out/sweet"

echo "build: $(du -h "$out/pi" | cut -f1) pi, $(du -h "$out/sweet" | cut -f1) sweet -> $out"
