#!/bin/bash
set -euo pipefail

: "${MACOS_RELEASE_P12:?Set the MACOS_RELEASE_P12 release secret}"
: "${MACOS_RELEASE_P12_PASSWORD:?Set the MACOS_RELEASE_P12_PASSWORD release secret}"
: "${MYGO_UPDATER_PRIVATE_KEY:?Set the MYGO_UPDATER_PRIVATE_KEY release secret}"
target=${1:?Pass the macOS build target}
fingerprint=$(cat scripts/macos-release-fingerprint.txt)
work=$(mktemp -d "${RUNNER_TEMP:?Run on a disposable macOS CI runner}/rockshinops-signing.XXXXXX")
keychain="$work/release.keychain-db"
password=$(/usr/bin/openssl rand -hex 32)

/usr/bin/security create-keychain -p "$password" "$keychain"
trap '/usr/bin/security delete-keychain "$keychain"; rm -r "$work"' EXIT
/usr/bin/security set-keychain-settings -lut 3600 "$keychain"
/usr/bin/security unlock-keychain -p "$password" "$keychain"
printf '%s' "$MACOS_RELEASE_P12" | /usr/bin/base64 -D > "$work/release.p12"
/usr/bin/security import "$work/release.p12" -k "$keychain" -t cert -f pkcs12 -P "$MACOS_RELEASE_P12_PASSWORD" -T /usr/bin/codesign
rm "$work/release.p12"
unset MACOS_RELEASE_P12 MACOS_RELEASE_P12_PASSWORD
/usr/bin/security set-key-partition-list -S apple-tool:,apple: -s -k "$password" "$keychain" >/dev/null
/usr/bin/security find-certificate -p -c 'RockshinOps Public Release Code Signing' "$keychain" > "$work/release.pem"
actual=$(/usr/bin/openssl x509 -in "$work/release.pem" -noout -fingerprint -sha1 | cut -d= -f2 | tr -d :)
[[ "$actual" == "$fingerprint" ]] || { printf '%s\n' 'The macOS release certificate fingerprint does not match.' >&2; exit 1; }

# Only the disposable signing runner needs to trust the public release certificate.
sudo /usr/bin/security add-trusted-cert -d -r trustRoot -p codeSign -k /Library/Keychains/System.keychain "$work/release.pem"
/usr/bin/security list-keychains -d user -s "$keychain"
identities=$(/usr/bin/security find-identity -v -p codesigning)
[[ "$identities" == *"$fingerprint"* ]] || { printf '%s\n' 'The macOS release signing identity is not available to codesign.' >&2; exit 1; }
cp /usr/bin/true "$work/signing-probe"
/usr/bin/codesign --force --timestamp=none --sign "$fingerprint" "$work/signing-probe"

PATH="$PWD/scripts/mygo-release-bin:$PATH" \
  sh scripts/mygo.sh build -platform "$target" -sign "$fingerprint"
