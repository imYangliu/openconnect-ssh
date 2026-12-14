#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
platform="${1:?linux-x86_64 or darwin-arm64}"
version="${2:?version}"
[[ "$version" =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-[A-Za-z0-9.-]+)?$ ]] || exit 2
name="tunless-$version-$platform"
root="dist/$name"
mkdir -p "$root/bin" "$root/examples" "$root/source"
case "$platform" in
  linux-x86_64)
    install -m 0755 build/bin/tunless "$root/bin/tunless"
    ;;
  darwin-arm64)
    cp -R build/macos-arm64/Tunless.app "$root/Tunless.app"
    cp docs/desktop.md "$root/"
    install -m 0755 build/macos-arm64/bin/tunless "$root/bin/tunless"
    ;;
  *) exit 2 ;;
esac
[[ "$("$root/bin/tunless" --version)" == "tunless $version ("* ]] || exit 1
install -m 0644 examples/ssh_config.example examples/config.yaml "$root/examples/"
install -m 0644 LICENSE THIRD_PARTY_NOTICES.md "$root/"
cp -R third_party "$root/third_party"
git archive HEAD | tar -x -C "$root/source"
go mod vendor -o "$root/source/vendor"
tar -czf "dist/$name.tar.gz" -C "$root" .
