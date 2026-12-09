package main

import (
	"fmt"
	"io"
	"os"
	"time"

	"github.com/spf13/cobra"

	"github.com/rmmartins/onduty/internal/collect"
	"github.com/rmmartins/onduty/internal/config"
	"github.com/rmmartins/onduty/internal/playbook"
	"github.com/rmmartins/onduty/internal/report"
	"github.com/rmmartins/onduty/playbooks"
)

type diagnoseOpts struct {
	noLLM  bool
	model  string
	format string
	output string
}

func newDiagnoseCmd() *cobra.Command {
	var o diagnoseOpts
	cmd := &cobra.Command{
		Use:   "diagnose",
		Short: "Collect read-only facts, run playbooks and report what is wrong",
		Long: "diagnose collects facts with read-only, allow-listed commands and file reads,\n" +
			"runs the built-in playbooks and reports what is wrong, with evidence.\n" +
			"Nothing on the machine is changed.",
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfgPath, _ := cmd.Flags().GetString("config")
			cfg, err := config.Load(cfgPath)
			if err != nil {
				return err
			}
			if o.model != "" { // flag beats config file and ONDUTY_LLM_MODEL
				cfg.LLM.Model = o.model
			}
			return runDiagnose(cmd, cfg, o)
		},
	}
	cmd.Flags().BoolVar(&o.noLLM, "no-llm", false, "do not call an LLM; report from playbooks only")
	cmd.Flags().StringVar(&o.model, "model", "", "LLM model to use (default from config, else claude-sonnet-5-5)")
	cmd.Flags().StringVarP(&o.format, "format", "f", "terminal", "output format: terminal, markdown, json")
	cmd.Flags().StringVarP(&o.output, "output", "o", "", "write the report to this file instead of stdout")
	return cmd
}

func runDiagnose(cmd *cobra.Command, cfg config.Config, o diagnoseOpts) error {
	format := report.Format(o.format)
	switch format {
	case report.Terminal, report.Markdown, report.JSON:
	default:
		return fmt.Errorf("unknown --format %q (terminal, markdown, json)", o.format)
	}
	pbs, err := playbook.Load(playbooks.FS)
	if err != nil {
		return fmt.Errorf("built-in playbooks: %w", err)
	}

	ctx := cmd.Context()
	facts := collect.RunAll(ctx, collect.DefaultEnv(), collect.Default())
	findings := playbook.EvaluateAll(pbs, facts)
	rep := report.Build(version, time.Now(), facts, len(pbs), findings)

	if o.noLLM {
		rep.SummaryNote = "LLM summary disabled (--no-llm)."
	} else {
		summarize(ctx, cfg, rep)
	}

	var w io.Writer = cmd.OutOrStdout()
	color := false
	if o.output != "" {
		f, err := os.OpenFile(o.output, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
		if err != nil {
			return err
		}
		defer f.Close()
		w = f
	} else if format == report.Terminal {
		color = isTerminal(os.Stdout) && os.Getenv("NO_COLOR") == ""
	}
	return report.Render(w, rep, format, color)
}

func isTerminal(f *os.File) bool {
	st, err := f.Stat()
	return err == nil && st.Mode()&os.ModeCharDevice != 0
}
