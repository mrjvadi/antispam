package pgstore

import "testing"

// tabchi_test.go pins ScoreTabchi's false-positive protections. Each case
// here is a scenario the user explicitly called out while specifying this
// feature — they are the requirements, not incidental coverage.

// TestScoreTabchi_RealUserWithOccasionalAnnouncementIsNotFlagged is the
// central requirement: "ی کاربر میاد داخل چندتا گروه ی تبلیغ رو میفرسته
// ولی چت های مفید هم داره شاید میخواد ی چیزی رو اطلاع رسانی کنه". Someone
// with a real conversational history who posts an announcement across
// several groups must not be confirmed, however many groups they hit.
func TestScoreTabchi_RealUserWithOccasionalAnnouncementIsNotFlagged(t *testing.T) {
	th := DefaultTabchiThresholds()
	score, status := ScoreTabchi(TabchiTally{
		AdMessages:    4,
		GroupsHit:     4,
		TotalMessages: 500, // a real member's ordinary chat history
	}, th)
	if status == TabchiConfirmed {
		t.Fatalf("a real user with 500 messages and 4 announcements was confirmed (score %.1f)", score)
	}
	if status == TabchiWatching {
		t.Errorf("score %.1f put a clearly-legitimate user under watch", score)
	}
}

// TestScoreTabchi_PureAdAccountIsConfirmed is the other side: an account
// whose entire message history is ads, spread across many groups, is
// exactly what this system exists to catch.
func TestScoreTabchi_PureAdAccountIsConfirmed(t *testing.T) {
	th := DefaultTabchiThresholds()
	score, status := ScoreTabchi(TabchiTally{
		AdMessages:    20,
		GroupsHit:     20,
		TotalMessages: 20, // every single message was an ad
	}, th)
	if status != TabchiConfirmed {
		t.Fatalf("a pure ad account scored %.1f / %q, want confirmed", score, status)
	}
}

// TestScoreTabchi_NewAccountBelowMinMessagesIsNotJudged covers the user's
// "ی کاربر باید مثلا حداقل ۱۰ تا پیام بده" requirement. Without the
// MinMessages gate a brand-new account whose first message is an ad has a
// perfect 100% ratio — the single most dangerous false positive this
// model can produce.
func TestScoreTabchi_NewAccountBelowMinMessagesIsNotJudged(t *testing.T) {
	th := DefaultTabchiThresholds()
	score, status := ScoreTabchi(TabchiTally{
		AdMessages:    3,
		GroupsHit:     3,
		TotalMessages: 3, // 100% ratio, but only 3 messages of evidence
	}, th)
	if status == TabchiConfirmed {
		t.Fatalf("a 3-message account was confirmed on a 100%% ratio (score %.1f)", score)
	}
	// The ratio term must contribute nothing at all below the gate;
	// breadth alone (3 groups x 3) is all that may remain.
	if score != 9 {
		t.Errorf("score = %.1f, want 9 (breadth only — the ratio term must be suppressed)", score)
	}
}

// TestScoreTabchi_SingleGroupNeverConfirms pins MinGroups: one venue is
// never a campaign, no matter how damning everything else looks.
func TestScoreTabchi_SingleGroupNeverConfirms(t *testing.T) {
	th := DefaultTabchiThresholds()
	_, status := ScoreTabchi(TabchiTally{
		AdMessages:    50,
		GroupsHit:     1,
		TotalMessages: 50,
		BioLink:       true,
		HoneypotHit:   true,
	}, th)
	if status != "" {
		t.Fatalf("status = %q, want empty — a single group must never confirm", status)
	}
}

// TestScoreTabchi_BreadthAloneCannotConfirm proves the deliberate cap:
// group-hopping on its own tops out below ConfirmScore, so a confirmation
// always requires the ratio (or a profile/trap signal) to agree.
func TestScoreTabchi_BreadthAloneCannotConfirm(t *testing.T) {
	th := DefaultTabchiThresholds()
	score, status := ScoreTabchi(TabchiTally{
		AdMessages:    50,
		GroupsHit:     50,     // far past the cap
		TotalMessages: 100000, // ratio is effectively zero
	}, th)
	if status == TabchiConfirmed {
		t.Fatalf("breadth alone confirmed a suspect (score %.1f)", score)
	}
	// The invariant that matters: however many groups are hit, breadth
	// alone must land short of the confirmation line. (An effectively-zero
	// ratio still contributes a hair above the 30-point cap, so this
	// asserts the threshold rather than an exact number.)
	if score >= th.ConfirmScore {
		t.Errorf("score = %.2f, want below ConfirmScore %.0f on breadth alone", score, th.ConfirmScore)
	}
}

// TestScoreTabchi_HoneypotAndBioLiftAWeakRatio covers the intended
// interaction: a trap-group join plus a link in the bio is strong enough
// to confirm an account whose ratio alone would only earn a watch.
func TestScoreTabchi_HoneypotAndBioLiftAWeakRatio(t *testing.T) {
	th := DefaultTabchiThresholds()
	_, status := ScoreTabchi(TabchiTally{
		AdMessages:    5,
		GroupsHit:     3,
		TotalMessages: 20,
		BioLink:       true,
		HoneypotHit:   true,
	}, th)
	if status != TabchiConfirmed {
		t.Fatalf("status = %q, want confirmed (honeypot + bio link + real ratio)", status)
	}
}
