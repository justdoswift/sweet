#!/bin/sh
# Install or upgrade Sweet from its standalone release feed.
#   curl -fsSL https://github.com/justdoswift/sweet/releases/latest/download/install.sh | sh
set -eu

repo="justdoswift/sweet"

os=$(uname -s)
case "$os" in
  Darwin) os=darwin ;;
  Linux) os=linux ;;
  *) echo "sweet install: unsupported operating system $os (supported: macOS, Linux)" >&2; exit 1 ;;
esac
arch=$(uname -m)
case "$arch" in
  arm64|aarch64) arch=arm64 ;;
  x86_64|amd64) arch=amd64 ;;
  *) echo "sweet install: unsupported architecture $arch (supported: arm64, x86_64)" >&2; exit 1 ;;
esac
platform=${SWEET_PLATFORM:-$os-$arch}

home=${HOME:?}
root=${SWEET_INSTALL_ROOT:-$home/.local/share/sweet}
bin_dir=${SWEET_BIN_DIR:-$home/.local/bin}
manifest="${SWEET_UPDATE_MANIFEST:-https://github.com/$repo/releases/latest/download/update-$platform.json}"

sha256() {
  if command -v shasum >/dev/null 2>&1; then
    shasum -a 256 "$1" | awk '{print $1}'
  elif command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1" | awk '{print $1}'
  else
    echo "sweet install: need shasum or sha256sum to verify the download" >&2
    exit 1
  fi
}

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
curl -fsSL "$manifest" -o "$work/update.json"
version=$(grep -o '"version"[[:space:]]*:[[:space:]]*"[^"]*"' "$work/update.json" | head -1 | sed 's/.*"\([^"]*\)"$/\1/')
url=$(grep -o '"url"[[:space:]]*:[[:space:]]*"[^"]*"' "$work/update.json" | head -1 | sed 's/.*"\([^"]*\)"$/\1/')
sha=$(grep -o '"sha256"[[:space:]]*:[[:space:]]*"[^"]*"' "$work/update.json" | head -1 | sed 's/.*"\([^"]*\)"$/\1/')
[ -n "$version" ] && [ -n "$url" ] && [ -n "$sha" ] || { echo "sweet install: malformed update manifest" >&2; exit 1; }

echo "Downloading Sweet $version for $platform"
curl -fsSL "$url" -o "$work/sweet.tar.gz"
got=$(sha256 "$work/sweet.tar.gz")
[ "$got" = "$sha" ] || { echo "sweet install: checksum mismatch" >&2; exit 1; }

mkdir -p "$root/versions" "$bin_dir"
stage=$(mktemp -d "$root/versions/.stage-XXXXXX")
tar -xzf "$work/sweet.tar.gz" -C "$stage"
[ -x "$stage/bin/sweet" ] && [ -x "$stage/bin/pi" ] || { echo "sweet install: archive is missing bin/sweet or bin/pi" >&2; exit 1; }
rm -rf "$root/versions/$version"
mv "$stage" "$root/versions/$version"
ln -sfn "versions/$version" "$root/current"
ln -sfn "$root/current/bin/sweet" "$bin_dir/sweet"

echo "Installed Sweet $version at $root/versions/$version"
echo "Launcher: $bin_dir/sweet"
case ":$PATH:" in
  *":$bin_dir:"*) ;;
  *) echo "Add $bin_dir to PATH: export PATH=\"$bin_dir:\$PATH\"" ;;
esac
