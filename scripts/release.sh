#!/usr/bin/env bash
# Build the release archive and update manifest. Pass --upload to also create
# a draft GitHub release with the assets (publish it from GitHub when ready).
set -euo pipefail
cd "$(dirname "$0")/.."

repo="justdoswift/sweet"
platform="${SWEET_PLATFORM:-darwin-arm64}"
build_dir="${SWEET_BUILD_DIR:-build}"
dist="$build_dir/dist"
mkdir -p "$dist"

./scripts/build.sh

bin="$build_dir/$platform/bin/sweet"
version=$("$bin" --version | awk '{print $2}')
[ -n "$version" ] || { echo "release: could not read sweet version" >&2; exit 1; }
archive_name="sweet-$version-$platform.tar.gz"
archive="$dist/$archive_name"

# COPYFILE_DISABLE keeps macOS tar from adding AppleDouble entries
# (bin/._sweet, bin/._pi) for the binaries' extended attributes.
COPYFILE_DISABLE=1 tar -C "$build_dir/$platform" -czf "$archive" bin/sweet bin/pi bin/pi-rust
sha=$(shasum -a 256 "$archive" | awk '{print $1}')
size=$(stat -f%z "$archive")
url="https://github.com/$repo/releases/download/v$version/$archive_name"

notes_file=$(mktemp)
trap 'rm -f "$notes_file"' EXIT
awk -v v="$version" '
  $0 == "## " v { body = 1; next }
  /^## / { body = 0 }
  body { print }
' CHANGELOG.md > "$notes_file"
if [ ! -s "$notes_file" ]; then
  echo "release: CHANGELOG.md has no ## $version section" >&2
  exit 1
fi

cp install.sh "$dist/install.sh"
chmod +x "$dist/install.sh"
( cd "$dist" && shasum -a 256 "$archive_name" install.sh > SHA256SUMS )

python3 - "$dist/update-$platform.json" "$version" "$url" "$size" "$sha" "$notes_file" <<'PY'
import json, sys
out, version, url, size, sha, notes_file = sys.argv[1:]
notes = open(notes_file).read().strip()
with open(out, "w") as f:
    json.dump({"version": version, "url": url, "size": int(size), "sha256": sha, "notes": notes}, f, ensure_ascii=False, indent=2)
    f.write("\n")
PY

echo "release: $archive ($size bytes, sha256 $sha)"
echo "release: $dist/update-$platform.json"

if [ "${1-}" = "--upload" ]; then
  gh release create "v$version" \
    "$archive" "$dist/install.sh" "$dist/SHA256SUMS" "$dist/update-$platform.json" \
    -R "$repo" --title "v$version" --notes-file "$notes_file" --draft
fi
