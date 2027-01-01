package desuwa

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DesuwaDev/Desuwa-Core/service"
	"golang.org/x/net/proxy"
)

// TestPanelPolling exercises the real periodic controller without a local reload.
// The panel moves the port, rotates a user and returns a conditional response.
func TestPanelPolling(t *testing.T) {
	var phase, fetched atomic.Int32
	var pushes, conditional, statuses atomic.Int32
	const old = "fixture-alpha-012345"
	const next = "fixture-bravo-012345"
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("node_id") != "48" || r.Header.Get("X-V2bX-Core") != "desuwa" || r.Header.Get("X-V2bX-Features") != "audit,chains" {
			t.Error("identity or capability mismatch")
		}
		i := phase.Load()
		switch filepath.Base(r.URL.Path) {
		case "config":
			w.Header().Set("X-V2bX-Audit", "4")
			if i == 3 && r.Header.Get("If-None-Match") == "p2" {
				w.Header().Set("X-V2bX-Audit", "0")
				conditional.Add(1)
				w.WriteHeader(304)
				return
			}
			w.Header().Set("ETag", fmt.Sprintf("p%d", i))
			port := 19094
			if i > 0 {
				port = 19095
			}
			routes := "[]"
			if i == 4 {
				routes = `[{"action":"block","match":["127.0.0.1/32"]}]`
			}
			fmt.Fprintf(w, `{"protocol":"socks","server_port":%d,"port":19105,"routes":%s,"base_config":{"push_interval":5,"pull_interval":5}}`, port, routes)
		case "user":
			if i == 3 && r.Header.Get("If-None-Match") == "u2" {
				w.WriteHeader(304)
				return
			}
			w.Header().Set("ETag", fmt.Sprintf("u%d", i))
			if i == 6 {
				io.WriteString(w, `{"users":[]}`)
				fetched.Store(i)
				return
			}
			key := old
			if i > 0 {
				key = next
			}
			fmt.Fprintf(w, `{"users":[{"id":9,"uuid":%q,"speed_limit":16,"device_limit":3}]}`, key)
			fetched.Store(i)
		case "alivelist":
			io.WriteString(w, `{"alive":{}}`)
		default:
			switch filepath.Base(r.URL.Path) {
			case "push":
				pushes.Add(1)
			case "status":
				statuses.Add(1)
			}
			io.WriteString(w, `{"data":true}`)
		}
	}))
	defer api.Close()
	dst := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "ok") }))
	defer dst.Close()
	plan, e := Load(fixture(t, t.TempDir(), "cfg", fmt.Sprintf(`{"drain_seconds":1,"Nodes":[{"ApiHost":%q,"NodeID":48,"ApiKey":"test-only","Upgrade":false,"ListenIP":"127.0.0.1","NodeType":"socks","DesuwaOptions":{"allow_private":["127.0.0.1/32"]}}]}`, api.URL)))
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 55*time.Second)
	defer cancel()
	var host service.Host
	defer host.Close()
	if e = host.Start(ctx, plan.File, 0); e != nil {
		t.Fatal(e)
	}
	transfer := func(port int, key string) bool {
		d, e := proxy.SOCKS5("tcp", fmt.Sprintf("127.0.0.1:%d", port), &proxy.Auth{User: key, Password: key}, proxy.Direct)
		if e != nil {
			t.Fatal(e)
		}
		c := http.Client{Timeout: 750 * time.Millisecond, Transport: &http.Transport{DialContext: d.(proxy.ContextDialer).DialContext, DisableKeepAlives: true}}
		r, e := c.Get(dst.URL)
		if e != nil {
			return false
		}
		defer r.Body.Close()
		b, e := io.ReadAll(r.Body)
		return e == nil && string(b) == "ok"
	}
	until := func(desc string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(12 * time.Second); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
			if ok() {
				return
			}
		}
		t.Fatalf("timeout: %s (phase %d, fetched %d)", desc, phase.Load(), fetched.Load())
	}
	if !transfer(19094, old) {
		t.Fatal("no initial route")
	}
	occupied, e := net.Listen("tcp", "127.0.0.1:19095")
	if e != nil {
		t.Fatal(e)
	}
	defer occupied.Close()
	phase.Store(1)
	until("conflicting snapshot", func() bool { return fetched.Load() == 1 })
	time.Sleep(300 * time.Millisecond)
	if !transfer(19094, old) || transfer(19094, next) {
		t.Fatal("partly committed rejected snapshot")
	}
	occupied.Close()
	phase.Store(2)
	until("recovery", func() bool { return fetched.Load() == 2 && transfer(19095, next) })
	if transfer(19095, old) || transfer(19094, old) {
		t.Fatal("stale credentials or port survived")
	}
	phase.Store(3)
	until("conditional pull", func() bool { return conditional.Load() > 0 })
	if !transfer(19095, next) || pushes.Load() == 0 || statuses.Load() == 0 {
		t.Fatalf("missing data or reporting: push=%d status=%d", pushes.Load(), statuses.Load())
	}
	for _, step := range []struct {
		id      int32
		name    string
		allowed bool
	}{
		{4, "block route", false}, {5, "remove route", true},
		{6, "revoke all users", false}, {7, "restore users", true},
	} {
		phase.Store(step.id)
		until(step.name, func() bool {
			return fetched.Load() == step.id && transfer(19095, next) == step.allowed
		})
		if transfer(19095, old) {
			t.Fatal("revoked credential reappeared")
		}
		t.Log(step.name, "verified")
	}
	t.Log("occupied port preserved service, port and user rotated, 304 and reporting verified")
}
