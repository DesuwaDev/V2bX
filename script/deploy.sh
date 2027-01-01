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
    unzip -p "$archive" V2bX >"$tmp/new"
else
    cp "$pkg/V2bX" "$tmp/new"
fi
chmod 755 "$tmp/new"
"$tmp/new" version | grep -q 'Desuwa Core' || die 'bad V2bX binary'
if [ -f "$conf/config.json" ]; then
    # Match the environment used by the service without sourcing arbitrary shell code.
    if [ "$mode" = openrc ]; then envfile=/etc/conf.d/V2bX; else envfile=/etc/default/V2bX; fi
    if [ -f "$envfile" ] && [ -z "${V2BX_TOKEN:-}" ]; then
        V2BX_TOKEN=$(sed -n 's/^\(export \)\{0,1\}V2BX_TOKEN=\([a-zA-Z0-9_./+=-]*\)$/\2/p' "$envfile" | tail -1)
        export V2BX_TOKEN
    fi
    "$tmp/new" check --panel -c "$conf/config.json" || die "existing configuration rejected, installation unchanged"
fi
if [ -L V2bX ]; then die "refusing to replace symlink"; fi
if [ -f V2bX ]; then ln V2bX "$tmp/previous" || cp -p V2bX "$tmp/previous"; fi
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
    if [ -f "$tmp/previous" ]; then mv -f "$tmp/previous" V2bX; else rm -f V2bX; fi
    if [ "$mode" != foreground ]; then
        if [ -f "$tmp/unit" ]; then cp -p "$tmp/unit" "$unit"; else rm -f "$unit"; fi
        if [ "$mode" = systemd ]; then systemctl daemon-reload; fi
        if [ "$active" = 1 ]; then svc start && running || die "rollback start failed"; fi
    fi
    die "deployment failed, previous binary and service restored"
}
if [ "$active" = 1 ]; then svc stop || die "could not stop previous service"; fi
trap restore HUP INT TERM
mv -f "$tmp/new" V2bX || restore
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
# Legacy datasets remain available in the ZIP. The default profile does
# not reference them. Never duplicate them onto a small tmpfs during install.
if [ -f "$pkg/config.json" ] && [ ! -e "$conf/config.json" ]; then cp "$pkg/config.json" "$conf/config.json"; fi
mkdir -p /usr/bin
if command -v bash >/dev/null && test -f "$pkg/V2bX.sh"; then
    cp "$pkg/V2bX.sh" "$tmp/menu"
    chmod 755 "$tmp/menu"
    mv -f "$tmp/menu" /usr/bin/V2bX
else
    ln -sf "$dir/V2bX" /usr/bin/V2bX
fi
ln -sf /usr/bin/V2bX /usr/bin/v2bx
echo "V2bX installed: $mode, previously running=$active"
if [ "$mode" = foreground ]; then echo "No running init. Run: $dir/V2bX server -c $conf/config.json"
elif [ "$active" = 0 ]; then echo "Edit $conf/config.json then run V2bX start"; fi
