package main

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/rmmartins/onduty/internal/config"
)

type diagnoseOpts struct {
	noLLM  bool
	format string
	output string
}

func newDiagnoseCmd() *cobra.Command {
	var o diagnoseOpts
	cmd := &cobra.Command{
		Use:   "diagnose",
		Short: "Collect read-only facts, run playbooks and report what is wrong",
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfgPath, _ := cmd.Flags().GetString("config")
			cfg, err := config.Load(cfgPath)
			if err != nil {
				return err
			}
			switch o.format {
			case "terminal", "markdown", "json":
			default:
				return fmt.Errorf("unknown --format %q (terminal, markdown, json)", o.format)
			}
			_ = cfg
			return errors.New("diagnose: not implemented yet")
		},
	}
	cmd.Flags().BoolVar(&o.noLLM, "no-llm", false, "do not call an LLM; report from playbooks only")
	cmd.Flags().StringVarP(&o.format, "format", "f", "terminal", "output format: terminal, markdown, json")
	cmd.Flags().StringVarP(&o.output, "output", "o", "", "write the report to this file instead of stdout")
	return cmd
}
