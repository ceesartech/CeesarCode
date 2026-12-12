#!/usr/bin/env bash
# Verify that every toolchain the executor advertises is present and runnable.
# Runs inside the sandbox image: `docker run --rm ceesarcode/sandbox:latest verify`.
set -uo pipefail

fail=0
check() {
    local name="$1"
    shift
    if "$@" >/dev/null 2>&1; then
        printf '  ok   %s\n' "$name"
    else
        printf '  FAIL %s\n' "$name"
        fail=1
    fi
}

printf 'sandbox toolchains:\n'
check "python3"    python3 --version
check "gcc"        gcc --version
check "g++"        g++ --version
check "javac"      javac -version
check "java"       java -version
check "kotlinc"    kotlinc -version
check "scalac"     scalac -version
check "go"         go version
check "rustc"      rustc --version
check "swift"      swift --version
check "ruby"       ruby --version
check "node"       node --version
check "tsc"        tsc --version
check "bash"       bash --version
check "sqlite3"    sqlite3 --version

if [ "$fail" -ne 0 ]; then
    printf 'sandbox verification FAILED\n'
    exit 1
fi
printf 'sandbox verification passed\n'
