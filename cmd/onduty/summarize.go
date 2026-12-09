package main

import (
	"context"

	"github.com/rmmartins/onduty/internal/config"
	"github.com/rmmartins/onduty/internal/report"
)

// summarize adds an LLM summary to rep. Implemented with the LLM layer.
func summarize(_ context.Context, _ config.Config, rep *report.Report) {
	rep.SummaryNote = "LLM summary not available yet; report built from playbooks only."
}
