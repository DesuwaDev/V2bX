#!/bin/bash
#
# Install, update, or put this build in place of the official V2bX (one installed by V2bX-script):
#
#   bash <(curl -Ls https://raw.githubusercontent.com/DesuwaDev/V2bX/main/script/install.sh) [version]
#
# It goes where V2bX-script puts V2bX (/usr/local/V2bX, the V2bX service, the V2bX menu command)
# and keeps /etc/V2bX as it is. The new program is downloaded to a temporary directory, its SHA-256
# checked and run once before anything is replaced; the old one is put back if the service doesn't
# stay up with the new one, and removed once it does. Only the program stays in /usr/local/V2bX,
# so nothing piles up from update to update. Nothing is reported anywhere.
#
# Adapted from https://github.com/wyx2685/V2bX-script (MPL-2.0).

REPO="DesuwaDev/V2bX"
SCRIPT_REF="main"
DIR=/usr/local/V2bX
CONF=/etc/V2bX

red='\033[0;31m'
green='\033[0;32m'
yellow='\033[0;33m'
plain='\033[0m'

if [[ -n ${NO_COLOR:-} || ${V2BX_COLOR:-auto} =~ ^(never|0|off)$ ]] ||
    { [[ ! -t 1 || ${TERM:-dumb} == dumb ]] && [[ ! ${V2BX_COLOR:-auto} =~ ^(always|1|on)$ ]]; }; then
    red= green= yellow= plain=
fi

fail() {
    echo -e "${red}错误：${plain}$*" >&2
    exit 1
}

[[ $EUID -ne 0 ]] && fail "必须使用 root 用户运行此脚本！"

# system
export PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
if [[ -f /etc/alpine-release ]]; then
    release=alpine
elif [[ -f /etc/debian_version ]]; then
    release=debian
elif [[ -f /etc/arch-release ]]; then
    release=arch
elif [[ -f /etc/redhat-release ]]; then
    release="centos"
elif cat /etc/issue 2>/dev/null | grep -Eqi "alpine"; then
    release="alpine"
elif cat /etc/issue 2>/dev/null | grep -Eqi "debian"; then
    release="debian"
elif cat /etc/issue 2>/dev/null | grep -Eqi "ubuntu"; then
    release="ubuntu"
elif cat /etc/issue 2>/dev/null | grep -Eqi "centos|red hat|redhat|rocky|alma|oracle linux"; then
    release="centos"
elif cat /proc/version | grep -Eqi "debian"; then
    release="debian"
elif cat /proc/version | grep -Eqi "ubuntu"; then
    release="ubuntu"
elif cat /proc/version | grep -Eqi "centos|red hat|redhat|rocky|alma|oracle linux"; then
    release="centos"
elif cat /proc/version | grep -Eqi "arch"; then
    release="arch"
else
    fail "未检测到系统版本"
fi

# the release zips there are (.github/workflows/release.yml)
case "$(uname -m)" in
    x86_64 | x64 | amd64) arch="64" ;;
    aarch64 | arm64) arch="arm64-v8a" ;;
    *) fail "不支持的架构：$(uname -m)，目前只有 x86_64 和 arm64 的版本" ;;
esac
! command -v getconf >/dev/null || [[ $(getconf LONG_BIT) == 64 ]] || fail "本软件不支持 32 位系统，请使用 64 位系统"

install_base() {
    case "$release" in
        centos)
            yum install -y epel-release >/dev/null 2>&1
            yum install -y wget curl unzip tar ca-certificates >/dev/null 2>&1
            ;;
        alpine)
            # openrc runs the service; a minimal image (a container, some VPS templates) has none
            apk add --no-cache wget curl unzip tar ca-certificates bash coreutils openrc >/dev/null 2>&1
            ;;
        debian | ubuntu)
            apt-get update -y >/dev/null 2>&1
            apt-get install -y wget curl unzip tar ca-certificates >/dev/null 2>&1
            ;;
        arch)
            pacman -Sy --noconfirm --needed wget curl unzip tar ca-certificates >/dev/null 2>&1
            ;;
    esac
    for tool in curl unzip sha256sum; do
        command -v $tool >/dev/null 2>&1 || fail "缺少 $tool，请先安装"
    done
}

file_size() {
    stat -c %s "$1" 2>/dev/null || echo 0
}

megabytes() {
    awk -v b="$1" 'BEGIN { printf "%.1f", b / 1048576 }'
}

# one line, redrawn: [█████░░░░░]  45%  13.6/30.3 MB, as wide as the terminal allows
progress() {
    local got=$1 total=$2 cols width filled pct bar="" i bar_done="=" bar_todo="-"
    if [[ -z $total || $total -le 0 ]]; then
        printf '\r  %s MB' "$(megabytes "$got")" >&2
        return
    fi
    ((got > total)) && got=$total
    cols=$(tput cols 2>/dev/null)
    [[ $cols =~ ^[0-9]+$ ]] || cols=80
    width=$((cols - 30))
    ((width > 50)) && width=50
    ((width < 10)) && width=10
    pct=$((got * 100 / total))
    filled=$((width * got / total))
    for ((i = 0; i < filled; i++)); do bar+=$bar_done; done
    for (( ; i < width; i++)); do bar+=$bar_todo; done
    printf '\r  [%s] %3d%%  %s/%s MB' "$bar" "$pct" "$(megabytes "$got")" "$(megabytes "$total")" >&2
}

# a download that stalls gives up instead of waiting forever: under 1 KB/s for 30 s, or no
# connection in 15 s (GitHub's file host is slow or blocked from some networks, mainland China's
# above all, even where github.com itself answers)
STALL=(--connect-timeout 15 --speed-limit 1024 --speed-time 30)

# downloads url $1 into $2: with a bar on a terminal, quietly into a log or a pipe
download() {
    local url=$1 out=$2 total pid code
    if [[ ! -t 2 ]]; then
        curl -fsSL --retry 3 "${STALL[@]}" -o "$out" "$url"
        return
    fi
    # the size, from the last answer of the redirects (GitHub sends releases on to its file host)
    total=$(curl -fsSLI --retry 3 "${STALL[@]}" "$url" 2>/dev/null | tr -d '\r' | awk 'tolower($1) == "content-length:" { n = $2 } END { print n }')
    curl -fsSL --retry 3 "${STALL[@]}" -o "$out" "$url" &
    pid=$!
    while kill -0 "$pid" 2>/dev/null; do
        progress "$(file_size "$out")" "$total"
        sleep 0.2
    done
    wait "$pid"
    code=$?
    if [[ $code == 0 ]]; then
        progress "$(file_size "$out")" "$(file_size "$out")"
    fi
    echo >&2
    return $code
}

latest_version() {
    # the release page redirects to the latest tag (no API, no rate limit)
    local url
    url=$(curl -fsSLI "${STALL[@]}" -o /dev/null -w '%{url_effective}' "https://github.com/$REPO/releases/latest") || return 1
    [[ $url == */releases/tag/* ]] || return 1
    echo "${url##*/}"
}

# releases are YYYYMMDD-<commit>: the date orders them
release_date() {
    [[ $1 =~ ^([0-9]{8})-[0-9a-f]{7,}$ ]] && echo "${BASH_REMATCH[1]}"
}

# what this run does, from what is there now ($current, the installed program's version if it
# runs) and the release to put in place: install (nothing there), replace (the official V2bX, or a
# build of its own), update, roll back, or install the same release again
mode_of() {
    local current=$1 version=$2 date
    date=$(release_date "$version")
    if [[ ! -f $DIR/V2bX ]]; then
        echo install
    elif [[ -z $(release_date "$current") ]]; then
        echo replace
    elif [[ $current == "$version" ]]; then
        echo reinstall
    elif [[ -n $date && $date < $(release_date "$current") ]]; then
        echo rollback
    else
        echo update
    fi
}

announce() {
    case $mode in
        install) echo -e "${green}开始安装${plain} V2bX ${green}${version}${plain}（${REPO}）" ;;
        replace)
            local was="原来的 V2bX ${current:-（无法运行）}"
            [[ $current =~ ^v[0-9] ]] && was="官方 V2bX ${current}"
            echo -e "${green}开始替换${plain}：${was} → ${green}${version}${plain}（${REPO}），配置原样保留"
            ;;
        update) echo -e "${green}开始更新${plain}：V2bX ${current} → ${green}${version}${plain}" ;;
        rollback) echo -e "${yellow}开始回退${plain}：V2bX ${current} → ${green}${version}${plain}" ;;
        reinstall) echo -e "已是 V2bX ${green}${version}${plain}，${green}开始重新安装${plain}" ;;
    esac
}

# what a run that went well says at its end
done_text() {
    case $mode in
        replace) echo "已替换为 V2bX ${version} 并启动，配置未改动" ;;
        update) echo "已更新到 V2bX ${version} 并启动" ;;
        rollback) echo "已回退到 V2bX ${version} 并启动" ;;
        reinstall) echo "已重新安装 V2bX ${version} 并启动" ;;
        *) echo "V2bX ${version} 已启动" ;;
    esac
}

install_V2bX() {
    # Keep the release archive off a RAM-backed /tmp when possible.
    # A separate disk may be provided via TMPDIR on diskless Alpine.
    mkdir -p "$DIR" || fail "无法创建安装目录"
    local stage="${TMPDIR:-$DIR}" candidate
    for candidate in "$stage" "$DIR" /var/tmp /tmp; do
        [[ -d $candidate && -w $candidate ]] || continue
        case $(stat -f -c %t "$candidate" 2>/dev/null) in
            1021994|858458f6) continue ;;
            *) stage=$candidate; break ;;
        esac
    done
    tmp=$(mktemp -d "$stage/.v2bx-download.XXXXXXXX") || fail "无法创建临时目录"
    trap 'rm -rf "$tmp"' EXIT
    local url="https://github.com/$REPO/releases/download/$version/V2bX-linux-$arch.zip"
    download "$url" "$tmp/V2bX.zip" || fail "下载失败或长时间没有进度：$url
本机连不上或连不好 GitHub 的下载服务器。可以走代理再运行，例如：
  export https_proxy=http://代理地址:端口
  bash <(curl -Ls https://raw.githubusercontent.com/$REPO/$SCRIPT_REF/script/install.sh)"
    curl -fsL --retry 3 "${STALL[@]}" -o "$tmp/V2bX.zip.dgst" "$url.dgst" || fail "下载校验文件失败：$url.dgst"
    local expected actual
    expected=$(grep -iE '^SHA2?-?256' "$tmp/V2bX.zip.dgst" | awk '{print $NF}' | tr 'A-F' 'a-f')
    actual=$(sha256sum "$tmp/V2bX.zip" | awk '{print $1}')
    [[ -n $expected && $expected == "$actual" ]] || fail "SHA-256 校验不通过，已放弃安装"
    unzip -p "$tmp/V2bX.zip" deploy.sh >"$tmp/deploy.sh" || fail "无法提取部署脚本"
    [[ -s $tmp/deploy.sh ]] || fail "该版本缺少 Desuwa 安装文件，请使用对应版本的安装脚本"
    sh "$tmp/deploy.sh" --zip "$tmp/V2bX.zip" || fail "安装失败，请检查上方错误"
    if [[ -t 0 ]] && { [[ -z $current ]] || "$DIR/V2bX" is-example -c "$CONF/config.json" >/dev/null 2>&1; }; then
        read -rp "现在配置 XBoard 节点？[y/N] " answer
        if [[ $answer == [Yy] ]]; then
            "$DIR/V2bX" configure --check-panel -c "$CONF/config.json" || return 1
            if [[ -d /run/systemd/system || -f /run/openrc/softlevel ]]; then
                "$DIR/V2bX" start || return 1
                echo "节点已启动。输入 V2bX 管理节点、证书和网络。"
            else
                echo "配置已完成，请在容器中运行 V2bX server -c $CONF/config.json"
            fi
        fi
    fi
}

# what is there now: nothing, the official V2bX (or a build of its own), or a release of this one
current=""
if [[ -f $DIR/V2bX ]]; then
    current=$("$DIR/V2bX" version 2>/dev/null | grep -o 'V2bX [^ ]*' | head -1 | cut -d' ' -f2)
fi
# the release to put in place: the one asked for, or the latest. curl fetched this script, so it is
# usually there; what else the install needs comes once the run has said what it does
based=false
if ! command -v curl >/dev/null 2>&1; then
    install_base
    based=true
fi
version=${1:-}
if [[ -z $version ]]; then
    version=$(latest_version) || fail "获取最新版本失败，请确认服务器能访问 GitHub，或指定版本号"
fi
mode=$(mode_of "$current" "$version")
announce
[[ $based == true ]] || install_base
install_V2bX
