package utilitymarket

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/mrjvadi/antispamV2/shared/locale"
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

	if got := s.handleRate(context.Background(), locale.Fa, "eur"); got != "💱 1 USD = 0.9200 EUR" {
		t.Fatalf("unexpected rate response: %q", got)
	}
}

func TestHandleRateUnknownCurrency(t *testing.T) {
	s := &Service{httpClient: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return response(http.StatusOK, `{"rates":{"EUR":0.92}}`), nil
	})}}
	if got := s.handleRate(context.Background(), locale.Fa, "XYZ"); got != "ارز XYZ پیدا نشد." {
		t.Fatalf("unexpected unknown-currency response: %q", got)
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
	if got := s.handleRate(context.Background(), locale.En, "XYZ"); got != "Currency XYZ not found." {
		t.Fatalf("unexpected en unknown-currency response: %q", got)
	}
}

func TestHandlePriceUsage(t *testing.T) {
	s := &Service{}
	if got := s.handlePrice(context.Background(), locale.Fa, ""); got != "مثال: /price BTC" {
		t.Fatalf("unexpected price-usage response: %q", got)
	}
	if got := s.handlePrice(context.Background(), locale.En, ""); got != "Example: /price BTC" {
		t.Fatalf("unexpected en price-usage response: %q", got)
	}
}
