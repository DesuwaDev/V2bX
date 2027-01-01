//go:build linux

package cmd

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/InazumaV/V2bX/core/desuwa"
	"github.com/spf13/cobra"
	"golang.org/x/sys/unix"
)

type wizardUI struct {
	in        *bufio.Reader
	out       io.Writer
	tty       bool
	color     bool
	width     int
	err       error
	acme      bool
	needsCert bool
	selected  map[string]bool
}

func init() {
	var path, mode string
	var preflight bool
	c := &cobra.Command{Use: "configure", Short: "交互管理 XBoard 节点", Args: cobra.NoArgs}
	c.Flags().StringVarP(&path, "config", "c", configPath, "配置文件路径")
	c.Flags().StringVar(&mode, "mode", "new", "new / add / cert / network / remove")
	c.Flags().BoolVar(&preflight, "check-panel", false, "保存前核对面板和证书")
	c.RunE = func(*cobra.Command, []string) error {
		_, err := unix.IoctlGetTermios(int(os.Stdin.Fd()), unix.TCGETS)
		w := wizardUI{in: bufio.NewReader(os.Stdin), out: os.Stderr, tty: err == nil}
		w.width = 80
		win, e := unix.IoctlGetWinsize(int(os.Stderr.Fd()), unix.TIOCGWINSZ)
		if e == nil && win.Col > 0 {
			w.width = int(win.Col)
		}
		switch os.Getenv("V2BX_COLOR") {
		case "always", "on", "1":
			w.color = true
		case "never", "off", "0":
		default:
			w.color = e == nil && os.Getenv("TERM") != "" && os.Getenv("TERM") != "dumb"
		}
		w.color = w.color && os.Getenv("NO_COLOR") == ""
		return w.run(path, mode, preflight)
	}
	command.AddCommand(c)
}

var cancelled = errors.New("已取消，配置未变更")

// Use the prompt stream for terminal detection. Piped automation remains plain.
func (w *wizardUI) style(code, text string) string {
	if !w.color {
		return text
	}
	return "\x1b[" + code + "m" + text + "\x1b[0m"
}

func (w *wizardUI) choices(labels ...string) {
	widest := 0
	width := func(label string) int {
		size := 0
		for _, c := range label {
			size++
			if c > 127 {
				size++
			}
		}
		return size
	}
	for _, v := range labels {
		widest = max(widest, width(v))
	}
	size := widest + 5
	columns := max(1, min(4, (w.width-1)/size))
	var row strings.Builder
	for i, v := range labels {
		row.WriteString(w.style("1;36", fmt.Sprintf("%2d", i+1)))
		row.WriteString(" " + v)
		if (i+1)%columns == 0 || i+1 == len(labels) {
			w.print("%s", row.String())
			row.Reset()
		} else {
			row.WriteString(strings.Repeat(" ", widest+2-width(v)))
		}
	}
}

func (w *wizardUI) print(format string, args ...any) {
	if w.err == nil {
		msg := fmt.Sprintf(format, args...)
		if strings.HasPrefix(format, "\n") {
			msg = w.style("1;36", msg)
		} else if strings.HasPrefix(format, "输入无效") {
			msg = w.style("1;33", msg)
		}
		fmt.Fprintln(w.out, msg)
	}
}
func (w *wizardUI) read(prompt string, secret bool) string {
	if w.err != nil {
		return ""
	}
	if secret {
		if !w.tty {
			w.err = errors.New("请在交互终端输入密钥，或使用环境变量")
			return ""
		}
		fd := int(os.Stdin.Fd())
		orig, e := unix.IoctlGetTermios(fd, unix.TCGETS)
		if e != nil {
			w.err = e
			return ""
		}
		hidden := *orig
		hidden.Lflag &^= unix.ECHO
		if e = unix.IoctlSetTermios(fd, unix.TCSETS, &hidden); e != nil {
			w.err = e
			return ""
		}
		defer unix.IoctlSetTermios(fd, unix.TCSETS, orig)
		defer fmt.Fprintln(w.out)
	}
	fmt.Fprint(w.out, w.style("1;36", "> "), w.style("1", prompt), "  ")
	s, e := w.in.ReadString('\n')
	s = strings.TrimSpace(s)
	if e != nil || s == "0" {
		w.err = cancelled
		return ""
	}
	return s
}
func (w *wizardUI) ask(prompt, def string, valid func(string) bool) string {
	for w.err == nil {
		v := w.read(prompt, false)
		if v == "" {
			v = def
		}
		if valid(v) {
			return v
		}
		w.print("输入无效，请重新填写。输入 0 取消。")
	}
	return ""
}
func (w *wizardUI) pick(prompt, def string, options ...string) string {
	return w.ask(prompt, def, func(s string) bool {
		for _, o := range options {
			if o == s {
				return true
			}
		}
		return false
	})
}
func (w *wizardUI) yes(prompt string, def bool) bool {
	fallback := "n"
	if def {
		fallback = "y"
		prompt += " [Y/n]"
	} else {
		prompt += " [y/N]"
	}
	return strings.EqualFold(w.pick(prompt, fallback, "Y", "y", "n", "N"), "y")
}
func positive(s string) bool { n, e := strconv.Atoi(s); return e == nil && n > 0 }
func validIP(s string) bool  { a, e := netip.ParseAddr(s); return e == nil && a.Zone() == "" }
func validPanel(host string) bool {
	u, e := url.Parse(host)
	return e == nil && u.Hostname() != "" && u.User == nil && u.RawQuery == "" && u.Fragment == "" && (u.Scheme == "https" || u.Scheme == "http" && net.ParseIP(u.Hostname()).IsLoopback())
}
func (w *wizardUI) network(item entry) {
	w.choices("自动", "仅解析 IPv4", "仅解析 IPv6", "优先 IPv4", "优先 IPv6", "仅 IPv4 出站", "仅 IPv6 出站")
	choice := w.pick("目标地址策略 [1]", "1", "1", "2", "3", "4", "5", "6", "7")
	if w.err != nil {
		return
	}
	family := map[string]string{"1": "as_is", "2": "ipv4_only", "3": "ipv6_only", "4": "prefer_ipv4", "5": "prefer_ipv6", "6": "ipv4_only", "7": "ipv6_only"}
	item["DomainStrategy"] = family[choice]
	if choice == "6" || choice == "7" {
		item["OutboundFamily"] = map[string]string{"6": "ipv4", "7": "ipv6"}[choice]
	} else {
		delete(item, "OutboundFamily")
	}
	delete(item, "TCPFastOpen")
	item["EnableTFO"] = w.yes("启用入站 TCP Fast Open？", false)
	item["Audit"] = w.yes("允许面板启用审计？开启后可记录来源与访问目标。", true)
	item["Routing"] = w.yes("同步面板路由？", true)
	item["Chains"] = w.yes("同步面板链路？", true)
	if item["Chains"] == true {
		item["ChainUDP"] = w.yes("允许链路 UDP？需下一跳支持。", false)
	} else {
		item["ChainUDP"] = false
	}
}
func (w *wizardUI) add(nodes []any, dir string) []any {
	types := []string{"", "shadowsocks", "vless", "vmess", "hysteria", "hysteria2", "trojan", "tuic", "anytls", "naive", "http", "socks"}
	seen := map[string]bool{}
	for _, raw := range nodes {
		if n, ok := raw.(entry); ok {
			seen[fmt.Sprint(n["ApiHost"], "/", n["NodeID"])] = true
		}
	}
	var host, key, addr string
	for w.err == nil {
		if host == "" {
			w.print("\n  01   连接 XBoard")
			host = strings.TrimRight(w.ask("面板地址（https://panel.example.com）", "", validPanel), "/")
			if w.tty {
				key = w.read("面板密钥（隐藏输入，留空使用 V2BX_TOKEN）", true)
			} else {
				w.print("非交互模式使用 V2BX_TOKEN")
			}
			addr = w.ask("监听 IP [0.0.0.0]，双栈可填 ::", "0.0.0.0", validIP)
		}
		w.print("\n  02   节点 %d", len(nodes)+1)
		w.choices("Shadowsocks", "VLESS", "VMess", "Hysteria", "Hysteria2", "Trojan", "TUIC", "AnyTLS", "Naive", "HTTP", "SOCKS")
		idx, _ := strconv.Atoi(w.ask("选择协议", "", func(s string) bool { i, e := strconv.Atoi(s); return e == nil && i > 0 && i < len(types) }))
		id, _ := strconv.Atoi(w.ask("XBoard 节点 ID（同面板不可重复）", "", func(s string) bool { return positive(s) && !seen[host+"/"+s] }))
		if w.err != nil {
			break
		}
		seen[fmt.Sprint(host, "/", id)] = true
		item := entry{"ApiHost": host, "NodeID": id, "NodeType": types[idx], "ListenIP": addr}
		if key != "" {
			item["ApiKey"] = key
		} else {
			item["ApiKeyEnv"] = "V2BX_TOKEN"
		}
		port := w.ask("监听端口 [跟随面板]", "", func(s string) bool { v, e := strconv.ParseUint(s, 10, 16); return s == "" || e == nil && v > 0 })
		if port != "" {
			item["ListenPort"], _ = strconv.Atoi(port)
		}
		tls := idx != 1
		if idx == 2 || idx == 3 || idx == 6 || idx == 10 || idx == 11 {
			prompt := "传输安全 [回车 TLS]"
			choices := []string{""}
			if idx == 2 || idx == 6 {
				prompt += "   1 REALITY"
				choices = append(choices, "1")
			}
			if idx != 6 {
				prompt += "   2 明文（仅限受保护网络）"
				choices = append(choices, "2")
			}
			switch w.pick(prompt, "", choices...) {
			case "1":
				tls = false
				item["RequireReality"] = true
			case "2":
				tls = false
				item["AllowPlain"] = true
			}
		}
		if tls {
			item["CertConfig"] = w.certificate(dir)
		}
		if w.tty && w.yes("自定义地址策略、TFO、审计、路由和链路？", false) {
			w.network(item)
		}
		nodes = append(nodes, item)
		more := w.pick("回车完成   1 同面板继续   2 添加其他面板", "", "", "1", "2")
		if more == "" {
			break
		}
		if more == "2" {
			host, key, addr = "", "", ""
		}
	}
	return nodes
}

func (w *wizardUI) run(path, mode string, preflight bool) error {
	path, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	snap, err := snapshot(path)
	if err != nil {
		return err
	}
	w.print("\n  V2bX    /    XBoard 节点管理\n  输入 0 取消，未保存前不修改配置。")
	root := entry{"Cores": []entry{{"Type": "desuwa"}}}
	var nodes []any
	if mode != "new" {
		if !snap.userConfig() {
			return errors.New("还没有节点，请先生成配置")
		}
		root, nodes, err = snap.document()
		if err != nil {
			return err
		}
	}
	switch mode {
	case "new", "add":
		nodes = w.add(nodes, filepath.Dir(path))
	case "cert", "network", "remove":
		if err = inspect(path); err != nil {
			return err
		}
		idx, _ := strconv.Atoi(w.ask("输入上面方括号中的序号", "", func(v string) bool { i, e := strconv.Atoi(v); return e == nil && i > 0 && i <= len(nodes) }))
		if w.err != nil {
			return w.err
		}
		if mode == "remove" {
			if len(nodes) == 1 {
				return errors.New("不能删除最后一个节点，请选择重新配置")
			}
			nodes = append(nodes[:idx-1], nodes[idx:]...)
		} else {
			n, ok := nodes[idx-1].(entry)
			if !ok || n["Include"] != nil || n["protocol"] != nil {
				return errors.New("请直接编辑 Include 或原生节点配置文件")
			}
			if mode == "cert" {
				if n["RequireReality"] == true || n["AllowPlain"] == true {
					return errors.New("请先确认该节点使用 TLS")
				}
				n["CertConfig"] = w.certificate(filepath.Dir(path))
			} else {
				w.network(n)
			}
			if w.err == nil {
				if err = checkNested(n, mode); err != nil {
					return err
				}
			}
		}
	default:
		return errors.New("未知配置操作")
	}
	if w.err != nil {
		return w.err
	}
	root["Nodes"] = nodes
	out, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return err
	}
	w.print("\n  保存前确认  ·  共 %d 个节点", len(nodes))
	for i, raw := range nodes {
		n, _ := raw.(entry)
		if n["NodeID"] != nil {
			w.print("  [%d] %v  ID %v  监听 %v", i+1, n["NodeType"], n["NodeID"], n["ListenIP"])
		}
	}
	w.print("  面板启用审计时可记录来源与访问目标，可在网络设置中关闭。")
	if snap.userConfig() {
		if w.read("已有配置，将保留原文件备份。输入 yes 确认保存", false) != "yes" {
			return cancelled
		}
	}
	if err = snap.save(path, append(out, '\n'), func(tmp string) error { return w.validate(tmp, preflight) }); err != nil {
		return err
	}
	w.print("配置已保存至 %s", path)
	if !preflight {
		w.print("启动前请运行 V2bX check --panel -c %s", path)
	}
	return nil
}
func checkNested(n entry, mode string) error {
	for _, name := range []string{"Options", "SingOptions", "XrayOptions", "ApiConfig"} {
		inner, ok := n[name].(entry)
		if !ok {
			continue
		}
		fields := []string{"DomainStrategy", "DNSType", "EnableTFO", "TCPFastOpen", "Audit", "Chains", "Routing", "ChainUDP", "OutboundFamily"}
		if mode == "cert" {
			fields = []string{"CertConfig", "RequireReality", "AllowPlain"}
		}
		for _, f := range fields {
			if _, ok = inner[f]; ok {
				return fmt.Errorf("配置使用嵌套的 %s，请在编辑器内修改，避免覆盖", f)
			}
		}
		if err := checkNested(inner, mode); err != nil {
			return err
		}
	}
	return nil
}

func (w *wizardUI) validate(path string, online bool) error {
	p, err := desuwa.Load(path)
	if err != nil {
		return err
	}
	if !online && !w.needsCert {
		return nil
	}
	ctx := context.Background()
	if w.needsCert {
		clean, err := p.PreviewCertificates(ctx)
		defer clean()
		if err != nil {
			return err
		}
	}
	if err = checkPlan(ctx, p, online); err != nil {
		return fmt.Errorf("预检失败，%w", err)
	}
	if !w.needsCert {
		return nil
	}
	if w.acme {
		if !w.yes("同意证书机构服务条款并立即申请证书？", false) {
			return cancelled
		}
		if desuwa.LegoPath() == "" {
			if !w.yes("未安装 lego，下载并校验官方版本供签发和续期使用？", true) {
				return cancelled
			}
			if err = installLego(ctx); err != nil {
				return err
			}
		}
	}
	p, err = desuwa.Load(path)
	if err != nil {
		return err
	}
	w.print("正在准备证书，完成后将校验实际证书和私钥。")
	if err = p.Provision(ctx, w.selected); err != nil {
		return err
	}
	return checkPlan(ctx, p, false)
}
