#!/usr/bin/env bash
# Build Sweet and the single-binary Pi it ships with into build/<os>-<arch>/bin.
set -euo pipefail
cd "$(dirname "$0")/.."

arch=$(uname -m)
[ "$arch" = "aarch64" ] && arch=arm64
platform="darwin-$arch"
root=$(pwd)
out="$root/${SWEET_BUILD_DIR:-build}/$platform/bin"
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

stage=$(mktemp -d)
trap 'rm -rf "$stage"' EXIT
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
    --outfile "$out/pi" \
    dist/bun/cli.js \
    src/utils/image-resize-worker.ts \
    src/extensions/codemode/worker.ts )
chmod +x "$out/pi"

# --- Sweet ---
go build -o "$out/sweet" ./cmd/sweet
chmod +x "$out/sweet"

echo "build: $(du -h "$out/pi" | cut -f1) pi, $(du -h "$out/sweet" | cut -f1) sweet -> $out"
