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
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/sys/unix"
)

func init() {
	var path string
	var preflight bool
	cmd := &cobra.Command{Use: "configure", Short: "生成单内核 XBoard 节点配置", Args: cobra.NoArgs}
	cmd.Flags().StringVarP(&path, "config", "c", "/etc/V2bX/config.json", "配置文件路径")
	cmd.Flags().BoolVar(&preflight, "check-panel", false, "替换前先核对面板和证书")
	cmd.Run = func(*cobra.Command, []string) {
		if e := wizard(path, preflight); e != nil {
			fmt.Fprintln(os.Stderr, e)
			os.Exit(1)
		}
	}
	command.AddCommand(cmd)
}

func wizard(path string, preflight bool) error {
	in := bufio.NewReader(os.Stdin)
	read := func(prompt string, secret bool) (string, error) {
		fmt.Fprint(os.Stderr, prompt, " ")
		if secret {
			fd := int(os.Stdin.Fd())
			if saved, e := unix.IoctlGetTermios(fd, unix.TCGETS); e == nil {
				hidden := *saved
				hidden.Lflag &^= unix.ECHO
				if err := unix.IoctlSetTermios(fd, unix.TCSETS, &hidden); err != nil {
					return "", err
				}
				defer unix.IoctlSetTermios(fd, unix.TCSETS, saved)
				defer fmt.Fprintln(os.Stderr)
			}
		}
		value, e := in.ReadString('\n')
		if e != nil || strings.TrimSpace(value) == "0" {
			return "", errors.New("已取消，配置未变更")
		}
		return strings.TrimSpace(value), nil
	}
	fmt.Fprintln(os.Stderr, "V2bX · Desuwa Core    输入 0 可取消")
	host, e := read("XBoard 地址，例如 https://panel.example.com", false)
	if e != nil {
		return e
	}
	u, e := url.Parse(host)
	if e != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Scheme != "https" && !(u.Scheme == "http" && net.ParseIP(u.Hostname()).IsLoopback()) {
		return errors.New("请使用 HTTPS 地址，回环地址也可使用 HTTP")
	}
	key := ""
	if b, e := unix.IoctlGetTermios(int(os.Stdin.Fd()), unix.TCGETS); e == nil && b != nil {
		key, e = read("面板密钥（隐藏输入，留空使用环境变量 V2BX_TOKEN）", true)
		if e != nil {
			return e
		}
	} else {
		fmt.Fprintln(os.Stderr, "非交互输入使用环境变量 V2BX_TOKEN")
	}
	addr, e := read("监听 IP（回车使用 0.0.0.0）", false)
	if e != nil {
		return e
	}
	if addr == "" {
		addr = "0.0.0.0"
	}
	if ip, e := netip.ParseAddr(addr); e != nil || ip.Zone() != "" {
		return errors.New("无效的监听地址")
	}
	type entry = map[string]any
	types := []string{"", "shadowsocks", "vless", "vmess", "hysteria", "hysteria2", "trojan", "tuic", "anytls", "naive", "http", "socks"}
	seen := map[int]bool{}
	var nodes []entry
	for {
		fmt.Fprintln(os.Stderr, "1 Shadowsocks   2 VLESS     3 VMess     4 Hysteria\n5 Hysteria2     6 Trojan    7 TUIC      8 AnyTLS\n9 Naive        10 HTTP     11 SOCKS")
		raw, e := read("选择协议", false)
		if e != nil {
			return e
		}
		idx, _ := strconv.Atoi(raw)
		if idx <= 0 || idx >= len(types) {
			return errors.New("无效的协议编号")
		}
		raw, e = read("XBoard 节点 ID", false)
		if e != nil {
			return e
		}
		id, e := strconv.Atoi(raw)
		if e != nil || id <= 0 || seen[id] {
			return errors.New("节点 ID 无效或重复")
		}
		seen[id] = true
		item := entry{"ApiHost": host, "NodeID": id, "NodeType": types[idx], "ListenIP": addr}
		if key != "" {
			item["ApiKey"] = key
		} else {
			item["ApiKeyEnv"] = "V2BX_TOKEN"
		}
		raw, e = read("监听端口（回车跟随面板）", false)
		if e != nil {
			return e
		}
		if raw != "" {
			port, e := strconv.ParseUint(raw, 10, 16)
			if e != nil || port == 0 {
				return errors.New("端口应在 1 到 65535 之间")
			}
			item["ListenPort"] = int(port)
		}
		tls := idx != 1
		if idx == 2 || idx == 3 || idx == 6 || idx == 10 || idx == 11 {
			prompt := "回车使用 TLS 证书"
			if idx == 2 || idx == 6 {
				prompt += "，1 使用 REALITY"
			}
			if idx != 6 {
				prompt += "，2 不启用 TLS（仅用于受保护的连接）"
			}
			raw, e = read(prompt, false)
			if e != nil {
				return e
			}
			switch {
			case raw == "":
			case raw == "1" && (idx == 2 || idx == 6):
				tls = false
				item["RequireReality"] = true
			case raw == "2" && idx != 6:
				tls = false
				item["AllowPlain"] = true
			default:
				return errors.New("无效的安全选项")
			}
		}
		if tls {
			item["CertConfig"] = entry{"CertMode": "file", "CertFile": "/etc/V2bX/fullchain.cer", "KeyFile": "/etc/V2bX/cert.key"}
			fmt.Fprintln(os.Stderr, "请准备 /etc/V2bX/fullchain.cer 和 /etc/V2bX/cert.key")
		}
		nodes = append(nodes, item)
		more, e := read("回车完成，1 继续添加", false)
		if e != nil {
			return e
		}
		if more == "" {
			break
		}
		if more != "1" {
			return errors.New("已取消，配置未变更")
		}
	}
	fmt.Fprintln(os.Stderr, "面板开启审计时可记录来源和访问目标。配置里设置 Audit 为 false 可在节点关闭。")
	out, e := json.MarshalIndent(entry{"Cores": []entry{{"Type": "desuwa"}}, "Nodes": nodes}, "", "  ")
	if e != nil {
		return e
	}
	if info, e := os.Lstat(path); e == nil {
		if !info.Mode().IsRegular() {
			return errors.New("目标必须是普通文件")
		}
		a, err := read("已有配置，输入 yes 先备份再替换", false)
		if err != nil {
			return err
		}
		if a != "yes" {
			return errors.New("已取消，配置未变更")
		}
		src, err := os.Open(path)
		if err != nil {
			return err
		}
		defer src.Close()
		backup := path + ".bak." + time.Now().Format("20060102-150405.000000000")
		f, err := os.OpenFile(backup, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		_, err = io.Copy(f, src)
		end := f.Close()
		if err != nil {
			return err
		}
		if end != nil {
			return end
		}
		fmt.Fprintln(os.Stderr, "旧配置已备份到", backup)
	} else if !os.IsNotExist(e) {
		return e
	}
	temp, e := os.CreateTemp(filepath.Dir(path), ".V2bX-config-*")
	if e != nil {
		return e
	}
	defer os.Remove(temp.Name())
	defer temp.Close()
	if _, e = temp.Write(append(out, '\n')); e != nil {
		return e
	}
	if e = temp.Sync(); e != nil {
		return e
	}
	if e = temp.Close(); e != nil {
		return e
	}
	if preflight {
		if e = integrated(context.Background(), temp.Name(), "", true, true, false, 0); e != nil {
			return fmt.Errorf("配置预检失败，原文件未替换: %w", e)
		}
	}
	if e = os.Rename(temp.Name(), path); e != nil {
		return e
	}
	fmt.Println("已生成", path, "，共", len(nodes), "个节点。启动前可用 V2bX check --panel -c", path, "检查。")
	return nil
}
