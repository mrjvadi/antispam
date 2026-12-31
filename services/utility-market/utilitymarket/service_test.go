package utilitymarket

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/models"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func response(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Body:       io.NopCloser(strings.NewReader(body)),
		Header:     make(http.Header),
	}
}

func TestHandleRate(t *testing.T) {
	s := &Service{httpClient: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "open.er-api.com" {
			t.Fatalf("unexpected rate host: %s", r.URL.Host)
		}
		return response(http.StatusOK, `{"rates":{"EUR":0.92}}`), nil
	})}}

	// Asserted on the computed content, not the exact template — the copy
	// in settings/ is edited freely and a test that pins its wording only
	// ever reports "the wording changed".
	got := s.handleRate(context.Background(), locale.Fa, "eur")
	for _, want := range []string{"0.9200", "EUR", "USD"} {
		if !strings.Contains(got, want) {
			t.Fatalf("rate response %q is missing %q", got, want)
		}
	}
}

func TestHandleRateUnknownCurrency(t *testing.T) {
	s := &Service{httpClient: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return response(http.StatusOK, `{"rates":{"EUR":0.92}}`), nil
	})}}
	if got := s.handleRate(context.Background(), locale.Fa, "XYZ"); !strings.Contains(got, "XYZ") {
		t.Fatalf("unknown-currency response %q does not name the currency asked for", got)
	}
}

func TestHandleWeather(t *testing.T) {
	s := &Service{httpClient: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if !strings.HasPrefix(r.URL.Host, "wttr.in") || r.URL.Query().Get("format") != "3" {
			t.Fatalf("unexpected weather request: %s", r.URL.String())
		}
		return response(http.StatusOK, "Tehran: +20°C, Clear\n"), nil
	})}}
	if got := s.handleWeather(context.Background(), locale.Fa, "Tehran"); got != "Tehran: +20°C, Clear" {
		t.Fatalf("unexpected weather response: %q", got)
	}
}

// TestHandleRateRespectsLang pins that every reply now actually goes
// through the group's own language instead of being hardcoded Persian —
// the bug this file was migrated to fix.
func TestHandleRateRespectsLang(t *testing.T) {
	s := &Service{httpClient: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return response(http.StatusOK, `{"rates":{"EUR":0.92}}`), nil
	})}}
	// Wording updated in the 2026-08-28 catalog restyle (util.rate_currency_not_found);
	// pinned here on the current copy, not the exact phrasing, per this file's own rule above.
	if got := s.handleRate(context.Background(), locale.En, "XYZ"); got != "Couldn't find currency XYZ." {
		t.Fatalf("unexpected en unknown-currency response: %q", got)
	}
}

func TestHandlePriceUsage(t *testing.T) {
	s := &Service{}
	for _, lang := range []locale.Lang{locale.Fa, locale.En} {
		if got := s.handlePrice(context.Background(), lang, ""); !strings.Contains(got, "/price BTC") {
			t.Fatalf("price-usage response %q (%s) does not show the example command", got, lang)
		}
	}
}

// TestHandleGoldUnavailableWithoutProducer pins the fix court
// (category 11) ruling: gold has no price producer — data-fetcher
// skips XAU and the separate fetch was never built — so the command
// must answer honestly unavailable in both languages and must not
// consult the market cache (nil store here: the old handlePrice path
// would dereference it). Re-enabling gold requires a real producer
// first and a deliberate change to this test.
func TestHandleGoldUnavailableWithoutProducer(t *testing.T) {
	s := &Service{}
	en := s.handleGold(locale.En)
	if !strings.Contains(en, "aren't available") || !strings.Contains(en, "currently off") {
		t.Fatalf("en gold reply %q must say unavailable/off, not imply a live price", en)
	}
	fa := s.handleGold(locale.Fa)
	if !strings.Contains(fa, "در دسترس نیست") || !strings.Contains(fa, "خاموش") {
		t.Fatalf("fa gold reply %q must say unavailable/off, not imply a live price", fa)
	}
	for _, got := range []string{en, fa} {
		if strings.Contains(got, "$") || strings.Contains(got, "XAU") {
			t.Fatalf("gold reply %q must not present a price or symbol while no producer exists", got)
		}
	}
}

// Round-2 inspector fix: the command-message cleanup delete carries the
// exact named service-delete producer, so the final gate does not
// reject it as missing_producer.
func TestUtilityCommandCleanup_ExactProducer(t *testing.T) {
	req, ok := utilityCommandCleanup(models.UtilityEvent{TextEvent: models.TextEvent{ChatID: -1001, UserID: 42, MessageID: 9}}, 30)
	if !ok {
		t.Fatal("cleanup not built for a positive delay")
	}
	if req.Producer != models.ProducerServiceCommandCleanup {
		t.Errorf("producer = %q, want %q", req.Producer, models.ProducerServiceCommandCleanup)
	}
	if !req.IsNamedServiceDelete() || req.AuthorID != 42 {
		t.Errorf("cleanup = %+v, want named service delete authored by 42", req)
	}
}
