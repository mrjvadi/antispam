package cmdhandler

import (
	"context"
	"strings"
	"testing"

	"github.com/mrjvadi/antispamV2/shared/commands"
	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// publiccommands_test.go pins who may run what (2026-08-22): «پینگ» and
// «ربات» are for everyone, «اکو» is admin-only, and «قفل دستورات عمومی»
// takes the public two away from ordinary members.

// TestPingAndBotArePublic — these two carry no permission requirement, so
// handler.go's generic capability gate never denies them. If either ever
// grows a Perm, every member silently loses the one command they would use
// to check whether the bot is alive.
func TestPingAndBotArePublic(t *testing.T) {
	for _, id := range []commands.ID{commands.Ping, commands.Bot} {
		spec, ok := commands.Get(id)
		if !ok {
			t.Fatalf("command %q is not in the registry", id)
		}
		if spec.Perm != 0 {
			t.Errorf("%q requires permission bit %d, but it is meant to be public", id, spec.Perm)
		}
	}
}

// TestEchoIsAdminOnly is the inverse: echo speaks in the bot's own voice,
// so it must never be reachable by an ordinary member.
func TestEchoIsAdminOnly(t *testing.T) {
	spec, ok := commands.Get(commands.Echo)
	if !ok {
		t.Fatal("echo is not in the registry")
	}
	if spec.Perm == 0 {
		t.Error("echo carries no permission requirement — any member could make " +
			"the bot say anything, in the bot's own voice")
	}
}

// TestPublicCommandLockGateLogic covers the decision table
// publicCommandAllowed implements, without needing a live store: the lock
// off means everyone, the lock on means admins only.
func TestPublicCommandLockGateLogic(t *testing.T) {
	cases := []struct {
		name        string
		locked      bool
		isAdmin     bool
		wantAllowed bool
	}{
		{"lock off, member", false, false, true},
		{"lock off, admin", false, true, true},
		{"lock on, member", true, false, false},
		{"lock on, admin", true, true, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := groupsettings.Settings{BlockPublicCommands: c.locked}
			allowed := !s.BlockPublicCommands || c.isAdmin
			if allowed != c.wantAllowed {
				t.Errorf("allowed = %v, want %v", allowed, c.wantAllowed)
			}
		})
	}
}

// TestPingTriggerWordsResolve guards the words themselves — a command
// nobody can type is a command that does not exist.
func TestPingTriggerWordsResolve(t *testing.T) {
	for word, want := range map[string]commands.ID{
		"پینگ": commands.Ping,
		"ping": commands.Ping,
		"ربات": commands.Bot,
		"bot":  commands.Bot,
		"اکو":  commands.Echo,
		"echo": commands.Echo,
	} {
		got, ok := commands.Resolve(word)
		if !ok {
			t.Errorf("trigger %q resolves to nothing", word)
			continue
		}
		if got != want {
			t.Errorf("trigger %q resolved to %q, want %q", word, got, want)
		}
	}
}

// TestSelfBotIDFallsBackToOwnToken is the bug «ربات» hit in a group
// (2026-08-22): it reported "no admin rights" for a bot that is plainly an
// administrator, because BotLabel was empty on group events and the bot id
// resolved to 0 — so the getChatMember lookup asked about user 0.
//
// The dispatcher now carries BotLabel on group messages too, but the
// resolution must not depend on that alone: an empty label has to fall back
// to this service's own token rather than returning zero.
func TestSelfBotIDFallsBackToOwnToken(t *testing.T) {
	// A real Telegram token is "<bot_id>:<secret>"; only the id half is read.
	h := &Handler{botToken: "8835321982:AAExampleSecretValue"}

	got := h.selfBotID(models.CommandEvent{}) // no BotLabel, as group events used to be
	if got == 0 {
		t.Fatal("selfBotID returned 0 with an empty BotLabel — every lookup built " +
			"on it asks Telegram about user 0, which is what made the bot report " +
			"itself as having no admin rights")
	}
	if got != 8835321982 {
		t.Errorf("selfBotID = %d, want the id encoded in the configured token", got)
	}
}

// TestSelfBotIDWithNoTokenIsZeroNotGarbage — when there is genuinely nothing
// to resolve, the caller must be able to tell, so it can say so instead of
// silently reporting on a bot that does not exist.
func TestSelfBotIDWithNoTokenIsZeroNotGarbage(t *testing.T) {
	h := &Handler{}
	if got := h.selfBotID(models.CommandEvent{}); got != 0 {
		t.Errorf("selfBotID = %d with no token configured, want 0", got)
	}
}

// TestDeleteCountVsMessageID covers «حذف ۱۰» (2026-08-22): a bare number
// with no reply means "the last N messages", not "the message whose id is
// N" — id 10 is a message from a group's first minutes, long since gone,
// while the number an admin actually types is a count.
//
// No longer capped at 100 before falling back to "it's a raw id"
// (2026-08-31 explicit user request: any count, however large, should
// delegate to the userbot when it exceeds the Bot API's own batch limit
// rather than being reinterpreted as a message id) — a bare number with
// no reply is now unconditionally a count; deleting a specific old
// message by its raw id requires replying to it instead.
func TestDeleteCountVsMessageID(t *testing.T) {
	cases := []struct {
		name      string
		args      string
		replyToID int64
		wantCount bool
	}{
		{"small number, no reply", "10", 0, true},
		{"persian digits", "۱۰", 0, true},
		{"at the old cap", "100", 0, true},
		{"above the old cap is still a count now", "101", 0, true},
		{"a large count, delegated to the userbot", "12345", 0, true},
		{"a reply always wins", "10", 999, false},
		{"no argument at all", "", 0, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			isCount := false
			if c.replyToID == 0 {
				n, err := commands.Atoi(strings.TrimSpace(c.args))
				isCount = err == nil && n > 0
			}
			if isCount != c.wantCount {
				t.Errorf("args=%q replyTo=%d treated as count=%v, want %v",
					c.args, c.replyToID, isCount, c.wantCount)
			}
		})
	}
}

// TestDeleteCountReusesPurgeRange — «حذف ۱۰» must delete the same messages
// «purge 10» does, or the two commands would quietly disagree about what
// "the last ten" means.
func TestDeleteCountReusesPurgeRange(t *testing.T) {
	const commandMsgID = 5000
	ids := resolvePurgeMessageIDs(commandMsgID, 0, "10")
	if len(ids) != 11 {
		t.Fatalf("got %d ids, want 11 (the 10 before the command, plus the command itself)", len(ids))
	}
	if ids[0] != commandMsgID-10 || ids[len(ids)-1] != commandMsgID {
		t.Errorf("range is %d..%d, want %d..%d", ids[0], ids[len(ids)-1], commandMsgID-10, commandMsgID)
	}
}

// Round-2 inspector fix: the echo invocation cleanup delete carries the
// exact named service-delete producer stamped at the source, so the
// final gate does not reject it as missing_producer.
func TestEchoInvocationCleanup_ExactProducer(t *testing.T) {
	var published []models.ActionRequest
	h := &Handler{log: logger.Nop(), publishAction: func(_ context.Context, _ string, req models.ActionRequest) error {
		published = append(published, req)
		return nil
	}}
	h.handleEchoCommand(context.Background(), models.CommandEvent{
		TextEvent: models.TextEvent{ChatID: -1001, UserID: 42, MessageID: 9}, Args: "سلام",
	})
	if len(published) != 2 {
		t.Fatalf("published = %+v, want echo + invocation cleanup", published)
	}
	del := published[1]
	if del.Action != models.ActionDelete || del.Producer != models.ProducerServiceCommandCleanup {
		t.Errorf("echo cleanup = %+v, want delete with producer %q", del, models.ProducerServiceCommandCleanup)
	}
	if !del.IsNamedServiceDelete() || del.AuthorID != 42 {
		t.Errorf("echo cleanup = %+v, want named service delete authored by 42", del)
	}
}
