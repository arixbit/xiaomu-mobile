#!/bin/sh
set -eu

cd "$(dirname "$0")/.."
project_dir=$PWD
go mod download github.com/egoist/mygo
mygo_dir=$(go list -m -f '{{.Dir}}' github.com/egoist/mygo)
toolchain=$(go env GOVERSION)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

# Patch a temporary copy of the pinned CLI, leaving the module cache intact.
cp -R "$mygo_dir" "$work/source"
chmod -R u+w "$work/source"
(
    cd "$work/source"
    patch -fs cmd/mygo/android.go < "$project_dir/scripts/mygo-android.patch"
    GOTOOLCHAIN="$toolchain" go build -o "$work/mygo" ./cmd/mygo
)

"$work/mygo" "$@"
