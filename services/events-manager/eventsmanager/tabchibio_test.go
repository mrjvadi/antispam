package eventsmanager

import "testing"

// TestProfileLinkEvidence_DetectsAdvertisedDestinations covers the shapes
// an advertising account actually uses — the user's own observation that
// "بعضی از تبچی ها اسم و بیو این چیزا رو لینک دار میزارن".
func TestProfileLinkEvidence_DetectsAdvertisedDestinations(t *testing.T) {
	cases := []struct{ name, first, bio string }{
		{"url in bio", "Ali", "buy here https://example.com/shop"},
		{"t.me link in bio", "Ali", "join t.me/somechannel"},
		{"channel handle in bio", "Ali", "ads: @bigadchannel"},
		{"link in display name", "Shop https://example.com", ""},
		{"handle in display name", "Ali | @promochannel", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, found := profileLinkEvidence(c.first, "", "aliuser", c.bio); !found {
				t.Errorf("missed an advertised destination in %q / %q", c.first, c.bio)
			}
		})
	}
}

// TestProfileLinkEvidence_IgnoresOrdinaryProfiles is the half that
// matters most: this signal is worth 25 points toward banning someone, so
// an ordinary member's profile must never trip it.
func TestProfileLinkEvidence_IgnoresOrdinaryProfiles(t *testing.T) {
	cases := []struct{ name, first, last, bio string }{
		{"plain name", "Ali", "Rezaei", ""},
		{"ordinary bio", "Ali", "", "student, love football"},
		{"persian bio", "علی", "", "دانشجوی مهندسی، اهل تهران"},
		{"bio with a dot but no link", "Ali", "", "Hi. I am here."},
		{"emoji only", "Ali", "", "🙂🙂🙂"},
		{"short @ is not a handle", "Ali", "", "email me @ work"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if detail, found := profileLinkEvidence(c.first, c.last, "aliuser", c.bio); found {
				t.Errorf("ordinary profile flagged as advertising: matched %q", detail)
			}
		})
	}
}

// TestProfileLinkEvidence_IgnoresSelfReference: an account whose display
// name repeats its own @username is not pointing anywhere else, and
// counting that would flag a large number of perfectly normal users.
func TestProfileLinkEvidence_IgnoresSelfReference(t *testing.T) {
	if detail, found := profileLinkEvidence("Ali @aliuser", "", "aliuser", ""); found {
		t.Errorf("self-reference flagged as advertising: matched %q", detail)
	}
	// ...but a different handle alongside it must still count.
	if _, found := profileLinkEvidence("Ali @aliuser", "", "aliuser", "also @otherchannel"); !found {
		t.Error("a second, different handle should still be evidence")
	}
}

// TestProfileLinkEvidence_EmptyProfile guards the common no-bio case.
func TestProfileLinkEvidence_EmptyProfile(t *testing.T) {
	if _, found := profileLinkEvidence("", "", "", ""); found {
		t.Error("an empty profile must never be evidence")
	}
}
