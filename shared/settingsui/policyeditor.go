// Package settingsui implements plan 020's "child architecture" on top of
// Plan 013's typed UI system (shared/telegramui): the settings-page
// interaction patterns plan 020 §Target Architecture calls "the four
// foundational patterns every settings page is built from only." This
// file is Phase A's own first deliverable — the Policy Editor component
// (§Target Architecture item 2), built once as a pure Go builder and
// meant to be reused by every PolicySpec-governed feature, instead of
// each settings page inventing its own button layout the way the
// reference bots this plan's own "نقد نمونه‌ها" section critiques do.
//
// Pure builder, foundation only: BuildPolicyEditorScreen takes a
// models.PolicySpec and returns a telegramui.ScreenSpec — no Telegram
// call, no locale resolution (telegramui's own renderer, already built in
// plan 029, does that once given a Resolver), and critically, ZERO live
// command-handler wiring yet. Phase A's own text also calls for applying
// this to 3 pilot pages (link/flood/media) behind a flag — that
// command-handler integration is a separate, larger follow-up
// deliberately deferred here (see this pass's own child plan's Scope
// boundaries), matching how plan 029's renderer itself shipped with zero
// live callers and was wired to real features only in later, dedicated
// passes.
package settingsui

import (
	"fmt"

	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/telegramui"
)

// Fixed, non-per-feature-customizable locale keys — §Target Architecture
// item 4's "گرامر ناوبری ثابت" (fixed navigation grammar) and the toggle/
// exceptions row are the same across every Policy Editor page by design,
// so their keys are conventions this package owns, not caller input
// (unlike the action row and status header, which are genuinely
// per-feature). These key NAMES are reserved here; the catalog entries
// themselves are Plan 013 Phase D's "بازنویسی کامل copy" job — this plan
// deliberately writes no fa/en text of its own (§Implementation: "این سند
// عمداً هیچ متن نهایی فارسی/انگلیسی تعیین نمی‌کند").
const (
	keyToggleDelete = "cmd.policyeditor_toggle_delete"
	keyToggleNotify = "cmd.policyeditor_toggle_notify"
	keyExceptions   = "cmd.policyeditor_exceptions"
	keyNavBack      = "cmd.panel_back" // reuses the existing panel nav key — same action, same word
	keyNavHome      = "cmd.policyeditor_nav_home"
	keyNavHelp      = "cmd.policyeditor_nav_help"
)

// Callback op segments — §Events' "set:<domain>:<key>:<op>" scheme, this
// package supplies only the <op> half; PolicyEditorInput.CallbackDomain
// carries the caller-chosen "<domain>:<key>" half together, since no
// canonical domain/key registry exists yet for this package to validate
// against or split itself (that registry is Phase B's "migrate all
// existing pages" job).
const (
	opAction       = "action"
	opDuration     = "duration"
	opToggleDelete = "toggle_delete"
	opToggleNotify = "toggle_notify"
	opExceptions   = "exceptions"
	opBack         = "back"
	opHome         = "home"
	opHelp         = "help"
)

// DurationPreset is one duration chip (§Target Architecture item 2:
// "چیپ‌های ۱ساعت/۱روز/۷روز/۳۰روز/∞"). A fixed caller-supplied list, not
// hardcoded here — a feature that never makes sense with a 30-day mute
// (or that wants a "سفارشی…" custom-entry chip, out of scope for this
// pass — see Scope boundaries) supplies its own set.
type DurationPreset struct {
	LabelKey string
	// Seconds is the preset's duration; 0 means permanent ("∞"), matching
	// models.PolicySpec.Duration's own "0 = permanent" convention exactly
	// (see that field's doc comment) so a selected chip's Seconds value
	// can be written straight into PolicySpec.Duration with no translation
	// step.
	Seconds int64
}

// PolicyEditorInput bundles everything BuildPolicyEditorScreen needs to
// render one PolicySpec as one screen.
type PolicyEditorInput struct {
	// CallbackDomain — see this file's own doc comment on the opX consts.
	CallbackDomain string

	// StatusHeaderKey/StatusHeaderArgs are §Target Architecture item 1's
	// "status-first header": a plain-language summary of the CURRENTLY
	// EFFECTIVE policy, e.g. "🔗 لینک تلگرام: حذف + سکوت ۳۰دقیقه · ۲
	// استثنا". This package does not compose that sentence itself — the
	// caller supplies the fully-formed key+args, since the exact wording
	// (which fields appear, in what order, pluralization) is content
	// work, not structure.
	StatusHeaderKey  string
	StatusHeaderArgs map[string]telegramui.SafeValue

	Spec models.PolicySpec

	// AvailableActions is which of models.PolicyAction's values this
	// feature actually supports — not every feature makes sense with,
	// say, PolicyActionBan. Rendered in this slice's own order, current
	// Spec.Action highlighted via IntentPrimary, every other option
	// IntentNeutral.
	AvailableActions []models.PolicyAction
	// ActionLabelKeys must have one entry per value in AvailableActions —
	// BuildPolicyEditorScreen returns an error if any is missing, rather
	// than silently rendering a blank/placeholder button.
	ActionLabelKeys map[models.PolicyAction]string

	// DurationPresets — empty means this feature's policy has no duration
	// concept at all (e.g. a pure delete-only lock), and the whole
	// duration row is omitted rather than rendered empty.
	DurationPresets []DurationPreset

	// ExceptionCount is shown on the exceptions button, matching §Target
	// Architecture item 2's "دکمهٔ استثنائات با شمارنده" (an exceptions
	// button with a counter) — this package only displays the count it's
	// given, it does not compute or store exceptions itself (that's
	// models.PolicyScope/PolicySpec.Exceptions' own job, read elsewhere).
	ExceptionCount int
}

// BuildPolicyEditorScreen implements §Target Architecture item 2's "Policy
// Editor واحد": always the same row order — action row, duration row (if
// any), toggle row (delete/notify), exceptions button — followed by item
// 4's fixed navigation grammar (back/home/help) as the final row. One
// implementation, meant to be reused by every PolicySpec-governed
// feature's settings page, closing the "UI انفجار" (UI explosion) problem
// this plan's own §Problems section names.
func BuildPolicyEditorScreen(in PolicyEditorInput) (telegramui.ScreenSpec, error) {
	if in.CallbackDomain == "" {
		return telegramui.ScreenSpec{}, fmt.Errorf("settingsui: CallbackDomain is required")
	}
	if in.StatusHeaderKey == "" {
		return telegramui.ScreenSpec{}, fmt.Errorf("settingsui: StatusHeaderKey is required")
	}
	if len(in.AvailableActions) == 0 {
		return telegramui.ScreenSpec{}, fmt.Errorf("settingsui: at least one AvailableAction is required")
	}

	var rows [][]telegramui.ButtonSpec

	actionRows, err := buildActionRows(in)
	if err != nil {
		return telegramui.ScreenSpec{}, err
	}
	rows = append(rows, actionRows...)

	if len(in.DurationPresets) > 0 {
		durationRows, err := buildDurationRows(in)
		if err != nil {
			return telegramui.ScreenSpec{}, err
		}
		rows = append(rows, durationRows...)
	}

	toggleRow, err := buildToggleRow(in)
	if err != nil {
		return telegramui.ScreenSpec{}, err
	}
	rows = append(rows, toggleRow)

	exceptionsButton, err := buildExceptionsButton(in)
	if err != nil {
		return telegramui.ScreenSpec{}, err
	}
	rows = append(rows, []telegramui.ButtonSpec{exceptionsButton})

	navRow, err := buildNavigationRow(in)
	if err != nil {
		return telegramui.ScreenSpec{}, err
	}
	rows = append(rows, navRow)

	return telegramui.ScreenSpec{
		TitleKey: in.StatusHeaderKey,
		BodyNodes: []telegramui.InlineNode{
			{Text: &telegramui.LocalizedText{Key: in.StatusHeaderKey, Args: in.StatusHeaderArgs}},
		},
		Keyboard: &telegramui.KeyboardSpec{Rows: rows},
	}, nil
}

// callbackData builds one "set:<domain>:<op>[:<arg>]" callback_data
// string and validates it against Telegram's 64-byte limit via
// telegramui.NewCallbackRef — a domain long enough to blow that budget
// surfaces as an error here, not a silently-truncated/rejected button
// discovered only at send time.
func callbackData(domain, op, arg string) (telegramui.CallbackRef, error) {
	s := fmt.Sprintf("set:%s:%s", domain, op)
	if arg != "" {
		s = fmt.Sprintf("%s:%s", s, arg)
	}
	return telegramui.NewCallbackRef(s)
}

// actionIntent highlights the currently-active action (IntentPrimary),
// every other option IntentNeutral — §Target Architecture item 2's own
// "اکشن فعلی highlight".
func actionIntent(a, current models.PolicyAction) telegramui.ButtonIntent {
	if a == current {
		return telegramui.IntentPrimary
	}
	return telegramui.IntentNeutral
}

func buildActionRows(in PolicyEditorInput) ([][]telegramui.ButtonSpec, error) {
	var row []telegramui.ButtonSpec
	for _, action := range in.AvailableActions {
		labelKey, ok := in.ActionLabelKeys[action]
		if !ok {
			return nil, fmt.Errorf("settingsui: missing ActionLabelKeys entry for action %q", action)
		}
		cb, err := callbackData(in.CallbackDomain, opAction, string(action))
		if err != nil {
			return nil, fmt.Errorf("settingsui: action %q: %w", action, err)
		}
		row = append(row, telegramui.ButtonSpec{
			LabelKey: labelKey,
			Intent:   actionIntent(action, in.Spec.Action),
			Action:   telegramui.ButtonAction{Callback: &cb},
		})
	}
	// One row is enough for the 6 actions this package's own action enum
	// has (models.PolicyAction has exactly 7 values including Off) —
	// wrapping into multiple rows for a hypothetically longer action list
	// is left to a future revision if AvailableActions ever needs to grow
	// past what one row can hold, not guessed at now.
	return [][]telegramui.ButtonSpec{row}, nil
}

func buildDurationRows(in PolicyEditorInput) ([][]telegramui.ButtonSpec, error) {
	var row []telegramui.ButtonSpec
	for _, preset := range in.DurationPresets {
		cb, err := callbackData(in.CallbackDomain, opDuration, fmt.Sprintf("%d", preset.Seconds))
		if err != nil {
			return nil, fmt.Errorf("settingsui: duration preset %q: %w", preset.LabelKey, err)
		}
		intent := telegramui.IntentNeutral
		if preset.Seconds == in.Spec.Duration {
			intent = telegramui.IntentPrimary
		}
		row = append(row, telegramui.ButtonSpec{
			LabelKey: preset.LabelKey,
			Intent:   intent,
			Action:   telegramui.ButtonAction{Callback: &cb},
		})
	}
	return [][]telegramui.ButtonSpec{row}, nil
}

// toggleIntent is IntentPositive when on, IntentNeutral when off — this
// package's own convention for a binary toggle (distinct from
// actionIntent's "exactly one active" semantics, since Delete and Notify
// are independent booleans, not mutually exclusive choices).
func toggleIntent(on bool) telegramui.ButtonIntent {
	if on {
		return telegramui.IntentPositive
	}
	return telegramui.IntentNeutral
}

func buildToggleRow(in PolicyEditorInput) ([]telegramui.ButtonSpec, error) {
	deleteCB, err := callbackData(in.CallbackDomain, opToggleDelete, "")
	if err != nil {
		return nil, fmt.Errorf("settingsui: toggle delete: %w", err)
	}
	notifyCB, err := callbackData(in.CallbackDomain, opToggleNotify, "")
	if err != nil {
		return nil, fmt.Errorf("settingsui: toggle notify: %w", err)
	}
	return []telegramui.ButtonSpec{
		{LabelKey: keyToggleDelete, Intent: toggleIntent(in.Spec.Delete), Action: telegramui.ButtonAction{Callback: &deleteCB}},
		{LabelKey: keyToggleNotify, Intent: toggleIntent(in.Spec.Notify), Action: telegramui.ButtonAction{Callback: &notifyCB}},
	}, nil
}

func buildExceptionsButton(in PolicyEditorInput) (telegramui.ButtonSpec, error) {
	cb, err := callbackData(in.CallbackDomain, opExceptions, "")
	if err != nil {
		return telegramui.ButtonSpec{}, fmt.Errorf("settingsui: exceptions button: %w", err)
	}
	return telegramui.ButtonSpec{
		LabelKey: keyExceptions,
		Args:     map[string]telegramui.SafeValue{"count": telegramui.NewSafeInt64(int64(in.ExceptionCount))},
		Intent:   telegramui.IntentNeutral,
		Action:   telegramui.ButtonAction{Callback: &cb},
	}, nil
}

// buildNavigationRow is §Target Architecture item 4's fixed grammar —
// identical on every Policy Editor screen regardless of domain, per that
// item's own "سطر آخر همیشه ↩ بازگشت · 🏠 خانه · ❓ راهنما" rule.
func buildNavigationRow(in PolicyEditorInput) ([]telegramui.ButtonSpec, error) {
	backCB, err := callbackData(in.CallbackDomain, opBack, "")
	if err != nil {
		return nil, fmt.Errorf("settingsui: nav back: %w", err)
	}
	homeCB, err := callbackData(in.CallbackDomain, opHome, "")
	if err != nil {
		return nil, fmt.Errorf("settingsui: nav home: %w", err)
	}
	helpCB, err := callbackData(in.CallbackDomain, opHelp, "")
	if err != nil {
		return nil, fmt.Errorf("settingsui: nav help: %w", err)
	}
	return []telegramui.ButtonSpec{
		{LabelKey: keyNavBack, Intent: telegramui.IntentNavigation, Action: telegramui.ButtonAction{Callback: &backCB}},
		{LabelKey: keyNavHome, Intent: telegramui.IntentNavigation, Action: telegramui.ButtonAction{Callback: &homeCB}},
		{LabelKey: keyNavHelp, Intent: telegramui.IntentNavigation, Action: telegramui.ButtonAction{Callback: &helpCB}},
	}, nil
}
