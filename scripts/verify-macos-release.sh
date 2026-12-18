#!/bin/bash
set -euo pipefail

directory=${1:?Pass the release files directory}
target=${2:?Pass the macOS build target}
version=${3:?Pass the release version}
fingerprint=${4:-$(cat scripts/macos-release-fingerprint.txt)}
requirement="identifier \"dev.rockshinops.desktop\" and certificate leaf = H\"$fingerprint\""
work=$(mktemp -d)
mount="$work/dmg"
mkdir "$mount" "$work/archive"
mounted=
cleanup() {
  if [[ -n "$mounted" ]]; then
    /usr/bin/hdiutil detach "$mount" -quiet || return
  fi
  rm -r "$work"
}
trap cleanup EXIT

/usr/bin/hdiutil attach "$directory/rockshinops-$version-${target#*/}.dmg" -mountpoint "$mount" -readonly -nobrowse -quiet
mounted=1
/usr/bin/tar -xf "$directory/rockshinops-$version-${target//\//-}.tar.gz" -C "$work/archive"

verify_bundle() {
  local app="$1"
  if [[ "$(/usr/libexec/PlistBuddy -c 'Print :CFBundleShortVersionString' "$app/Contents/Info.plist")" != "$version" ]]; then
    printf 'Unexpected bundle version in %s\n' "$app" >&2
    return 1
  fi
  if [[ -e "$app/Contents/Resources/rockshinops-local-signing" ]]; then
    printf 'Local signing marker found in public app %s\n' "$app" >&2
    return 1
  fi
  /usr/bin/codesign --verify --strict --deep "-R=$requirement" "$app" || return
  /bin/bash scripts/charge-helper.sh verify "$app" "$fingerprint" || return
  /usr/bin/codesign --display --verbose=4 "$app" 2>&1 | sed -n 's/^CDHash=//p'
}

installer_hash=$(verify_bundle "$mount/RockshinOps.app")
archive_hash=$(verify_bundle "$work/archive/RockshinOps.app")
[[ -n "$installer_hash" && "$installer_hash" == "$archive_hash" ]] ||
  { printf '%s\n' 'The macOS installer and update archive contain different signed apps.' >&2; exit 1; }
printf 'Verified macOS release %s for %s, CDHash %s\n' "$version" "$target" "$installer_hash"
