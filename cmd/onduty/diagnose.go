package main

import (
	"fmt"
	"io"
	"os"
	"os/user"
	"slices"
	"strconv"
	"time"

	"github.com/spf13/cobra"

	"github.com/opsonduty/onduty/internal/collect"
	"github.com/opsonduty/onduty/internal/config"
	"github.com/opsonduty/onduty/internal/playbook"
	"github.com/opsonduty/onduty/internal/report"
	"github.com/opsonduty/onduty/playbooks"
)

type diagnoseOpts struct {
	noLLM    bool
	offline  bool
	model    string
	provider string
	baseURL  string
	format   string
	output   string
	cfgErr   error // config could not be loaded: report without the LLM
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
			// The config only configures the LLM call: a broken one must not
			// cost the playbook report. It does cost the summary: falling
			// back to defaults could send the report to a provider other
			// than the one configured (a local model, a gateway).
			cfg, err := config.Load(cfgPath)
			if err != nil {
				o.cfgErr = err
				if !o.noLLM && !o.offline {
					fmt.Fprintf(cmd.ErrOrStderr(), "onduty: %v; no LLM summary\n", err)
				}
			}
			// Flags beat the config file and ONDUTY_LLM_*. A --provider
			// that differs from the configured one drops that provider's
			// model and base URL.
			if o.provider != "" {
				cfg.LLM.SetProvider(o.provider)
			}
			if o.model != "" {
				cfg.LLM.Model = o.model
			}
			if o.baseURL != "" {
				cfg.LLM.BaseURL = o.baseURL
			}
			return runDiagnose(cmd, cfg, o)
		},
	}
	cmd.Flags().BoolVar(&o.noLLM, "no-llm", false, "do not call an LLM; report from playbooks only")
	cmd.Flags().BoolVar(&o.offline, "offline", false, "send nothing off the box: skip DNS queries to the nameservers; implies --no-llm, even for a local model")
	cmd.Flags().StringVar(&o.provider, "provider", "", "LLM provider: anthropic (default), openai, ollama, azure, openrouter, gemini, groq")
	cmd.Flags().StringVar(&o.baseURL, "base-url", "", "LLM API base URL (default per provider; e.g. http://10.0.0.5:8000/v1 for a self-hosted server)")
	cmd.Flags().StringVar(&o.model, "model", "", "LLM model to use (default from config; for anthropic claude-sonnet-5-5, required for other providers)")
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
	env := collect.DefaultEnv()
	env.Offline = o.offline
	facts := collect.RunAll(ctx, env, collect.Default())
	findings := playbook.EvaluateAll(pbs, facts)
	rep := report.Build(version, time.Now(), facts, len(pbs), findings)
	rep.Visibility = visibility(env.Vis)
	rep.Debug = misses(pbs, facts)

	switch {
	case o.offline:
		// The LLM call is the other thing that leaves the box.
		if !o.noLLM {
			fmt.Fprintln(cmd.ErrOrStderr(), "onduty: note: --offline implies --no-llm; no LLM is called")
		}
		rep.SummaryNote = "LLM summary disabled (--offline implies --no-llm)."
	case o.noLLM:
		rep.SummaryNote = "LLM summary disabled (--no-llm)."
	case o.cfgErr != nil:
		rep.SummaryNote = fmt.Sprintf("No LLM summary: %v.", o.cfgErr)
	default:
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

// visibility turns recorded blind spots into the report section. Running as
// a non-root user is itself noted, even if nothing was denied.
func visibility(v *collect.Visibility) *report.Visibility {
	paths, limits := v.Snapshot()
	uid := os.Geteuid()
	if uid == 0 && len(paths) == 0 && len(limits) == 0 {
		return nil
	}
	name := strconv.Itoa(uid)
	if u, err := user.LookupId(name); err == nil {
		name = u.Username
	}
	if uid != 0 {
		limits = append([]string{"not running as root: anything that needs root could not be checked"}, limits...)
	}
	return &report.Visibility{User: name, UID: uid, Unreadable: paths, Limits: limits}
}

func isTerminal(f *os.File) bool {
	st, err := f.Stat()
	return err == nil && st.Mode()&os.ModeCharDevice != 0
}

// explainedMisses are the playbooks whose miss is recorded in the JSON
// report's debug section: what was measured and which gate blocked it.
// memory-thrashing reads sampled rates that are gone a second later.
var explainedMisses = []string{"memory-thrashing"}

func misses(pbs []*playbook.Playbook, facts collect.Facts) map[string]any {
	out := map[string]any{}
	for _, pb := range pbs {
		if !slices.Contains(explainedMisses, pb.ID) {
			continue
		}
		if m := pb.Miss(facts); m != nil {
			out[pb.ID+" (not fired)"] = m
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
