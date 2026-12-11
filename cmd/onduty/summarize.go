package main

import (
	"context"
	"errors"
	"fmt"
	"os"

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
	timeout := llm.Timeout(cfg.LLM.Timeout, p.Endpoint())
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	sum, note, err := llm.Summarize(ctx, p, rep, cfg.Mask)
	if errors.Is(err, context.DeadlineExceeded) {
		rep.SummaryNote = fmt.Sprintf("No LLM summary: %s gave no answer within %s (raise llm.timeout or ONDUTY_LLM_TIMEOUT; a local model on a CPU is slowest on its first call).", p.Name(), timeout)
		return
	}
	if err != nil {
		rep.SummaryNote = fmt.Sprintf("No LLM summary: %v.", err)
		return
	}
	rep.Summary, rep.SummaryNote = sum, note
}
