package main

import (
	"encoding/json"

	"github.com/spf13/cobra"

	"github.com/ricmmartins/onduty/internal/collect"
)

// newFactsCmd dumps raw collector output; useful when writing playbooks.
func newFactsCmd() *cobra.Command {
	var offline bool
	cmd := &cobra.Command{
		Use:    "facts",
		Short:  "Print raw collected facts as JSON (debugging aid)",
		Hidden: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			env := collect.DefaultEnv()
			env.Offline = offline
			facts := collect.RunAll(cmd.Context(), env, collect.Default())
			enc := json.NewEncoder(cmd.OutOrStdout())
			enc.SetIndent("", "  ")
			return enc.Encode(facts)
		},
	}
	cmd.Flags().BoolVar(&offline, "offline", false, "skip checks that send packets off the box")
	return cmd
}
