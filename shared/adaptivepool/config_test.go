package adaptivepool

import (
	"strings"
	"testing"
	"time"
)

func validAdaptivePolicy() Policy {
	return Policy{
		Service: "message-analyzer", Stage: "rule_engine", Mode: ModeAdaptive,
		Min: 1, Initial: 5, Max: 20,
		QueueCapacity: 100,
		SampleWindow:  time.Second, MinSamples: 10, HealthyWindows: 3, Cooldown: 5 * time.Second,
		TargetP95: 100 * time.Millisecond, ErrorRateLimit: 0.05, TimeoutRateLimit: 0.05,
		IncreasePercent: 20, DecreasePercent: 50,
	}
}

func TestPolicyValidate_ValidPolicyPasses(t *testing.T) {
	if err := validAdaptivePolicy().Validate(); err != nil {
		t.Fatalf("valid policy failed validation: %v", err)
	}
}

func TestPolicyValidate_OffModeSkipsAdaptiveOnlyFields(t *testing.T) {
	p := Policy{Service: "s", Stage: "st", Mode: ModeOff, Min: 1, Initial: 1, Max: 1}
	if err := p.Validate(); err != nil {
		t.Fatalf("ModeOff policy with zero-value adaptive fields should pass: %v", err)
	}
}

func TestPolicyValidate_MissingServiceAndStage(t *testing.T) {
	p := validAdaptivePolicy()
	p.Service = ""
	p.Stage = ""
	err := p.Validate()
	if err == nil {
		t.Fatal("expected an error for missing Service/Stage")
	}
	if !strings.Contains(err.Error(), "Service") || !strings.Contains(err.Error(), "Stage") {
		t.Errorf("expected both Service and Stage errors in one pass, got: %v", err)
	}
}

func TestPolicyValidate_InvalidMode(t *testing.T) {
	p := validAdaptivePolicy()
	p.Mode = Mode("bogus")
	if err := p.Validate(); err == nil {
		t.Fatal("expected an error for an unrecognized Mode")
	}
}

func TestPolicyValidate_MinMaxInitialRelationships(t *testing.T) {
	cases := []struct {
		name           string
		min, init, max int
	}{
		{"min zero", 0, 5, 10},
		{"min negative", -1, 5, 10},
		{"max below min", 10, 10, 5},
		{"initial below min", 5, 1, 10},
		{"initial above max", 5, 20, 10},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			p := validAdaptivePolicy()
			p.Min, p.Initial, p.Max = tt.min, tt.init, tt.max
			if err := p.Validate(); err == nil {
				t.Errorf("expected a validation error for %s (min=%d init=%d max=%d)", tt.name, tt.min, tt.init, tt.max)
			}
		})
	}
}

func TestPolicyValidate_AdaptiveModeRequiresControllerFields(t *testing.T) {
	p := validAdaptivePolicy()
	p.SampleWindow = 0
	p.ErrorRateLimit = 0
	err := p.Validate()
	if err == nil {
		t.Fatal("expected errors for missing adaptive-mode-only fields")
	}
	if !strings.Contains(err.Error(), "SampleWindow") {
		t.Errorf("expected a SampleWindow error, got: %v", err)
	}
}

func TestPolicyValidate_ErrorRateLimitBounds(t *testing.T) {
	for _, bad := range []float64{0, -0.1, 1.1} {
		p := validAdaptivePolicy()
		p.ErrorRateLimit = bad
		if err := p.Validate(); err == nil {
			t.Errorf("ErrorRateLimit=%v should be rejected (must be in (0,1])", bad)
		}
	}
	p := validAdaptivePolicy()
	p.ErrorRateLimit = 1.0
	if err := p.Validate(); err != nil {
		t.Errorf("ErrorRateLimit=1.0 should be valid (upper bound inclusive): %v", err)
	}
}
