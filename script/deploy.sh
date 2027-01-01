#!/bin/sh
# Install the unpacked, verified release. No network, Bash or systemd dependency.
set -eu
umask 077
export PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
pkg=$(CDPATH= cd "$(dirname "$0")" && pwd)
dir=/usr/local/V2bX
conf=/etc/V2bX
die() { echo "$*" >&2; exit 1; }
test "$(id -u)" = 0 || die "run as root"
archive=
if [ "$#" -gt 0 ]; then
    [ "$#" -eq 2 ] && [ "$1" = --zip ] && [ -f "$2" ] || die 'usage: sh deploy.sh [--zip verified.zip]'
    archive=$(realpath "$2") || die 'cannot resolve archive'
    command -v unzip >/dev/null || die 'unzip required'
else
    test -f "$pkg/V2bX" || die 'missing V2bX binary'
fi
mode=foreground
if [ -d /run/systemd/system ] && command -v systemctl >/dev/null; then
    mode=systemd
    unit=/etc/systemd/system/V2bX.service
elif [ -f /run/openrc/softlevel ] && command -v rc-service >/dev/null; then
    mode=openrc
    unit=/etc/init.d/V2bX
fi
svc() {
    case "$mode" in
        openrc) rc-service V2bX "$1" ;;
        systemd) systemctl "$1" V2bX.service ;;
        *) return 1 ;;
    esac
}
running() {
    if [ "$mode" = systemd ]; then systemctl is-active --quiet V2bX.service
    else svc status >/dev/null 2>&1; fi
}
mkdir -p "$dir" "$conf"
cd "$dir"
# ZIP readers may discard executable permissions. Validate the exact staged
# binary on the destination filesystem even when the source is mounted noexec.
tmp=$(mktemp -d "$dir/.install.XXXXXXXX")
trap 'rm -rf "$tmp"' EXIT
if [ -n "$archive" ]; then
    # Select named members only. Keep one uncompressed copy of the executable.
    pkg=$tmp/package
    mkdir "$pkg"
    for f in V2bX.service V2bX.openrc V2bX.sh config.json; do
        unzip -p "$archive" "$f" >"$pkg/$f"
        test -s "$pkg/$f" || die "archive missing $f"
    done
fi
if [ -L V2bX ]; then die "refusing to replace symlink"; fi
same_program() {
    test -f V2bX && test -x V2bX || return 1
    if [ -n "$archive" ]; then unzip -p "$archive" V2bX | cmp -s - V2bX
    else cmp -s "$pkg/V2bX" V2bX; fi
}
# Running two different images on tmpfs consumes both files until
# rollback completes. Check visible ancestor budgets before staging.
room_for_image() {
    case $(stat -f -c %T "$dir" 2>/dev/null || :) in
        tmpfs|ramfs|TMPFS|RAMFS) ;;
        *) return 0 ;;
    esac
    if [ -n "$archive" ]; then
        bytes=$(unzip -l "$archive" | awk '$NF=="V2bX"{print $1;exit}')
    else bytes=$(stat -c %s "$pkg/V2bX"); fi
    case $bytes in ''|*[!0-9]*) die "cannot determine executable size" ;; esac
    need=$((bytes+6291456))
    available=$(awk '/^MemAvailable:/ {print $2}' /proc/meminfo)
    if [ -n "$available" ] && [ "$((available*1024))" -lt "$need" ]; then return 1; fi
    rel=$(sed -n 's/^0:://p' /proc/self/cgroup)
    case $rel in /*..*|'') rel=/ ;; esac
    while :; do
        group=/sys/fs/cgroup${rel%/}
        if [ -r "$group/memory.current" ]; then
            used=$(head -1 "$group/memory.current")
            for field in memory.max memory.high; do
                max=$(head -1 "$group/$field" 2>/dev/null || :)
                case $max in ''|max) continue ;; esac
                if [ "$((max-used))" -lt "$need" ]; then return 1; fi
            done
        fi
        [ "$rel" != / ] || break
        rel=$(dirname "$rel")
    done
    return 0
}
changed=1
if same_program; then
    changed=0
    candidate=$dir/V2bX
else
    room_for_image || die 'insufficient RAM for safe tmpfs upgrade, previous service unchanged'
    candidate=$tmp/new
    if [ -n "$archive" ]; then unzip -p "$archive" V2bX >"$candidate"
    else cp "$pkg/V2bX" "$candidate"; fi
    chmod 755 "$candidate"
fi
"$candidate" version | grep -q 'Desuwa Core' || die 'bad V2bX binary'
if [ -L "$conf/config.json" ]; then die "拒绝写入符号链接配置，请检查 $conf/config.json"; fi
pristine=0
if [ -f "$conf/config.json" ] && ! running && "$candidate" is-example -c "$conf/config.json" >/dev/null 2>&1; then
    pristine=1
elif [ -f "$conf/config.json" ]; then
    # Match the environment used by the service without sourcing arbitrary shell code.
    if [ "$mode" = openrc ]; then envfile=/etc/conf.d/V2bX; else envfile=/etc/default/V2bX; fi
    if [ -f "$envfile" ] && [ -z "${V2BX_TOKEN:-}" ]; then
        V2BX_TOKEN=$(sed -n 's/^\(export \)\{0,1\}V2BX_TOKEN=\([a-zA-Z0-9_./+=-]*\)$/\2/p' "$envfile" | tail -1)
        export V2BX_TOKEN
    fi
    "$candidate" check --panel -c "$conf/config.json" || die "existing configuration rejected, installation unchanged"
fi
if [ "$changed" = 1 ] && [ -f V2bX ]; then
    ln V2bX "$tmp/previous" || die 'cannot reserve previous binary for rollback'
fi
if [ "$mode" != foreground ]; then
    mkdir -p "$(dirname "$unit")"
    if [ -e "$unit" ]; then cp -p "$unit" "$tmp/unit"; fi
    if [ "$mode" = openrc ]; then src="$pkg/V2bX.openrc"; else src="$pkg/V2bX.service"; fi
    test -s "$src" || die "service definition missing"
fi
active=0
if running; then active=1; fi
restore() {
    trap - HUP INT TERM
    set +e
    if [ "$mode" != foreground ]; then svc stop >/dev/null 2>&1; fi
    if [ "$changed" = 1 ]; then
        if [ -f "$tmp/previous" ]; then mv -f "$tmp/previous" V2bX; else rm -f V2bX; fi
    fi
    if [ "$mode" != foreground ]; then
        if [ -f "$tmp/unit" ]; then cp -p "$tmp/unit" "$unit"; else rm -f "$unit"; fi
        if [ "$mode" = systemd ]; then systemctl daemon-reload; fi
        if [ "$active" = 1 ]; then svc start && running || die "rollback start failed"; fi
    fi
    die "deployment failed, previous binary and service restored"
}
if [ "$active" = 1 ]; then svc stop || die "could not stop previous service"; fi
trap restore HUP INT TERM
if [ "$changed" = 1 ]; then mv -f "$tmp/new" V2bX || restore; fi
if [ "$mode" != foreground ]; then
    cp "$src" "$unit" || restore
    if [ "$mode" = openrc ]; then chmod 755 "$unit" || restore
    else chmod 644 "$unit" && systemctl daemon-reload || restore; fi
    if [ "$active" = 1 ]; then svc start && running || restore; fi
    if [ ! -e "$tmp/unit" ]; then
        if [ "$mode" = openrc ]; then rc-update add V2bX default || restore
        else systemctl enable V2bX.service || restore; fi
    fi
fi
trap - HUP INT TERM
# Geo data is a separate optional download. Preserve any existing datasets.
if [ -f "$pkg/config.json" ] && [ ! -e "$conf/config.json" ]; then
    cp "$pkg/config.json" "$conf/config.json"
    chmod 600 "$conf/config.json"
    if "$dir/V2bX" is-example -c "$conf/config.json" >/dev/null 2>&1; then pristine=1; fi
fi
mkdir -p /usr/bin
if command -v bash >/dev/null && test -f "$pkg/V2bX.sh"; then
    cp "$pkg/V2bX.sh" "$tmp/menu"
    chmod 755 "$tmp/menu"
    mv -f "$tmp/menu" /usr/bin/V2bX
else
    ln -sf "$dir/V2bX" /usr/bin/V2bX
fi
ln -sf /usr/bin/V2bX /usr/bin/v2bx
echo "V2bX 安装完成（$mode）"
if [ "$pristine" = 1 ]; then
    echo "已保留默认示例。可运行 V2bX configure --check-panel 配置节点。"
    exit 0
fi
if [ "$mode" = foreground ]; then echo "当前环境没有服务管理器，请运行 $dir/V2bX server -c $conf/config.json"
elif [ "$active" = 0 ]; then echo "服务尚未启动，核对配置后运行 V2bX start"; fi
