package desuwa

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"github.com/DesuwaDev/Desuwa-Core/service"
	"github.com/InazumaV/V2bX/conf"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"
)

func (p *Plan) certificate(n *service.Node, c conf.CertConfig) error {
	switch c.CertMode {
	case "", "none":
		return nil
	case "file", "http", "dns", "self":
	default:
		return errors.New("unknown CertMode")
	}
	if c.CertFile == "" || c.KeyFile == "" || filepath.Clean(c.CertFile) == filepath.Clean(c.KeyFile) {
		return errors.New("set distinct CertFile and KeyFile")
	}
	n.TLS = &service.Certificate{Cert: c.CertFile, Key: c.KeyFile}
	n.RejectSNI = c.RejectUnknownSni
	if c.CertMode != "file" {
		for _, other := range p.certs {
			if c.CertFile == other.CertFile || c.KeyFile == other.KeyFile || c.CertFile == other.KeyFile || c.KeyFile == other.CertFile {
				if !reflect.DeepEqual(other, c) {
					return errors.New("不同证书不能共用输出路径")
				}
				return nil
			}
		}
		p.certs = append(p.certs, c)
	}
	return nil
}

func writePrivate(name string, data []byte, mode os.FileMode) error {
	f, err := os.CreateTemp(filepath.Dir(name), ".v2bx-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if err = f.Chmod(mode); err != nil {
		return err
	}
	if _, err = f.Write(data); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), name)
}

func issue(ctx context.Context, c conf.CertConfig) error {
	host := c.CertDomain
	if !ValidCertHost(host, c.CertMode == "dns", c.CertMode == "self") || strings.ContainsAny(host, "/\\ \t\r\n") || strings.HasPrefix(host, "-") {
		return errors.New("invalid CertDomain")
	}
	_, e1 := os.Stat(c.CertFile)
	_, e2 := os.Stat(c.KeyFile)
	if (e1 == nil) != (e2 == nil) {
		return errors.New("incomplete certificate pair")
	}
	if e1 == nil {
		b, e := os.ReadFile(c.CertFile)
		if e != nil {
			return e
		}
		block, _ := pem.Decode(b)
		if block == nil {
			return errors.New("invalid certificate")
		}
		cert, e := x509.ParseCertificate(block.Bytes)
		if e != nil {
			return e
		}
		if !covers(cert, host) {
			return errors.New("已有证书未覆盖指定域名，请使用独立路径")
		}
		if _, e := tls.LoadX509KeyPair(c.CertFile, c.KeyFile); e != nil {
			return errors.New("当前证书和私钥不匹配")
		}
		if time.Until(cert.NotAfter) > 30*24*time.Hour {
			return nil
		}
		if c.CertMode == "self" && cert.CheckSignature(cert.SignatureAlgorithm, cert.RawTBSCertificate, cert.Signature) != nil {
			return errors.New("refusing to replace a CA-issued certificate in self mode")
		}
	} else if !os.IsNotExist(e1) || !os.IsNotExist(e2) {
		return errors.New("certificate paths inaccessible")
	}
	var crt, key []byte
	if c.CertMode == "self" {
		k, e := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if e != nil {
			return e
		}
		serial, e := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
		if e != nil {
			return e
		}
		t := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: host}, NotBefore: time.Now().Add(-5 * time.Minute), NotAfter: time.Now().AddDate(5, 0, 0), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
		if ip := net.ParseIP(host); ip != nil {
			t.IPAddresses = []net.IP{ip}
		} else {
			t.DNSNames = []string{host}
		}
		der, e := x509.CreateCertificate(rand.Reader, t, t, &k.PublicKey, k)
		if e != nil {
			return e
		}
		pk, e := x509.MarshalECPrivateKey(k)
		if e != nil {
			return e
		}
		crt = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
		key = pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: pk})
	} else {
		if c.Email == "" || c.CertMode == "dns" && c.Provider == "" {
			return errors.New("missing ACME account or DNS provider")
		}
		dir := filepath.Join(filepath.Dir(c.CertFile), ".v2bx-acme")
		if e := os.MkdirAll(dir, 0700); e != nil {
			return e
		}
		if e := runLego(ctx, c, dir); e != nil {
			return e
		}
		stem := filepath.Join(dir, "certificates", strings.ReplaceAll(host, "*", "_"))
		var e error
		if crt, e = os.ReadFile(stem + ".crt"); e != nil {
			return e
		}
		if key, e = os.ReadFile(stem + ".key"); e != nil {
			return e
		}
	}
	pair, e := tls.X509KeyPair(crt, key)
	if e != nil || pair.Leaf == nil || !covers(pair.Leaf, host) || time.Now().Before(pair.Leaf.NotBefore) || time.Now().After(pair.Leaf.NotAfter) {
		return errors.New("invalid replacement certificate")
	}
	var previous []byte
	if e2 == nil {
		previous, e = os.ReadFile(c.KeyFile)
		if e != nil {
			return e
		}
	}
	if e = writePrivate(c.KeyFile, key, 0600); e != nil {
		return e
	}
	if e = writePrivate(c.CertFile, crt, 0644); e != nil {
		if e2 == nil {
			return errors.Join(e, writePrivate(c.KeyFile, previous, 0600))
		}
		return errors.Join(e, os.Remove(c.KeyFile))
	}
	return nil
}
func (p *Plan) Certificates(ctx context.Context) error {
	return p.Provision(ctx, nil)
}

// Provision limits a wizard operation to the selected output paths; scheduled
// renewal and explicit full maintenance pass nil to process all managed pairs.
func (p *Plan) Provision(ctx context.Context, selected map[string]bool) error {
	for _, c := range p.certs {
		if selected != nil && !selected[c.CertFile] {
			continue
		}
		if e := issue(ctx, c); e != nil {
			return e
		}
	}
	return nil
}
