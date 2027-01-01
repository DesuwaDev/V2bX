#!/usr/bin/env bash
# Compile on a trusted machine. Only stripped executables leave it.
set -euo pipefail
umask 077
cd "$(dirname "$0")/.."
repo=DesuwaDev/V2bX
commit=$(git rev-parse HEAD)
version="${VERSION:-$(TZ=Asia/Shanghai date +%Y%m%d)-${commit:0:7}}"
[[ $version =~ ^[0-9]{8}-[0-9a-f]{7}$ && ${version#*-} == "${commit:0:7}" ]]
git diff --quiet HEAD -- .
case ${1:-} in
build)
    core=$(cd "$2" && pwd -P)
    rev=$(head -1 script/desuwa.rev)
    [[ $(git -C "$core" rev-parse HEAD) == "$rev" ]]
    git -C "$core" diff --quiet HEAD -- .
    mkdir -p "$3"
    out=$(cd "$3" && pwd -P)
    tmp=$(mktemp -d)
    trap 'rm -rf -- "$tmp"' EXIT
    # Export tracked sources only and keep the private checkout path relative.
    mkdir "$tmp/V2bX"
    git archive "$commit" | tar -xf - -C "$tmp/V2bX"
    git clone --quiet --local --no-hardlinks --no-checkout "$core" "$tmp/Desuwa-Core"
    git -C "$tmp/Desuwa-Core" checkout --quiet --detach "$rev"
    cd "$tmp/V2bX"
    export VERSION="$version" CGO_ENABLED=0 GOOS=linux
    bash -n script/install.sh
    bash -n script/V2bX.sh
    sh -n script/deploy.sh
    sh script/build-desuwa.sh ../Desuwa-Core vet
    sh script/build-desuwa.sh ../Desuwa-Core test -o "$tmp/adapter.test"
    for arch in amd64 arm64; do
        echo "Building $version linux/$arch"
        GOARCH=$arch sh script/build-desuwa.sh ../Desuwa-Core build -o "$out/V2bX-$arch"
        go version -m "$out/V2bX-$arch" > "$tmp/modules"
        grep -q 'github.com/DesuwaDev/Desuwa-Core' "$tmp/modules"
        grep -q "GOARCH=$arch" "$tmp/modules"
        if grep -Eq 'github.com/(xtls/xray-core|sagernet/sing-box|apernet/hysteria/core)|=>[[:space:]]+/' "$tmp/modules"; then exit 1; fi
    done
    cd "$out"
    printf '%s\n%s\n%s\n' "$commit" "$rev" "$version" > revision
    sha256sum V2bX-amd64 V2bX-arm64 revision > SHA256SUMS
    ;;
stage)
    dir=$(cd "$2" && pwd -P)
    [[ $(gh api "repos/$repo/commits/main" --jq .sha) == "$commit" ]]
    [[ $(head -1 "$dir/revision") == "$commit" && $(tail -1 "$dir/revision") == "$version" ]]
    [[ $(sed -n '2p' "$dir/revision") == "$(head -1 script/desuwa.rev)" ]]
    (cd "$dir"; sha256sum -c SHA256SUMS)
    gh release create "$version" --repo "$repo" --target "$commit" --draft --title "$version" \
        --notes "V2bX $version" "$dir/V2bX-amd64" "$dir/V2bX-arm64"
    id=$(gh api "repos/$repo/releases?per_page=100" --jq ".[]|select(.draft and .name==\"$version\" and .target_commitish==\"$commit\")|.id")
    [[ $id =~ ^[0-9]+$ ]]
    echo "Draft $id for $version"
    gh workflow run release.yml --repo "$repo" --ref main -f draft_id="$id"
    ;;
*)
    echo 'usage: bash script/stage-release.sh build CORE OUT | stage OUT' >&2
    exit 2
    ;;
esac
