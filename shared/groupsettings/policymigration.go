package groupsettings

import "github.com/mrjvadi/antispamV2/shared/models"

// BlockFieldsToPolicyKeys is the pure, reviewable mapping from every
// current Block* boolean field to its future models.PolicyKey (plan 019
// Migration Plan Phase A, plan 026) — the source of truth a future
// migration script or admin UI would use to convert a `true` Block* value
// into a `{Enabled:true, Action:delete_only, Delete:true}` PolicySpec
// entry (plan 019's own stated conversion rule). This is intentionally
// 1:1 with today's field granularity, not a redesign of the taxonomy —
// e.g. BlockForwarded maps to a single "forward.any" key even though Plan
// 019 Phase B later wants per-source-type forward policy
// (forward.channel/forward.group/forward.user/forward.bot); splitting
// that apart is real per-feature migration work for that phase, not this
// core-model phase.
//
// No caller applies this mapping yet — see this package's own Policies
// field doc comment. This function exists so the mapping itself is
// written down once, reviewed, and testable, not re-derived ad hoc by
// whichever future phase first needs it.
func BlockFieldsToPolicyKeys() map[string]models.PolicyKey {
	return map[string]models.PolicyKey{
		// Locks
		"BlockForwarded":       "forward.any",
		"BlockInlineBots":      "content.inline_bot",
		"BlockFiles":           "media.file",
		"BlockTelegramService": "service.telegram",
		"BlockUnknownBots":     "member.unknown_bot",
		"BlockBotAdder":        "member.bot_adder",
		"BlockPublicCommands":  "command.public",

		// Media locks
		"BlockPhoto":     "media.photo",
		"BlockVideo":     "media.video",
		"BlockGif":       "media.gif",
		"BlockSticker":   "media.sticker",
		"BlockVoice":     "media.voice",
		"BlockAudio":     "media.audio",
		"BlockVideoNote": "media.video_note",
		"BlockPoll":      "media.poll",
		"BlockContact":   "media.contact",
		"BlockLocation":  "media.location",

		// Plan 017 Phase E / plan 031's newest structural locks.
		"BlockDice":      "media.dice",
		"BlockVenue":     "media.venue",
		"BlockGame":      "media.game",
		"BlockStory":     "content.story",
		"BlockGiveaway":  "content.giveaway",
		"BlockChecklist": "content.checklist",

		// Content locks
		"BlockCyrillic":     "content.script.cyrillic",
		"BlockEnglishText":  "content.script.english",
		"BlockPersianText":  "content.script.persian",
		"BlockZalgo":        "content.script.zalgo",
		"BlockEmoji":        "content.emoji_excess",
		"BlockMention":      "content.mention_spam",
		"BlockDuplicateMsg": "content.duplicate",
	}
}
