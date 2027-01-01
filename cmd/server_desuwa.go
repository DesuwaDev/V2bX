package cmd

import (
	"context"
	"fmt"
	"github.com/DesuwaDev/Desuwa-Core/service"
	"github.com/InazumaV/V2bX/api/panel"
	"github.com/InazumaV/V2bX/core/desuwa"
	"github.com/InazumaV/V2bX/module"
	"github.com/spf13/cobra"
	"log"
	"os"
	"os/signal"
	"runtime/debug"
	"syscall"
	"time"
)

func init() {
	intro = "Desuwa Core " + service.Features()
	var path, controlDir string
	var watch, online bool
	var wait time.Duration
	server := &cobra.Command{Use: "server", Aliases: []string{"run"}, Short: "Start the embedded Desuwa server", Args: cobra.NoArgs}
	check := &cobra.Command{Use: "check", Short: "Validate configuration without binding node ports", Args: cobra.NoArgs}
	for _, cmd := range []*cobra.Command{server, check} {
		cmd.Flags().StringVarP(&path, "config", "c", "/etc/V2bX/config.json", "configuration path")
		command.AddCommand(cmd)
	}
	server.Flags().BoolVarP(&watch, "watch", "w", true, "reload changed configuration files")
	server.Flags().StringVar(&controlDir, "reload-dir", "", "private readiness and reload directory")
	server.Flags().DurationVar(&wait, "panel-wait", 0, "retry transient panel errors during startup")
	check.Flags().BoolVar(&online, "panel", false, "also check XBoard snapshots")
	server.Run = func(*cobra.Command, []string) { runIntegrated(path, controlDir, false, false, watch, wait) }
	check.Run = func(*cobra.Command, []string) { runIntegrated(path, "", true, online, false, 0) }
}
func runIntegrated(path, controlDir string, check, online, watch bool, wait time.Duration) {
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer cancel()
	panel.ProgramVersion = version
	if err := integrated(ctx, path, controlDir, check, online, watch, wait); err != nil {
		if !check {
			module.Started(err)
		}
		log.Print(err)
		os.Exit(1)
	}
}
func integrated(ctx context.Context, path, controlDir string, check, online, watch bool, wait time.Duration) error {
	old := debug.SetMemoryLimit(-1)
	debug.SetMemoryLimit(service.MemoryBudget(0, old))
	defer debug.SetMemoryLimit(old)
	plan, err := desuwa.Load(path)
	if err != nil {
		return err
	}
	debug.SetMemoryLimit(service.MemoryBudget(plan.File.MemoryMB, old))
	if check {
		return checkPlan(ctx, plan, online)
	}
	if plan.Log.Output != "" {
		out, e := os.OpenFile(plan.Log.Output, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
		if e != nil {
			return e
		}
		defer out.Close()
		log.SetOutput(out)
	}
	var endpoint *service.Control
	var requests <-chan service.Request
	if controlDir != "" {
		endpoint, err = service.OpenControl(controlDir)
		if err != nil {
			return err
		}
		defer endpoint.Close()
		requests = endpoint.Requests
	}
	reload := make(chan os.Signal, 4)
	signal.Notify(reload, syscall.SIGHUP, syscall.SIGUSR1)
	defer signal.Stop(reload)
	if err = plan.Certificates(ctx); err != nil {
		return err
	}
	var changesAPI <-chan desuwa.Switch
	var api *desuwa.Controller
	if plan.Control.Listen != "" {
		api, err = desuwa.OpenController(plan, version)
		if err != nil {
			return err
		}
		defer api.Close()
		changesAPI = api.Changes()
	}
	var host service.Host
	defer host.Close()
	if err = host.Start(ctx, plan.File, wait); err != nil {
		return err
	}
	if endpoint != nil {
		go endpoint.Serve(ctx)
	}
	module.Started(nil)
	log.Printf("V2bX ready core=desuwa nodes=%d", len(plan.File.Nodes))
	daily := time.NewTicker(24 * time.Hour)
	defer daily.Stop()
	var changes <-chan time.Time
	if watch {
		poll := time.NewTicker(2 * time.Second)
		defer poll.Stop()
		changes = poll.C
	}
	refresh := time.NewTimer(time.Hour)
	defer refresh.Stop()
	schedule := func() {
		refresh.Stop()
		if plan.Refresh != 0 {
			refresh.Reset(plan.Refresh)
		}
	}
	schedule()
	seen := desuwa.Stamp(plan.Paths)
	var retryAt time.Time
	var retryDelay time.Duration
	update := func(req context.Context) bool {
		next, e := desuwa.Load(path)
		if e == nil && next.Control != plan.Control {
			e = fmt.Errorf("controller change requires restart")
		}
		if e == nil && next.Log.Output != plan.Log.Output {
			e = fmt.Errorf("log output change requires restart")
		}
		if e == nil {
			e = next.Certificates(req)
		}
		if e == nil {
			e = host.Replace(req, next.File)
		}
		if e != nil {
			log.Printf("reload rejected: %v", e)
			return false
		}
		plan = next
		if api != nil {
			api.Publish(plan)
		}
		schedule()
		seen = desuwa.Stamp(plan.Paths)
		retryDelay = 0
		retryAt = time.Time{}
		debug.SetMemoryLimit(service.MemoryBudget(plan.File.MemoryMB, old))
		log.Print("configuration reloaded")
		return true
	}
	for {
		select {
		case <-ctx.Done():
			return nil
		case change := <-changesAPI:
			plan = change.Apply(ctx, api, plan, &host)
			continue
		case req := <-requests:
			req.Reply <- update(req.Context)
			continue
		case sig := <-reload:
			if sig == syscall.SIGUSR1 {
				host.LogCounters(debug.SetMemoryLimit(-1))
				continue
			}
		case <-daily.C:
			if e := plan.Certificates(ctx); e != nil {
				log.Printf("certificate renewal: %v", e)
			}
			continue
		case <-refresh.C:
			if !update(ctx) {
				refresh.Reset(time.Minute)
			}
			continue
		case <-changes:
			// Retry a file change rejected during a partial write or panel outage.
			// A different stamp always bypasses the backoff.
			if next := desuwa.Stamp(plan.Paths); next != seen {
				seen = next
				retryDelay = 0
			} else if retryDelay == 0 || time.Now().Before(retryAt) {
				continue
			}
			if !update(ctx) {
				retryDelay = min(time.Minute, max(2*time.Second, retryDelay*2))
				retryAt = time.Now().Add(retryDelay)
			}
			continue
		}
		update(ctx)
	}
}

func checkPlan(ctx context.Context, plan *desuwa.Plan, online bool) error {
	// A validation request must never initiate upgrades or issue certificates.
	for i := range plan.File.Nodes {
		if p := plan.File.Nodes[i].Panel; p != nil && p.Link != nil {
			p.Link.Report = new(service.PolicyReport)
			p.Link.Upgrade = false
			p.Link.Events = panel.Notifications{}
		}
	}
	if err := service.Check(ctx, plan.File, online); err != nil {
		return err
	}
	for i, n := range plan.File.Nodes {
		if n.Panel == nil || n.Panel.Link == nil {
			continue
		}
		r := n.Panel.Link.Report
		if r == nil || r.DNSSource == "" {
			continue
		}
		family := r.DomainStrategy
		if family == "" {
			family = "auto"
		}
		fmt.Printf("node[%d] dns=%s strategy=%s block_groups(local=%d panel=%d)\n", i, r.DNSSource, family, r.LocalBlocks, r.PanelBlocks)
	}
	fmt.Printf("configuration OK, core=desuwa nodes=%d panel=%t\n", len(plan.File.Nodes), online)
	return nil
}
