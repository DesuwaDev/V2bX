package cmd

import (
	"errors"
	"fmt"
	"github.com/spf13/cobra"
	"os"
	"os/exec"
)

func runTool(name string, args ...string) error {
	// Minimal containers may omit PATH entirely or leave out /sbin.
	for _, dir := range []string{"/sbin/", "/usr/sbin/", "/usr/bin/", "/bin/"} {
		if f, e := os.Stat(dir + name); e == nil && f.Mode().IsRegular() && f.Mode()&0111 != 0 {
			name = dir + name
			break
		}
	}
	c := exec.Command(name, args...)
	c.Env = append(os.Environ(), "PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin")
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := c.Run(); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}

func serviceAction(action string) error {
	if _, err := os.Stat("/run/systemd/system"); err == nil {
		if action == "log" {
			return runTool("journalctl", "-u", "V2bX.service", "-n", "100", "--no-pager", "-f")
		}
		return runTool("systemctl", "--no-pager", action, "V2bX.service")
	}
	if _, err := os.Stat("/run/openrc/softlevel"); err == nil {
		if action == "log" {
			return runTool("tail", "-n", "100", "-f", "/var/log/V2bX.log")
		}
		return runTool("rc-service", "V2bX", action)
	}
	return errors.New("no running OpenRC or systemd detected; use V2bX server -c /etc/V2bX/config.json in the foreground")
}
func init() {
	for _, action := range []string{"start", "stop", "restart", "status", "log"} {
		command.AddCommand(&cobra.Command{Use: action, Short: "V2bX service: " + action, Args: cobra.NoArgs,
			RunE: func(*cobra.Command, []string) error { return serviceAction(action) }})
	}
}
