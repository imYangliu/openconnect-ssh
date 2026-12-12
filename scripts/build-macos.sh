#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
arch="${1:-$(go env GOARCH)}"
case "$arch" in arm64|amd64) ;; *) echo "use arm64 or amd64" >&2; exit 2 ;; esac
export GOWORK=off CGO_ENABLED=0
out="build/macos-$arch"
app="$out/OCH.app"
mode=readonly
if [[ -f vendor/modules.txt ]]; then mode=vendor; fi
mkdir -p "$app/Contents/MacOS" "$app/Contents/Resources" "$out/bin"
version=$(sed -nE 's/^[[:space:]]*const[[:space:]]+Version[[:space:]]*=[[:space:]]*"v([0-9]+\.[0-9]+\.[0-9]+).*".*/\1/p' internal/buildinfo/version.go)
[[ "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || exit 2
sed -e "s/@OCH_VERSION@/$version/g" desktop/macos/Info.plist > "$app/Contents/Info.plist"
go run -mod="$mode" ./tools/och-icon "$app/Contents/Resources/OCH.icns"
GOOS=darwin GOARCH="$arch" go build -mod="$mode" -trimpath -buildvcs=false -o "$out/bin/och" ./cmd/och
cp "$out/bin/och" "$app/Contents/MacOS/och"
GOOS=darwin GOARCH="$arch" go build -mod="$mode" -trimpath -buildvcs=false -o "$app/Contents/MacOS/och-tray" ./cmd/och-tray
chmod 0755 "$app/Contents/MacOS/och" "$app/Contents/MacOS/och-tray" "$out/bin/och"
if [[ $(uname -s) == Darwin ]]; then
  plutil -lint "$app/Contents/Info.plist"
  codesign --force --sign - "$app/Contents/MacOS/och"
  codesign --force --sign - "$app"
  codesign --verify --deep --strict "$app"
  if [[ $(go env GOARCH) == "$arch" ]]; then
    "$app/Contents/MacOS/och-tray" --self-test
  fi
fi
echo "Built $app and $out/bin/och"
