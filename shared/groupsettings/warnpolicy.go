package groupsettings

import "github.com/mrjvadi/antispamV2/shared/models"

// warnpolicy.go holds what a group does when someone reaches its warn
// limit.
//
// 2026-08-22, at explicit user request: the answer must default to a mute,
// never a ban. "کاربر نیازی نیست بن بشه و این اصلا نباید اتفاق بیفته مگر خود
// ادمین ها تنظیم بن بهش بدن" — a ban may only ever happen because a group's
// own admins asked for one.
//
// Both escalation paths previously banned outright: command-handler's
// handleWarn (an admin's own /warn reaching the limit) and action-worker's
// applyAutomatedWarn (a lock in warn mode reaching it). Neither was
// configurable, so a group that wanted warnings had no way to avoid
// eventually banning its members.

// DefaultWarnLimitDurationSecs is the fallback mute length at the warn
// limit — one hour, matching the severity ladder's own mute and the
// per-lock default in command-handler's lock modes.
const DefaultWarnLimitDurationSecs int64 = 3600

// EffectiveWarnLimitAction is the action to take at the warn limit, with
// the safe default applied. An unset or unrecognised value resolves to
// mute, so a corrupt/partial settings document can never escalate a group
// into banning people.
func (s Settings) EffectiveWarnLimitAction() (models.PolicyAction, int) {
	action := s.WarnLimitAction
	switch action {
	case models.PolicyActionMute, models.PolicyActionBan,
		models.PolicyActionKick, models.PolicyActionWarn,
		models.PolicyActionDeleteOnly:
	default:
		action = models.PolicyActionMute
	}
	duration := s.WarnLimitDuration
	if duration <= 0 {
		duration = DefaultWarnLimitDurationSecs
	}
	return action, int(duration)
}
