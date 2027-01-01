#!/bin/bash
# Build payloads before use. Only the isolated KVM guest executes them.
set -euo pipefail
repo=$(cd "$(dirname "$0")/.." && pwd -P)
core=$(cd "${CORE:-$repo/../Desuwa-Core}" && pwd -P)
out=$(cd "${PAYLOAD:-$repo/build_assets/vm}" && pwd -P)
cd "$core"
test "$(git rev-parse HEAD)" = "$(head -1 "$repo/script/desuwa.rev")"
p=$repo/script
lib=/lib/x86_64-linux-gnu
runtime=(/lib64/ld-linux-x86-64.so.2:lib64/ld-linux-x86-64.so.2 "$lib/libc.so.6:lib/x86_64-linux-gnu/libc.so.6")
vm() {
    local size=$1 seconds=$2
    shift 2
    VM_RAM=$size VM_TIMEOUT=$seconds bash scripts/vm/run.sh "$@"
}
case "${1:-}" in
    wizard)
        vm 360 45 "$p/wizard-guest.sh" "$out/node:pkg/V2bX" "$p/deploy.sh:pkg/deploy.sh" "$p/V2bX.sh:pkg/V2bX.sh" \
            "$repo/example/config.json:pkg/config.json" /bin/bash:bin/bash /usr/bin/script:pty-script "${runtime[@]}" "$lib/libtinfo.so.6:lib/x86_64-linux-gnu/libtinfo.so.6" ;;
    mrs)
        vm 640 60 "$p/mrs-guest.sh" "${INTEROP_DIR:-$HOME/.cache/desuwa-interop}/test-sing-box:sb" "$out/unit:unit" "$out/node:node" "${INTEROP_DIR:-$HOME/.cache/desuwa-interop}/test-mihomo:mh" ;;
    unit)
        vm 640 290 "$p/desuwa-guest.sh" "$out/unit:unit" "$out/node:v2bx" "$out/race:race" "${runtime[@]}" \
            "$p/initconfig.sh:initconfig.sh" "$repo/example/geoip.dat:geoip.dat" "$repo/example/geosite.dat:geosite.dat" \
            "$out/arm64:arm64" bin/qemu-lab/usr/bin/qemu-aarch64:qemu "$out/extras/upgrade:upgrade" "$out/extras/panel:panel" ;;
    upgrade)
        vm 256 80 "$p/upgrade-guest.sh" "${V2BX_PREVIOUS:?supply previous amd64 executable}:pkg/old" \
            "$out/node:pkg/new" "$p/deploy.sh:pkg/deploy.sh" examples/loopback.json:pkg/config.json \
            bin/isolated-vm/unified/loopcheck:loopcheck ;;
    normal)
        vm 800 65 scripts/vm/normal.sh "$out/core:core" "$out/node:node" examples/loopback.json:fixture bin/isolated-vm/unified/loopcheck:loopcheck ;;
    memory|pressure|burst)
        args=("$out/core:core" "$out/node:node" examples/loopback.json:fixture bin/isolated-vm/unified/loopcheck:loopcheck scripts/vm/boot.sh:tiny)
        if [[ $1 != memory ]]; then args+=("scripts/vm/boot.sh:$1"); fi
        vm 352 220 "$p/memory-guest.sh" "${args[@]}" ;;
    pair|pair-load)
        extra=()
        if [[ $1 == pair-load ]]; then extra+=(scripts/vm/boot.sh:load); fi
        for build in core node; do
            echo "pair program=$build"
            vm 128 125 "$p/pair-guest.sh" "$out/$build:V2bX" "$p/pair-wrapper.sh:desuwa" "$out/pair:pair" "${extra[@]}"
        done ;;
    alpine|lxc|mapped|soak|archive|lxc29|soak29)
        files=("$out/node:pkg/V2bX" examples/loopback.json:pkg/config.json "$p/V2bX.openrc:pkg/V2bX.openrc" \
               "$p/deploy.sh:pkg/deploy.sh" "$p/os-inside.sh:inside.sh" bin/isolated-vm/alpine.tar:alpine.tar \
               /usr/libexec/docker/docker-init:tini bin/isolated-vm/unified/loopcheck:loopcheck)
        for i in bin/openrc-lab/*.apk; do files+=("$i:packages/${i##*/}"); done
        if [[ $1 == archive ]]; then
            files=("${V2BX_ZIP:?supply a verified amd64 package}:pkg/release.zip" examples/loopback.json:pkg/valid.json \
                   "$p/os-inside.sh:inside.sh" bin/isolated-vm/alpine.tar:alpine.tar \
                   /usr/libexec/docker/docker-init:tini bin/isolated-vm/unified/loopcheck:loopcheck)
            for i in bin/openrc-lab/*.apk; do files+=("$i:packages/${i##*/}"); done
        fi
        if [[ $1 != alpine ]]; then
            tools=bin/lxc-lab/tools/usr
            files+=("${runtime[@]}" "$tools/bin/lxc-start:lxc-start" scripts/lxc/config:config \
                    "$tools/lib/x86_64-linux-gnu/liblxc.so.1:lib/x86_64-linux-gnu/liblxc.so.1")
            for file in libdbus-1.so.3 libseccomp.so.2 libselinux.so.1 libapparmor.so.1 libcap.so.2 \
                        libgcc_s.so.1 libpcre2-8.so.0 libsystemd.so.0 libm.so.6; do
                files+=("$lib/$file:lib/x86_64-linux-gnu/$file")
            done
        fi
        if [[ $1 == lxc29 || $1 == soak29 ]]; then files+=(scripts/vm/boot.sh:tiny); fi
        if [[ $1 == mapped || $1 == lxc29 || $1 == soak29 || $1 == soak || $1 == archive ]]; then files+=(scripts/vm/boot.sh:idmap); fi
        if [[ $1 == soak || $1 == soak29 ]]; then files+=(scripts/vm/boot.sh:soak); fi
        vm 384 165 "$p/os-guest.sh" "${files[@]}" ;;
    systemd)
        sd=("${runtime[@]}")
        for bin in /usr/lib/systemd/systemd{,-executor} /usr/bin/systemctl /usr/lib/x86_64-linux-gnu/systemd/libsystemd-{core,shared}-257.so; do
            sd+=("$bin:${bin#/}")
        done
        for file in libacl.so.1 libapparmor.so.1 libaudit.so.1 libblkid.so.1 libcap.so.2 libcrypto.so.3 libcrypt.so.1 \
                    libmount.so.1 libm.so.6 libpam.so.0 libseccomp.so.2 libselinux.so.1 libcap-ng.so.0 libpcre2-8.so.0 \
                    libz.so.1 libzstd.so.1 libbpf.so.1 libelf.so.1 libkmod.so.2; do
            sd+=("$lib/$file:lib/x86_64-linux-gnu/$file")
        done
        vm 384 165 "$p/systemd-guest.sh" "${sd[@]}" "$p/systemd-init:systemd-init" "$out/node:usr/local/V2bX/V2bX" \
            "$p/V2bX.service:etc/systemd/system/V2bX.service" examples/loopback.json:valid.json bin/isolated-vm/unified/loopcheck:loopcheck ;;
    v2bx|v2bx-audit)
        V2BX_EXECUTABLE="$out/node" V2BX_XBOARD_SOURCE="${XBOARD:?provide a clean XBoard checkout}" bash scripts/vm/tasks.sh "$1" ;;
    *) echo "expected wizard, mrs, upgrade, normal, memory, pressure, burst, unit, pair, pair-load, alpine, lxc, mapped, lxc29, soak, soak29, archive, systemd, v2bx or v2bx-audit" >&2; exit 2 ;;
esac
