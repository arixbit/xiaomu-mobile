#!/bin/sh
set -eu

cd "$(dirname "$0")/.."
project_dir=$PWD
go mod download github.com/egoist/mygo
mygo_dir=$(go list -m -f '{{.Dir}}' github.com/egoist/mygo)
toolchain=$(go env GOVERSION)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

# Patch a temporary copy of the pinned CLI and Android renderer.
cp -R "$mygo_dir" "$work/source"
chmod -R u+w "$work/source"
(
    cd "$work/source"
    patch -fs cmd/mygo/android.go < "$project_dir/scripts/mygo-android.patch"
    patch -fs -p1 < "$project_dir/scripts/mygo-android-gles.patch"
    GOTOOLCHAIN="$toolchain" go build -o "$work/mygo" ./cmd/mygo
)

# Build the app against the same copy without editing go.mod or go.sum.
cp go.mod "$work/app.mod"
cp go.sum "$work/app.sum"
go mod edit -modfile="$work/app.mod" -replace="github.com/egoist/mygo=$work/source"
GOFLAGS="${GOFLAGS:+$GOFLAGS }-modfile=$work/app.mod" "$work/mygo" "$@"
