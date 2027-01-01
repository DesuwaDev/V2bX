module github.com/InazumaV/V2bX

go 1.27.0

require (
	github.com/DesuwaDev/Desuwa-Core v0.0.0
	github.com/beevik/ntp v1.4.4-0.20240716062501-06ef196b89ec
	github.com/sirupsen/logrus v1.9.4
	github.com/spf13/cobra v1.9.1
	golang.org/x/crypto v0.55.0
	golang.org/x/net v0.58.0
	golang.org/x/sys v0.47.0
	google.golang.org/protobuf v1.36.11
	gopkg.in/yaml.v3 v3.0.1
)

require (
	github.com/andybalholm/brotli v1.1.1 // indirect
	github.com/anytls/sing-anytls v0.0.11 // indirect
	github.com/bahlo/generic-list-go v0.2.0 // indirect
	github.com/coder/websocket v1.8.14 // indirect
	github.com/gofrs/uuid/v5 v5.5.1 // indirect
	github.com/google/gopacket v1.1.19 // indirect
	github.com/hashicorp/yamux v0.1.2 // indirect
	github.com/huin/goupnp v1.2.0 // indirect
	github.com/inconshreveable/mousetrap v1.1.0 // indirect
	github.com/jackpal/go-nat-pmp v1.0.2 // indirect
	github.com/klauspost/compress v1.17.9 // indirect
	github.com/klauspost/cpuid/v2 v2.3.0 // indirect
	github.com/koron/go-ssdp v0.0.4 // indirect
	github.com/kr/pretty v0.3.1 // indirect
	github.com/libp2p/go-nat v1.0.1-0.20250821073202-01afc089f138 // indirect
	github.com/libp2p/go-netroute v0.2.1 // indirect
	github.com/metacubex/blake3 v0.1.0 // indirect
	github.com/metacubex/cpu v0.1.2 // indirect
	github.com/metacubex/hkdf v0.1.0 // indirect
	github.com/metacubex/hpke v0.1.0 // indirect
	github.com/metacubex/http v0.1.8 // indirect
	github.com/metacubex/mihomo v1.19.36 // indirect
	github.com/metacubex/mlkem v0.1.0 // indirect
	github.com/metacubex/randv2 v0.2.0 // indirect
	github.com/metacubex/sing v0.5.11 // indirect
	github.com/metacubex/tls v0.1.9 // indirect
	github.com/metacubex/utls v1.9.0-alpha.1 // indirect
	github.com/mroth/weightedrand/v2 v2.1.0 // indirect
	github.com/quic-go/qpack v0.6.0 // indirect
	github.com/rogpeppe/go-internal v1.10.0 // indirect
	github.com/sagernet/quic-go v0.61.0-sing-box-mod.16 // indirect
	github.com/sagernet/sing v0.9.7-0.20261230095658-58e6c43ce4bb // indirect
	github.com/sagernet/sing-mux v0.3.10-0.20261230102415-5a3948a84c7e // indirect
	github.com/sagernet/sing-quic v0.7.2-0.20261230081637-f9ebbd469c9a // indirect
	github.com/sagernet/sing-shadowsocks v0.2.9-0.20261222105445-c2a6315dad87 // indirect
	github.com/sagernet/sing-shadowtls v0.2.2-0.20261230081606-84bf1aa59bd2 // indirect
	github.com/sagernet/sing-vmess v0.2.9-0.20261222105445-389585b06e6f // indirect
	github.com/sagernet/smux v1.5.50-sing-box-mod.1 // indirect
	github.com/samber/lo v1.53.0 // indirect
	github.com/spf13/pflag v1.1.0 // indirect
	golang.org/x/exp v0.0.0-20250911091902-df9299821621 // indirect
	golang.org/x/sync v0.22.0 // indirect
	golang.org/x/text v0.41.0 // indirect
	golang.org/x/time v0.15.0 // indirect
	gopkg.in/check.v1 v1.0.0-20201130134442-10cb98267c6c // indirect
	lukechampine.com/blake3 v1.4.1 // indirect
)

exclude github.com/enfein/mieru/v3 v3.41.0

// Only Mihomo's REALITY fallback imports this client. Keep one HTTP stack.
replace github.com/metacubex/http v0.1.8 => ../Desuwa-Core/internal/httpcompat

replace github.com/DesuwaDev/Desuwa-Core => ../Desuwa-Core
