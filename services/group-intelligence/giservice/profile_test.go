package giservice

import "testing"

func TestApplyBucketSnapshot_DecodesEveryKnownField(t *testing.T) {
	snap := map[string]string{
		"message_count":    "10",
		"edit_count":       "3",
		"reply_count":      "4",
		"command_count":    "2",
		"forwarded_count":  "1",
		"inline_bot_count": "5",
		"kind:text":        "7",
		"kind:photo":       "3",
	}
	profile := LocalProfile{MediaMix: map[string]int64{}}
	applyBucketSnapshot(&profile, snap)

	if profile.MessageCount != 10 {
		t.Errorf("MessageCount = %d, want 10", profile.MessageCount)
	}
	if profile.EditCount != 3 {
		t.Errorf("EditCount = %d, want 3", profile.EditCount)
	}
	if profile.ReplyCount != 4 {
		t.Errorf("ReplyCount = %d, want 4", profile.ReplyCount)
	}
	if profile.CommandCount != 2 {
		t.Errorf("CommandCount = %d, want 2", profile.CommandCount)
	}
	if profile.ForwardedCount != 1 {
		t.Errorf("ForwardedCount = %d, want 1", profile.ForwardedCount)
	}
	if profile.InlineBotCount != 5 {
		t.Errorf("InlineBotCount = %d, want 5", profile.InlineBotCount)
	}
	if profile.MediaMix["text"] != 7 {
		t.Errorf("MediaMix[text] = %d, want 7", profile.MediaMix["text"])
	}
	if profile.MediaMix["photo"] != 3 {
		t.Errorf("MediaMix[photo] = %d, want 3", profile.MediaMix["photo"])
	}
}

func TestApplyBucketSnapshot_EmptySnapshotLeavesZeroValues(t *testing.T) {
	profile := LocalProfile{MediaMix: map[string]int64{}}
	applyBucketSnapshot(&profile, map[string]string{})

	if profile.MessageCount != 0 || profile.EditCount != 0 || len(profile.MediaMix) != 0 {
		t.Errorf("profile = %+v, want all-zero for an empty snapshot", profile)
	}
}

func TestApplyBucketSnapshot_UnknownFieldsIgnored(t *testing.T) {
	profile := LocalProfile{MediaMix: map[string]int64{}}
	applyBucketSnapshot(&profile, map[string]string{"some_future_field": "99"})

	if profile.MessageCount != 0 {
		t.Errorf("MessageCount = %d, want 0 (unknown field must not be misparsed)", profile.MessageCount)
	}
}

func TestApplyBucketSnapshot_NonIntegerValueSkippedNotPanic(t *testing.T) {
	profile := LocalProfile{MediaMix: map[string]int64{}}
	// Defensive-only path — observeEventScript never actually writes a
	// non-integer value, but this proves the decode loop doesn't panic on
	// one.
	applyBucketSnapshot(&profile, map[string]string{"message_count": "not-a-number"})

	if profile.MessageCount != 0 {
		t.Errorf("MessageCount = %d, want 0 for an unparseable value", profile.MessageCount)
	}
}
