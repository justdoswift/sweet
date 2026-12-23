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

# --- pi-rust ---
pi_rust_version="${SWEET_PI_RUST_VERSION:-0.13.6}"
pi_rust_stamp="$out/.pi-rust-version"
case "$platform" in
  darwin-arm64)
    pi_rust_asset="pi-v${pi_rust_version}-aarch64-apple-darwin.tar.gz"
    pi_rust_sha="a005f35daf0b0fe1de574f55baf88dc92dcc76eb403dcbf434090ca398d74778"
    ;;
  linux-amd64)
    pi_rust_asset="pi-v${pi_rust_version}-x86_64-unknown-linux-musl.tar.gz"
    pi_rust_sha="aa3f3885ecdf9df62df058e3378908becd886d79e611ee9e4578a2ea73ecd7db"
    ;;
  *)
    echo "build: pi-rust has no binary for $platform" >&2
    exit 1
    ;;
esac

if [ -n "${SWEET_PI_RUST_BIN:-}" ]; then
  cp "$SWEET_PI_RUST_BIN" "$out/pi-rust"
  chmod +x "$out/pi-rust"
  printf "%s\n" "$pi_rust_version" > "$pi_rust_stamp"
  echo "build: copied pi-rust $pi_rust_version from $SWEET_PI_RUST_BIN -> $out/pi-rust"
elif [ "${SWEET_REBUILD_PI_RUST:-0}" = "1" ] \
  || [ ! -x "$out/pi-rust" ] \
  || [ "$(cat "$pi_rust_stamp" 2>/dev/null || true)" != "$pi_rust_version" ]; then
  cache="$root/build/pi-rust/$pi_rust_version/$platform"
  mkdir -p "$cache"
  if [ ! -x "$cache/pi" ]; then
    archive="$cache/$pi_rust_asset"
    curl -fsSL "https://github.com/yannelli/pi-rust/releases/download/v$pi_rust_version/$pi_rust_asset" -o "$archive"
    got=$(shasum -a 256 "$archive" | awk "{print \$1}")
    if [ "$got" != "$pi_rust_sha" ]; then
      rm -f "$archive"
      echo "build: pi-rust checksum mismatch (want $pi_rust_sha, got $got)" >&2
      exit 1
    fi
    tar -xzf "$archive" -C "$cache"
    extracted=$(find "$cache" -maxdepth 3 -type f -name pi | head -1)
    if [ -z "$extracted" ]; then
      echo "build: pi-rust archive has no pi binary" >&2
      exit 1
    fi
    cp "$extracted" "$cache/pi"
    chmod +x "$cache/pi"
    rm -f "$archive"
  fi
  cp "$cache/pi" "$out/pi-rust"
  chmod +x "$out/pi-rust"
  printf "%s\n" "$pi_rust_version" > "$pi_rust_stamp"
  echo "build: installed pi-rust $pi_rust_version -> $out/pi-rust"
else
  echo "build: reusing cached pi-rust $pi_rust_version -> $out/pi-rust (set SWEET_REBUILD_PI_RUST=1 to rebuild)"
fi

# --- Sweet ---
go build -o "$out/sweet" ./cmd/sweet
chmod +x "$out/sweet"

echo "build: $(du -h "$out/pi" | cut -f1) pi, $(du -h "$out/pi-rust" | cut -f1) pi-rust, $(du -h "$out/sweet" | cut -f1) sweet -> $out"
