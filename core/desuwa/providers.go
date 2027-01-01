package desuwa

import (
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

type metaFilter struct {
	Filter      string
	Exclude     string `yaml:"exclude-filter"`
	ExcludeType string `yaml:"exclude-type"`
}
type metaSource struct {
	Type, Path, URL, SHA256 string
	Interval                int
	Payload                 []metaProxy
	Filter                  metaFilter `yaml:",inline"`
}

var errSource = errors.New("invalid proxy provider, unsupported option or empty selection")

func (f metaFilter) match() (func(metaProxy) bool, error) {
	if len(f.Filter)+len(f.Exclude)+len(f.ExcludeType) > 1024 || strings.ContainsAny(f.Filter+f.Exclude, "`") {
		return nil, errSource
	}
	include, e := regexp.Compile(f.Filter)
	if e != nil {
		return nil, errSource
	}
	exclude, e := regexp.Compile(f.Exclude)
	if e != nil {
		return nil, errSource
	}
	return func(v metaProxy) bool {
		typ := strings.ToLower(v.Type)
		if typ == "ss" {
			typ = "shadowsocks"
		}
		if typ == "" {
			return false
		}
		return include.MatchString(v.Name) && (f.Exclude == "" || !exclude.MatchString(v.Name)) &&
			!strings.Contains("|"+strings.ToLower(f.ExcludeType)+"|", "|"+typ+"|") && !strings.Contains("|"+strings.ToLower(f.ExcludeType)+"|", "|"+strings.ToLower(v.Type)+"|")
	}, nil
}
func (s metaSource) read(p *Plan, dir string) ([]metaProxy, error) {
	if s.Interval < 0 || s.Interval > 2592000 {
		return nil, errSource
	}
	var data []byte
	var e error
	switch s.Type {
	case "inline":
		if s.URL != "" || s.Path != "" || s.SHA256 != "" || s.Interval != 0 {
			return nil, errSource
		}
		return s.Payload, nil
	case "file":
		if s.URL != "" || s.Path == "" || s.SHA256 != "" || len(s.Payload) != 0 {
			return nil, errSource
		}
		file := s.Path
		if !filepath.IsAbs(file) {
			file = filepath.Join(dir, file)
		}
		data, e = p.read(file)
	case "http":
		if len(s.Payload) != 0 {
			return nil, errSource
		}
		set := singSet{URL: s.URL, Hash: s.SHA256}
		if s.Interval > 0 {
			set.Interval = (time.Duration(s.Interval) * time.Second).String()
		}
		data, _, e = p.remoteSet(set)
	default:
		return nil, errSource
	}
	if e != nil || len(data) > 2<<20 {
		return nil, errSource
	}
	var doc struct{ Proxies []metaProxy }
	if strictYAML(data, &doc) != nil {
		return nil, errSource
	}
	return doc.Proxies, nil
}

// Expand sources before compiling. Only groups can address provider nodes.
// A remote name never binds an explicit user rule or another source's entry.
func (m *metaProfile) expandSources(p *Plan, path string) error {
	if len(m.Sources) > 16 || len(m.Proxies)+len(m.Groups) > 128 {
		return errSource
	}
	const prefix = "_desuwa_source_"
	names := make([]string, 0, len(m.Sources))
	for name := range m.Sources {
		if name == "" {
			return errSource
		}
		names = append(names, name)
	}
	sort.Strings(names)
	original := m.Proxies
	types := map[string]string{"DIRECT": "direct", "REJECT": "reject", "REJECT-DROP": "rejectdrop"}
	for _, v := range original {
		if strings.HasPrefix(v.Name, prefix) {
			return errSource
		}
		types[v.Name] = v.Type
	}
	for _, g := range m.Groups {
		types[g.Name] = g.Type
	}
	type entry struct {
		v   metaProxy
		tag string
	}
	cache := map[string][]entry{}
	for i := range m.Groups {
		g := &m.Groups[i]
		if strings.HasPrefix(g.Name, prefix) || strings.HasPrefix(g.Default, prefix) || len(g.Use) > 16 {
			return errSource
		}
		for _, name := range g.Proxies {
			if strings.HasPrefix(name, prefix) {
				return errSource
			}
		}
		if g.All || g.AllSources {
			g.Use = names
		}
		if !g.All && !g.AllNodes && len(g.Use) == 0 && g.Match == (metaFilter{}) {
			continue
		}
		keep, e := g.Match.match()
		if e != nil {
			return e
		}
		if g.Match.Exclude != "" || g.Match.ExcludeType != "" {
			except := g.Match
			except.Filter = ""
			allow, e := except.match()
			if e != nil {
				return e
			}
			explicit := g.Proxies[:0]
			for _, name := range g.Proxies {
				if types[name] == "" {
					return errSource
				}
				if allow(metaProxy{Name: name, Type: types[name]}) {
					explicit = append(explicit, name)
				}
			}
			g.Proxies = explicit
		}
		if g.All || g.AllNodes {
			for _, v := range original {
				if keep(v) {
					g.Proxies = append(g.Proxies, v.Name)
				}
			}
		}
		def := g.Default
		used := map[string]bool{}
		for _, name := range g.Use {
			src, ok := m.Sources[name]
			if !ok || used[name] {
				return errSource
			}
			used[name] = true
			if _, ok := cache[name]; !ok {
				list, e := src.read(p, filepath.Dir(path))
				if e != nil || len(list) == 0 || len(list) > 512 {
					return errSource
				}
				accept, e := src.Filter.match()
				if e != nil {
					return e
				}
				seen := map[string]bool{}
				cache[name] = nil
				for _, v := range list {
					if len(v.Name) > 256 || v.Name == "" || seen[v.Name] || strings.HasPrefix(v.Name, prefix) || metaTag(v.Name) != v.Name {
						return errSource
					}
					seen[v.Name] = true
					if !accept(v) {
						continue
					}
					switch v.Type {
					case "http", "socks5", "ss", "vmess", "vless", "trojan", "hysteria", "hysteria2", "tuic", "anytls":
					default:
						return errSource
					}
					cache[name] = append(cache[name], entry{v: v})
					if len(cache[name]) > 128 {
						return errSource
					}
				}
				if len(cache[name]) == 0 {
					return errSource
				}
			}
			for j := range cache[name] {
				item := &cache[name][j]
				if !keep(item.v) {
					continue
				}
				if item.tag == "" {
					if len(m.Proxies)+len(m.Groups) >= 128 {
						return errSource
					}
					v := item.v
					item.tag = fmt.Sprintf("%s%d", prefix, len(m.Proxies))
					if p.Control.Listen != "" {
						if p.display == nil {
							p.display = map[string]string{}
						}
						p.display[item.tag] = name + " / " + v.Name
					}
					v.Name = item.tag
					m.Proxies = append(m.Proxies, v)
				}
				if def == item.v.Name {
					for _, v := range g.Proxies {
						if v == def {
							return errSource
						}
					}
					if g.Default != def {
						return errSource
					}
					g.Default = item.tag
				}
				g.Proxies = append(g.Proxies, item.tag)
			}
		}
		if len(g.Proxies) == 0 || len(g.Proxies) > 64 {
			return errSource
		}
	}
	if len(cache) != len(m.Sources) {
		return errors.New("proxy provider missing from group use")
	}
	return nil
}
