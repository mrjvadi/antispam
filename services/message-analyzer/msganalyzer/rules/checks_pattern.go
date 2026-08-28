package rules

import (
	"context"
	"regexp"

	"github.com/mrjvadi/antispamV2/shared/models"
)

// spec/44-CURRENT-STATE-MAPPING.md item #2 (2026-08-25): plain-text pattern
// locks. NumbersRule (checks_lang.go) only catches Telegram's own structural
// phone_number entity — text Telegram doesn't auto-link (e.g. a number
// written with spaces or a leading 0 in a non-linkified way) slips through
// it entirely. PhoneRule/EmailRule match the raw normalized text instead.

var (
	phoneRe = regexp.MustCompile(`(?:\+?\d[\d\-\s]{7,13}\d)`)
	emailRe = regexp.MustCompile(`(?i)[a-z0-9._%+\-]+@[a-z0-9.\-]+\.[a-z]{2,}`)
)

type PhoneRule struct{}

func (r PhoneRule) Name() string                       { return "phone_number_text" }
func (r PhoneRule) Version() string                    { return "v1" }
func (r PhoneRule) Priority() int                      { return 30 }
func (r PhoneRule) Applies(pctx *PipelineContext) bool { return pctx.Settings.BlockPhone }
func (r PhoneRule) Evaluate(_ context.Context, pctx *PipelineContext) (RuleResult, error) {
	if phoneRe.MatchString(pctx.Normalized) {
		return RuleResult{Violations: []models.Violation{{Type: models.ViolationPhone, Detail: "phone number in text", Severity: 1, PolicyKey: "content.phone"}}}, nil
	}
	return RuleResult{}, nil
}

type EmailRule struct{}

func (r EmailRule) Name() string                       { return "email_text" }
func (r EmailRule) Version() string                    { return "v1" }
func (r EmailRule) Priority() int                      { return 30 }
func (r EmailRule) Applies(pctx *PipelineContext) bool { return pctx.Settings.BlockEmail }
func (r EmailRule) Evaluate(_ context.Context, pctx *PipelineContext) (RuleResult, error) {
	if emailRe.MatchString(pctx.Normalized) {
		return RuleResult{Violations: []models.Violation{{Type: models.ViolationEmail, Detail: "email address in text", Severity: 1, PolicyKey: "content.email"}}}, nil
	}
	return RuleResult{}, nil
}
