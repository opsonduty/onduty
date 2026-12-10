package main

import (
	"fmt"
	"github.com/spf13/cobra"
)

// version is set at build time: -ldflags "-X main.version=v0.1.0".
var version = "dev"

func newRootCmd() *cobra.Command {
	root := &cobra.Command{
		Use:           "onduty",
		Short:         "A senior sysadmin on call for every Linux box",
		Long:          "onduty diagnoses a plain Linux server from read-only facts (/proc, /sys, logs,\nsystemd) and explains what is wrong, with evidence for every claim.",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.PersistentFlags().String("config", "", "config file (default ~/.config/onduty/config.yaml)")
	root.AddCommand(newDiagnoseCmd(), newVersionCmd(), newFactsCmd())
	return root
}

func newVersionCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print the onduty version",
		Run: func(cmd *cobra.Command, _ []string) {
			fmt.Fprintln(cmd.OutOrStdout(), "onduty", version)
		},
	}
}
