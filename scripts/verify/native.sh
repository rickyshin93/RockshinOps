#!/bin/sh
set -eu
cd "$(dirname "$0")/../.."

if [ "$(uname -s)" != Darwin ]; then
  if [ "${1:-}" = --if-supported ]; then
    echo "Skipping native desktop verification (requires macOS)"
    exit 0
  fi
  echo "Native desktop verification requires a logged-in macOS session" >&2
  exit 1
fi

mkdir -p .logs
dir=$(mktemp -d "$PWD/.logs/native-XXXXXX")
echo "Native evidence: $dir/verification.log"
if sh scripts/go.sh test -count=1 -v -skip '^TestNativeChargeHelper$' . ./internal/menubar \
  -run '^Test(Native|MenuBar|ViewMenu|MenuTracking|Tray|SavePreferencesReleasesLockBeforeTray|LauncherShortcut|LauncherCreatesWindowOnlyOnFirstUse|QuitWithHiddenLauncher)' \
  > "$dir/verification.log" 2>&1; then
  grep -E 'native: |^ok[[:space:]]' "$dir/verification.log"
  grep -q '^--- PASS: TestNativeDesktop ' "$dir/verification.log"
else
  status=$?
  cat "$dir/verification.log" >&2
  exit "$status"
fi
