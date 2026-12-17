#!/bin/sh
# Install or upgrade Sweet from its standalone release feed.
#   curl -fsSL https://github.com/justdoswift/sweet/releases/latest/download/install.sh | sh
set -eu

repo="justdoswift/sweet"
[ "$(uname -s)" = "Darwin" ] || { echo "sweet install: only macOS is supported for now" >&2; exit 1; }
arch=$(uname -m)
[ "$arch" = "aarch64" ] && arch=arm64
[ "$arch" = "arm64" ] || { echo "sweet install: only Apple Silicon is supported for now" >&2; exit 1; }

home=${HOME:?}
root=${SWEET_INSTALL_ROOT:-$home/.local/share/sweet}
bin_dir=${SWEET_BIN_DIR:-$home/.local/bin}
manifest="${SWEET_UPDATE_MANIFEST:-https://github.com/$repo/releases/latest/download/update-darwin-$arch.json}"

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
curl -fsSL "$manifest" -o "$work/update.json"
version=$(grep -o '"version"[[:space:]]*:[[:space:]]*"[^"]*"' "$work/update.json" | head -1 | sed 's/.*"\([^"]*\)"$/\1/')
url=$(grep -o '"url"[[:space:]]*:[[:space:]]*"[^"]*"' "$work/update.json" | head -1 | sed 's/.*"\([^"]*\)"$/\1/')
sha=$(grep -o '"sha256"[[:space:]]*:[[:space:]]*"[^"]*"' "$work/update.json" | head -1 | sed 's/.*"\([^"]*\)"$/\1/')
[ -n "$version" ] && [ -n "$url" ] && [ -n "$sha" ] || { echo "sweet install: malformed update manifest" >&2; exit 1; }

echo "Downloading Sweet $version"
curl -fsSL "$url" -o "$work/sweet.tar.gz"
got=$(shasum -a 256 "$work/sweet.tar.gz" | awk '{print $1}')
[ "$got" = "$sha" ] || { echo "sweet install: checksum mismatch" >&2; exit 1; }

mkdir -p "$root/versions" "$bin_dir"
stage=$(mktemp -d "$root/versions/.stage-XXXXXX")
tar -xzf "$work/sweet.tar.gz" -C "$stage"
[ -x "$stage/bin/sweet" ] && [ -x "$stage/bin/pi" ] || { echo "sweet install: archive is missing bin/sweet or bin/pi" >&2; exit 1; }
rm -rf "$root/versions/$version"
mv "$stage" "$root/versions/$version"
ln -sfn "versions/$version" "$root/current.new"
mv -f "$root/current.new" "$root/current"
ln -sfn "$root/current/bin/sweet" "$bin_dir/sweet"

echo "Installed Sweet $version at $root/versions/$version"
echo "Launcher: $bin_dir/sweet"
case ":$PATH:" in
  *":$bin_dir:"*) ;;
  *) echo "Add $bin_dir to PATH: export PATH="$bin_dir:$PATH"" ;;
esac
