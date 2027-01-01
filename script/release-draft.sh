#!/usr/bin/env bash
# The public runner never runs the staged binaries or checks out private code.
set -euo pipefail
[[ $GITHUB_REF == refs/heads/main && $DRAFT_ID =~ ^[1-9][0-9]*$ ]]
repo="repos/$GITHUB_REPOSITORY"
endpoint="$repo/releases/$DRAFT_ID"
draft=$(gh api "$endpoint")
version=$(jq -er --arg sha "$GITHUB_SHA" 'select(.draft and .target_commitish == $sha and .name == .tag_name) | .tag_name' <<<"$draft")
[[ $version =~ ^[0-9]{8}-[0-9a-f]{7}$ && ${version#*-} == "${GITHUB_SHA:0:7}" ]]
asset() {
    jq -er --arg file "$1" --arg key "$2" '.assets[] | select(.name == $file and .state == "uploaded") | .[$key]' <<<"$draft"
}
case $1 in
fetch)
    file="V2bX-$GOARCH"
    id=$(asset "$file" id)
    digest=$(asset "$file" digest)
    [[ $id =~ ^[0-9]+$ && $digest =~ ^sha256:[a-f0-9]{64}$ ]]
    mkdir -p build_assets
    gh api -H 'Accept: application/octet-stream' "$repo/releases/assets/$id" > build_assets/V2bX
    echo "${digest#sha256:}  build_assets/V2bX" | sha256sum -c -
    echo "version=$version" >> "$GITHUB_ENV"
    ;;
publish)
    [[ $(gh api "$repo/commits/main" --jq .sha) == "$GITHUB_SHA" ]]
    files=()
    for arch in amd64 arm64; do
        if [[ $arch == amd64 ]]; then name=64; else name=arm64-v8a; fi
        file="V2bX-linux-$name.zip"
        expected=$(awk 'toupper($1) ~ /^SHA2?-?256/ {print $NF}' "dist/$file.dgst")
        [[ $expected =~ ^[a-f0-9]{64}$ ]]
        echo "$expected  dist/$file" | sha256sum -c -
        unzip -tq "dist/$file"
        actual=$(unzip -p "dist/$file" V2bX | sha256sum | cut -d' ' -f1)
        [[ sha256:$actual == "$(asset V2bX-$arch digest)" ]]
        files+=("dist/$file" "dist/$file.dgst")
    done
    gh release upload "$version" --repo "$GITHUB_REPOSITORY" --clobber "${files[@]}"
    draft=$(gh api "$endpoint")
    jq -e '.draft and (.assets|length == 6)' <<<"$draft" >/dev/null
    for file in "${files[@]}"; do
        [[ $(asset "${file##*/}" digest) == sha256:$(sha256sum "$file" | cut -d' ' -f1) ]]
    done
    # The two temporary executables are now contained in verified archives.
    for arch in amd64 arm64; do
        id=$(asset "V2bX-$arch" id)
        gh api -X DELETE "$repo/releases/assets/$id"
    done
    gh api -X PATCH "$endpoint" -F draft=false -f make_latest=true --jq '.html_url'
    ;;
*) exit 2 ;;
esac
