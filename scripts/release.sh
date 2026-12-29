#!/usr/bin/env bash
# Build the release archives and per-platform update manifests for every
# supported platform. Pass --upload to also create a draft GitHub release
# with the assets (publish it from GitHub when ready).
set -euo pipefail
cd "$(dirname "$0")/.."

repo="justdoswift/sweet"
platforms="${SWEET_PLATFORMS:-darwin-arm64 darwin-amd64 linux-amd64 linux-arm64}"
build_dir="${SWEET_BUILD_DIR:-build}"
dist="$build_dir/dist"
mkdir -p "$dist"

version=$(sed -n 's/^const Version = "\([^"]*\)".*/\1/p' sweet/rpc.go | head -1)
[ -n "$version" ] || { echo "release: could not read Version from sweet/rpc.go" >&2; exit 1; }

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

assets=()
sums=""
for platform in $platforms; do
  SWEET_PLATFORM="$platform" ./scripts/build.sh
  bin="$build_dir/$platform/bin/sweet"
  archive_name="sweet-$version-$platform.tar.gz"
  archive="$dist/$archive_name"
  # COPYFILE_DISABLE keeps macOS tar from adding AppleDouble entries
  # (bin/._sweet, bin/._pi) for the binaries' extended attributes.
  COPYFILE_DISABLE=1 tar -C "$build_dir/$platform" -czf "$archive" bin/sweet bin/pi
  sha=$(shasum -a 256 "$archive" | awk '{print $1}')
  size=$(stat -f%z "$archive")
  url="https://github.com/$repo/releases/download/v$version/$archive_name"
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
  sums="$sums$(printf '%s  %s\n' "$sha" "$archive_name")"$'\n'
  assets+=("$archive" "$dist/update-$platform.json")
done

cp install.sh "$dist/install.sh"
chmod +x "$dist/install.sh"
install_sha=$(shasum -a 256 "$dist/install.sh" | awk '{print $1}')
sums="$sums$(printf '%s  install.sh' "$install_sha")"$'\n'
printf '%s' "$sums" > "$dist/SHA256SUMS"

if [ "${1-}" = "--upload" ]; then
  gh release create "v$version" \
    "${assets[@]}" "$dist/install.sh" "$dist/SHA256SUMS" \
    -R "$repo" --title "v$version" --notes-file "$notes_file" --draft
fi
