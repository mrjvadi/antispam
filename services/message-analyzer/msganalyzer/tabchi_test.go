package msganalyzer

import (
	"testing"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/models"
)

func zero() *int { z := 0; return &z }

var adViolations = []models.Violation{{Type: models.ViolationCrossGroup}, {Type: models.ViolationLink}}

// TestTabchiEvidence_AdvertisingGroupProducesNoEvidence is the user's own
// requirement: "بعضی از گروه ها برای تبلیغات هستن... اگه قفل لینک باز بود
// و فروارد باز بود خیلی روی شناسایی تبچی ها تاثیر نزاره چون باعث میشه
// همه ای افراد داخل اون چت رو به عنوان تبچی شناسایی بشه". A group that
// locks neither links nor forwards is an advertising venue by its own
// configuration, and nothing posted there may count against the sender.
func TestTabchiEvidence_AdvertisingGroupProducesNoEvidence(t *testing.T) {
	adGroup := groupsettings.Settings{} // no link lock, no forward lock
	if got := tabchiEvidenceFor(adGroup, 0, adViolations); len(got) != 0 {
		t.Fatalf("collected %v from an advertising group, want nothing", got)
	}
}

// TestTabchiEvidence_LinkLockedGroupProducesEvidence is the inverse: a
// group that does forbid links is a place where a promotional message is
// genuinely out of order, so it counts.
func TestTabchiEvidence_LinkLockedGroupProducesEvidence(t *testing.T) {
	strict := groupsettings.Settings{MaxLinksAllowed: zero()}
	got := tabchiEvidenceFor(strict, 0, adViolations)
	if len(got) != 2 {
		t.Fatalf("got %v, want both cross_group and link_spam evidence", got)
	}
}

// TestTabchiEvidence_ForwardLockAloneIsEnough — either lock qualifies a
// group as ad-restrictive; a group can ban forwards without banning links.
func TestTabchiEvidence_ForwardLockAloneIsEnough(t *testing.T) {
	strict := groupsettings.Settings{BlockForwarded: true}
	if got := tabchiEvidenceFor(strict, 0, adViolations); len(got) == 0 {
		t.Fatal("a forward-locked group produced no evidence")
	}
}

// TestTabchiEvidence_AdvertisingTopicIsExcludedFromAStrictGroup covers the
// forum case the user raised alongside ad groups ("یا داخل تایپ های
// تبلیغاتی"): one topic opened up for ads inside an otherwise strict
// group must stop collecting evidence on its own, without disarming the
// rest of that group.
func TestTabchiEvidence_AdvertisingTopicIsExcludedFromAStrictGroup(t *testing.T) {
	const adTopic = int64(42)
	strictGroupWithAdTopic := groupsettings.Settings{
		MaxLinksAllowed: zero(), // group-wide: links banned
		BlockForwarded:  true,   // group-wide: forwards banned
		TopicOverrides: map[int64]map[string]bool{
			adTopic: {"link": false, "fwd": false}, // ...except in this one topic
		},
	}

	if got := tabchiEvidenceFor(strictGroupWithAdTopic, adTopic, adViolations); len(got) != 0 {
		t.Fatalf("collected %v from the group's designated advertising topic, want nothing", got)
	}
	// Every other topic in the same group must still collect normally.
	if got := tabchiEvidenceFor(strictGroupWithAdTopic, 99, adViolations); len(got) == 0 {
		t.Fatal("an ordinary topic in the same group stopped collecting evidence")
	}
}

// TestTabchiEvidence_NonAdViolationsAreIgnored pins the kind filter:
// being rude is not being a Tabchi, so profanity/emoji/flood must never
// feed the ad ratio.
func TestTabchiEvidence_NonAdViolationsAreIgnored(t *testing.T) {
	strict := groupsettings.Settings{MaxLinksAllowed: zero()}
	got := tabchiEvidenceFor(strict, 0, []models.Violation{
		{Type: models.ViolationProfanity},
		{Type: models.ViolationEmoji},
		{Type: models.ViolationFlood},
	})
	if len(got) != 0 {
		t.Fatalf("got %v from non-advertising violations, want nothing", got)
	}
}
