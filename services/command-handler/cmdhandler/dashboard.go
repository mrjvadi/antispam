package cmdhandler

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
)

// dashboard.go implements spec/02-GLOBAL-ADMIN-PANEL.md's "📊 داشبورد"
// screen — the one piece of that spec's global-admin surface superpanel.go
// was missing entirely. Same primitives as every other superpanel screen
// (renderSuperAdminPicker/renderFeatureSwitches/renderSuperAdminsList):
// locale.T for the body, marshalKeyboard for the buttons, edit-in-place via
// publishPanelEdit — no parallel mechanism.
//
// Every number here comes from a real, already-exposed source: Prometheus
// metrics this fleet's services already export (see each service's own
// metrics.go — not one metric was invented for this screen) for the live
// throughput/queue tiles, and direct Postgres/Redis/Mongo/NATS reachability
// for the health tiles, the same pgstore.Store/redisstore.Store/
// mongostore.Store/jetstream.JetStream the rest of command-handler already
// holds (h.pg/h.redis/h.mongo/h.js).
const superPanelDashboardRoute = "sap:dash"

// dashboardQueryTimeout bounds the whole fan-out below — a slow or
// unreachable Prometheus/Postgres/Redis/Mongo/NATS must never block the
// panel from rendering; every tile it couldn't reach in time just falls
// back to the "unknown" placeholder.
const dashboardQueryTimeout = 4 * time.Second

// dashboardMetric is one Prometheus instant query, tagged with the locale
// label key for its line and a formatter for the raw float64 PromQL
// returns.
type dashboardMetric struct {
	labelKey string
	promQL   string
	format   func(float64) string
}

// formatRatePerSec omits a "/s" suffix deliberately (2026-08-25 wording
// audit): every label this feeds already says "بر ثانیه"/"per second", so
// the suffix was pure redundant jargon on top of a Persian label.
func formatRatePerSec(v float64) string { return fmt.Sprintf("%.1f", v) }
func formatCount(v float64) string      { return fmt.Sprintf("%.0f", v) }

// formatMillis returns a bare number, not "%.0f ms" — same reasoning as
// formatRatePerSec: cmd.superpanel_dash_ai_latency's own label text now
// carries the unit ("میلی‌ثانیه"/"ms") instead of stapling a Latin
// abbreviation onto the value.
func formatMillis(v float64) string { return fmt.Sprintf("%.0f", v*1000) }

// dashboardMetrics is the live-throughput half of the screen — everything
// Prometheus already scrapes (infra/prometheus/prometheus.yml). See each
// query's own comment for exactly which service/metrics.go it reads.
var dashboardMetrics = []dashboardMetric{
	{
		// messages/sec — msganalyzer_handle_duration_seconds is a per-message
		// histogram (services/message-analyzer/msganalyzer/metrics.go); its
		// _count series increments once per processed message, so its rate
		// is messages/sec.
		labelKey: "cmd.superpanel_dash_msgs_per_sec",
		promQL:   `sum(rate(msganalyzer_handle_duration_seconds_count[1m]))`,
		format:   formatRatePerSec,
	},
	{
		// spam detections — msganalyzer_rule_evaluations_total{outcome="matched"}
		// (services/message-analyzer/msganalyzer/rules/metrics.go) is the
		// closest real counter: a rule matching is exactly a spam/violation
		// detection. Shown as a 5-minute count, not a rate, since a single
		// detection is the meaningful unit here.
		labelKey: "cmd.superpanel_dash_spam_detections",
		promQL:   `sum(increase(msganalyzer_rule_evaluations_total{outcome="matched"}[5m]))`,
		format:   formatCount,
	},
	{
		// actions/sec — action_worker_executed_total (services/action-worker/
		// actionworker/metrics.go) counts every action actually sent to the
		// Telegram API.
		labelKey: "cmd.superpanel_dash_actions_per_sec",
		promQL:   `sum(rate(action_worker_executed_total[1m]))`,
		format:   formatRatePerSec,
	},
	{
		// queue depth — gateway_pool_queue_length (services/gateway/gateway/
		// gateway.go) is a live gauge of jobs waiting in the ingress worker
		// pool, the closest real "queue depth" this fleet exposes.
		labelKey: "cmd.superpanel_dash_queue_depth",
		promQL:   `gateway_pool_queue_length`,
		format:   formatCount,
	},
	{
		// AI latency — nsfw_scan_duration_seconds (services/nsfw-scanner/
		// nsfwscanner/scanner.go) is this fleet's only ML/AI inference-call
		// histogram; average latency over the last 5 minutes.
		labelKey: "cmd.superpanel_dash_ai_latency",
		promQL:   `rate(nsfw_scan_duration_seconds_sum[5m]) / rate(nsfw_scan_duration_seconds_count[5m])`,
		format:   formatMillis,
	},
}

// dashboardCheck is one boolean reachability probe for the infra-health
// half of the screen.
type dashboardCheck struct {
	labelKey string
	probe    func(ctx context.Context, h *Handler) bool
}

var dashboardChecks = []dashboardCheck{
	{
		labelKey: "cmd.superpanel_dash_health_nats",
		// AccountInfo is a lightweight round trip to the JetStream account
		// — the same jetstream.JetStream handle Start() already uses to
		// manage consumers, no new connection.
		probe: func(ctx context.Context, h *Handler) bool {
			if h.js == nil {
				return false
			}
			_, err := h.js.AccountInfo(ctx)
			return err == nil
		},
	},
	{
		labelKey: "cmd.superpanel_dash_health_redis",
		probe: func(ctx context.Context, h *Handler) bool {
			return h.redis != nil && h.redis.Ping(ctx) == nil
		},
	},
	{
		labelKey: "cmd.superpanel_dash_health_postgres",
		probe: func(ctx context.Context, h *Handler) bool {
			return h.pg != nil && h.pg.Ping(ctx) == nil
		},
	},
	{
		labelKey: "cmd.superpanel_dash_health_mongo",
		probe: func(ctx context.Context, h *Handler) bool {
			return h.mongo != nil && h.mongo.Ping(ctx) == nil
		},
	},
}

// renderDashboard fans out every count/metric/health probe concurrently
// (each already individually timeout-bounded — promclient.Client's own
// 3s HTTP timeout, dashboardQueryTimeout for the whole fan-out) so
// one unreachable dependency never delays the others, then renders
// whatever came back. A tile that couldn't be fetched in time shows
// cmd.superpanel_dash_unknown ("—") rather than blocking the screen or
// erroring the whole panel.
func (h *Handler) renderDashboard(ctx context.Context, lang locale.Lang) (text, markup string) {
	ctx, cancel := context.WithTimeout(ctx, dashboardQueryTimeout)
	defer cancel()

	var wg sync.WaitGroup

	// ── Group/user counts ────────────────────────────────────────────────
	// groupCount now sources from h.listAllKnownGroupIDs (superpanel.go),
	// not the plain h.pg.CountGroups query this line used before 2026-08-25:
	// that helper merges Mongo group_settings docs with Postgres
	// bot_group_permissions (see its own doc comment), which is exactly the
	// completeness fix the group picker itself just got — this dashboard
	// tile should count the same set a root admin actually sees when they
	// tap "📁 گروه‌ها", not a narrower Postgres-only figure.
	var groupCount, userCount, activeBotCount, memberCount int64
	var groupOK, userOK, botOK, memberOK bool
	var topRules []pgstore.RuleViolationCount
	// 2026-09-02 real-incident fix: this was wg.Add(4) while 5 goroutines
	// below each call wg.Done() exactly once (groupCount, memberCount,
	// topRules, userCount, activeBotCount) — the topRules probe was added
	// later without updating this count, so whichever goroutine's Done()
	// happened to be the "extra" one drove the counter negative and
	// panicked ("sync: negative WaitGroup counter"), crashing the entire
	// command-handler process on every /superpanel dashboard open (live,
	// repeatedly, 2026-09-02 — confirmed via docker's RestartCount).
	wg.Add(5)
	go func() {
		defer wg.Done()
		groupCount, groupOK = int64(len(h.listAllKnownGroupIDs(ctx))), true
	}()
	go func() {
		defer wg.Done()
		if h.pg == nil {
			return
		}
		if n, err := h.countGroupMembersTotalCached(ctx); err == nil {
			memberCount, memberOK = n, true
		}
	}()
	go func() {
		defer wg.Done()
		if h.pg == nil {
			return
		}
		if rules, err := h.getTopViolationRulesCached(ctx, 5); err == nil {
			topRules = rules
		}
	}()
	go func() {
		defer wg.Done()
		if h.pg == nil {
			return
		}
		if n, err := h.countUsersCached(ctx); err == nil {
			userCount, userOK = n, true
		}
	}()
	go func() {
		defer wg.Done()
		if h.pg == nil {
			return
		}
		if n, err := h.countActiveBotsCached(ctx); err == nil {
			activeBotCount, botOK = n, true
		}
	}()

	// ── Prometheus-backed live metrics ──────────────────────────────────
	metricValues := make([]string, len(dashboardMetrics))
	for i, m := range dashboardMetrics {
		wg.Add(1)
		go func(i int, m dashboardMetric) {
			defer wg.Done()
			v, ok := h.prom.Query(ctx, m.promQL)
			if !ok {
				metricValues[i] = locale.TPlain(lang, "cmd.superpanel_dash_unknown")
				return
			}
			metricValues[i] = m.format(v)
		}(i, m)
	}

	// ── Direct infra-reachability checks ────────────────────────────────
	checkOK := make([]bool, len(dashboardChecks))
	for i, c := range dashboardChecks {
		wg.Add(1)
		go func(i int, c dashboardCheck) {
			defer wg.Done()
			checkOK[i] = c.probe(ctx, h)
		}(i, c)
	}

	wg.Wait()

	unknown := locale.TPlain(lang, "cmd.superpanel_dash_unknown")
	groupText, userText, botText := unknown, unknown, unknown
	if groupOK {
		groupText = fmt.Sprintf("%d", groupCount)
	}
	if userOK {
		userText = fmt.Sprintf("%d", userCount)
	}
	if botOK {
		botText = fmt.Sprintf("%d", activeBotCount)
	}
	memberText := unknown
	if memberOK {
		memberText = fmt.Sprintf("%d", memberCount)
	}

	var lines []string
	lines = append(lines, locale.TSafeHTML(lang, "cmd.superpanel_dash_line", locale.TPlain(lang, "cmd.superpanel_dash_groups"), groupText))
	lines = append(lines, locale.TSafeHTML(lang, "cmd.superpanel_dash_line", locale.TPlain(lang, "cmd.superpanel_dash_users"), userText))
	lines = append(lines, locale.TSafeHTML(lang, "cmd.superpanel_dash_line", locale.TPlain(lang, "cmd.superpanel_dash_members"), memberText))
	for i, m := range dashboardMetrics {
		lines = append(lines, locale.TSafeHTML(lang, "cmd.superpanel_dash_line", locale.TPlain(lang, m.labelKey), metricValues[i]))
	}
	lines = append(lines, locale.TSafeHTML(lang, "cmd.superpanel_dash_line", locale.TPlain(lang, "cmd.superpanel_dash_bot_health"), botText))
	for i, c := range dashboardChecks {
		stateKey := "cmd.superpanel_dash_health_down"
		if checkOK[i] {
			stateKey = "cmd.superpanel_dash_health_up"
		}
		lines = append(lines, locale.TSafeHTML(lang, "cmd.superpanel_dash_line", locale.TPlain(lang, c.labelKey), locale.TPlain(lang, stateKey)))
	}

	// ── This-week health snapshot: top violation types ──────────────────
	// pgstore.GetTopViolationRules reuses audit_log's existing rule_name/
	// created_at columns (same table learning.go and reviewqueue.go already
	// aggregate over) — no new aggregation infra invented for this tile.
	lines = append(lines, "", locale.TPlain(lang, "cmd.superpanel_dash_top_violations_header"))
	if len(topRules) == 0 {
		lines = append(lines, locale.TPlain(lang, "cmd.superpanel_dash_top_violations_empty"))
	} else {
		for _, r := range topRules {
			lines = append(lines, locale.T(lang, "cmd.superpanel_dash_top_violation_line", r.RuleName, r.Count))
		}
	}

	rows := [][]inlineButton{
		// Refresh: same route as the screen itself — pressing it just
		// re-runs this render and edits the message in place, exactly like
		// every other panel screen's edit-in-place convention. No
		// navButtonStyle entry for "refresh" (that helper is reserved for
		// back/close/next_page/prev_page — see its own doc comment), so
		// this stays the plain, unstyled look every non-nav button uses.
		{{
			Text: locale.TPlain(lang, "cmd.superpanel_dash_refresh_btn"), CallbackData: superPanelDashboardRoute,
		}},
		{{
			Text: locale.TPlain(lang, "cmd.panel_back"), CallbackData: superPanelPickRoute,
			Style: navButtonStyle("back"), IconCustomEmojiID: navButtonIconCustomEmojiID("back"),
		}},
	}
	return locale.T(lang, "cmd.superpanel_dash_header", strings.Join(lines, "\n")), marshalKeyboard(rows)
}
