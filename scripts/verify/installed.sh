#!/bin/sh
set -eu
cd "$(dirname "$0")/../.."
if [ "$(uname -s)" != Darwin ]; then
  echo "Installed desktop verification requires macOS" >&2
  exit 1
fi
app=/Applications/RockshinOps.app
candidate=
if [ "${1:-}" = --candidate ] && [ "$#" -ge 2 ]; then
  candidate=$2
  shift 2
fi
case "$#:${1:-}" in
  0:|1:--check|1:--launcher|1:--dock|1:--focus) ;;
  *) echo "Usage: bun run verify:installed [--candidate path/to/RockshinOps.app] [--check|--launcher|--dock|--focus]" >&2; exit 2 ;;
esac

mkdir -p .logs
dir=$(mktemp -d "$PWD/.logs/installed-XXXXXX")
echo "Installed evidence: $dir/verification.log"
if [ "${1:-}" != --check ]; then
  echo "Foreground run: temporarily switches windows. Leave keyboard and mouse idle."
fi

verify_installed_desktop() {
  profile=$HOME
  if [ -n "$candidate" ]; then
    # Give a separately signed build its own Launch Services identity, user
    # data and shortcut. Never replace or quit the user's installed app.
    echo "Candidate source: $candidate"
    /usr/bin/codesign --verify --strict --deep "$candidate"
    if [ "$(/usr/bin/plutil -extract CFBundleIdentifier raw "$candidate/Contents/Info.plist")" != dev.rockshinops.desktop ]; then
      echo "Expected a RockshinOps desktop bundle" >&2
      exit 1
    fi
    app="$dir/Applications/RockshinOps.app"
    profile="$dir/home"
    config="$profile/Library/Application Support/RockshinOps"
    mkdir -p "$dir/Applications" "$config"
    touch "$config/login-default-applied"
    echo '{"automaticChecks":false}' > "$config/updater.json"
    echo '{"enabled":true,"files":false,"shortcut":"Ctrl+Alt+Space"}' > "$config/launcher.json"
    /usr/bin/ditto "$candidate" "$app"
    /usr/bin/plutil -replace CFBundleIdentifier -string dev.rockshinops.desktop.verify "$app/Contents/Info.plist"
    /usr/bin/codesign --force --sign - "$app"
  fi
  /usr/bin/codesign --verify --strict --deep "$app"
  /usr/bin/swiftc scripts/verify/installed.swift -o "$dir/driver"
  "$dir/driver" "$app" "$profile" "$@"
}
exec 3>&1
trap 'tail -80 "$dir/verification.log" >&3' EXIT
verify_installed_desktop "$@" > "$dir/verification.log" 2>&1
