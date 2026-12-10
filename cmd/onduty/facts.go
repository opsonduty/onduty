package main

import (
	"encoding/json"

	"github.com/spf13/cobra"

	"github.com/ricmmartins/onduty/internal/collect"
)

// newFactsCmd dumps raw collector output; useful when writing playbooks.
func newFactsCmd() *cobra.Command {
	return &cobra.Command{
		Use:    "facts",
		Short:  "Print raw collected facts as JSON (debugging aid)",
		Hidden: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			facts := collect.RunAll(cmd.Context(), collect.DefaultEnv(), collect.Default())
			enc := json.NewEncoder(cmd.OutOrStdout())
			enc.SetIndent("", "  ")
			return enc.Encode(facts)
		},
	}
}
