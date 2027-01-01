package desuwa

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/InazumaV/V2bX/conf"
)

const ManagedLego = "/usr/local/V2bX/lego"

func LegoPath() string {
	if info, e := os.Stat(ManagedLego); e == nil && info.Mode().IsRegular() && info.Mode().Perm()&0111 != 0 {
		return ManagedLego
	}
	p, _ := exec.LookPath("lego")
	if filepath.IsAbs(p) {
		return p
	}
	return ""
}

var providerID = regexp.MustCompile("^[a-z][a-z0-9_-]{0,63}$")
var credentialKey = regexp.MustCompile("^[A-Z][A-Z0-9_]{1,100}$")

func ValidProvider(s string) bool { return providerID.MatchString(s) }
func ValidCredentialKey(s string) bool {
	if !credentialKey.MatchString(s) || !strings.Contains(s, "_") {
		return false
	}
	for _, prefix := range []string{"LD_", "DYLD_", "LEGO_", "GODEBUG", "SSL_", "BASH_", "HTTP_", "HTTPS_", "ALL_PROXY", "NO_PROXY", "REQUESTS_", "CURL_", "XDG_"} {
		if strings.HasPrefix(s, prefix) {
			return false
		}
	}
	return true
}

func ValidCertHost(s string, wild, ip bool) bool {
	if wild {
		s = strings.TrimPrefix(s, "*.")
	}
	if net.ParseIP(s) != nil {
		return ip
	}
	if len(s) < 1 || len(s) > 253 {
		return false
	}
	for _, part := range strings.Split(s, ".") {
		if len(part) < 1 || len(part) > 63 || part[0] == '-' || part[len(part)-1] == '-' {
			return false
		}
		for _, c := range part {
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-') {
				return false
			}
		}
	}
	return true
}

func covers(leaf *x509.Certificate, domain string) bool {
	if leaf == nil {
		return false
	}
	if strings.HasPrefix(domain, "*.") {
		for _, d := range leaf.DNSNames {
			if strings.EqualFold(d, domain) {
				return true
			}
		}
		return false
	}
	return leaf.VerifyHostname(domain) == nil
}

func CheckCertFile(cert, key, domain string) error {
	p, e := tls.LoadX509KeyPair(cert, key)
	if e != nil {
		return fmt.Errorf("证书和私钥无法读取或不匹配，%w", e)
	}
	if p.Leaf == nil || time.Now().Before(p.Leaf.NotBefore) || !time.Now().Before(p.Leaf.NotAfter) {
		return errors.New("证书尚未生效或已过期")
	}
	if domain != "" && !covers(p.Leaf, domain) {
		return errors.New("证书未覆盖指定域名")
	}
	return nil
}

func CertificateInfo(cert, key string) string {
	p, e := tls.LoadX509KeyPair(cert, key)
	if e != nil || p.Leaf == nil {
		return "文件缺失或证书与私钥不匹配"
	}
	return fmt.Sprintf("到期 %s（剩余 %d 天）", p.Leaf.NotAfter.Format("2006-01-02"), int(time.Until(p.Leaf.NotAfter).Hours()/24))
}

// Only the configure wizard uses this path. Dry-run validation substitutes
// a short-lived local test pair for absent managed files. Ordinary check
// never writes certificates and always validates the real configured pair.
func (p *Plan) PreviewCertificates(ctx context.Context) (func(), error) {
	var dir string
	cleanup := func() {
		if dir != "" {
			os.RemoveAll(dir)
		}
	}
	for _, c := range p.certs {
		_, a := os.Stat(c.CertFile)
		_, b := os.Stat(c.KeyFile)
		if !os.IsNotExist(a) || !os.IsNotExist(b) {
			continue
		}
		if dir == "" {
			var err error
			dir, err = os.MkdirTemp("", ".v2bx-preview-*")
			if err != nil {
				return cleanup, err
			}
			probe := conf.CertConfig{CertMode: "self", CertDomain: "localhost", CertFile: filepath.Join(dir, "check.crt"), KeyFile: filepath.Join(dir, "check.key")}
			if err = issue(ctx, probe); err != nil {
				return cleanup, err
			}
		}
		for i := range p.File.Nodes {
			t := p.File.Nodes[i].TLS
			if t != nil && t.Cert == c.CertFile && t.Key == c.KeyFile {
				t.Cert = filepath.Join(dir, "check.crt")
				t.Key = filepath.Join(dir, "check.key")
			}
		}
	}
	return cleanup, nil
}

func legoArgs(major int, c conf.CertConfig, dir string) []string {
	args := []string{"--path", dir, "--email", c.Email, "--domains", c.CertDomain, "--accept-tos"}
	if c.CertMode == "http" {
		args = append(args, "--http")
	} else {
		args = append(args, "--dns", c.Provider)
	}
	if major == 5 {
		return append([]string{"run", "--no-random-sleep", "--renew-days", "30"}, args...)
	}
	return append(args, "run")
}

func runLego(ctx context.Context, c conf.CertConfig, dir string) error {
	path := LegoPath()
	if path == "" {
		return errors.New("缺少 lego，请运行 V2bX acme-install 或安装 lego v4/v5")
	}
	if c.CertMode == "dns" && !ValidProvider(c.Provider) {
		return errors.New("DNS 服务商标识无效")
	}
	task, cancel := context.WithTimeout(ctx, 8*time.Minute)
	defer cancel()
	version, e := exec.CommandContext(task, path, "--version").Output()
	if e != nil {
		return errors.New("无法读取 lego 版本")
	}
	fields := strings.Fields(string(version))
	if len(fields) < 3 || fields[0] != "lego" || fields[1] != "version" {
		return errors.New("无法识别 lego 版本")
	}
	major := 0
	switch strings.Split(strings.TrimPrefix(fields[2], "v"), ".")[0] {
	case "4":
		major = 4
	case "5":
		major = 5
	default:
		return errors.New("请安装 lego v4 或 v5")
	}
	cmd := exec.CommandContext(task, path, legoArgs(major, c, dir)...)
	cmd.Env = os.Environ()
	if c.CertMode == "dns" {
		for k, v := range c.DNSEnv {
			if !ValidCredentialKey(k) || strings.ContainsAny(v, "\x00\r\n") {
				return errors.New("DNS 凭据变量名或内容无效")
			}
			cmd.Env = append(cmd.Env, k+"="+v)
		}
	}
	if e := cmd.Run(); e != nil {
		if task.Err() != nil {
			return task.Err()
		}
		if c.CertMode == "http" {
			return fmt.Errorf("HTTP 验证失败，请检查域名 A/AAAA、80 端口占用及入站放行，%w", e)
		}
		return fmt.Errorf("DNS 验证失败，请检查服务商、授权范围和 TXT 传播，%w", e)
	}
	return nil
}
