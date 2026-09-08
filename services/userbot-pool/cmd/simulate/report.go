package main

import (
	"fmt"
	"strings"

	"github.com/mrjvadi/antispamV2/shared/logger"
)

// report.go: prints the final PASS/FAIL/SKIP table to stdout (this is a
// one-shot CLI tool run via `docker exec ... /simulate`, not a service —
// stdout is exactly where its operator is watching) and also to the log,
// so it survives in `docker logs` even if the interactive exec session was
// detached before it finished.
func (h *harness) printReport() {
	var passed, failed, skipped int
	for _, r := range h.results {
		switch r.Verdict {
		case "PASS":
			passed++
		case "FAIL":
			failed++
		case "SKIP":
			skipped++
		}
	}

	var b strings.Builder
	b.WriteString("\n")
	b.WriteString("═══════════════════════════════════════════════════════════════\n")
	b.WriteString(" simulate: full-capability live test report\n")
	b.WriteString("═══════════════════════════════════════════════════════════════\n")
	for _, r := range h.results {
		mark := "?"
		switch r.Verdict {
		case "PASS":
			mark = "✓ PASS"
		case "FAIL":
			mark = "✗ FAIL"
		case "SKIP":
			mark = "− SKIP"
		}
		fmt.Fprintf(&b, "%-8s %-28s %s\n", mark, r.Name, r.Detail)
	}
	b.WriteString("───────────────────────────────────────────────────────────────\n")
	fmt.Fprintf(&b, " %d passed, %d failed, %d skipped (of %d cases)\n", passed, failed, skipped, len(h.results))
	b.WriteString("═══════════════════════════════════════════════════════════════\n")

	report := b.String()
	fmt.Print(report)
	h.inf.Log.Info("simulate: finished",
		logger.String("report", report),
		logger.Int("passed", passed),
		logger.Int("failed", failed),
		logger.Int("skipped", skipped),
	)
}
