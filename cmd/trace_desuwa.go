package cmd

import (
	"context"
	"fmt"
	"runtime/debug"
	"time"

	"github.com/DesuwaDev/Desuwa-Core/service"
	"github.com/InazumaV/V2bX/api/panel"
	"github.com/InazumaV/V2bX/core/desuwa"
	"github.com/spf13/cobra"
)

func init() {
	var path string
	var probe service.Trace
	var online bool
	trace := &cobra.Command{Use: "trace", Short: "Test one supplied destination against the node routing policy without dialing it", Args: cobra.NoArgs}
	trace.Flags().StringVarP(&path, "config", "c", "/etc/V2bX/config.json", "configuration path")
	trace.Flags().BoolVar(&online, "panel", false, "also fetch and merge XBoard policy")
	trace.Flags().StringVar(&probe.Target, "target", "", "numeric destination IP:port, e.g. 1.1.1.1:443")
	trace.Flags().StringVar(&probe.Domain, "domain", "", "optional original domain for the supplied resolved IP")
	trace.Flags().StringVar(&probe.Source, "source", "", "authenticated peer IP:port for source-based rules")
	trace.Flags().StringVar(&probe.Network, "network", "tcp", "tcp or udp")
	trace.RunE = func(cmd *cobra.Command, args []string) error {
		if probe.Target == "" {
			return fmt.Errorf("请指定 --target IP:端口")
		}
		previous := debug.SetMemoryLimit(-1)
		debug.SetMemoryLimit(service.MemoryBudget(0, previous))
		defer debug.SetMemoryLimit(previous)
		ctx, stop := context.WithTimeout(cmd.Context(), 60*time.Second)
		defer stop()
		panel.ProgramVersion = version
		plan, e := desuwa.Load(path)
		if e != nil {
			return e
		}
		for i := range plan.File.Nodes {
			copy := probe
			plan.File.Nodes[i].Trace = &copy
		}
		if e = checkPlan(ctx, plan, online); e != nil {
			return e
		}
		for i, n := range plan.File.Nodes {
			fmt.Printf("[%d] %s %s  %s\n", i+1, n.Protocol, probe.Network, n.Trace.Action)
		}
		fmt.Println("仅模拟节点地址与路由策略。未连接目标，不含用户专属链路、协议内容识别、实时 DNS 和连通性检查。")
		return nil
	}
	command.AddCommand(trace)
}
