#!/bin/bash
# V2bX management for systemd, OpenRC and foreground containers.
# Adapted from wyx2685/V2bX-script (MPL-2.0).
export PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
umask 077
bin=/usr/local/V2bX/V2bX
conf=/etc/V2bX/config.json
repo=https://raw.githubusercontent.com/DesuwaDev/V2bX/main/script
init=foreground
envfile=/etc/default/V2bX
if [[ -d /run/systemd/system ]] && command -v systemctl >/dev/null; then
    init=systemd
elif [[ -f /run/openrc/softlevel ]] && command -v rc-service >/dev/null; then
    init=openrc
    envfile=/etc/conf.d/V2bX
fi
if [[ $EUID != 0 ]]; then echo "请使用 root 运行 V2bX。" >&2; exit 1; fi
if [[ -z ${V2BX_TOKEN:-} && -f "$envfile" ]]; then
    token=$(sed -n 's/^\(export \)\{0,1\}V2BX_TOKEN=\([a-zA-Z0-9_./+=-]*\)$/\2/p' "$envfile" | tail -1)
    if [[ -n $token ]]; then export V2BX_TOKEN="$token"; fi
    unset token
fi
yes_no() { local a; read -r -p "$1 [y/N] " a && [[ $a == [Yy] || $a == yes ]]; }
running() {
    case $init in
        systemd) systemctl is-active --quiet V2bX.service ;;
        openrc) rc-service V2bX status >/dev/null 2>&1 ;;
        *) return 1 ;;
    esac
}
boot() {
    case "$init/$1" in
        systemd/*) systemctl "$1" V2bX.service ;;
        openrc/enable) rc-update add V2bX default ;;
        openrc/disable) rc-update del V2bX default ;;
        openrc/is-enabled) rc-update show default | grep -qw V2bX ;;
        *) echo "前台容器请在容器管理器内设置自启。"; return 1 ;;
    esac
}
apply_config() {
    if running; then
        "$bin" reload || { echo "当前运行配置未切换。请查看日志，协议或身份变化可能需要重启。"; return 1; }
    elif [[ $init == foreground ]]; then
        echo "请在前台运行 V2bX server -c $conf"
    elif yes_no "现在启动服务？"; then
        "$bin" start
    fi
}
wizard() {
    "$bin" configure --check-panel --mode "$1" -c "$conf" && apply_config
}
backup() {
    [[ -f $conf && ! -L $conf ]] || { echo "未找到普通配置文件。"; return 1; }
    local dst
    dst=$(mktemp "$conf.bak.$(date +%Y%m%d-%H%M%S).XXXXXXXX") || return 1
    cat "$conf" >"$dst" || { rm -f "$dst"; return 1; }
    echo "备份已保存至 $dst"
}
# Edit a private copy, validate it and only then replace the watched file.
edit_config() (
    [[ -f $conf && ! -L $conf ]] || { echo "请先生成配置。"; exit 1; }
    local_file=$(mktemp -d /etc/V2bX/.edit.XXXXXXXX) || exit 1
    trap 'rm -rf -- "$local_file"' EXIT
    cp "$conf" "$local_file/original" || exit 1
    if [[ -n ${1:-} ]]; then
        [[ -f $1 && ! -L $1 ]] || exit 1
        cp "$1" "$local_file/config.json" || exit 1
    else
        cp "$conf" "$local_file/config.json" || exit 1
        "${EDITOR:-vi}" "$local_file/config.json" || exit 1
    fi
    file=$local_file/config.json
    [[ -f $file && ! -L $file ]] || exit 1
    if cmp -s "$file" "$local_file/original"; then echo "配置无变化。"; exit 0; fi
    "$bin" check --panel -c "$file" || { echo "预检失败，原配置未修改。"; exit 1; }
    cmp -s "$conf" "$local_file/original" || { echo "原配置已改变，请重新编辑。"; exit 1; }
    backup && chmod 600 "$file" && mv -f "$file" "$conf" && apply_config
)
restore_config() {
    local list=() file i
    for file in "$conf".bak.*; do [[ -f $file && ! -L $file ]] && list+=("$file"); done
    if ((${#list[@]}==0)); then echo "没有备份。"; return 1; fi
    for i in "${!list[@]}"; do printf '  %d  %s\n' "$((i+1))" "${list[i]}"; done
    read -r -p "选择备份序号，回车取消  " i || return 1
    [[ $i =~ ^[1-9][0-9]{0,5}$ ]] && ((i<=${#list[@]})) || return 1
    yes_no "先校验备份，成功后替换并保留当前配置？" && edit_config "${list[i-1]}"
}
run_installer() (
    f=$(mktemp) || exit 1
    trap 'rm -f "$f"' EXIT
    curl -fsSL --retry 2 "$repo/install.sh" -o "$f" && test -s "$f" && bash -n "$f" && bash "$f" "$@"
)
update_shell() (
    f=$(mktemp /usr/bin/.V2bX-menu.XXXXXXXX) || exit 1
    trap 'rm -f "$f"' EXIT
    curl -fsSL --retry 2 "$repo/V2bX.sh" -o "$f" && grep -q '^#!/bin/bash' "$f" &&
        bash -n "$f" && chmod 755 "$f" && mv -f "$f" /usr/bin/V2bX && echo "管理菜单已更新。"
)
uninstall() {
    yes_no "停止并卸载程序？保留配置、备份和证书。" || return
    if running; then "$bin" stop || return 1; fi
    if [[ $init != foreground ]]; then boot disable || return 1; fi
    case $init in
        systemd) rm -f /etc/systemd/system/V2bX.service; systemctl daemon-reload ;;
        openrc) rm -f /etc/init.d/V2bX ;;
    esac
    rm -f "$bin" /usr/bin/V2bX /usr/bin/v2bx
    echo "已卸载。/etc/V2bX 和证书工具已保留。"
}
network_info() {
    if command -v ss >/dev/null; then ss -H -lnptu | grep -i V2bX || echo "未检测到 V2bX 监听端口。"; fi
    if [[ -r /proc/sys/net/ipv4/tcp_congestion_control ]]; then
        printf 'TCP 拥塞控制  '; cat /proc/sys/net/ipv4/tcp_congestion_control
        printf '可用算法      '; cat /proc/sys/net/ipv4/tcp_available_congestion_control
    fi
}
bbr() {
    network_info
    if ! grep -qw bbr /proc/sys/net/ipv4/tcp_available_congestion_control 2>/dev/null; then
        echo "当前内核未提供 BBR，在 LXC 中由宿主机管理。"; return 1
    fi
    yes_no "将本机 TCP 拥塞控制切换为 BBR？本次开机有效。" && sysctl -w net.ipv4.tcp_congestion_control=bbr
}
open_port() {
    local port proto
    network_info
    read -r -p "放行单个入站端口，回车退出  " port || return 1
    [[ $port =~ ^[1-9][0-9]{0,4}$ ]] && (( port<=65535 )) || return 1
    read -r -p "协议 tcp 或 udp  " proto || return 1
    [[ $proto == tcp || $proto == udp ]] || return 1
    yes_no "确认放行 $port/$proto ？" || return 1
    if command -v ufw >/dev/null && LC_ALL=C ufw status | grep -q '^Status: active'; then
        ufw allow "$port/$proto"
    elif command -v firewall-cmd >/dev/null && firewall-cmd --state >/dev/null; then
        firewall-cmd --add-port="$port/$proto" && firewall-cmd --permanent --add-port="$port/$proto"
    else
        echo "未检测到运行中的 ufw 或 firewalld。请核对宿主机和云防火墙。"; return 1
    fi
}
test_route() {
    local target host net src
    local args=()
    read -r -p "目标 IP:端口，IPv6 带方括号  " target || return 1
    [[ -n $target ]] || return 0
    read -r -p "原域名，直连 IP 留空  " host || return 1
    read -r -p "网络 tcp / udp，默认 tcp  " net || return 1
    read -r -p "来源 IP:端口，可留空  " src || return 1
    yes_no "拉取 XBoard 最新策略并合并检查？" && args+=(--panel)
    "$bin" trace --target "$target" --domain "$host" --network "${net:-tcp}" --source "$src" "${args[@]}"
}
menu() {
    local v state auto choice tag
    while :; do
        v=$("$bin" version 2>/dev/null | awk '/^V2bX /{print $2; exit}')
        state=已停止; auto=关
        running && state=运行中
        boot is-enabled >/dev/null 2>&1 && auto=开
        [[ $init == foreground ]] && { state=前台托管; auto=外部管理; }
        printf '\n  V2bX  /  %s    ·    %s\n  服务 %s    开机自启 %s\n' "${v:-未安装}" "$init" "$state" "$auto"
        cat <<'MENU'

  节点与证书
    1  配置新节点 / 重新生成      2  追加节点
    3  查看节点与证书到期日       4  申请或更换证书
    5  地址策略与面板联动         6  移除单个节点
    7  编辑配置并校验             8  检查及续签证书

  服务与排障
    9  启动       10  停止       11  重启       12  热重载
   13  服务状态   14  实时日志   15  本地校验   16  面板预检
   17  开机自启   18  取消自启   19  就绪检查   20  监听端口

  维护与工具
   21  备份配置   22  恢复备份   23  版本详情   24  X25519
   25  更新程序   26  指定版本   27  更新菜单   28  安装 ACME
   29  BBR 设置   30  放行端口   31  安装程序   32  卸载程序
   33  模拟路由判定（不连接目标）

    0  退出
MENU
        read -r -p "选择操作  " choice || return 0
        case $choice in
            0|q|Q) return 0 ;;
            1) wizard new ;; 2) wizard add ;; 3) "$bin" inspect ;; 4) wizard cert ;;
            5) wizard network ;; 6) wizard remove ;; 7) edit_config ;;
            8) yes_no "检查已有证书并为到期的托管证书签发或续期？" && "$bin" certificates ;;
            9) "$bin" start ;; 10) "$bin" stop ;; 11) "$bin" restart ;; 12) "$bin" reload ;;
            13) "$bin" status ;; 14) "$bin" log ;; 15) "$bin" check ;; 16) "$bin" check --panel ;;
            17) boot enable ;; 18) boot disable ;; 19) "$bin" ready ;; 20) network_info ;;
            21) backup ;; 22) restore_config ;; 23) "$bin" version ;; 24) "$bin" x25519 ;;
            25) run_installer ;; 26) read -r -p "指定版本号  " tag && [[ -n $tag ]] && run_installer "$tag" ;;
            27) update_shell && return 0 ;; 28) "$bin" acme-install ;; 29) bbr ;; 30) open_port ;;
            33) test_route ;;
            31) run_installer ;; 32) uninstall; [[ -x $bin ]] || return 0 ;;
            *) echo "请填写菜单中的编号。" ;;
        esac
        read -r -p "回车返回菜单  " _ || return 0
    done
}
case ${1:-menu} in
    menu) menu ;;
    install|update) shift; run_installer "$@" ;;
    uninstall) uninstall ;;
    enable|disable) boot "$1" ;;
    config) edit_config ;;
    generate) wizard new ;;
    add) wizard add ;;
    cert) wizard cert ;;
    network) wizard network ;;
    remove) wizard remove ;;
    backup) backup ;;
    restore) restore_config ;;
    update_shell) update_shell ;;
    help|--help|-h)
        echo "V2bX 交互菜单   generate / add / cert / network / remove / config"
        echo "维护   backup / restore / enable / disable / update [版本] / update_shell / uninstall"
        "$bin" --help ;;
    *) exec "$bin" "$@" ;;
esac
