package desuwa

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"
)

var errRemote = errors.New("remote rule-set download, size or integrity check failed")

// Only locally authored profiles may name a URL. No redirects, cookies,
// environment proxies, decompression or URLs in error messages.
func (p *Plan) remoteSet(set singSet) ([]byte, string, error) {
	u, e := url.Parse(set.URL)
	if e != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Fragment != "" || len(set.URL) > 2048 {
		return nil, "", errRemote
	}
	interval := 24 * time.Hour
	if set.Interval != "" {
		interval, e = time.ParseDuration(set.Interval)
		if e != nil || interval < time.Minute || interval > 30*24*time.Hour {
			return nil, "", errors.New("remote update_interval must be between 1m and 720h")
		}
	}
	if p.Refresh == 0 || interval < p.Refresh {
		p.Refresh = interval
	}
	if p.remote == nil {
		p.remote = map[string][]byte{}
		p.deadline = time.Now().Add(15 * time.Second)
	}
	data, ok := p.remote[set.URL]
	if !ok {
		if len(p.remote) >= 16 || p.received >= 8<<20 {
			return nil, "", errRemote
		}
		ctx, cancel := context.WithDeadline(context.Background(), p.deadline)
		defer cancel()
		req, e := http.NewRequestWithContext(ctx, "GET", set.URL, nil)
		if e != nil {
			return nil, "", errRemote
		}
		tr := &http.Transport{DisableCompression: true, DisableKeepAlives: true, MaxResponseHeaderBytes: 32768}
		client := &http.Client{Transport: tr, Timeout: 6 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		if p.remoteClient != nil {
			client.Transport = p.remoteClient.Transport
		}
		res, e := client.Do(req)
		if e != nil {
			return nil, "", errRemote
		}
		defer res.Body.Close()
		limit := min(2<<20, (8<<20)-p.received)
		if res.StatusCode != 200 || res.ContentLength > int64(limit) {
			return nil, "", errRemote
		}
		data, e = io.ReadAll(io.LimitReader(res.Body, int64(limit)+1))
		if e != nil || len(data) == 0 || len(data) > limit {
			return nil, "", errRemote
		}
		p.received += len(data)
		p.remote[set.URL] = data
	}
	if set.Hash != "" {
		digest := sha256.Sum256(data)
		if !strings.EqualFold(hex.EncodeToString(digest[:]), set.Hash) {
			return nil, "", errRemote
		}
	}
	return data, path.Ext(u.Path), nil
}
