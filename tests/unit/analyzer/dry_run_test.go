package analyzer_test

import (
	"context"
	"testing"

	"github.com/mrjvadi/antispamV2/services/message-analyzer/msganalyzer"
	"github.com/mrjvadi/antispamV2/shared/groupsettings"
)

// TestDryRunFlagPropagates confirms Settings.DryRunEnabled reaches
// PipelineContext.DryRun (prog.md §42) via AnalysisResult.DryRun — the
// analyzer.handle() consumer path branches on this same field to log
// instead of publish, which AnalyzeWithSettings itself never does either
// way (it has no publish step to suppress), so this is the boundary
// AnalyzeWithSettings can actually verify.
func TestDryRunFlagPropagates(t *testing.T) {
	az := msganalyzer.NewWithStore(&mockStore{crossCount: 5})

	live, err := az.AnalyzeWithSettings(context.Background(), event("spam"),
		groupsettings.Settings{AntiSpamEnabled: true, CrossGroupEnabled: true, DryRunEnabled: false})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if live.DryRun {
		t.Error("DryRunEnabled: false should produce DryRun: false")
	}

	sim, err := az.AnalyzeWithSettings(context.Background(), event("spam"),
		groupsettings.Settings{AntiSpamEnabled: true, CrossGroupEnabled: true, DryRunEnabled: true})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !sim.DryRun {
		t.Error("DryRunEnabled: true should produce DryRun: true")
	}

	// Rule evaluation itself is unaffected by DryRun — the same violation
	// (and its would-be action) is still found either way.
	if len(live.Violations) != len(sim.Violations) {
		t.Errorf("dry run should not change what rules find: live=%d sim=%d violations", len(live.Violations), len(sim.Violations))
	}
}
