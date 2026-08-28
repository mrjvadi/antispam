package cmdhandler

import (
	"testing"

	"github.com/mrjvadi/antispamV2/shared/models"
)

// settitle_test.go pins the real bug fixed 2026-08-28 (see
// settitleTitleFromArgs' own doc comment): title-text extraction used to
// assume the target token was always first, independently of
// resolveTarget's own order-independent target-finding logic
// (splitCommandArgs, commandargs.go). "/settitle عالی @username" (title
// text BEFORE the target) used to silently produce the wrong title.

func TestSettitleTitleFromArgs_ReplyUsesFullArgsVerbatim(t *testing.T) {
	event := models.CommandEvent{Args: "Senior Mod", TargetID: 555}
	if got := settitleTitleFromArgs(event); got != "Senior Mod" {
		t.Errorf("settitleTitleFromArgs() = %q, want %q", got, "Senior Mod")
	}
}

func TestSettitleTitleFromArgs_NoReplyTargetFirst(t *testing.T) {
	event := models.CommandEvent{Args: "@username Senior Mod", TargetID: 0}
	if got := settitleTitleFromArgs(event); got != "Senior Mod" {
		t.Errorf("settitleTitleFromArgs() = %q, want %q", got, "Senior Mod")
	}
}

// TestSettitleTitleFromArgs_NoReplyTargetLast is the real bug scenario:
// the target token comes AFTER the title text, order-independent, exactly
// like resolveTarget itself already tolerates for every other moderation
// command (see splitCommandArgs' own doc comment on the mute bug this
// generalizes).
func TestSettitleTitleFromArgs_NoReplyTargetLast(t *testing.T) {
	event := models.CommandEvent{Args: "عالی @username", TargetID: 0}
	if got := settitleTitleFromArgs(event); got != "عالی" {
		t.Errorf("settitleTitleFromArgs() = %q, want %q (target-last order must not corrupt the title)", got, "عالی")
	}
}

func TestSettitleTitleFromArgs_NoReplyNumericTargetFirst(t *testing.T) {
	event := models.CommandEvent{Args: "7654321 Senior Mod", TargetID: 0}
	if got := settitleTitleFromArgs(event); got != "Senior Mod" {
		t.Errorf("settitleTitleFromArgs() = %q, want %q", got, "Senior Mod")
	}
}

func TestSettitleTitleFromArgs_NoReplyNoTitleText(t *testing.T) {
	event := models.CommandEvent{Args: "@username", TargetID: 0}
	if got := settitleTitleFromArgs(event); got != "" {
		t.Errorf("settitleTitleFromArgs() = %q, want empty (no title text given)", got)
	}
}
