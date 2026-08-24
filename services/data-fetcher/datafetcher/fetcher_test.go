package datafetcher

import (
	"encoding/json"
	"net/url"
	"reflect"
	"testing"
)

func TestBinanceTickerURLEncodesSymbolsAsJSONQuery(t *testing.T) {
	raw, err := binanceTickerURL([]string{"BTCUSDT", "ETHUSDT"})
	if err != nil {
		t.Fatalf("binanceTickerURL: %v", err)
	}

	parsed, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse URL: %v", err)
	}
	if parsed.Scheme != "https" || parsed.Host != "api.binance.com" || parsed.Path != "/api/v3/ticker/price" {
		t.Fatalf("unexpected endpoint: %s", raw)
	}

	var symbols []string
	if err := json.Unmarshal([]byte(parsed.Query().Get("symbols")), &symbols); err != nil {
		t.Fatalf("symbols query is not JSON: %v", err)
	}
	if want := []string{"BTCUSDT", "ETHUSDT"}; !reflect.DeepEqual(symbols, want) {
		t.Fatalf("symbols = %v, want %v", symbols, want)
	}
}

func TestBinanceTickerURLRejectsEmptySymbols(t *testing.T) {
	if _, err := binanceTickerURL(nil); err == nil {
		t.Fatal("expected an error for an empty symbol list")
	}
}
