#!/bin/sh
set -eu
cd "$(dirname "$0")/../.."

if_supported=0
skip_race=0
for arg in "$@"; do
  case "$arg" in
    --if-supported) if_supported=1 ;;
    --skip-race) skip_race=1 ;;
  esac
done

if [ "$(uname -s)" != Darwin ]; then
  if [ "$if_supported" = "1" ]; then
    echo "Skipping native desktop verification (requires macOS)"
    exit 0
  fi
  echo "Native desktop verification requires a logged-in macOS session" >&2
  exit 1
fi

mkdir -p .logs
dir=$(mktemp -d "$PWD/.logs/native-XXXXXX")
echo "Native evidence: $dir/verification.log"
: > "$dir/verification.log"
if { [ "$skip_race" = "1" ] || sh scripts/verify/go-race.sh -v >> "$dir/verification.log" 2>&1; } && \
   sh scripts/go.sh test -count=1 -v -skip '^TestNativeChargeHelper$' . \
     -run '^Test(Native|MenuBar|Menubar|ViewMenu|MenuTracking|Tray|SavePreferencesReleasesLockBeforeTray|LauncherShortcut|LauncherPrewarmsHiddenWindow|QuitWithHiddenLauncher)' \
     >> "$dir/verification.log" 2>&1; then
  grep -E 'native: |^ok[[:space:]]' "$dir/verification.log"
  grep -q '^--- PASS: TestNativeDesktop ' "$dir/verification.log"
else
  status=$?
  cat "$dir/verification.log" >&2
  exit "$status"
fi
