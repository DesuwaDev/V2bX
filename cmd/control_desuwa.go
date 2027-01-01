package cmd

import (
	"fmt"
	"os"
	"time"

	"github.com/DesuwaDev/Desuwa-Core/service"
	"github.com/spf13/cobra"
)

func init() {
	var dir string
	var pid int
	var wait time.Duration
	ready := &cobra.Command{Use: "ready", Args: cobra.NoArgs, Short: "Wait for the running generation"}
	reload := &cobra.Command{Use: "reload", Args: cobra.NoArgs, Short: "Reload and wait for confirmation"}
	for _, c := range []*cobra.Command{ready, reload} {
		c.Flags().StringVar(&dir, "reload-dir", "/run/V2bX", "private server control directory")
		command.AddCommand(c)
	}
	ready.Flags().IntVar(&pid, "pid", 0, "expected server PID")
	ready.Flags().DurationVar(&wait, "wait", 15*time.Second, "readiness deadline")
	finish := func(e error) {
		if e != nil {
			fmt.Fprintln(os.Stderr, e)
			os.Exit(1)
		}
	}
	ready.Run = func(*cobra.Command, []string) { finish(service.WaitReady(dir, pid, wait)) }
	reload.Run = func(*cobra.Command, []string) { finish(service.RequestReload(dir)) }
}
