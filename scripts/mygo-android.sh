#!/bin/sh
set -eu

cd "$(dirname "$0")/.."
if [ -e .git ] && [ -z "${CI:-}" ] && [ -z "${XIAOMU_WORKSPACE_LOCKED:-}" ]; then
    exec python3 -B scripts/build_lock.py scripts/mygo-android.sh "$@"
fi
project_dir=$PWD
go mod download github.com/egoist/mygo github.com/arixbit/mygo-player
mygo_dir=$(go list -m -f '{{.Dir}}' github.com/egoist/mygo)
player_dir=$(go list -m -f '{{.Dir}}' github.com/arixbit/mygo-player)
toolchain=$(go env GOVERSION)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

# Patch a temporary copy of the pinned CLI and Android renderer.
cp -R "$mygo_dir" "$work/source"
chmod -R u+w "$work/source"
(
    cd "$work/source"
    patch -fs cmd/mygo/android.go < "$project_dir/scripts/mygo-android.patch"
    patch -fs -p1 < "$project_dir/scripts/mygo-android-videoplayer.patch"
    # Only the managed build uses a disposable Gradle project. Keep dev
    # and CI on the original incremental .mygo/android path.
    if [ "${XIAOMU_LOCAL_TEST:-}" = 1 ]; then
        patch -fs -F0 cmd/mygo/android.go <<'PATCH'
@@ -909,2 +909,2 @@
-	dir := c.path(filepath.Join(".mygo", "android"))
-	if err := t.project(dir, c.Android.Gradle); err != nil {
+	dir := filepath.Join(opts.work, "gradle")
+	if err := t.project(dir, c.Android.Gradle); err != nil {
PATCH
    fi
    GOTOOLCHAIN="$toolchain" go build -o "$work/mygo" ./cmd/mygo
)

# Gradle requires a writable native project. Leave the module cache read-only.
cp -R "$player_dir" "$work/player"
chmod -R u+w "$work/player"
# Keep range reads active after seeks and start them sooner on slow streams.
patch -fs -d "$work/player" -p1 < "$project_dir/scripts/mygo-player-range.patch"
# Keep Android SurfaceHolder callbacks off synchronous libmpv property calls.
patch -fs -d "$work/player" -p1 < "$project_dir/scripts/mygo-player-android-surface.patch"

# Build against the temporary copies without editing go.mod or go.sum.
cp go.mod "$work/app.mod"
cp go.sum "$work/app.sum"
go mod edit -modfile="$work/app.mod" -replace="github.com/egoist/mygo=$work/source" \
    -replace="github.com/arixbit/mygo-player=$work/player"
if [ -n "${XIAOMU_LOCAL_TMP:-}" ]; then export TMPDIR="$XIAOMU_LOCAL_TMP"; fi
GOFLAGS="${GOFLAGS:+$GOFLAGS }-modfile=$work/app.mod" "$work/mygo" "$@"
