package telegramui

// TelegramMessageRef identifies a specific message to reply to/reference
// — chat + message ID, the minimal identity a ReplySpec needs.
type TelegramMessageRef struct {
	ChatID    int64
	MessageID int64
}

// LinkPreviewSpec is plan 013 §6.4's exact shape.
type LinkPreviewSpec struct {
	Mode          string // "disabled" | "selected_url"
	URL           *SafeURL
	Size          string // "default" | "small" | "large"
	ShowAboveText bool
}

// ReplySpec is plan 013 §6.4's exact shape.
type ReplySpec struct {
	MessageRef           TelegramMessageRef
	AllowWithoutOriginal bool
	Quote                *SafePlainText
}

// MessageLifetime mirrors how long a rendered message should live —
// mapping this onto an actual scheduled-delete task (Plan 018's
// scheduler) is a renderer/producer concern, not defined here.
type MessageLifetime struct {
	// Permanent means the message is never auto-deleted. When false,
	// AfterSeconds gives how long it should live (0 with Permanent=false
	// is not meaningful — a future renderer should treat that as a
	// caller bug, not silently pick a default).
	Permanent    bool
	AfterSeconds int64
}

// MediaSpec is a minimal placeholder for attached media — full media-type
// coverage (Plan 013 §6.3's "componentهای... shared" media variants) is
// deferred; this exists so TelegramPresentation is structurally complete.
type MediaSpec struct {
	FileID string
	Type   string // "photo" | "video" | "document" | ... — not enumerated/validated this pass
}

// NotificationMode mirrors Telegram's own disable_notification flag as a
// named type rather than a bare bool at every call site.
type NotificationMode string

const (
	NotificationDefault NotificationMode = "default"
	NotificationSilent  NotificationMode = "silent"
)

// TelegramPresentation is plan 013 §6.4's exact shape — every Telegram
// send/edit parameter this typed system is meant to eventually cover in
// one place, instead of each producer deciding ad hoc which fields to set.
type TelegramPresentation struct {
	LinkPreview  LinkPreviewSpec
	Notification NotificationMode
	Reply        *ReplySpec
	ThreadID     *int64
	Protect      bool
	Media        *MediaSpec
	Lifetime     MessageLifetime
}
