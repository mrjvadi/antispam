package cmdhandler

import (
	"testing"

	"github.com/mrjvadi/antispamV2/shared/commands"
	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/locale"
)

func TestParseDatabaseBackedMessageSettings(t *testing.T) {
	current := groupsettings.DefaultSettings()
	for _, tc := range []struct {
		cmd       commands.ID
		args      string
		wantField string
	}{
		{commands.SetAutoDelete, "90", "auto_delete_secs"},
		{commands.SetBotMessageDedup, "45", "bot_message_dedup_secs"},
		{commands.SetCommandCleanup, "120", "command_cleanup_secs"},
	} {
		field, _, _, mutate, err := parseSettingsCommand(string(tc.cmd), tc.args, current)
		if err != nil || field != tc.wantField || mutate == nil {
			t.Fatalf("%s: field=%q mutate=%v err=%v", tc.cmd, field, mutate != nil, err)
		}
	}
}

func TestSettingsConfirmationUsesLocalizedLabelAndValue(t *testing.T) {
	got := settingsConfirmation(locale.Fa, "bot_message_dedup_secs", "60")
	if got == "" || got == "bot_message_dedup_secs" {
		t.Fatalf("got raw storage field instead of localized confirmation: %q", got)
	}
}
