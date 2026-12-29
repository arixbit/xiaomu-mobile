#!/bin/sh
set +x
set -eu
cd "$(dirname "$0")/.."
if [ "$#" -lt 2 ] || [ "$1" != android-arm64 ]; then
    echo '用法: sh scripts/install-test.sh android-arm64 BUILD_ID [--device SERIAL]，保留凭据从标准输入读取。未签名 IPA 需自行签名。' >&2
    exit 2
fi
target=$1
shift
exec python3 -B scripts/local_build.py "$target" --install "$@"
