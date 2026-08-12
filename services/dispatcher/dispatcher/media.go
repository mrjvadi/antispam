package dispatcher

import (
	"encoding/json"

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

// structuralMediaLocked maps a detected media type to the per-group Settings
// field gating it — checked synchronously in routeMessage so a locked type
// is deleted before it's ever published downstream, the same treatment
// BlockFiles already got. A type with no matching lock (or an unset one)
// always passes through, so adding a new case here is purely additive.
func structuralMediaLocked(mediaType string, s groupsettings.Settings) bool {
	switch mediaType {
	case "document":
		return s.BlockFiles
	case "photo":
		return s.BlockPhoto
	case "video":
		return s.BlockVideo
	case "gif":
		return s.BlockGif
	case "sticker":
		return s.BlockSticker
	case "voice":
		return s.BlockVoice
	case "audio":
		return s.BlockAudio
	case "video_note":
		return s.BlockVideoNote
	}
	return false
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
	case "sticker":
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
