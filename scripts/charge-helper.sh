#!/bin/bash
set -euo pipefail
action=${1:?Pass build, resign or verify}
app=${2:?Pass the path to RockshinOps.app}
fingerprint=${3:?Pass a signing certificate fingerprint}
[[ "$fingerprint" =~ ^[a-fA-F0-9]{40}$ ]] || { echo "Invalid helper signing identity" >&2; exit 1; }
cd "$(dirname "$0")/.."
id=dev.rockshinops.desktop.charge
program="Contents/Library/LaunchServices/$id"
binary="$app/$program"
plist="$app/Contents/Library/LaunchDaemons/$id.plist"
arch=$(/usr/bin/lipo -archs "$app/Contents/MacOS/RockshinOps")
case "$arch" in arm64|x86_64) ;; *) echo "Unsupported helper architecture: $arch" >&2; exit 1 ;; esac

case "$action" in
  build)
    min=$(/usr/bin/plutil -extract customChargeMinimum raw rockshinops.json)
    idle=$(/usr/bin/plutil -extract chargeHelperIdleSeconds raw rockshinops.json)
    [[ "$min" =~ ^[1-7][0-9]$ && "$idle" =~ ^[1-9][0-9]{0,2}$ && "$idle" -le 300 ]] ||
      { echo "Invalid charge helper configuration" >&2; exit 1; }
    mkdir -p "$(dirname "$binary")" "$(dirname "$plist")"
    /usr/bin/xcrun clang -arch "$arch" -mmacosx-version-min=15.0 -fobjc-arc -Os -Wall -Wextra -Werror \
      -DROC_MIN_CHARGE="$min" -DROC_IDLE_SECONDS="$idle" native/charge-helper/main.m \
      -framework AppKit -framework Security -o "$binary"
    cp "native/charge-helper/$id.plist" "$plist"
    ;;
  resign|verify) ;;
  *) echo "Invalid charge helper action" >&2; exit 1 ;;
esac

[[ -x "$binary" && ! -L "$binary" && -f "$plist" && ! -L "$plist" ]]
[[ "$(/usr/bin/lipo -archs "$binary")" == "$arch" ]]
[[ "$(/usr/libexec/PlistBuddy -c 'Print :Label' "$plist")" == "$id" ]]
[[ "$(/usr/libexec/PlistBuddy -c 'Print :BundleProgram' "$plist")" == "$program" ]]
[[ "$(/usr/libexec/PlistBuddy -c "Print :MachServices:$id" "$plist")" == true ]]
for key in KeepAlive RunAtLoad; do
  if /usr/bin/plutil -extract "$key" raw "$plist" &>/dev/null; then
    echo "An on-demand helper cannot specify $key" >&2
    exit 1
  fi
done
if [[ "$action" != verify ]]; then
  /usr/bin/codesign --force --identifier "$id" --options runtime --timestamp=none --sign "$fingerprint" "$binary"
fi
/usr/bin/codesign --verify --strict "-R=identifier \"$id\" and certificate leaf = H\"$fingerprint\"" "$binary"
