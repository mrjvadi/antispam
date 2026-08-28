package dispatcher

import (
	"encoding/json"
	"strconv"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
)

// ── Helpers ────────────────────────────────────────────────────────────────────

func (d *Dispatcher) detectMedia(m *rawMessage) string {
	switch {
	case m.Photo != nil:
		return "photo"
	case m.Video != nil:
		return "video"
	case m.Animation != nil:
		return "gif"
	case m.Sticker != nil:
		// animated_sticker (plan 089 Phase 1) is a distinct lock from the
		// plain "sticker" one — checked first since it's the more specific
		// case; extractFileID/extractFileUniqueID both alias it back to
		// m.Sticker (same underlying Telegram object either way).
		if isAnimatedOrVideoSticker(m.Sticker) {
			return "animated_sticker"
		}
		return "sticker"
	case m.Voice != nil:
		return "voice"
	case m.Audio != nil:
		return "audio"
	case m.VideoNote != nil:
		return "video_note"
	case m.Document != nil:
		return "document"
	}
	return ""
}

// isAnimatedOrVideoSticker peeks a Sticker object's is_animated/is_video
// flags (Telegram's own two distinct "not a static sticker" cases —
// TGS-format and WEBM-format respectively) without needing a fully typed
// Sticker struct elsewhere in this package. A parse failure is treated as
// "not animated" (fail open to the existing plain-sticker behavior, never
// a new false-positive delete).
func isAnimatedOrVideoSticker(raw *json.RawMessage) bool {
	if raw == nil {
		return false
	}
	var s struct {
		IsAnimated bool `json:"is_animated"`
		IsVideo    bool `json:"is_video"`
	}
	if err := json.Unmarshal(*raw, &s); err != nil {
		return false
	}
	return s.IsAnimated || s.IsVideo
}

// structuralMediaLocked maps a detected media type to the per-group Settings
// field gating it — checked synchronously in routeMessage so a locked type
// is deleted before it's ever published downstream, the same treatment
// BlockFiles already got. A type with no matching lock (or an unset one)
// always passes through, so adding a new case here is purely additive.
// topicID (2026-08-18, explicit user request): per-forum-topic lock
// overrides — see groupsettings.Settings.EffectiveLock/TopicOverrides.
// topicID 0 (non-forum group, or the default "General" topic) always
// falls straight through to the group-wide field, identical to this
// function's own behavior before topic overrides existed.
func structuralMediaLocked(mediaType string, s groupsettings.Settings, topicID int64) bool {
	switch mediaType {
	case "document":
		return s.EffectiveLock(topicID, "files", s.BlockFiles)
	case "photo":
		return s.EffectiveLock(topicID, "photo", s.BlockPhoto)
	case "video":
		return s.EffectiveLock(topicID, "video", s.BlockVideo)
	case "gif":
		return s.EffectiveLock(topicID, "gif", s.BlockGif)
	case "sticker":
		return s.EffectiveLock(topicID, "sticker", s.BlockSticker)
	case "animated_sticker":
		return s.EffectiveLock(topicID, "animated_sticker", s.BlockAnimatedSticker)
	case "voice":
		return s.EffectiveLock(topicID, "voice", s.BlockVoice)
	case "audio":
		return s.EffectiveLock(topicID, "audio", s.BlockAudio)
	case "video_note":
		return s.EffectiveLock(topicID, "video_note", s.BlockVideoNote)
	}
	return false
}

// forwardSourceIdentity peeks a forward_origin object for the
// MessageOriginChannel case (Bot API 7.0+ tagged union:
// {"type":"channel","chat":{...},...}) and returns the source channel's
// "@username" (preferred) or numeric chat id as a string — backs
// AllowedForwardSources (plan 089 Phase 2, فوروارد مجاز). Every other
// origin type ("user"/"hidden_user"/"chat") has no channel identity to
// whitelist and returns "", same as raw == nil or a parse failure —
// "not a channel-origin forward" is never distinguished from "unparseable"
// here, both simply mean no whitelist entry can ever match.
func forwardSourceIdentity(raw *json.RawMessage) string {
	if raw == nil {
		return ""
	}
	var origin struct {
		Type string  `json:"type"`
		Chat rawChat `json:"chat"`
	}
	if err := json.Unmarshal(*raw, &origin); err != nil || origin.Type != "channel" {
		return ""
	}
	if origin.Chat.Username != "" {
		return "@" + origin.Chat.Username
	}
	if origin.Chat.ID != 0 {
		return strconv.FormatInt(origin.Chat.ID, 10)
	}
	return ""
}

// forwardOriginType peeks a forward_origin object for its real Bot API
// 7.0+ "type" discriminator — "user", "hidden_user", "chat", or "channel"
// (Telegram's MessageOrigin union: MessageOriginUser/MessageOriginHiddenUser/
// MessageOriginChat/MessageOriginChannel, confirmed against
// core.telegram.org/bots/api#messageorigin) — or "" when raw is nil or
// unparseable. Sibling to forwardSourceIdentity above: both parse the same
// forward_origin JSON, but for different jobs — that one exposes a
// channel's specific IDENTITY for AllowedForwardSources' exemption
// allowlist, this one exposes the coarse origin CATEGORY
// groupsettings.Settings.ForwardLockMode filters on ("all"/"channel"/
// "user" — see rules.ForwardedRule.Evaluate). A second small Unmarshal of
// the same bytes rather than merging into forwardSourceIdentity's own
// struct: that function's return type and every existing caller/test
// expect a single identity string, and re-parsing a couple hundred bytes
// of already-in-memory JSON costs nothing next to the NATS round trip this
// value travels over regardless.
func forwardOriginType(raw *json.RawMessage) string {
	if raw == nil {
		return ""
	}
	var origin struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(*raw, &origin); err != nil {
		return ""
	}
	return origin.Type
}

func extractFileID(m *rawMessage, mediaType string) string {
	// Extract file_id from the relevant media field.
	// For photos we take the last (largest) size.
	type withFileID struct {
		FileID string `json:"file_id"`
	}
	var w withFileID
	switch mediaType {
	case "photo":
		if len(m.Photo) > 0 {
			_ = json.Unmarshal(m.Photo[len(m.Photo)-1], &w)
		}
	case "video":
		if m.Video != nil {
			_ = json.Unmarshal(*m.Video, &w)
		}
	case "document":
		if m.Document != nil {
			_ = json.Unmarshal(*m.Document, &w)
		}
	case "sticker", "animated_sticker":
		if m.Sticker != nil {
			_ = json.Unmarshal(*m.Sticker, &w)
		}
	case "voice":
		if m.Voice != nil {
			_ = json.Unmarshal(*m.Voice, &w)
		}
	case "gif":
		if m.Animation != nil {
			_ = json.Unmarshal(*m.Animation, &w)
		}
	case "audio":
		if m.Audio != nil {
			_ = json.Unmarshal(*m.Audio, &w)
		}
	case "video_note":
		if m.VideoNote != nil {
			_ = json.Unmarshal(*m.VideoNote, &w)
		}
	}
	return w.FileID
}

func extractFileUniqueID(m *rawMessage, mediaType string) string {
	type withUniqueID struct {
		FileUniqueID string `json:"file_unique_id"`
	}
	var value withUniqueID
	var raw *json.RawMessage
	switch mediaType {
	case "photo":
		if len(m.Photo) > 0 {
			raw = &m.Photo[len(m.Photo)-1]
		}
	case "video":
		raw = m.Video
	case "document":
		raw = m.Document
	case "sticker", "animated_sticker":
		raw = m.Sticker
	case "voice":
		raw = m.Voice
	case "gif":
		raw = m.Animation
	case "audio":
		raw = m.Audio
	case "video_note":
		raw = m.VideoNote
	}
	if raw != nil {
		_ = json.Unmarshal(*raw, &value)
	}
	return value.FileUniqueID
}

func replyMediaIdentity(m *rawReplyMessage) (mediaType, uniqueID string) {
	if m == nil {
		return "", ""
	}
	raw := &rawMessage{
		Photo: m.Photo, Video: m.Video, Document: m.Document, Sticker: m.Sticker,
		Animation: m.Animation, Voice: m.Voice, Audio: m.Audio, VideoNote: m.VideoNote,
	}
	mediaType = (&Dispatcher{}).detectMedia(raw)
	return mediaType, extractFileUniqueID(raw, mediaType)
}

// parseCommand extracts command and args.
// Handles: /ban, !mute, .kick, بن, /ban@botname arg1 arg2
// largestPhotoFileID returns the file_id of the largest (last, per
// Telegram's own ordering) PhotoSize in raw — used by /setrules,
// /setwelcome, /setgoodbye when replying to a photo. Returns "" for a
// message with no photo or on any parse error (never an error itself —
// this is best-effort metadata extraction, not part of a message's
// routing decision).
func largestPhotoFileID(raw []json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var size struct {
		FileID string `json:"file_id"`
	}
	if err := json.Unmarshal(raw[len(raw)-1], &size); err != nil {
		return ""
	}
	return size.FileID
}

// DetectMedia is the exported version for unit tests.
func DetectMedia(hasPhoto, hasVideo, hasSticker, hasVoice, hasAnim, hasDoc bool) string {
	m := &rawMessage{}
	if hasPhoto {
		m.Photo = []json.RawMessage{[]byte(`{}`)}
	}
	if hasVideo {
		r := json.RawMessage(`{}`)
		m.Video = &r
	}
	if hasSticker {
		r := json.RawMessage(`{}`)
		m.Sticker = &r
	}
	if hasVoice {
		r := json.RawMessage(`{}`)
		m.Voice = &r
	}
	if hasAnim {
		r := json.RawMessage(`{}`)
		m.Animation = &r
	}
	if hasDoc {
		r := json.RawMessage(`{}`)
		m.Document = &r
	}
	d := &Dispatcher{}
	return d.detectMedia(m)
}
