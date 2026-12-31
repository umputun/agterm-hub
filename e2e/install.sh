#!/bin/sh
# installs the driver and the WebKit of the page tests where playwright-go looks for them.
#
# playwright-go can download the driver and its node by itself but checks neither, so this does it with their checksums.
# version and node are those of vendor/github.com/mxschmitt/playwright-go/run.go: it looks for its driver by version.
set -eu

version=1.64.1
package=3af03703c967c95037454f2283f709d53ce804a4776d4219d319f5bbcc2a0185
node=v24.21.0

case "$(uname -s)-$(uname -m)" in
Darwin-arm64) system=darwin-arm64 sum=bed7eea5325e1108f32ce5228ddd6a5f0f08a499ee42aa7442aea583702f6057 ;;
Darwin-x86_64) system=darwin-x64 sum=1462cb3b3046b815cf8ea436d3da450ec1a9f11dac7e5a46b0ada5305d7e8097 ;;
Linux-aarch64) system=linux-arm64 sum=724282c3b43aec998aa9527380465b45d229e021b58035f5f4f63095eabfe5d5 ;;
Linux-x86_64) system=linux-x64 sum=6e1db87ef58b8819e5d5402eff1536491b18edd8eb7bee5ef7897876e88dc5ff ;;
*) echo "there is no driver for $(uname -s) on $(uname -m)" >&2 && exit 1 ;;
esac
cache="${XDG_CACHE_HOME:-$HOME/.cache}"
[ "$(uname -s)" = Darwin ] && cache="$HOME/Library/Caches"
driver="$cache/ms-playwright-go/$version"
mkdir -p "$driver"
parts="$(mktemp -d "$driver/parts-XXXXXX")"
trap 'rm -rf "$parts"' EXIT

# fetch URL SHA256 puts an archive into the folder of the parts and unpacks it there
fetch() {
    curl -fsSL -o "$parts/archive" "$1"
    got="$(openssl dgst -sha256 -r "$parts/archive" | cut -d ' ' -f 1)"
    [ "$got" = "$2" ] || { echo "$1 has another checksum: $got" >&2 && exit 1; }
    tar -xzf "$parts/archive" -C "$parts"
}

if [ ! -f "$driver/package/cli.js" ]; then
    fetch "https://registry.npmjs.org/playwright-core/-/playwright-core-$version.tgz" "$package"
    mv "$parts/package" "$driver/package"
fi
if [ ! -x "$driver/node" ]; then
    fetch "https://nodejs.org/dist/$node/node-$node-$system.tar.gz" "$sum"
    mv "$parts/node-$node-$system/bin/node" "$driver/node"
fi

# without the first one this would remove the browsers of other versions of playwright
PLAYWRIGHT_SKIP_BROWSER_GC=1 "$driver/node" "$driver/package/cli.js" install "$@" webkit
