package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/opsonduty/onduty/internal/config"
	"github.com/opsonduty/onduty/internal/llm"
	"github.com/opsonduty/onduty/internal/report"
)

// summarize adds an LLM summary to rep. Any failure leaves the playbook
// report intact and records why in SummaryNote: the LLM is never required.
func summarize(ctx context.Context, cfg config.Config, rep *report.Report) {
	p, err := llm.New(cfg.LLM, os.Getenv)
	if err != nil {
		rep.SummaryNote = fmt.Sprintf("No LLM summary: %v.", err)
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	sum, note, err := llm.Summarize(ctx, p, rep, cfg.Mask)
	if err != nil {
		rep.SummaryNote = fmt.Sprintf("No LLM summary: %v.", err)
		return
	}
	rep.Summary, rep.SummaryNote = sum, note
}
