package dispatcher

import (
	"context"
	"testing"
)

// reactionevent_test.go covers plan 042 (Plan 011 Phase B, sub-step 3):
// MessageReactionEvent/MessageReactionCountEvent.

func TestReactionKind(t *testing.T) {
	cases := []struct {
		name string
		rt   rawReactionType
		want string
	}{
		{"emoji", rawReactionType{Type: "emoji", Emoji: "👍"}, "👍"},
		{"custom_emoji", rawReactionType{Type: "custom_emoji", CustomEmojiID: "5368324170671202286"}, "custom_emoji"},
		{"paid", rawReactionType{Type: "paid"}, "paid"},
		{"unknown_future_type", rawReactionType{Type: "something_new"}, "unknown"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := reactionKind(c.rt); got != c.want {
				t.Errorf("reactionKind(%+v) = %q, want %q", c.rt, got, c.want)
			}
		})
	}
}

func TestReactionKind_NeverLeaksCustomEmojiID(t *testing.T) {
	// The actual privacy-relevant property: whatever the custom_emoji_id
	// value is, it must never appear in the output — only the fixed
	// "custom_emoji" category label does.
	got := reactionKind(rawReactionType{Type: "custom_emoji", CustomEmojiID: "some-unbounded-external-id"})
	if got != "custom_emoji" {
		t.Errorf("reactionKind leaked the raw custom_emoji_id: got %q", got)
	}
}

func TestReactionKinds_MapsSlice(t *testing.T) {
	got := reactionKinds([]rawReactionType{{Type: "emoji", Emoji: "❤️"}, {Type: "paid"}})
	if len(got) != 2 || got[0] != "❤️" || got[1] != "paid" {
		t.Errorf("reactionKinds = %v, want [❤️ paid]", got)
	}
}

// TestPublishMessageReaction_DisabledByDefault_NeverTouchesPub proves the
// gate: with publishReactionEvents at its zero-value default (false), a
// nil *publisher.Publisher (noopDispatcher's own shape) never panics.
func TestPublishMessageReaction_DisabledByDefault_NeverTouchesPub(t *testing.T) {
	d := noopDispatcher(t)
	if d.publishReactionEvents {
		t.Fatal("noopDispatcher must not have publishReactionEvents set")
	}
	ctx := context.Background()
	d.publishMessageReaction(ctx, &rawMessageReaction{Chat: rawChat{ID: -100123, Type: "supergroup"}})
	d.publishMessageReactionCount(ctx, &rawMessageReactionCount{Chat: rawChat{ID: -100123, Type: "supergroup"}})
}
