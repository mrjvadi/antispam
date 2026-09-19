package dispatcher_test

import (
	"fmt"
	"testing"

	"github.com/mrjvadi/antispamV2/services/dispatcher/dispatcher"
	"github.com/mrjvadi/antispamV2/services/gateway/gateway"
	"github.com/mrjvadi/antispamV2/shared/models"
)

func TestProbeUpdateCoversChannelPostsAndJoinRequests(t *testing.T) {
	tests := []struct {
		name   string
		body   string
		group  int64
		bypass bool
	}{
		{"channel post", `{"channel_post":{"chat":{"id":-1001},"message_id":7}}`, -1001, false},
		{"edited channel post", `{"edited_channel_post":{"chat":{"id":-1002},"message_id":8}}`, -1002, false},
		{"join request", `{"chat_join_request":{"chat":{"id":-1003},"from":{"id":42},"date":1}}`, -1003, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			group, bypass, ok := gateway.ProbeUpdate([]byte(tt.body))
			if !ok || group != tt.group || bypass != tt.bypass {
				t.Fatalf("got group=%d bypass=%v ok=%v", group, bypass, ok)
			}
		})
	}
}

func TestNewEnvelopeHasStableContractFields(t *testing.T) {
	env := models.NewEventEnvelope("dispatcher", 42, 7)
	if env.EventID == "" || env.SchemaVersion != 1 || env.Producer != "dispatcher" || env.TelegramID != 42 || env.BotID != 7 || env.CreatedAt.IsZero() {
		t.Fatalf("incomplete event envelope: %+v", env)
	}
}

func TestParseCommand(t *testing.T) {
	tests := []struct {
		input    string
		wantCmd  string
		wantArgs string
	}{
		{"/ban @user", "ban", "@user"},
		{"!mute 1h", "mute", "1h"},
		{".kick 123456", "kick", "123456"},
		{"/ban@mybot @target reason", "ban", "@target reason"},
		// No-prefix Persian triggers now resolve to the canonical ID
		// (not the raw matched word) — see commands.ResolveText's own
		// doc comment. Every downstream consumer re-resolves this value
		// through commands.Resolve/ResolveForGroup anyway (which
		// round-trips an already-canonical ID unchanged per its own doc
		// comment), so this is a pure return-contract cleanup, not a
		// behavior change to any real command dispatch.
		{"بن", "ban", ""},
		{"سکوت 1h", "mute", "1h"},
		{"hello world", "", ""},
		{"", "", ""},
		{"/warn @user spamming links", "warn", "@user spamming links"},
		// Multi-word Persian triggers (2026-08-13 real live bug — a
		// trigger phrase longer than one word could never match at all,
		// since this used to just take text's first whitespace-delimited
		// word). "پاک کردن اخطارها" (3 words, /clearwarns) must win over
		// "پاک" (1 word, /del) since it's the longer match on the same
		// prefix.
		{"پاک کردن اخطارها", "clearwarns", ""},
		// lockPrefixWords fallback (2026-08-13): the operator kept
		// editing what /lock's own registered phrase means for the
		// whole-group action (settled on "قفل گروه" as of this test),
		// which would otherwise leave bare "قفل" unrecognized and break
		// command-handler's "قفل <name>" per-lock-toggle feature. "قفل"
		// must always resolve to lock, independent of whatever else is
		// or isn't registered for it.
		{"قفل", "lock", ""},
		{"قفل لینک", "lock", "لینک"},
		{"آزاد", "unlock", ""},
		// "گروه" is not a registered multi-word phrase for "lock" — settings/
		// commands.json only registers the bare verb ("قفل"), so this still
		// goes through the single-word fallback with "گروه" left as args.
		// command-handler's own isLockAllWord (cmdhandler.IsLockAllWord)
		// recognizes "گروه" from there as the explicit whole-group
		// qualifier — the dispatcher doesn't need to special-case it.
		{"قفل گروه", "lock", "گروه"},
		// A multi-line argument's own newlines must survive byte-exact
		// through the fallback path too, not get collapsed into spaces.
		{"قفل لینک\nخط دوم", "lock", "لینک\nخط دوم"},
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			cmd, args := dispatcher.ParseCommand(tt.input)
			if cmd != tt.wantCmd {
				t.Errorf("cmd: got %q, want %q", cmd, tt.wantCmd)
			}
			if args != tt.wantArgs {
				t.Errorf("args: got %q, want %q", args, tt.wantArgs)
			}
		})
	}
}

func TestClassifyMemberChange(t *testing.T) {
	tests := []struct {
		old                   string
		new                   string
		isBot                 bool
		isMyCM                bool
		selfInflictedRestrict bool
		wantAction            string
	}{
		{"left", "member", false, false, false, "join"},
		{"kicked", "member", false, false, false, "join"},
		{"left", "member", true, true, false, "bot_added"},
		{"member", "left", false, false, false, "leave"},
		{"member", "left", true, true, false, "bot_removed"},
		{"member", "kicked", false, false, false, "kicked"},
		{"member", "administrator", false, false, false, "promoted"},
		{"administrator", "member", false, false, false, "demoted"},
		{"member", "restricted", false, false, false, "restricted"},
		{"administrator", "administrator", false, false, false, ""},
		// 2026-08-28 mute/join disambiguation fix: reply-muting a user
		// Telegram currently considers left/kicked (e.g. banned then
		// unbanned, not yet rejoined) must NOT be classified as "join" once
		// action-worker's self-inflicted-restrict marker is present, while
		// the exact same (old, new) pair with no marker still IS a genuine
		// join (a real new member landing directly in restricted status).
		{"left", "restricted", false, false, true, "restricted"},
		{"kicked", "restricted", false, false, true, "restricted"},
		{"left", "restricted", false, false, false, "join"},
		{"kicked", "restricted", false, false, false, "join"},
	}

	for _, tt := range tests {
		name := fmt.Sprintf("%s->%s/selfInflicted=%v", tt.old, tt.new, tt.selfInflictedRestrict)
		t.Run(name, func(t *testing.T) {
			got := dispatcher.ClassifyMemberChange(tt.old, tt.new, tt.isBot, tt.isMyCM, tt.selfInflictedRestrict)
			if got != tt.wantAction {
				t.Errorf("got %q, want %q", got, tt.wantAction)
			}
		})
	}
}

func TestDetectMedia(t *testing.T) {
	tests := []struct {
		name       string
		hasPhoto   bool
		hasVideo   bool
		hasSticker bool
		hasVoice   bool
		hasAnim    bool
		hasDoc     bool
		want       string
	}{
		{"photo", true, false, false, false, false, false, "photo"},
		{"video", false, true, false, false, false, false, "video"},
		{"sticker", false, false, true, false, false, false, "sticker"},
		{"voice", false, false, false, true, false, false, "voice"},
		{"gif", false, false, false, false, true, false, "gif"},
		{"document", false, false, false, false, false, true, "document"},
		{"text only", false, false, false, false, false, false, ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := dispatcher.DetectMedia(tt.hasPhoto, tt.hasVideo, tt.hasSticker, tt.hasVoice, tt.hasAnim, tt.hasDoc)
			if got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}
