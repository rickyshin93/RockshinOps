#!/bin/sh
# Compile translation and media export together. Go links the matching platform object.
set -eu
src=internal/screenshot/TranslationView.swift
media=internal/screenshot/Recording.swift
arch=${1:-$(go env GOARCH)}
case "$arch" in
  amd64) cpu=x86_64 ;;
  arm64) cpu=arm64 ;;
  *) echo "Unsupported macOS architecture: $arch" >&2; exit 1 ;;
esac
obj=internal/screenshot/translation_darwin_$arch.syso
if [ ! -f "$obj" ] || [ "$src" -nt "$obj" ] || [ "$media" -nt "$obj" ] || [ "$0" -nt "$obj" ]; then
  /usr/bin/swiftc -parse-as-library -Osize -target "$cpu-apple-macosx15.0" -whole-module-optimization -emit-object "$src" "$media" -o "$obj.$$.o"
  mv "$obj.$$.o" "$obj"
fi
