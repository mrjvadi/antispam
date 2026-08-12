// Package adaptivepool implements plan 010's shared, infra-agnostic
// bounded-concurrency primitives (§5): a cancellable dynamic Limiter, a
// bounded fixed-worker Pool, a window-based controller, and their
// supporting types. Built per plan 010 §14 Phase 2's own scope ("files
// only under shared/adaptivepool/") — a standalone, independently tested
// package, not wired into any live service's concurrency limits yet. That
// wiring is Phase 3+ (per-service canary rollout, starting with
// message-analyzer per §10.1), gated on this package's own correctness
// being proven first, and is a separate, larger, higher-risk pass.
//
// This first cut covers Policy/Mode (config + validation) and Limiter (the
// cancellable admission primitive) — the two pieces every later piece
// (Pool, controller, stage gates) builds on. Pool, the window-based
// controller, the heartbeat helper, and the Prometheus collector are not
// built yet; flagged as the concrete next step, not guessed at here.
package adaptivepool

import (
	"fmt"
	"time"
)

// Mode controls whether a Limiter's configured Max is actually enforced,
// matching plan 010 §5.1 exactly — four modes so a service can roll out
// gradually (off -> observe -> fixed -> adaptive) without a code change at
// each step, only a config one.
type Mode string

const (
	// ModeOff is today's behavior — unbounded, kept only as an explicit
	// rollback target, never a silent default a new Policy falls into.
	ModeOff Mode = "off"
	// ModeObserve computes what a controller would decide but never
	// changes the actual limit — Phase 1's whole point (telemetry without
	// behavior change).
	ModeObserve Mode = "observe"
	// ModeFixed enforces a bounded pool at a constant limit — no
	// controller adjustment.
	ModeFixed Mode = "fixed"
	// ModeAdaptive is the real thing: the controller actually changes the
	// limit within [Min, Max] based on observed Signals.
	ModeAdaptive Mode = "adaptive"
)

// Policy configures one stage's concurrency bounds — one Policy per
// (Service, Stage) pair, per plan 010 §5.1.
type Policy struct {
	Service string
	Stage   string
	Mode    Mode

	Min     int
	Initial int
	Max     int

	QueueCapacity int

	SampleWindow   time.Duration
	MinSamples     int
	HealthyWindows int
	Cooldown       time.Duration

	TargetP95        time.Duration
	ErrorRateLimit   float64
	TimeoutRateLimit float64

	IncreasePercent int
	DecreasePercent int
}

// Validate returns every configuration error found (not just the first),
// per plan 010 §14 Phase 2 item 1's "explicit errors" — a caller wiring a
// new Policy should see every problem in one pass, not fix-and-rerun
// repeatedly.
func (p Policy) Validate() error {
	var errs []error
	req := func(cond bool, format string, args ...any) {
		if !cond {
			errs = append(errs, fmt.Errorf(format, args...))
		}
	}

	req(p.Service != "", "Service must not be empty")
	req(p.Stage != "", "Stage must not be empty")

	switch p.Mode {
	case ModeOff, ModeObserve, ModeFixed, ModeAdaptive:
	default:
		errs = append(errs, fmt.Errorf("Mode %q is not one of off/observe/fixed/adaptive", p.Mode))
	}

	req(p.Min > 0, "Min must be positive, got %d", p.Min)
	req(p.Max >= p.Min, "Max (%d) must be >= Min (%d)", p.Max, p.Min)
	req(p.Initial >= p.Min && p.Initial <= p.Max, "Initial (%d) must be within [Min, Max] = [%d, %d]", p.Initial, p.Min, p.Max)
	req(p.QueueCapacity >= 0, "QueueCapacity must not be negative, got %d", p.QueueCapacity)

	if p.Mode == ModeAdaptive {
		req(p.SampleWindow > 0, "SampleWindow must be positive in adaptive mode, got %v", p.SampleWindow)
		req(p.MinSamples > 0, "MinSamples must be positive in adaptive mode, got %d", p.MinSamples)
		req(p.HealthyWindows > 0, "HealthyWindows must be positive in adaptive mode, got %d", p.HealthyWindows)
		req(p.Cooldown >= 0, "Cooldown must not be negative, got %v", p.Cooldown)
		req(p.TargetP95 > 0, "TargetP95 must be positive in adaptive mode, got %v", p.TargetP95)
		req(p.ErrorRateLimit > 0 && p.ErrorRateLimit <= 1, "ErrorRateLimit must be in (0, 1], got %v", p.ErrorRateLimit)
		req(p.TimeoutRateLimit > 0 && p.TimeoutRateLimit <= 1, "TimeoutRateLimit must be in (0, 1], got %v", p.TimeoutRateLimit)
		req(p.IncreasePercent > 0, "IncreasePercent must be positive in adaptive mode, got %d", p.IncreasePercent)
		req(p.DecreasePercent > 0 && p.DecreasePercent <= 100, "DecreasePercent must be in (0, 100], got %d", p.DecreasePercent)
	}

	if len(errs) == 0 {
		return nil
	}
	joined := errs[0]
	for _, e := range errs[1:] {
		joined = fmt.Errorf("%w; %w", joined, e)
	}
	return joined
}

// Signals is one window's worth of observed stage behavior — the
// controller's only input (plan 010 §5.1). Deliberately carries no
// group/user/message-scoped field: this feeds a Prometheus-adjacent
// decision loop, and prog.md §51's cardinality discipline applies to what
// a Signals value is built from just as much as to metric labels
// themselves.
type Signals struct {
	QueueDepth     int
	InFlight       int
	Completed      uint64
	P95            time.Duration
	ErrorRate      float64
	TimeoutRate    float64
	DependencyWait time.Duration
	CPUUtilization float64
	MemoryPressure bool
	RateLimited    bool
}

// Snapshot is a Limiter/Pool's current state, exposed for metrics/debugging.
type Snapshot struct {
	Limit      int
	InFlight   int
	QueueDepth int
	LastReason string
	Mode       Mode
}
