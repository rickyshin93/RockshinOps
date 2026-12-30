#!/bin/bash
set -euo pipefail
action=${1:?Pass build, resign, verify or verify-release}
app=${2:?Pass the path to RockshinOps.app}
fingerprint=${3:?Pass a signing certificate fingerprint}
[[ "$fingerprint" =~ ^[a-fA-F0-9]{40}$ ]] || { echo "Invalid helper signing identity" >&2; exit 1; }
cd "$(dirname "$0")/.."
# The registered service has its own version. A main app update must not
# invalidate launchd's existing CDHash constraint for the approved daemon.
helper_version=0.5.30
release_check=false
if [[ "$action" == verify-release ]]; then
  release_check=true
  action=verify
fi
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
    timeout=$(/usr/bin/plutil -extract machineInfoTimeoutSeconds raw rockshinops.json)
    [[ "$timeout" =~ ^[1-9][0-9]*$ && "$min" =~ ^[1-7][0-9]$ && "$idle" =~ ^[1-9][0-9]{0,2}$ && "$idle" -le 300 ]] ||
      { echo "Invalid charge helper configuration" >&2; exit 1; }
    mkdir -p "$(dirname "$binary")" "$(dirname "$plist")"
    /usr/bin/xcrun clang -arch "$arch" -mmacosx-version-min=15.0 -fobjc-arc -Os -Wall -Wextra -Werror \
      -DROC_MIN_CHARGE="$min" -DROC_IDLE_SECONDS="$idle" -DROC_POWER_TIMEOUT="$timeout" native/charge-helper/main.m \
      -framework AppKit -framework IOKit -framework Security -o "$binary"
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

# A separately signed registrar avoids conflicts with the legacy main-app
# registration when a user switches from a locally signed build to a release.
registrar="$app/Contents/Helpers/RockshinOps Charge.app"
scoped="dev.rockshinops.desktop.charge.registration.v2.$(echo "$fingerprint" | tr '[:upper:]' '[:lower:]')"
service="$scoped.daemon"
scoped_program="Contents/Library/LaunchServices/daemon"
scoped_binary="$registrar/$scoped_program"
scoped_plist="$registrar/Contents/Library/LaunchDaemons/$service.plist"
info="$registrar/Contents/Info.plist"
registrar_binary="$registrar/Contents/MacOS/registrar"

if [[ "$action" == build ]]; then
  recheck=$(/usr/bin/plutil -extract chargeHelperRegistrationRecheckMs raw rockshinops.json)
  [[ "$recheck" =~ ^[1-9][0-9]*$ ]] || { echo "Invalid charge helper registration interval" >&2; exit 1; }
  mkdir -p "$(dirname "$registrar_binary")" "$(dirname "$scoped_binary")" "$(dirname "$scoped_plist")"
  cat > "$info" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>CFBundleIdentifier</key><string>$scoped</string>
<key>CFBundleName</key><string>RockshinOps Battery Helper</string>
<key>CFBundleDisplayName</key><string>RockshinOps Battery Helper</string>
<key>CFBundleExecutable</key><string>registrar</string>
<key>CFBundlePackageType</key><string>APPL</string>
<key>CFBundleVersion</key><string>$helper_version</string>
<key>CFBundleShortVersionString</key><string>$helper_version</string>
<key>LSUIElement</key><true/>
</dict></plist>
EOF
  /usr/bin/xcrun clang -arch "$arch" -mmacosx-version-min=15.0 -fobjc-arc -Os -Wall -Wextra -Werror \
    -DROC_POWER_TIMEOUT="$timeout" -DROC_REGISTRATION_RECHECK_MS="$recheck" native/charge-helper/registrar.m -framework Foundation -framework Security -framework ServiceManagement -o "$registrar_binary"
  /usr/bin/xcrun clang -arch "$arch" -mmacosx-version-min=15.0 -fobjc-arc -Os -Wall -Wextra -Werror \
    -DROC_MIN_CHARGE="$min" -DROC_IDLE_SECONDS="$idle" -DROC_POWER_TIMEOUT="$timeout" -DROC_SCOPED_SERVICE native/charge-helper/main.m \
    -framework AppKit -framework IOKit -framework Security -o "$scoped_binary"
  cat > "$scoped_plist" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>Label</key><string>$service</string>
<key>BundleProgram</key><string>$scoped_program</string>
<key>MachServices</key><dict><key>$service</key><true/></dict>
</dict></plist>
EOF
elif [[ ! -d "$registrar" ]]; then
  # The first helper-enabled release supports the legacy layout only.
  [[ "$release_check" == false ]] || { echo "Missing release registrar" >&2; exit 1; }
  [[ "$(/usr/bin/plutil -extract CFBundleShortVersionString raw "$app/Contents/Info.plist")" == 0.5.0 ]] ||
    { echo "Missing charge registrar" >&2; exit 1; }
  exit 0
elif [[ "$action" == resign ]]; then
  old_id=$(/usr/bin/plutil -extract CFBundleIdentifier raw "$info")
  [[ "$old_id" =~ ^dev\.rockshinops\.desktop\.charge\.registration\.v2\.[a-f0-9]{40}$ ]]
  if [[ "$old_id" != "$scoped" ]]; then
    old_service="$old_id.daemon"
    mv "$registrar/Contents/Library/LaunchDaemons/$old_service.plist" "$scoped_plist"
    /usr/libexec/PlistBuddy -c "Set :CFBundleIdentifier $scoped" "$info"
    /usr/libexec/PlistBuddy -c "Set :Label $service" -c "Delete :MachServices:$old_service" \
      -c "Add :MachServices:$service bool true" "$scoped_plist"
  fi
fi

# The main program and daemon must agree on the registration ID. This also
# catches a stale native compile when a shared protocol header changes.
registration_prefix="${scoped%.*}."
/usr/bin/strings "$app/Contents/MacOS/RockshinOps" | /usr/bin/grep -F "$registration_prefix" >/dev/null ||
  { echo "Main program uses a different charge registration identity" >&2; exit 1; }
[[ -x "$registrar_binary" && ! -L "$registrar_binary" && -x "$scoped_binary" && ! -L "$scoped_binary" ]]
[[ -f "$scoped_plist" && ! -L "$scoped_plist" ]]
[[ "$(/usr/bin/plutil -extract CFBundleIdentifier raw "$info")" == "$scoped" ]]
[[ "$(/usr/bin/lipo -archs "$registrar_binary")" == "$arch" && "$(/usr/bin/lipo -archs "$scoped_binary")" == "$arch" ]]
[[ "$(/usr/libexec/PlistBuddy -c 'Print :Label' "$scoped_plist")" == "$service" ]]
[[ "$(/usr/libexec/PlistBuddy -c 'Print :BundleProgram' "$scoped_plist")" == "$scoped_program" ]]
[[ "$(/usr/libexec/PlistBuddy -c "Print :MachServices:$service" "$scoped_plist")" == true ]]
for key in KeepAlive RunAtLoad; do
  if /usr/bin/plutil -extract "$key" raw "$scoped_plist" &>/dev/null; then
    echo "An on-demand helper cannot specify $key" >&2
    exit 1
  fi
done
if [[ "$action" != verify ]]; then
  /usr/bin/codesign --force --identifier "$service" --options runtime --timestamp=none --sign "$fingerprint" "$scoped_binary"
  /usr/bin/codesign --force --options runtime --timestamp=none --sign "$fingerprint" "$registrar"
fi
/usr/bin/codesign --verify --strict "-R=identifier \"$service\" and certificate leaf = H\"$fingerprint\"" "$scoped_binary"
/usr/bin/codesign --verify --strict --deep "-R=identifier \"$scoped\" and certificate leaf = H\"$fingerprint\"" "$registrar"

# Check both installer and update archive against the published helper.
# Re-signing changes the CMS signature, so compare CodeDirectory hashes.
if [[ "$release_check" == true ]]; then
  case "$arch" in
    arm64)
      daemon_hash=a7b6199e17335ec376ac96ae42f2cecc6cd4fcd0
      legacy_hash=25f2d182682442f876257a78adb441408a80c500 ;;
    x86_64)
      daemon_hash=62f5239b43c66d7c2613fd4cec1df93764227184
      legacy_hash=d7af5936998d11c6589ff747f47a45263681660f ;;
  esac
  check_daemon() {
    local executable=$1 expected=$2 config=$3 digest=$4
    /usr/bin/codesign --verify --strict "-R=cdhash H\"$expected\"" "$executable" &&
      [[ "$(/usr/bin/shasum -a 256 "$config" | cut -d' ' -f1)" == "$digest" ]] ||
      { echo "Incompatible $arch charge helper $helper_version: $executable or $config changed" >&2; exit 1; }
  }
  check_daemon "$scoped_binary" "$daemon_hash" "$scoped_plist" 435b5ed63de5a5d40404fefe66860f17b9cae1ee4c3e0fc164f2fc0b79443fd5
  check_daemon "$binary" "$legacy_hash" "$plist" 36cb8ca2b9075d9d5cdbe7bbbe28f20117cd0d345fecd7b5be570d55a922b6a3
  [[ "$(/usr/bin/plutil -extract CFBundleVersion raw "$info")" == "$helper_version" ]] ||
    { echo "Unexpected charge helper version, expected $helper_version" >&2; exit 1; }
fi
