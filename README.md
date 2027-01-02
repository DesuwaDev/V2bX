# V2bX · Desuwa Core

Linux 节点程序。每个架构生成一份静态二进制，节点、用户、监听器、流量和上报由同一个进程管理。启动入口为 `V2bX server`。旧配置里的 `sing`、`xray`、`hysteria2` 用于识别配置格式，运行时统一使用 Desuwa。

## 从 XBoard 接入

1. 检查服务端口、节点 ID、证书路径和监听地址。面板中的连接端口可与服务端口不同，端口映射由部署环境负责。
2. 确认发布包及其 SHA-256。解压对应架构的 ZIP 后，使用 `sh ./deploy.sh` 离线安装。首次安装保留示例配置，配置完成后启动。在线安装脚本 `script/install.sh` 需要 Bash 和包含新部署文件的版本。
3. 在交互终端运行 `V2bX configure --check-panel`，或按 `example/config.json` 填写配置。向导支持多个节点。每个节点使用 `ApiKey` 或 `ApiKeyEnv` 之一。请限制配置及密钥文件权限。非交互模式使用环境变量 `V2BX_TOKEN`。
4. 运行下列命令复核。直接运行二进制时，安装目录为 `/usr/local/V2bX`。

```sh
V2bX check -c /etc/V2bX/config.json
V2bX check --panel -c /etc/V2bX/config.json
V2bX start
V2bX ready
V2bX status
V2bX reload
V2bX log
```

本地检查不请求面板。在线检查会读取面板快照，不打开业务端口、不签发证书、不执行更新。面板地址使用 HTTPS，回环测试允许 HTTP。检查命令需要能读取密钥及证书。使用环境变量时，也要给检查命令提供同一个变量。

### 安装向导与日常管理

首次安装会写入示例。向导只将与发行包逐字节一致的示例识别为未配置。真实配置需要输入 `yes`，通过预检后以 0600 权限备份到同目录，再原子替换。取消或校验失败保留原配置。向导保存时会重新格式化 JSON，注释保留在原始备份中。使用 Include 的节点请直接编辑被引用的文件。

输入 `V2bX` 进入菜单。按 `s` 看状态、`l` 看日志、`c` 本地校验、`q` 或 `0` 退出。六个分区保留原编号，随终端宽度切换布局。青色用于操作编号，绿色标出启动和校验，黄色提醒变更，红色标出停止、移除和卸载。systemd 运行时显示进程当前 RSS，窄屏自动隐藏。

- 在交互终端自动启用颜色，重定向默认输出纯文本。`V2bX menu --color=always` 强制上色，`V2bX menu --no-color` 关闭颜色。环境变量 `V2BX_COLOR=always|auto|never` 同时控制向导。非空 `NO_COLOR` 优先。设置 `V2BX_CLEAR=0` 保留上屏输出。
- `V2bX update_shell` 只更新管理脚本，内核和配置向导随程序包更新。无 Bash 的精简容器可以直接使用下面的二进制命令。

| 功能 | 命令 |
| --- | --- |
| 查看节点、证书到期和地址策略 | `V2bX inspect` |
| 重新生成或追加节点 | `V2bX configure --check-panel` 或增加 `--mode add` |
| 单独换证或更新网络设置 | `V2bX configure --check-panel --mode cert` 或 `--mode network` |
| 移除节点 | `V2bX configure --check-panel --mode remove` |
| 核对面板与本地策略 | `V2bX check --panel`，输出中 dns 为 local、panel 或 system，block_groups 表示本地与面板的拦截规则组数 |
| 管理证书 | `V2bX certificates` 检查托管证书并在需要时签发或续期。仅查看请用 `V2bX inspect` |

- HTTP 验证需要公网可访问 TCP 80，域名记录应指向节点。DNS 验证可申请泛域名。支持 Cloudflare、阿里云、腾讯云和自定义 lego 服务商。可隐藏输入 DNS 凭据，或配置服务环境变量。配置和备份可能包含明文凭据，请限制读取权限。
- 向导会在确认后按需安装固定摘要的 lego v5，或使用已安装的 lego v4/v5。只有自动申请需要它。内置 `check` 和 `check --panel` 不签发证书。在线向导在首次签发前用临时证书检查面板，正式签发后再核对实际密钥对。新签发文件按方式和域名分开命名。
- 已有证书可用 `/etc/V2bX/fullchain.cer`、`/etc/V2bX/cert.key` 或指定绝对路径。向导校验名称、有效期和密钥匹配，不会替换已有证书模式的文件。自签模式需要客户端信任。
- `DomainStrategy` 的 `ipv4_only`、`ipv6_only` 只筛选域名解析结果，`prefer_ipv4`、`prefer_ipv6` 用于排序。要同时限制客户端直接提交的 IP 地址，可使用 `OutboundFamily` 的 `ipv4` 或 `ipv6`。严格模式也会约束内核校验的 DNS 上游地址，请使用相同地址族的上游。监听 IP 和面板管理连接独立设置。

### 小内存机器离线安装

在私有临时目录中核对 ZIP 与发布方提供的校验值后，按下列步骤安装。ARM64 使用对应文件名。此方式从 ZIP 直接写入安装目录，可以避免在内存文件系统中重复存放解压后的程序。

```sh
archive=V2bX-linux-64.zip
unzip -p "$archive" deploy.sh >deploy.sh && sh ./deploy.sh --zip "$archive"
```

原有配置和 Geo 文件会保留。新装时仅复制默认配置。Geo 数据单独提供给两种架构共用。只有使用这些规则的节点才需要下载同一 Release 中的 `V2bX-geo.zip`，按 `.dgst` 校验后提取所需的 `geoip.dat` 和 `geosite.dat` 至规则目录。小内存机器请将数据放在磁盘上，避免在内存盘里完整解压。首次下载前确认 Release 含 Desuwa 部署脚本，推送 main 不会生成 Release。

### 运行环境

- systemd 使用 `/etc/default/V2bX`，OpenRC 使用 `/etc/conf.d/V2bX`。令牌使用简单的 `V2BX_TOKEN=值` 格式。OpenRC 的日志在 `/var/log/V2bX.log`。
- Alpine 的离线部署脚本使用 POSIX sh。安装 Bash 后可用交互管理菜单。未运行服务管理器的容器请前台运行 `/usr/local/V2bX/V2bX server -c /etc/V2bX/config.json`，由容器管理程序控制启停。需要开机自启时，先在容器内正常启动 OpenRC，再执行部署脚本。
- 启动检查会等待监听器就绪。端口冲突、错误密钥和无效配置会导致启动失败。更新运行中的服务时先预检，失败保留旧配置。新服务未就绪会恢复旧程序和服务定义。停止的服务在更新后保持停止。
- 初始证书可通过 `CertMode=file` 指定。自签模式为 `self`。HTTP 与 DNS 自动签发使用 `lego`，需预先配置域名和账号。证书续签与系统时间同步应在实际部署环境复核。

## 节点和面板同步

| 功能 | 规则 |
| --- | --- |
| 协议 | Shadowsocks、VLESS、VMess、Hysteria 1/2、Trojan、TUIC v5、AnyTLS、Naive、HTTP、SOCKS。各自的传输和 TLS 组合见内核兼容性表 |
| 端口 | 省略 `ListenPort` 时跟随面板的 `server_port`。显式指定表示本地覆盖。`ListenIP` 由本地设置。端口冲突保留正在工作的配置，后续轮询重试 |
| 用户和用量 | 同步用户和限额。拉取、上报分别使用 `pull_interval`、`push_interval`。支持状态、在线设备、流量补报和按用户关闭记录 |
| 规则和链路 | 支持 `routes`、`custom_routes`、`custom_outbounds`、`chains`。链路缺失、用户与链路不匹配会拒绝更新。链路 UDP 需显式开启 `ChainUDP` 并核实下一跳支持 |
| 审计 | 面板可通过响应头切换，节点设置 `Audit=false` 可关闭。审计涉及来源和访问目标。默认不保存待报审计到磁盘。持久化需指定私有 `StateDir` 和 `AuditPersist` |
| 管理更新 | `Upgrade=false` 禁止由面板请求更新。开启后只有面板明确请求时才会尝试。更新校验版本、内核标识和 SHA-256，按票据回传失败信息 |
| 本地变更 | 默认监视主配置和本地 Include。支持原子替换、失败重试和显式重载。协议或身份等无法热切换的改动需重启 |

## 迁移边界

升级前保留旧程序、配置、证书和状态目录。先在隔离节点核对旧配置的实际行为。配置名称兼容不保证第三方内核的任意 JSON、YAML、插件或任意传输组合可用。

- 兼容旧的平铺字段及 `ApiConfig`、`Options`、`SingOptions`、`XrayOptions`。支持本地 Include、部分本地 DNS 和拦截规则、Hysteria2 的部分 QUIC 窗口及 ACL。
- 部分第三方入站和出站组合、入站协议回落（`EnableFallback`）、独立 IP 记录器、内置 NTP、关闭 IV 校验和部分 Hysteria2 解析器或伪装配置仍有迁移限制。遇到未支持的配置时，先核对规则和运行要求，不要直接删除限制项绕过检查。
- 单项测试通过不能替代公网、多日负载、原生 ARM 和实际宿主策略下的验收。小内存节点还应监测 `memory.events`、文件描述符、连接上限和存储空间。向服务进程发送 USR1 可查看各节点会话、流、拒绝数量及内存软上限。

### sing-box 节点配置兼容范围

`OriginalPath` 读取本地 JSON 或带注释的 JSON。支持 `sing`、`sb`、`singbox` 和 `sing-box`。新旧写法可在同一文件中使用。升级前应分别运行本地和面板检查。两者都不会开启业务端口。

| 项目 | 接入范围 |
| --- | --- |
| DNS | 旧版 `address`、新版 `type/server/server_port`、本机解析、UDP、TCP、TLS、HTTPS、QUIC、H3，支持 DoH 路径、TLS 校验名称、解析超时和禁用缓存 |
| 解析顺序 | 直连出站的 `domain_resolver` 可写标签或对象，优先于 `route.default_domain_resolver`。未指定时取 `dns.final`，仍为空则用首个服务器。保留 V2bX 的 `fallback` 扩展，主服务器失败或没有可用结果时查询指定的备用服务器。面板下发 DNS 时优先采用面板计划 |
| DNS 分流 | 旧版 `server` 和新版 `action: route` 或 `reject`，按域名、后缀、关键词、正则顺序匹配。支持旧版 `address_resolver` 和新版 `domain_resolver` 指向单层、独立的引导服务器。上游域名在实际查询时解析，证书校验保持开启 |
| 路由 | 支持旧式直连和拦截出站、新式 `route` 和 `reject`、`route.final`、`logical` 的 `and/or`、`invert`，含源地址、目的地址、IP 版本、域名、网络、端口与端口范围。保留规则顺序，直接拒绝优先于另一套策略的放行。面板与本地同时选择不同代理时拒绝连接 |
| 规则集 | `inline` JSON 以及 `local` 或 `remote` 的 JSON 和 SRS 规则集，相对路径按 OriginalPath 所在目录解析，文件加入重载监视。旧 `geoip` 和 `geosite` 标签可用同目录的对应 .dat 数据或本地 `route_sets`。同名冲突会被拒绝 |
| 代理出站 | 支持 HTTP CONNECT、SOCKS5 CONNECT 以及其他内核支持的 TCP 代理出站和传输组合。路由选中不支持 UDP 的代理时拒绝该数据报。出站 `tcp_fast_open` 只设置外拨套接字。支持位于前部的无条件 `resolve` 和配合协议拦截的 `sniff` |

### 新增的配置与路由诊断

菜单第 33 项或 `V2bX trace` 可检查节点的地址和路由判定。将给定的 IP 当作域名的一个解析结果。命令不会连接该目标，不签发证书，也不启动监听。带 `--panel` 时读取面板快照，配置的远程规则集也会下载。源地址规则请同时提供 `--source`。

```sh
V2bX trace --target 1.1.1.1:443 --domain example.org --source 192.0.2.2:50000
V2bX trace --target '[2606:4700:4700::1111]:443' --domain example.org --panel
V2bX trace --target 1.1.1.1:53 --network udp
```

每个节点返回 direct、proxy、reject 或 hijack-dns。此检查不能判断实时 DNS、用户专属链路、协议内容识别、目标连通性或整条代理链是否可用。只选 ipv4_only 时，带域名的 IPv6 解析结果会被滤掉。直接输入 IPv6 地址适用独立的目标 IP 规则。

| 入口 | 可用范围 |
| --- | --- |
| 保留 XBoard | `Cores[].Type` 选择 `sing`、`sb`、`sing-box` 或 `mihomo`、`clash.meta`，`OriginalPath` 指向对应的 JSON 或 YAML 节点策略。面板节点由 XBoard 授权，策略文件禁止暗中追加监听器 |
| 独立 JSON | `V2bX check -c standalone.json` 支持顶层 sing-box `inbounds`，支持含凭据的 mixed、socks、http、naive、VLESS、VMess、Trojan、AnyTLS、Shadowsocks、Hysteria 两代、TUIC。支持证书文件和部分传输。按协议提供 UUID、密码或用户名和密码。沿用内核凭据强度和 TLS 要求 |
| 独立 YAML | 以 `.yaml` 或 `.yml` 结尾。支持回环地址的 mixed-port、port、socks-port，必须配置 authentication。先 check，再用 `V2bX server -c 文件名` 启动。独立文件不走 XBoard 上报 |
| Mihomo 规则 | rule 模式，域名、后缀、关键词、正则、IP-CIDR、源 CIDR、源和目标端口、NETWORK、GEOSITE、GEOIP、RULE-SET、AND、OR、NOT、MATCH。支持 inline、file、HTTPS 的 domain、ipcidr、classical 提供器，支持文本和 YAML。domain 和 ipcidr 的文件或 HTTPS 源也可用 `format: mrs`。MRS v1 单份压缩上限 2 MiB，解压上限 4 MiB，每份策略合计解压上限 8 MiB |
| Mihomo DNS | hosts、nameserver、nameserver-policy、顺序备用服务器、fake-ip 和常见的过滤模式。备用仅在主查询失败或无可用地址时使用。没有模拟并发查询及地理筛选 |
| Mihomo 代理提供器 | `proxy-providers` 支持 inline、file、HTTPS。组内可用 `use`、`include-all`、`include-all-proxies`、`include-all-providers`，按名称和类型过滤。支持下述 YAML 代理和 UDP 选项 |
| TCP 与 UDP 代理组 | selector 或 select 选择默认成员，urltest 或 url-test 在使用时按间隔发送 HEAD，fallback 按序切换，load-balance 轮询或按目标散列。建议显式配置自有 URL，默认探测 www.gstatic.com。可修改配置热重载，独立模式还可通过下述本机接口切换 selector |
| 额外保护 | 检查循环、未知成员和过深嵌套。组外不会自动直连。路由代理不支持的 UDP 会被拒绝，独立的 SOCKS5 UDP 和面板链式 UDP 路径不受影响 |

独立 YAML 的最小示例。把示例密码换成自己的随机长密码，配置文件权限设为 0600。

```yaml
mixed-port: 7890
authentication:
  - "operator:change-this-random-password"
rules:
  - DOMAIN-SUFFIX,blocked.example,REJECT
  - MATCH,DIRECT
```

#### UDP 出站和策略组

YAML 代理显式设置 `udp: true`。JSON 出站可用 `"network":"udp"` 限定 UDP，或 `"network":["tcp","udp"]` 同时启用两种网络。默认保留既有 TCP 出站行为。HTTP CONNECT 拒绝 UDP。代理组可通过 YAML 的 `disable-udp: true` 或 JSON 的 `disable_udp` 拒绝 UDP。

- 支持 SOCKS5、SS 与 SS2022、Trojan、AnyTLS、TUIC、Hysteria 两代，以及 VLESS、VMess 的原生 UDP、XUDP 和 PacketAddr。后两种编码用 YAML 的 `packet-encoding` 或 JSON 的 `packet_encoding` 指定 `xudp` 或 `packetaddr`。Vision 使用 XUDP。加密、传输和证书选项仍须通过校验。
- 单个 UDP 关联最多同时保留八个代理目标，按代理、原目的和解析结果隔离回复。建链失败时可以尝试同组可用成员。静默丢包不会自动触发切换。禁用 UDP、成员不可用或与另一个代理出站冲突时不会绕过策略直接发包。使用 `V2bX trace -c config.yaml --network udp --target 1.1.1.1:443` 检查判定。

#### 独立模式的本机代理组接口

默认关闭。独立 YAML 配置 `external-controller: 127.0.0.1:9090` 和 `secret`。独立 JSON 使用 `experimental.clash_api.external_controller` 和同级 `secret`。密钥要求 16 到 256 个不含空格的可打印 ASCII 字符，请使用随机值。只接受数字回环地址，禁止通过 XBoard 的 OriginalPath 打开控制端口。修改监听地址或密钥需重启。禁止转发或公开此接口。

每个请求均须携带 `Authorization: Bearer <密钥>`。支持 `GET /version`、`GET /proxies`、`GET /proxies/{组名}`，以及用 `PUT /proxies/{组名}` 和请求体 `{"name":"成员名"}` 切换 selector。响应只列名称、类型、成员和 selector 选择。更改通过内核热重载提交，失败保留旧策略。选择只在内存生效，重新加载文件、刷新订阅或重启后按配置重新选择。

#### 从本地或远程加载节点

下面的策略可以放在面板节点的 Mihomo 策略文件中。文件提供器的路径相对于该 YAML，内容为仅含 `proxies` 列表的 YAML。其他规则不会从提供器导入。请将示例代理主机和端口改为实际值，只有指定域名走该代理。

```yaml
proxy-providers:
  edge:
    type: inline
    payload:
      - {name: edge-a, type: http, server: proxy.example.net, port: 8080}
proxy-groups:
  - {name: selected, type: select, use: [edge], filter: "^edge-"}
rules:
  - DOMAIN-SUFFIX,example.org,selected
  - MATCH,DIRECT
```

- 使用文件时改为 `type: file` 并用 `path` 替换 payload。远程使用 `type: http`、HTTPS 地址 `url` 和秒数 `interval`，可用 `sha256` 固定摘要。远程源只读进程内存，不按 path 写入磁盘。更新失败保留旧配置。远程订阅只应使用可信来源。
- 支持 `filter`、`exclude-filter` 的单个 Go 正则和 `exclude-type` 的竖线分隔列表。不支持 Base64 分享链接、多表达式、脚本覆盖、提供器主动健康检查或自定义请求头。提供器内的成员只通过组使用，按内部标签隔离，不能覆盖本地规则里的名称。未引用的提供器、重复名称、空组或不支持的协议会导致检查失败。
- 最多 16 个提供器，每个文件或远程响应解析前最多 2 MiB、最多 512 条记录，过滤后最多 128 个。整个配置最多 128 个出站含策略组。自动包含多个提供器时按提供器名称排序。指定顺序请使用 `use` 列表。

## 解析器与规则集

- 多个直连出站可分别选择解析器。分支支持解析前可知的域名、网络、端口和来源条件。依赖尚未解析的目的 IP 的分支会拒绝加载。面板指定 DNS 时优先使用面板计划。
- 现代 `hijack-dns` 或旧 `dns` 出站需放在转发规则之前，由 `port: 53` 或 `protocol: dns` 指定。只接管已认证会话的 TCP/UDP 53 端口，处理 A、AAAA，其他类型返回 NOTIMP。不会修改宿主 DNS 或开放递归解析端口。
- 兼容旧 `dns.fakeip` 和新 `type: fakeip` 的主要配置。FakeIP 放在首条 A/AAAA 查询规则或作为 final。真实解析使用常规 DNS。仅允许 198.18.0.0/15 内的范围和 IPv6 ULA。每个地址族最多 1024 条记录，租期 5 分钟，池满返回失败。相同网段热重载保留映射。重启后须重新查询。
- 规则集支持本地和 HTTPS 远程 JSON 源文件以及 SRS 1 至 5 的域名、IP、网络、端口和逻辑字段。SRS 中的设备、应用等未支持字段会被拒绝。URL 仅来自本地配置，禁止重定向，可指定 `sha256`。单个下载上限 2 MiB，单个 SRS 解压上限 4 MiB。多个远程源按最短 `update_interval` 刷新整个计划，默认 24h。刷新失败保留旧计划并重试。
- 仍不支持任意 TUN 或透明代理接管、按应用和进程分流、所有端点协议、完整的 Clash 控制器和仪表盘、任意嗅探改写、全部插件和所有平台专属功能。使用前请检查具体配置。内核每份 DNS 计划最多 16 个端点，每组最多 64 个成员，urltest 最多 16 个，顶层最多 256 条路由，逻辑规则最多 8 层。

## 并发和内存

在隔离虚拟机中运行 `script/test-vm.sh normal` 可以复测默认并发。服务限额 384 MiB，16 个本地客户端分别保持 64 条 VLESS TCP 流，验证每条流的内容、热更新和连接回收。该场景与 29 MiB 压力测试独立。普通 VLESS 上传仅在协议允许替换读端且确认是同一条已认证的 TCP 连接时，在等待数据期间归还缓冲区。保留原有的写入、统计、限速和审计流程。

常规配置无需填写并发参数。V2bX 与独立内核使用相同的准入策略。物理内存和可见 cgroup v2 的 `memory.max`、`memory.high` 最小值超过 256 MiB 且可读到实时余量时，不按总内存设置固定的自动并发上限。小内存或限额不明的环境仍使用保守上限。新增请求共享内存余量和文件描述符预算，资源紧张时优先保留已有连接。

常规节点的 TUIC、Hysteria、Hysteria2、QUIC 流和 XHTTP/3 入站保留原有初始接收窗口。当可见内存大于 256 MiB，扣除安全保留后还有至少 32 MiB 可用时，允许按需增长至每流 8 MiB、每连接 20 MiB。扩展连接窗口还需通过实时余量检查。HTTP/2 流入站按建连时的余量选择每流 1 MiB、每连接 4 MiB 或原有的 256 KiB、1 MiB。

单连接协商的双向流上限在资源充裕时默认为 1024，小内存或资源信息不完整时保持 128。节点限额、用户限额和实际文件描述符限制继续生效。Hysteria2 自定义窗口和流数量仍优先。QUIC 监听参数在监听器创建时选择，已连接的会话不会强制重连。

- 节点的 `DesuwaOptions` 下可设置 `max_sessions`、`max_streams`、`max_udp_streams`。省略时继承所选内核配置，未配置或显式填 0 时自动调节。正数表示该节点对应的手动上限。旧配置中的正数仍然生效。
- 多路 gRPC 上传排队时，可在对应节点的 `DesuwaOptions` 试用 `grpc_streams_per_connection`。例如 16 允许每条 HTTP/2 连接承载至多 16 条并发流。请先确认客户端支持连接池，预留额外会话和文件描述符。固定单连接客户端保留默认值 0。同一来源 IP 共用小内存模式下的窗口判断。
- 传统 SS 裸 TCP 节点可单独设置 `ss_upload_read_buffer`，例如 32768 字节。仅在节点达到 64 个会话后尝试设置，Linux 上降至 48 个或更少时尝试恢复先前大小。长距离上传可能受小窗口限制，默认值 0 保留系统自动调节。SS2022 或带封装的 SS 节点请保持 0。
- 根级 `max_total_sessions`、`max_total_streams`、`max_total_udp_streams` 为额外的进程上限，默认 0。UDP 关联也占用流名额。XBoard 和本地配置中的限速、设备数、用户并发限制继续生效。
- systemd 模板使用 `LimitNOFILE=infinity`，OpenRC 继承系统设置。内核尊重进程实际文件描述符软上限，手动设置正数也不能跳过资源保护。QUIC 会话共享套接字，XHTTP 按实际接入的 TCP 套接字预留，UDP 关联不与出站流重复预留。
- 向服务进程发送 USR1 可查看 `auto_sessions`、`auto_streams`、`auto_udp` 与已用数量。`pressure_only=true` 时三项自动上限为 0，表示无固定的自动数量上限。对照 `fd_budget`（预算）、`fd_open`（采样值，0 表示不可用）和 `fd_estimate`（估算用量）可排查文件描述符不足。单连接协议限制继续生效。

V2bX 和独立内核共用 Go 内存预算。两者按可见物理内存和 cgroup v2 祖先限额自动调整，保留更小的显式设置。预算只约束 Go 运行时的回收目标。进程驻留内存、整个服务组和包含安装过程的容器峰值是三种不同的读数。

- 接收新会话、流和 UDP 关联时检查可见的剩余内存。余量不足时拒绝新请求，保留已接入的连接。内存恢复后自动重试准入。受限环境如果隐藏了 cgroup 层级，就无法提前感知全部限制。在 UID 映射受限且本组 `memory.max` 不可读时，两个程序默认采用最高 5 MiB 的 Go 软预算。已核实容量的管理员可以设置 `GOMEMLIMIT` 调整该回退值。
- 升级期间旧程序要保留到新程序通过检查。优先使用磁盘存放程序和下载包，必要时将 `TMPDIR` 设为磁盘目录。若 `/usr/local/V2bX` 位于 tmpfs 且可见余量不足，安装脚本会在停止旧服务之前退出。同版本重装复用相同的程序文件。
- `memory` 和 `pressure` 对两个程序分别设置 29 MiB、禁用交换空间，计入完整可执行文件和服务端套接字。压力场景还验证旧流量持续传输、拒绝新请求和解除压力后恢复。独立客户端在组外运行。`pair` 在同样的服务限额下测试 AnyTLS 和 TUIC，`lxc29` 观察非特权 Alpine LXC 内实际负载组。
- 这些是指定负载下的回归条件。大用户表、复杂规则、QUIC 连接数、并发热重载及其他进程都可能提高峰值。新部署应依据实际流量验证资源上限并留出余量。

## 构建和复测

使用 Go 1.27 和有权读取的 Desuwa-Core 工作树。将两个仓库放在同级目录，将内核检出到 `script/desuwa.rev` 指定的提交。脚本校验内核提交及受跟踪文件，并统一启用 `with_utls`。Docker 构建读取 BuildKit 密钥 `desuwa_read_token`。切勿向公开仓库提交内核源码或令牌。

发布时可在受信任的 Linux 构建机上完成两个架构的编译。构建目录应在工作树之外。`stage` 仅供维护者在确认发布时使用，会将两个精简后的程序上传到草稿并触发 Release 工作流。工作流校验提交、架构和摘要，打包两个 ZIP，核对上传结果后移除临时程序，发布版本标签和安装包。需要已登录且拥有发布权限的 GitHub CLI，无需将私有仓库密钥交给公开仓库。

```bash
out=$(mktemp -d)
bash script/stage-release.sh build ../Desuwa-Core "$out"
bash script/stage-release.sh stage "$out"
```

若需要从 Actions 直接编译源码，需另行配置只读密钥 `DESUWA_CORE_READ_TOKEN`。该方式下推送版本标签会发布，未指定草稿的手动运行只构建产物。

```sh
make CORE=../Desuwa-Core
make vet CORE=../Desuwa-Core
GOARCH=arm64 make CORE=../Desuwa-Core OUT=build_assets/V2bX-arm64
make vm-payload CORE=../Desuwa-Core
```

按照内核的 VM-VALIDATION.md 准备 KVM、离线依赖和已校验的测试程序。`wizard` 需要构建机的 `/usr/bin/script` 来测试真实终端。`mrs` 使用 `INTEROP_DIR` 下的 `test-mihomo` 和带 `with_clash_api` 的 `test-sing-box`，默认目录是 `$HOME/.cache/desuwa-interop`。下列脚本只向一次性虚拟机传入测试夹具。各场景串行执行，禁止将 guest 脚本直接放到宿主执行。

```sh
export CORE=../Desuwa-Core XBOARD=../xboard
for scenario in wizard mrs unit memory pressure burst pair pair-load alpine lxc mapped lxc29 systemd v2bx v2bx-audit soak soak29; do
  bash script/test-vm.sh "$scenario" || exit 1
done
V2BX_ZIP="$PWD/V2bX-linux-64.zip" bash script/test-vm.sh archive
V2BX_PREVIOUS="$PWD/V2bX-previous" bash script/test-vm.sh upgrade
```

## 免责声明

* 此项目用于本人自用，因此本人不能保证向后兼容性。
* 由于本人能力有限，不能保证所有功能的可用性，如果出现问题请在Issues反馈。
* 本人不对任何人使用本项目造成的任何后果承担责任。
* 本人比较多变，因此本项目可能会随想法或思路的变动随性更改项目结构或大规模重构代码，若不能接受请勿使用。

## 赞助

[赞助链接](https://v-50.me/)

## Thanks

* [Project X](https://github.com/XTLS/)
* [V2Fly](https://github.com/v2fly)
* [VNet-V2ray](https://github.com/ProxyPanel/VNet-V2ray)
* [Air-Universe](https://github.com/crossfw/Air-Universe)
* [XrayR](https://github.com/XrayR/XrayR)
* [sing-box](https://github.com/SagerNet/sing-box)

## Stars 增长记录

[![Stargazers over time](https://starchart.cc/wyx2685/V2bX.svg)](https://starchart.cc/wyx2685/V2bX)
