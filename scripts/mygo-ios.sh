#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
if [ -e .git ] && [ -z "${CI:-}" ] && [ -z "${XIAOMU_WORKSPACE_LOCKED:-}" ]; then
    exec python3 -B scripts/build_lock.py scripts/mygo-ios.sh "$@"
fi

mode=device
if [ "${1:-}" = simulator ]; then
    mode=simulator
    shift
fi
out=dist
if [ "$#" -ne 0 ]; then
    [ "$#" = 2 ] && [ "$1" = -o ] && [ -n "$2" ] || exit 2
    out=$2
fi

# The CLI embeds the Swift host. Patch a disposable copy before compiling it
# so the root view matches the launch screen even before Go creates a window.
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
go mod download github.com/egoist/mygo
src=$(go list -m -f '{{.Dir}}' github.com/egoist/mygo)
toolchain=$(go env GOVERSION)
cp -R "$src" "$work/source"
chmod -R u+w "$work/source"
(
    cd "$work/source"
    patch -f internal/mobile/ios/Sources/MyGoHost/App.swift <<'PATCH'
@@ -315,5 +315,6 @@
     override func loadView() {
         view = UIView()
-        view.backgroundColor = .systemBackground
+        view.backgroundColor = UIColor(named: "LaunchBackground")
+            ?? UIColor(red: 11/255, green: 21/255, blue: 48/255, alpha: 1)
         statusBarTap.scrollsToTop = true
         statusBarTap.delegate = self
PATCH
    GOTOOLCHAIN="$toolchain" go build -o "$work/mygo" ./cmd/mygo
)

if [ -n "${XIAOMU_LOCAL_TMP:-}" ]; then export TMPDIR="$XIAOMU_LOCAL_TMP"; fi
if [ "$mode" = simulator ]; then
    if [ "$out" = dist ]; then "$work/mygo" doctor || true; fi
    "$work/mygo" build -platform ios/simulator -o "$out"
    exit 0
fi
XCODE_XCCONFIG_FILE="$PWD/scripts/ios-device.xcconfig" "$work/mygo" build -platform ios -o "$out"

version=$(plutil -extract version raw mygo.json)
display_name=$(plutil -extract displayName raw mygo.json)
cd "$out/ios-arm64"
ipa="xiaomu-$version.ipa"
unzip -q "$ipa" -d "$work"
app="$work/Payload/Xiaomu.app"
test "$(plutil -extract CFBundleDisplayName raw "$app/Info.plist")" = "$display_name"
test "$(plutil -extract CFBundleName raw "$app/Info.plist")" = "$display_name"
test "$(plutil -extract CFBundleIdentifier raw "$app/Info.plist")" = dev.arixbit.xiaomu
test "$(plutil -extract CFBundleShortVersionString raw "$app/Info.plist")" = "$version"
test -z "$(find "$app" \( -name '*.mobileprovision' -o -name _CodeSignature -o -name '*.entitlements' \) -print)"

test "$(plutil -extract UILaunchScreen.UIColorName raw "$app/Info.plist")" = LaunchBackground
test "$(plutil -extract UILaunchScreen.UIImageName raw "$app/Info.plist")" = LaunchImage

bridge="$app/Frameworks/Mobilempv.framework/Mobilempv"
for bin in "$app/Xiaomu" "$bridge" "$app/Frameworks/Libmpv.framework/Libmpv"; do
    test "$(xcrun lipo -archs "$bin")" = arm64
    xcrun vtool -show-build "$bin" | grep -E 'platform +IOS$'
    codesign -dv "$bin" 2>&1 | grep -F 'code object is not signed at all'
done
otool -l "$bridge" | grep -F 'path @executable_path/Frameworks '
shasum -a 256 "$ipa" > SHA256SUMS
shasum -a 256 -c SHA256SUMS
