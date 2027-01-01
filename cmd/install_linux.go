package cmd

import (
	"errors"
	"github.com/spf13/cobra"
	"os"
)

// Use the installed manager for updates and interactive removal. In particular,
// an absent manager or a negative confirmation must not delete configuration.
func init() {
	var version string
	for _, name := range []string{"update", "uninstall"} {
		c := &cobra.Command{Use: name, Short: name + " via the installed V2bX manager", Args: cobra.NoArgs,
			RunE: func(*cobra.Command, []string) error {
				const manager = "/usr/bin/V2bX"
				binary, e := os.Executable()
				if e != nil {
					return e
				}
				self, e := os.Stat(binary)
				if e != nil {
					return e
				}
				m, e := os.Stat(manager)
				if e != nil || os.SameFile(m, self) {
					return errors.New("V2bX management script is not installed")
				}
				args := []string{name}
				if name == "update" && version != "" {
					args = append(args, version)
				}
				return runTool(manager, args...)
			}}
		if name == "update" {
			c.Flags().StringVar(&version, "version", "", "target release")
		}
		command.AddCommand(c)
	}
}
