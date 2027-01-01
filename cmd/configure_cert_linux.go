//go:build linux

package cmd

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/InazumaV/V2bX/core/desuwa"
	"github.com/spf13/cobra"
)

func (w *wizardUI) certificate(dir string) entry {
	w.print("\n  03   TLS 证书")
	if w.width < 56 {
		w.choices("HTTP 申请", "DNS 申请", "已有证书", "自签证书")
		w.print("HTTP 需公网 TCP 80，泛域名选 DNS。")
	} else {
		w.print("  1 HTTP 自动申请    域名指向本机，公网 TCP 80 可用")
		w.print("  2 DNS 自动申请     支持泛域名，需要 DNS 服务商授权")
		w.print("  3 已有证书         默认路径或自定义绝对路径")
		w.print("  4 自签证书         客户端需信任签发的证书")
	}
	choice := w.pick("证书方式 [3]", "3", "1", "2", "3", "4")
	mode := map[string]string{"1": "http", "2": "dns", "3": "file", "4": "self"}[choice]
	host := strings.ToLower(w.ask("证书域名（不含 https:// 和端口）", "", func(s string) bool {
		return desuwa.ValidCertHost(s, mode == "dns" || mode == "file", mode == "self" || mode == "file") && (mode == "self" || mode == "file" || strings.Contains(strings.TrimPrefix(s, "*."), "."))
	}))
	if w.err != nil {
		return nil
	}
	cert, key := filepath.Join(dir, "fullchain.cer"), filepath.Join(dir, "cert.key")
	if mode != "file" {
		name := mode + "-" + strings.ReplaceAll(host, "*", "wildcard")
		cert, key = filepath.Join(dir, name+".cer"), filepath.Join(dir, name+".key")
	}
	w.print("  证书链  %s\n  私钥    %s", cert, key)
	if w.yes("指定证书和私钥的绝对路径？", false) {
		valid := func(s string) bool { return filepath.IsAbs(s) && filepath.Clean(s) == s && s != "/" }
		cert = w.ask("证书链绝对路径", "", valid)
		key = w.ask("私钥绝对路径", "", func(s string) bool { return valid(s) && s != cert })
	}
	if w.err != nil {
		return nil
	}
	item := entry{"CertMode": mode, "CertDomain": host, "CertFile": cert, "KeyFile": key}
	if mode == "file" {
		if err := desuwa.CheckCertFile(cert, key, host); err != nil {
			w.err = err
			return nil
		}
		w.print("  已核对域名、密钥和有效期。%s", desuwa.CertificateInfo(cert, key))
		return item
	}
	for _, p := range []string{cert, key} {
		if info, err := os.Stat(filepath.Dir(p)); err != nil || !info.IsDir() {
			w.err = errors.New("证书父目录不存在，请创建后重试")
			return nil
		}
		if info, err := os.Lstat(p); err == nil && !info.Mode().IsRegular() {
			w.err = errors.New("自动签发路径必须是普通文件，不能覆盖软链接")
			return nil
		}
	}
	w.needsCert = true
	if w.selected == nil {
		w.selected = map[string]bool{}
	}
	w.selected[cert] = true
	if mode == "self" {
		return item
	}
	w.acme = true
	item["Email"] = w.ask("ACME 联系邮箱", "", func(s string) bool {
		a, b, ok := strings.Cut(s, "@")
		return ok && a != "" && strings.Contains(b, ".") && !strings.ContainsAny(s, " ,\t\r\n") && desuwa.ValidCertHost(b, false, false)
	})
	if mode == "dns" {
		w.provider(item)
	}
	return item
}

func (w *wizardUI) provider(item entry) {
	w.choices("Cloudflare", "阿里云", "腾讯云", "其他 lego 服务商")
	c := w.pick("DNS 服务商 [1]", "1", "1", "2", "3", "4")
	provider := map[string]string{"1": "cloudflare", "2": "alidns", "3": "tencentcloud"}[c]
	if c == "4" {
		provider = w.ask("服务商标识（例如 godaddy）", "", desuwa.ValidProvider)
	}
	item["Provider"] = provider
	fields := map[string][]string{"cloudflare": {"CF_DNS_API_TOKEN"}, "alidns": {"ALICLOUD_ACCESS_KEY", "ALICLOUD_SECRET_KEY"}, "tencentcloud": {"TENCENTCLOUD_SECRET_ID", "TENCENTCLOUD_SECRET_KEY"}}
	vars := fields[provider]
	if provider == "cloudflare" {
		w.print("  Token 需要该域名的 DNS 编辑和区域读取权限。")
	}
	if len(vars) > 0 {
		w.print("  凭据变量  %s", strings.Join(vars, "、"))
	}
	if !w.tty || !w.yes("现在隐藏输入凭据并保存至仅 root 可读的配置？选 n 使用服务环境变量。", true) {
		w.print("  请确认当前进程和服务环境都能读取 DNS 凭据。")
		return
	}
	if provider == "cloudflare" && w.yes("另有独立的 Zone 读取令牌？", false) {
		vars = append(vars, "CF_ZONE_API_TOKEN")
	}
	env := map[string]string{}
	for _, name := range vars {
		val := w.read(name+"（隐藏）", true)
		if val == "" {
			w.err = errors.New("凭据不能为空")
			return
		}
		env[name] = val
	}
	if len(vars) == 0 {
		for w.err == nil {
			name := w.ask("DNS 凭据变量名", "", desuwa.ValidCredentialKey)
			v := w.read("变量值（隐藏）", true)
			if v == "" {
				w.err = errors.New("凭据不能为空")
				return
			}
			env[name] = v
			if !w.yes("继续添加凭据？", false) {
				break
			}
		}
	}
	item["DNSEnv"] = env
}

// Pinned by architecture. The CLI is installed only on explicit request.
// Extract a single verified member without trusting archive paths.
func installLego(ctx context.Context) error {
	if desuwa.LegoPath() != "" {
		fmt.Println("已安装 lego")
		return nil
	}
	const version = "v5.10.3"
	sums := map[string]string{"amd64": "7cc659e72831edb002a772269b8c23eddb258f620ab2b3406bda52ea3223aa24", "arm64": "0332bfe7917da3799c1d0e0cba9e4720bdcb757cd7bd2d25495580079be42999"}
	expected := sums[runtime.GOARCH]
	if expected == "" {
		return errors.New("当前架构请手动安装 lego v4/v5")
	}
	target := desuwa.ManagedLego
	dir, err := os.MkdirTemp(filepath.Dir(target), ".lego-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	url := "https://github.com/go-acme/lego/releases/download/" + version + "/lego_" + version + "_linux_" + runtime.GOARCH + ".tar.gz"
	archive := filepath.Join(dir, "lego.tar.gz")
	task, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(task, "curl", "-q", "-fsSL", "--proto", "=https", "--retry", "2", "--max-filesize", "20000000", "-o", archive, url)
	cmd.Stderr = os.Stderr
	if err = cmd.Run(); err != nil {
		return fmt.Errorf("lego 下载失败，%w", err)
	}
	f, err := os.Open(archive)
	if err != nil {
		return err
	}
	hash := sha256.New()
	_, err = io.Copy(hash, f)
	f.Close()
	if err != nil || fmt.Sprintf("%x", hash.Sum(nil)) != expected {
		return errors.New("lego SHA-256 不匹配")
	}
	tmp := filepath.Join(dir, "lego")
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0700)
	if err != nil {
		return err
	}
	cmd = exec.CommandContext(task, "tar", "-xOzf", archive, "lego")
	cmd.Stdout = out
	err = cmd.Run()
	if end := out.Close(); err != nil || end != nil {
		return errors.Join(err, end)
	}
	if err = os.Link(tmp, target); err != nil {
		return err
	}
	fmt.Println("已校验并安装 lego", version)
	return nil
}

func init() {
	command.AddCommand(&cobra.Command{Use: "acme-install", Short: "按需安装 ACME 签发工具 lego", Args: cobra.NoArgs, RunE: func(c *cobra.Command, _ []string) error { return installLego(c.Context()) }})
}
