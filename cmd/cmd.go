package cmd

import (
	log "github.com/sirupsen/logrus"
	"os"

	_ "github.com/InazumaV/V2bX/module/upgrade"
	"github.com/spf13/cobra"
)

var command = &cobra.Command{
	Use:           "V2bX",
	SilenceUsage:  true,
	SilenceErrors: true,
}

func Run() {
	err := command.Execute()
	if err != nil {
		log.WithField("err", err).Error("Execute command failed")
		os.Exit(1)
	}
}
