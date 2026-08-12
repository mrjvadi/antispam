package groupsettings

import (
	"testing"

	"github.com/mrjvadi/antispamV2/shared/telegramui"
)

func intp(n int) *int { return &n }

func TestMessageLifetimeMode_IsValid(t *testing.T) {
	valid := []MessageLifetimeMode{LifetimeInheritGroup, LifetimeKeep, LifetimeDeleteAfter, LifetimeSession}
	for _, m := range valid {
		if !m.IsValid() {
			t.Errorf("IsValid(%q) = false, want true", m)
		}
	}
}

// TestMessageLifetimeMode_HostileUnknownFailsClosed is plan 015 Phase B
// item 5: "hostile/unknown mode test اضافه کن." An unrecognized mode —
// whether from a future schema version this build predates, or corrupted/
// hand-edited storage — must never be treated as valid, and specifically
// must never be silently treated as an instruction to delete anything.
// IsValid is the fail-closed gate every caller (Validate, ResolveMessageLifetime)
// routes through; this test exercises it directly with adversarial inputs.
func TestMessageLifetimeMode_HostileUnknownFailsClosed(t *testing.T) {
	hostile := []MessageLifetimeMode{
		"",
		"delete",              // plausible-looking but not an actual mode
		"DELETE_AFTER",        // wrong case
		"delete_after ",       // trailing whitespace
		"keep; DROP TABLE x;", // injection-shaped garbage — must be inert, not special-cased
		"session\x00keep",     // embedded NUL
		"inherit_group\ndelete_after",
	}
	for _, m := range hostile {
		if m.IsValid() {
			t.Errorf("IsValid(%q) = true, want false (hostile/unknown mode must fail closed)", m)
		}
	}
}

func TestMessageLifetimePolicy_Validate_HostileUnknownMode(t *testing.T) {
	p := MessageLifetimePolicy{Mode: MessageLifetimeMode("not_a_real_mode")}
	if err := p.Validate(DefaultPlatformLifetimeBounds); err == nil {
		t.Error("Validate must reject an unknown mode, not silently accept it")
	}
}

func TestMessageLifetimePolicy_Validate_DeleteAfter(t *testing.T) {
	bounds := PlatformLifetimeBounds{MinSeconds: 10, MaxSeconds: 3600}

	cases := []struct {
		name    string
		secs    *int
		wantErr bool
	}{
		{"nil seconds", nil, true},
		{"zero seconds", intp(0), true},
		{"negative seconds", intp(-5), true},
		{"below platform min", intp(5), true},
		{"at platform min", intp(10), false},
		{"within bounds", intp(60), false},
		{"at platform max", intp(3600), false},
		{"above platform max", intp(3601), true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := MessageLifetimePolicy{Mode: LifetimeDeleteAfter, DeleteAfterSeconds: c.secs}
			err := p.Validate(bounds)
			if (err != nil) != c.wantErr {
				t.Errorf("Validate(delete_after, secs=%v) error = %v, wantErr %v", c.secs, err, c.wantErr)
			}
		})
	}
}

func TestMessageLifetimePolicy_Validate_KeepAndInheritAlwaysValid(t *testing.T) {
	for _, mode := range []MessageLifetimeMode{LifetimeKeep, LifetimeInheritGroup} {
		p := MessageLifetimePolicy{Mode: mode}
		if err := p.Validate(DefaultPlatformLifetimeBounds); err != nil {
			t.Errorf("Validate(%q) = %v, want nil (no duration to validate)", mode, err)
		}
	}
}

func TestMessageLifetimePolicy_Validate_Session(t *testing.T) {
	bounds := PlatformLifetimeBounds{MinSeconds: 10, MaxSeconds: 100}

	if err := (MessageLifetimePolicy{Mode: LifetimeSession}).Validate(bounds); err != nil {
		t.Errorf("session with no MaxDeferralSeconds should be valid (safety expiry is optional): %v", err)
	}
	if err := (MessageLifetimePolicy{Mode: LifetimeSession, MaxDeferralSeconds: intp(50)}).Validate(bounds); err != nil {
		t.Errorf("session within platform max should be valid: %v", err)
	}
	if err := (MessageLifetimePolicy{Mode: LifetimeSession, MaxDeferralSeconds: intp(0)}).Validate(bounds); err == nil {
		t.Error("session with MaxDeferralSeconds=0 should be rejected (must be positive when set)")
	}
	if err := (MessageLifetimePolicy{Mode: LifetimeSession, MaxDeferralSeconds: intp(1000)}).Validate(bounds); err == nil {
		t.Error("session exceeding platform max should be rejected")
	}
}

func TestResolveMessageLifetime_PrecedenceOrder(t *testing.T) {
	bounds := DefaultPlatformLifetimeBounds
	trusted := MessageLifetimePolicy{Mode: LifetimeDeleteAfter, DeleteAfterSeconds: intp(11)}
	surfacePolicy := MessageLifetimePolicy{Mode: LifetimeDeleteAfter, DeleteAfterSeconds: intp(22)}
	groupDefault := MessageLifetimePolicy{Mode: LifetimeDeleteAfter, DeleteAfterSeconds: intp(33)}
	systemDefault := MessageLifetimePolicy{Mode: LifetimeDeleteAfter, DeleteAfterSeconds: intp(44)}
	templateSecs := 55

	t.Run("trusted explicit wins over everything", func(t *testing.T) {
		got, err := ResolveMessageLifetime(LifetimePrecedenceInputs{
			TrustedExplicit:         &trusted,
			TemplateDeleteAfterSecs: &templateSecs,
			PerSurfaceGroupPolicy:   &surfacePolicy,
			GroupDefault:            &groupDefault,
			SystemDefault:           &systemDefault,
		}, bounds)
		if err != nil || got.DeleteAfterSeconds == nil || *got.DeleteAfterSeconds != 11 {
			t.Errorf("got %+v, err %v; want trusted explicit (11s)", got, err)
		}
	})

	t.Run("template beats per-surface/group/system", func(t *testing.T) {
		got, err := ResolveMessageLifetime(LifetimePrecedenceInputs{
			TemplateDeleteAfterSecs: &templateSecs,
			PerSurfaceGroupPolicy:   &surfacePolicy,
			GroupDefault:            &groupDefault,
			SystemDefault:           &systemDefault,
		}, bounds)
		if err != nil || got.DeleteAfterSeconds == nil || *got.DeleteAfterSeconds != 55 {
			t.Errorf("got %+v, err %v; want template (55s)", got, err)
		}
	})

	t.Run("per-surface beats group/system default", func(t *testing.T) {
		got, err := ResolveMessageLifetime(LifetimePrecedenceInputs{
			PerSurfaceGroupPolicy: &surfacePolicy,
			GroupDefault:          &groupDefault,
			SystemDefault:         &systemDefault,
		}, bounds)
		if err != nil || got.DeleteAfterSeconds == nil || *got.DeleteAfterSeconds != 22 {
			t.Errorf("got %+v, err %v; want per-surface (22s)", got, err)
		}
	})

	t.Run("group default beats system default", func(t *testing.T) {
		got, err := ResolveMessageLifetime(LifetimePrecedenceInputs{
			GroupDefault:  &groupDefault,
			SystemDefault: &systemDefault,
		}, bounds)
		if err != nil || got.DeleteAfterSeconds == nil || *got.DeleteAfterSeconds != 33 {
			t.Errorf("got %+v, err %v; want group default (33s)", got, err)
		}
	})

	t.Run("system default is the last real level", func(t *testing.T) {
		got, err := ResolveMessageLifetime(LifetimePrecedenceInputs{SystemDefault: &systemDefault}, bounds)
		if err != nil || got.DeleteAfterSeconds == nil || *got.DeleteAfterSeconds != 44 {
			t.Errorf("got %+v, err %v; want system default (44s)", got, err)
		}
	})

	t.Run("everything absent falls back to safe keep", func(t *testing.T) {
		got, err := ResolveMessageLifetime(LifetimePrecedenceInputs{}, bounds)
		if err != nil || got.Mode != LifetimeKeep {
			t.Errorf("got %+v, err %v; want safe keep", got, err)
		}
	})

	t.Run("inherit_group at a level is skipped, not stopped at", func(t *testing.T) {
		inherit := MessageLifetimePolicy{Mode: LifetimeInheritGroup}
		got, err := ResolveMessageLifetime(LifetimePrecedenceInputs{
			TrustedExplicit: &inherit,
			GroupDefault:    &groupDefault,
			SystemDefault:   &systemDefault,
		}, bounds)
		if err != nil || got.DeleteAfterSeconds == nil || *got.DeleteAfterSeconds != 33 {
			t.Errorf("got %+v, err %v; want group default (33s), inherit_group at a higher level should be skipped", got, err)
		}
	})

	t.Run("template with zero/negative seconds is skipped, matching legacy AutoDeleteSecs semantics", func(t *testing.T) {
		zero := 0
		got, err := ResolveMessageLifetime(LifetimePrecedenceInputs{
			TemplateDeleteAfterSecs: &zero,
			GroupDefault:            &groupDefault,
		}, bounds)
		if err != nil || got.DeleteAfterSeconds == nil || *got.DeleteAfterSeconds != 33 {
			t.Errorf("got %+v, err %v; want group default (33s), zero template seconds should be skipped", got, err)
		}
	})

	t.Run("invalid resolved policy returns an error, not a silent fallback", func(t *testing.T) {
		invalid := MessageLifetimePolicy{Mode: LifetimeDeleteAfter, DeleteAfterSeconds: intp(-1)}
		_, err := ResolveMessageLifetime(LifetimePrecedenceInputs{TrustedExplicit: &invalid}, bounds)
		if err == nil {
			t.Error("ResolveMessageLifetime must surface a validation error, not silently substitute a fallback")
		}
	})
}

func TestLegacyAutoDeleteSecsToPolicy(t *testing.T) {
	cases := []struct {
		name string
		in   *int
		want MessageLifetimePolicy
	}{
		{"nil means inherit", nil, MessageLifetimePolicy{Mode: LifetimeInheritGroup}},
		{"zero means keep", intp(0), MessageLifetimePolicy{Mode: LifetimeKeep}},
		{"negative means keep", intp(-1), MessageLifetimePolicy{Mode: LifetimeKeep}},
		{"positive means delete_after", intp(30), MessageLifetimePolicy{Mode: LifetimeDeleteAfter, DeleteAfterSeconds: intp(30)}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := LegacyAutoDeleteSecsToPolicy(c.in)
			if got.Mode != c.want.Mode {
				t.Errorf("Mode = %q, want %q", got.Mode, c.want.Mode)
			}
			if (got.DeleteAfterSeconds == nil) != (c.want.DeleteAfterSeconds == nil) {
				t.Fatalf("DeleteAfterSeconds nilness mismatch: got %v, want %v", got.DeleteAfterSeconds, c.want.DeleteAfterSeconds)
			}
			if got.DeleteAfterSeconds != nil && *got.DeleteAfterSeconds != *c.want.DeleteAfterSeconds {
				t.Errorf("DeleteAfterSeconds = %d, want %d", *got.DeleteAfterSeconds, *c.want.DeleteAfterSeconds)
			}
		})
	}
}

func TestToTelegramUILifetime(t *testing.T) {
	t.Run("keep becomes permanent", func(t *testing.T) {
		got, err := ToTelegramUILifetime(MessageLifetimePolicy{Mode: LifetimeKeep})
		if err != nil || !got.Permanent {
			t.Errorf("got %+v, err %v; want Permanent=true", got, err)
		}
	})

	t.Run("delete_after becomes AfterSeconds", func(t *testing.T) {
		got, err := ToTelegramUILifetime(MessageLifetimePolicy{Mode: LifetimeDeleteAfter, DeleteAfterSeconds: intp(42)})
		want := telegramui.MessageLifetime{Permanent: false, AfterSeconds: 42}
		if err != nil || got != want {
			t.Errorf("got %+v, err %v; want %+v", got, err, want)
		}
	})

	t.Run("delete_after with no seconds is an error, not a guessed default", func(t *testing.T) {
		if _, err := ToTelegramUILifetime(MessageLifetimePolicy{Mode: LifetimeDeleteAfter}); err == nil {
			t.Error("want an error for delete_after with nil DeleteAfterSeconds")
		}
	})

	t.Run("session has no fixed duration to translate", func(t *testing.T) {
		if _, err := ToTelegramUILifetime(MessageLifetimePolicy{Mode: LifetimeSession}); err == nil {
			t.Error("want an error — session must be resolved to a concrete decision before this call")
		}
	})

	t.Run("inherit_group must be resolved first", func(t *testing.T) {
		if _, err := ToTelegramUILifetime(MessageLifetimePolicy{Mode: LifetimeInheritGroup}); err == nil {
			t.Error("want an error — inherit_group is not a resolved policy")
		}
	})

	t.Run("hostile unknown mode is rejected, not passed through", func(t *testing.T) {
		if _, err := ToTelegramUILifetime(MessageLifetimePolicy{Mode: "garbage"}); err == nil {
			t.Error("want an error for an unknown mode")
		}
	})
}
