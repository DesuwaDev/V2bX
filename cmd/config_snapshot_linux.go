//go:build linux

package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/InazumaV/V2bX/common/json5"
	"github.com/InazumaV/V2bX/core/desuwa"
	"github.com/InazumaV/V2bX/example"
	"github.com/spf13/cobra"
	"golang.org/x/sys/unix"
)

const configPath = "/etc/V2bX/config.json"

type entry = map[string]any
type configSnapshot struct {
	data []byte
	info os.FileInfo
}

func snapshot(path string) (configSnapshot, error) {
	var snap configSnapshot
	info, e := os.Lstat(path)
	if os.IsNotExist(e) {
		return snap, nil
	}
	if e != nil {
		return snap, e
	}
	if !info.Mode().IsRegular() || info.Size() > 8<<20 {
		return snap, errors.New("配置必须是 8 MiB 以内的普通文件")
	}
	data, e := os.ReadFile(path)
	return configSnapshot{data, info}, e
}
func (s configSnapshot) userConfig() bool { return s.info != nil && !example.Pristine(s.data) }
func (s configSnapshot) verify(path string) error {
	current, err := snapshot(path)
	if err != nil {
		return err
	}
	if (s.info == nil) != (current.info == nil) || s.info != nil && !os.SameFile(s.info, current.info) || !bytes.Equal(s.data, current.data) {
		return errors.New("填写期间配置已被其他进程修改，已取消保存")
	}
	return nil
}
func (s configSnapshot) document() (entry, []any, error) {
	var root entry
	d := json.NewDecoder(json5.NewTrimNodeReader(bytes.NewReader(s.data)))
	d.UseNumber()
	if d.Decode(&root) != nil || d.Decode(new(any)) != io.EOF {
		return nil, nil, errors.New("原配置无法解析，请先检查文件")
	}
	nodes, ok := root["Nodes"].([]any)
	if !ok || len(nodes) == 0 {
		return nil, nil, errors.New("需要使用 Nodes 数组的 V2bX 配置")
	}
	return root, nodes, nil
}
func (s configSnapshot) save(path string, data []byte, validate func(string) error) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".V2bX-config-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if _, err = f.Write(data); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	folder, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer folder.Close()
	if err = unix.Flock(int(folder.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		return errors.New("配置正在由另一个向导保存")
	}
	if err = s.verify(path); err != nil {
		return err
	}
	if validate != nil {
		if err = validate(f.Name()); err != nil {
			return fmt.Errorf("未替换原配置，%w", err)
		}
	}
	if err = s.verify(path); err != nil {
		return err
	}
	if s.userConfig() {
		backup := path + ".bak." + time.Now().Format("20060102-150405.000000000")
		file, e := os.OpenFile(backup, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e != nil {
			return e
		}
		if _, e = file.Write(s.data); e == nil {
			e = file.Sync()
		}
		end := file.Close()
		if e != nil || end != nil {
			os.Remove(backup)
			return errors.Join(e, end)
		}
		fmt.Fprintln(os.Stderr, "原配置已备份到", backup)
	}
	if err = os.Rename(f.Name(), path); err != nil {
		return err
	}
	return folder.Sync()
}

func inspect(path string) error {
	s, err := snapshot(path)
	if err != nil {
		return err
	}
	if !s.userConfig() {
		fmt.Println("尚未配置节点，请运行 V2bX configure --check-panel")
		return nil
	}
	p, err := desuwa.Load(path)
	if err != nil {
		return err
	}
	fmt.Println("本地生效配置 · 面板下发的 DNS 计划优先，地址族过滤仍然保留")
	for i, n := range p.File.Nodes {
		family := n.DomainStrategy
		if family == "" {
			family = "自动"
		}
		port := "跟随面板"
		id := 0
		if n.Panel != nil {
			id = n.Panel.ID
			if n.Panel.Link != nil && n.Panel.Link.Port != 0 {
				port = fmt.Sprint(n.Panel.Link.Port)
			}
		} else {
			port = n.Listen
		}
		fmt.Printf("[%d] %s  ID %d  监听 %s  端口 %s\n", i+1, n.Protocol, id, n.ListenIP, port)
		fmt.Printf("    域名策略 %s  UDP %t  TFO %t", family, n.UDP, n.FastOpen)
		for _, v := range n.Deny {
			if v == "::/0" {
				fmt.Print("  禁止 IPv6 目标")
			} else if v == "0.0.0.0/0" {
				fmt.Print("  禁止 IPv4 目标")
			}
		}
		fmt.Println()
		if n.Panel != nil {
			fmt.Printf("    路由 %t  链路 %t  审计 %t\n", n.Panel.Routing, n.Panel.Chains, n.Panel.Audit)
		}
		if n.TLS != nil {
			fmt.Println("    证书", n.TLS.Cert, desuwa.CertificateInfo(n.TLS.Cert, n.TLS.Key))
		}
	}
	return nil
}

func init() {
	for _, action := range []string{"inspect", "certificates", "is-example"} {
		var path string
		c := &cobra.Command{Use: action, Args: cobra.NoArgs, Hidden: action == "is-example", RunE: func(_ *cobra.Command, _ []string) error {
			switch action {
			case "inspect":
				return inspect(path)
			case "is-example":
				s, e := snapshot(path)
				if e != nil || s.info == nil || s.userConfig() {
					return errors.New("not the packaged sample")
				}
				return nil
			}
			s, e := snapshot(path)
			if e != nil {
				return e
			}
			if !s.userConfig() {
				return errors.New("未配置节点")
			}
			p, e := desuwa.Load(path)
			if e != nil {
				return e
			}
			if e = p.Certificates(context.Background()); e != nil {
				return e
			}
			return inspect(path)
		}}
		c.Flags().StringVarP(&path, "config", "c", configPath, "配置文件路径")
		command.AddCommand(c)
	}
}
