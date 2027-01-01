#!/bin/sh
# Build against a pinned source checkout, using the same graph for all supported platforms.
set -eu
core=$(cd "$1" && pwd -P)
shift
cd "$(dirname "$0")/.."
test -f "$core/service/service.go"
if test -f script/desuwa.rev; then
    ref=$(head -1 script/desuwa.rev)
    test "$(git -C "$core" rev-parse HEAD)" = "$ref" || { echo "Desuwa-Core revision mismatch" >&2; exit 2; }
    git -C "$core" diff --quiet HEAD -- . || { echo "Uncommitted Desuwa-Core changes" >&2; exit 2; }
fi
# Keep private builder paths out of Go's embedded module information.
case "$core" in
    "$PWD"/*) core="./${core#"$PWD"/}" ;;
    "${PWD%/*}"/*) core="../${core#"${PWD%/*}"/}" ;;
esac
umask 077
tmp=$(mktemp -d)
trap 'rm -f "$tmp/desuwa.mod" "$tmp/desuwa.sum"; rmdir "$tmp"' EXIT
export GOEXPERIMENT=jsonv2 GOWORK=off
mod=$tmp/desuwa.mod
cp go.mod "$mod"
cp go.sum "$tmp/desuwa.sum"
go mod edit -modfile="$mod" \
    -replace="github.com/DesuwaDev/Desuwa-Core=$core" \
    -replace="github.com/metacubex/http@v0.1.8=$core/internal/httpcompat"
tags=with_utls
case "$1" in
    build)
        shift
        CGO_ENABLED=0 go build -mod=readonly -modfile="$mod" -tags "$tags" -trimpath -buildvcs=false \
          -ldflags="-s -w -funcalign=16 -X github.com/InazumaV/V2bX/cmd.version=${VERSION:-development}" "$@" . ;;
    test)
        shift
        go test -c -trimpath -ldflags="-s -w" -mod=readonly -modfile="$mod" -tags "$tags" "$@" ./core/desuwa ;;
    extras)
        shift
        mkdir -p "$1"
        for pkg in module/upgrade api/panel; do
            go test -c -trimpath -ldflags="-s -w" -mod=readonly -modfile="$mod" -tags "$tags" -o "$1/${pkg##*/}" "./$pkg"
        done ;;
    vet)
        go vet -mod=readonly -modfile="$mod" -tags "$tags" ./... ;;
    *) echo "usage: sh script/build-desuwa.sh CORE_PATH build|test|extras|vet [go flags]" >&2; exit 2 ;;
esac
