#!/bin/sh
set -eu
cd "$(dirname "$0")/../.."

cgo=$(sh scripts/go.sh env CGO_ENABLED)
goos=$(sh scripts/go.sh env GOOS)
goarch=$(sh scripts/go.sh env GOARCH)
hostos=$(sh scripts/go.sh env GOHOSTOS)
hostarch=$(sh scripts/go.sh env GOHOSTARCH)

# Matches Go 1.27.3 internal/platform.RaceDetectorSupported(goos, goarch).
race_supported=0
if [ "$cgo" = "1" ] && [ "$goos" = "$hostos" ] && [ "$goarch" = "$hostarch" ]; then
  case "$goos/$goarch" in
    darwin/amd64|darwin/arm64|linux/amd64|linux/arm64|linux/loong64|linux/ppc64le|linux/riscv64|linux/s390x|windows/amd64|freebsd/amd64|netbsd/amd64)
      race_supported=1
      ;;
  esac
fi

if [ "$race_supported" = "1" ]; then
  exec sh scripts/go.sh test -race -count=1 "$@" ./internal/menubar ./internal/battery
fi

printf '%s\n' "Skipping Go -race tests (unsupported for GOOS=$goos GOARCH=$goarch CGO_ENABLED=$cgo on host $hostos/$hostarch)"
if [ "$goos" = "$hostos" ] && [ "$goarch" = "$hostarch" ]; then
  exec sh scripts/go.sh test -count=1 "$@" ./internal/menubar ./internal/battery
fi
printf '%s\n' "Cross-target environment detected; verifying full package + test compilation instead of running host tests"
sh scripts/go.sh build ./...
exec sh scripts/go.sh test -run='^$' -exec=true ./internal/menubar ./internal/battery
