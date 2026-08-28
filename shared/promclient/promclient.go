// Package promclient is a minimal Prometheus HTTP API client — just
// enough for superpanel's dashboard screen (spec/02-GLOBAL-ADMIN-PANEL.md)
// to read a single instant-vector scalar back from the Prometheus that
// already scrapes every service (infra/prometheus/prometheus.yml). No new
// dependency: net/http and encoding/json only, the same outbound-HTTP
// convention cmdhandler already uses for its own httpClient
// (services/command-handler/cmdhandler/handler.go).
package promclient

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Client queries one Prometheus server's /api/v1/query endpoint.
type Client struct {
	baseURL    string
	httpClient *http.Client
}

// New builds a Client against baseURL (e.g. "http://prometheus:9090").
// The HTTP client carries a short, fixed timeout — this backs a live
// dashboard render, so an unreachable Prometheus must fail fast rather
// than blocking the whole panel.
func New(baseURL string) *Client {
	return &Client{
		baseURL:    strings.TrimRight(baseURL, "/"),
		httpClient: &http.Client{Timeout: 3 * time.Second},
	}
}

// queryResponse is the subset of Prometheus's instant-query response this
// client cares about — https://prometheus.io/docs/prometheus/latest/querying/api/#instant-queries
type queryResponse struct {
	Status string `json:"status"`
	Data   struct {
		Result []struct {
			// Value is [unix_timestamp, "string_value"] per the API's own
			// wire format — the sample's value always arrives as a string,
			// never a JSON number.
			Value []any `json:"value"`
		} `json:"result"`
	} `json:"data"`
}

// Query runs an instant PromQL query and returns its first result's
// value. ok is false whenever Prometheus is unreachable, the query
// errors, or the result vector is empty (e.g. the metric hasn't been
// scraped yet) — every caller must treat that as "unknown" and render a
// placeholder, never crash or block the panel on it.
func (c *Client) Query(ctx context.Context, promQL string) (value float64, ok bool) {
	if c == nil || c.baseURL == "" {
		return 0, false
	}

	endpoint := c.baseURL + "/api/v1/query?" + url.Values{"query": {promQL}}.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return 0, false
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return 0, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, false
	}

	var qr queryResponse
	if err := json.NewDecoder(resp.Body).Decode(&qr); err != nil {
		return 0, false
	}
	if qr.Status != "success" || len(qr.Data.Result) == 0 || len(qr.Data.Result[0].Value) != 2 {
		return 0, false
	}
	str, isStr := qr.Data.Result[0].Value[1].(string)
	if !isStr {
		return 0, false
	}
	f, err := strconv.ParseFloat(str, 64)
	if err != nil {
		return 0, false
	}
	return f, true
}
