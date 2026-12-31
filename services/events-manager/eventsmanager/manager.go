package eventsmanager

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"

	"github.com/mrjvadi/antispamV2/shared/botregistry"
	sharedcfg "github.com/mrjvadi/antispamV2/shared/config"
	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
	"github.com/mrjvadi/antispamV2/shared/publisher"
	"github.com/mrjvadi/antispamV2/shared/redisstore"
	"github.com/mrjvadi/antispamV2/shared/scheduler"
	"github.com/mrjvadi/antispamV2/shared/tracer"
)

var (
	eventsHandled = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "events_manager_handled_total",
		Help: "Chat action events handled by type",
	}, []string{"action"})

	botRemovedTotal = promauto.NewCounter(prometheus.CounterOpts{
		Name: "events_manager_bot_removed_total",
		Help: "Times the bot was removed from a group",
	})
)

// Manager handles non-text, non-spam events:
// joins, leaves, pins, bot added/removed, promotions, lockdowns.
type Manager struct {
	js    jetstream.JetStream
	pub   *publisher.Publisher
	redis *redisstore.Store
	pg    *pgstore.Store
	// auditWrite overrides pg.WriteAuditLog in tests; nil in production.
	auditWrite func(ctx context.Context, e pgstore.AuditEntry) error
	settings   settingsStore
	bots       *botregistry.Store
	scheduler  *scheduler.Store
	cfg        sharedcfg.NATSConfig
	log        *logger.Logger
	// Configurable thresholds
	newMemberWelcome bool
	botWhitelist     map[int64]struct{} // bot IDs allowed to be added
	// captchaKickSecs is the system-default timeout (phase 3H) before an
	// unverified new member is auto-kicked — per-group Settings.CaptchaKickSecs
	// overrides this when set.
	captchaKickSecs int
	// captchaMaxAttempts is the system-default wrong-pick budget (plan 008
	// §9.1) for digits/math/multi_choice challenges before an immediate
	// kick — per-group Settings.CaptchaMaxAttempts overrides this when set.
	// Unused by the plain "button" mode (a tap is always correct).
	captchaMaxAttempts int
	// botToken/httpClient back forced-join's live getChatMember check
	// against an external channel — same "any configured bot works, this
	// isn't the action-execution bot-selection path" reasoning as
	// command-handler's identical fields.
	botToken   string
	httpClient *http.Client
	// dedupTTL bounds the plan-001 redelivery-guard claim (IsDuplicateChatAction)
	// — long enough to cover a single Nak/redeliver cycle, matching
	// command-handler's identical field/convention.
	dedupTTL time.Duration
}

type publishCollectorKey struct{}

type publishCollector struct {
	err error
}

func (m *Manager) emit(ctx context.Context, subject string, value any) {
	if err := m.pub.Publish(ctx, subject, value); err != nil {
		if collector, ok := ctx.Value(publishCollectorKey{}).(*publishCollector); ok && collector.err == nil {
			collector.err = err
		}
		m.log.Warn("events-manager publish failed", logger.String("subject", subject), logger.Error(err))
	}
}

func New(
	js jetstream.JetStream,
	pub *publisher.Publisher,
	redis *redisstore.Store,
	pg *pgstore.Store,
	settings settingsStore,
	bots *botregistry.Store,
	sched *scheduler.Store,
	cfg sharedcfg.NATSConfig,
	log *logger.Logger,
) *Manager {
	rawTokens := sharedcfg.Env("BOT_TOKENS", sharedcfg.Env("BOT_TOKEN", ""))
	firstToken, _, _ := strings.Cut(rawTokens, ",")

	return &Manager{
		js:                 js,
		pub:                pub,
		redis:              redis,
		pg:                 pg,
		settings:           settings,
		bots:               bots,
		scheduler:          sched,
		cfg:                cfg,
		log:                log,
		newMemberWelcome:   sharedcfg.Bool("WELCOME_NEW_MEMBERS", false),
		botWhitelist:       parseWhitelist(sharedcfg.Env("BOT_WHITELIST_IDS", "")),
		captchaKickSecs:    sharedcfg.Int("CAPTCHA_KICK_SECS", 300),
		captchaMaxAttempts: sharedcfg.Int("CAPTCHA_MAX_ATTEMPTS", 3),
		botToken:           strings.TrimSpace(firstToken),
		httpClient:         &http.Client{Timeout: 10 * time.Second},
		dedupTTL:           sharedcfg.Duration("REDIS_DEDUP_TTL", 120*time.Second),
	}
}

func (m *Manager) Name() string { return "events-manager" }

func (m *Manager) Start(ctx context.Context) error {
	cons, err := m.js.CreateOrUpdateConsumer(ctx, models.StreamName, jetstream.ConsumerConfig{
		Name:          "events-manager",
		Durable:       "events-manager",
		FilterSubject: models.SubjectChatAction,
		AckPolicy:     jetstream.AckExplicitPolicy,
		AckWait:       m.cfg.AckWait,
		MaxDeliver:    m.cfg.MaxDeliver,
		MaxAckPending: m.cfg.MaxAckPending,
	})
	if err != nil {
		return fmt.Errorf("consumer: %w", err)
	}

	joinGateCons, err := m.js.CreateOrUpdateConsumer(ctx, models.StreamName, jetstream.ConsumerConfig{
		Name:          "events-manager-joingate",
		Durable:       "events-manager-joingate",
		FilterSubject: models.SubjectJoinGateCallback,
		AckPolicy:     jetstream.AckExplicitPolicy,
		AckWait:       m.cfg.AckWait,
		MaxDeliver:    m.cfg.MaxDeliver,
		MaxAckPending: m.cfg.MaxAckPending,
	})
	if err != nil {
		return fmt.Errorf("joingate consumer: %w", err)
	}

	joinReqCons, err := m.js.CreateOrUpdateConsumer(ctx, models.StreamName, jetstream.ConsumerConfig{
		Name:          "events-manager-joinrequest",
		Durable:       "events-manager-joinrequest",
		FilterSubject: models.SubjectChatJoinRequest,
		AckPolicy:     jetstream.AckExplicitPolicy,
		AckWait:       m.cfg.AckWait,
		MaxDeliver:    m.cfg.MaxDeliver,
		MaxAckPending: m.cfg.MaxAckPending,
	})
	if err != nil {
		return fmt.Errorf("joinrequest consumer: %w", err)
	}

	m.log.Info("events-manager started")

	cc, err := cons.Consume(func(msg jetstream.Msg) {
		m.handle(ctx, msg)
	})
	if err != nil {
		return fmt.Errorf("consume: %w", err)
	}
	defer cc.Stop()

	joinGateCC, err := joinGateCons.Consume(func(msg jetstream.Msg) {
		m.handleJoinGateMsg(ctx, msg)
	})
	if err != nil {
		return fmt.Errorf("joingate consume: %w", err)
	}
	defer joinGateCC.Stop()

	joinReqCC, err := joinReqCons.Consume(func(msg jetstream.Msg) {
		m.handleJoinRequestMsg(ctx, msg)
	})
	if err != nil {
		return fmt.Errorf("joinrequest consume: %w", err)
	}
	defer joinReqCC.Stop()

	<-ctx.Done()
	return nil
}

func (m *Manager) handle(ctx context.Context, msg jetstream.Msg) {
	start := time.Now()
	defer func() { handleDuration.Observe(time.Since(start).Seconds()) }()

	ctx = tracer.FromNATSHeaders(ctx, msg.Headers())
	ctx, span := tracer.Start(ctx, "handle")
	defer span.End()
	collector := &publishCollector{}
	ctx = context.WithValue(ctx, publishCollectorKey{}, collector)

	var event models.ChatActionEvent
	if err := json.Unmarshal(msg.Data(), &event); err != nil {
		_ = msg.Term()
		return
	}

	// Redelivery guard (plan 001). handleJoin has side effects that must not
	// run twice (member_adds rows, join-gate prompts). The claim is released
	// again on the failure path below so a genuine Nak-retry still proceeds.
	if m.redis != nil && event.UpdateID != 0 {
		if dup, err := m.redis.IsDuplicateChatAction(ctx, event.ChatID, event.UpdateID, m.dedupTTL); err == nil && dup {
			_ = msg.Ack()
			return
		}
	}

	eventsHandled.WithLabelValues(event.Action).Inc()

	switch event.Action {
	case "join":
		m.handleJoin(ctx, event)
	case "leave":
		m.handleLeave(ctx, event)
	case "kicked":
		m.handleKicked(ctx, event)
	case "pin":
		m.handlePin(ctx, event)
	case "bot_added":
		m.handleBotAdded(ctx, event)
	case "bot_removed":
		m.handleBotRemoved(ctx, event)
	case "promoted":
		m.handlePromotion(ctx, event, true)
	case "demoted":
		m.handlePromotion(ctx, event, false)
	case "bot_promoted":
		m.handleBotPromotion(ctx, event, true)
	case "bot_demoted":
		m.handleBotPromotion(ctx, event, false)
	case "restricted":
		m.handleRestricted(ctx, event)
	}

	if collector.err != nil {
		m.log.Warn("events-manager handler failed — retrying source event", logger.Error(collector.err))
		if m.redis != nil && event.UpdateID != 0 {
			// Self-healing even on failure (the claim's own TTL eventually
			// expires it) — logged for visibility only (2026-08-10 audit fix).
			if err := m.redis.ReleaseChatActionClaim(ctx, event.ChatID, event.UpdateID); err != nil {
				m.log.Warn("release chat-action claim failed", logger.Error(err), logger.Int64("group_id", event.ChatID))
			}
		}
		_ = msg.Nak()
		return
	}
	_ = msg.Ack()
}

// blacklistCacheTTL bounds how long a global-blacklist check result stays
// cached — see isBlacklisted. TTL-only (no write-invalidation call site
// exists anywhere in this codebase yet: there's no "unblacklist" command,
// and AddToBlacklist has no caller either — blacklist rows are written by
// hand today), so a user blacklisted directly in Postgres is caught within
// one TTL window, an accepted, self-healing gap.
const blacklistCacheTTL = 30 * time.Minute

// isBlacklisted wraps pgstore.IsBlacklisted with a Redis cache-aside layer
// — every single join used to hit Postgres with no caching at all.
func (m *Manager) isBlacklisted(ctx context.Context, userID int64) (bool, error) {
	if m.redis != nil {
		if cached, found, err := m.redis.GetBlacklistCache(ctx, userID); err == nil && found {
			return cached, nil
		}
	}
	banned, err := m.pg.IsBlacklisted(ctx, userID)
	if err != nil {
		return false, err
	}
	if m.redis != nil {
		// Cache-aside write; failure just means the next lookup re-queries
		// Postgres instead of hitting cache (self-healing) — logged only
		// for visibility (2026-08-10 audit fix).
		if err := m.redis.SetBlacklistCache(ctx, userID, banned, blacklistCacheTTL); err != nil {
			m.log.Warn("set blacklist cache failed", logger.Error(err), logger.Int64("user_id", userID))
		}
	}
	return banned, nil
}

// ── Join ──────────────────────────────────────────────────────────────────────

func (m *Manager) handleJoin(ctx context.Context, event models.ChatActionEvent) {
	// A third-party bot added by a human arrives here too (a normal
	// new_chat_members entry with IsBot=true) — distinct from
	// handleBotAdded/handleBotPromotion, which are specifically about this
	// service's own bot's my_chat_member updates.
	if event.IsBot {
		m.handleBotJoinedByMember(ctx, event)
		return
	}

	// A userbot account (services/userbot-pool's own real MTProto account,
	// see pgstore.IsUserbotAccount's own doc comment) is this project's
	// own infrastructure, not a real member — Telegram reports it here
	// exactly like an ordinary human join (IsBot is false for it), so it
	// falls through the event.IsBot branch above and must be caught
	// separately, before any of the blacklist/tabchi/sybil/welcome/join-
	// gate machinery below ever runs. None of that should ever apply to
	// our own account: it should never be greeted, blacklist-checked, or
	// treated as sybil evidence. See handleUserbotJoin (userbotjoin.go).
	if isUserbot, err := m.pg.IsUserbotAccount(ctx, event.UserID); err != nil {
		m.log.Warn("userbot-account check failed — proceeding as ordinary member",
			logger.Error(err), logger.Int64("user_id", event.UserID))
	} else if isUserbot {
		m.handleUserbotJoin(ctx, event)
		return
	}

	m.log.Debug("user joined",
		logger.Int64("user_id", event.UserID),
		logger.Int64("group_id", event.ChatID),
	)

	// The blacklist check, group upsert, and settings fetch are three
	// independent round trips (Redis/Postgres blacklist lookup, Postgres
	// group upsert, Redis/Mongo settings fetch) that used to run
	// sequentially — found 2026-08-17 via a load-test latency profile that
	// this whole handler was ~99% network wait, not CPU, so running them
	// concurrently turns 3 round trips into roughly 1. wg.Wait() below is
	// still a hard barrier before anything that writes a group-referencing
	// row (RecordMemberAdd, RecordInviteJoin both have a real FK on
	// groups(id)) — this must stay synchronous, not become fire-and-forget,
	// or those inserts could race a not-yet-committed group row.
	var (
		banned       bool
		blacklistErr error
		snap         *groupsettings.Snapshot
		settingsErr  error
	)
	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		banned, blacklistErr = m.isBlacklisted(ctx, event.UserID)
	}()
	go func() {
		defer wg.Done()
		_ = m.pg.UpsertGroup(ctx, event.ChatID, "", "")
	}()
	go func() {
		defer wg.Done()
		snap, settingsErr = m.settings.Get(ctx, event.ChatID)
	}()
	wg.Wait()

	// Producer gate (immunity.go): VIP/exempt/admin/creator of this
	// group, an unknown immunity read, and dry-run all suppress every
	// punitive join action below (blacklist, tabchi, emergency, gates).
	punitiveOK := gateOutcome(snap, settingsErr, event.UserID) == ""

	// Check global blacklist — if banned globally, kick immediately
	if blacklistErr != nil {
		m.log.Warn("blacklist check failed", logger.Error(blacklistErr))
	} else if banned && !punitiveOK {
		// Record the suppressed ban (immune/dry-run/unknown) instead of
		// silently waving a blacklisted join through.
		_ = m.punitiveAllowed(ctx, snap, settingsErr, event.UserID, models.ActionRequest{
			GroupID: event.ChatID, UserID: event.UserID, Action: models.ActionBan,
			Reason: "globally blacklisted user", RuleName: "global_blacklist",
		})
	} else if banned && punitiveOK {
		m.log.Warn("blacklisted user joined — kicking",
			logger.Int64("user_id", event.UserID),
			logger.Int64("group_id", event.ChatID),
		)
		req := models.ActionRequest{
			GroupID:  event.ChatID,
			UserID:   event.UserID,
			Action:   models.ActionBan,
			Reason:   "globally blacklisted user",
			RuleName: "global_blacklist",
			Producer: "events-manager/global-blacklist",
		}
		m.emit(ctx, req.ActionSubject(), req)
		return
	}

	// قفل تبچی (2026-08-18): a Tabchi is an automated advertising account
	// (see db/migrations/024_tabchi.sql). Detection happens elsewhere and
	// never acts on its own; this is one of the two places a group that
	// opted in via BlockTabchi actually enforces the result — the user's
	// own "اگه پیامی فرستاد یا عضو شد درجا بن میشه". Checked after the
	// global blacklist above (that one outranks it and already returned)
	// and before any welcome/join-gate work, so a confirmed Tabchi is
	// never greeted or handed a captcha.
	if punitiveOK && settingsErr == nil && snap != nil && snap.Settings.BlockTabchi {
		if status, err := m.pg.TabchiStatus(ctx, event.UserID); err != nil {
			m.log.Warn("tabchi status check failed", logger.Error(err), logger.Int64("user_id", event.UserID))
		} else if status == pgstore.TabchiConfirmed {
			m.log.Warn("confirmed tabchi joined — banning",
				logger.Int64("user_id", event.UserID), logger.Int64("group_id", event.ChatID))
			req := models.ActionRequest{
				GroupID: event.ChatID, UserID: event.UserID, Action: models.ActionBan,
				Reason: "tabchi: confirmed advertising account", RuleName: "tabchi", Producer: "events-manager/tabchi",
			}
			m.emit(ctx, req.ActionSubject(), req)
			lang := locale.Lang(snap.Settings.Language)
			notice := models.ActionRequest{
				GroupID: event.ChatID, UserID: event.UserID, Action: models.ActionSendMessage,
				Reason: locale.T(lang, "auto.tabchi_banned", locale.Mention(event.UserID, "")),
			}
			m.emit(ctx, notice.ActionSubject(), notice)
			return
		}
	}

	// Profile-link evidence (2026-08-18): an advertising account usually
	// carries its destination in its own name or bio, which is readable
	// the moment they join — before they have posted anything.
	//
	// Gated rather than universal because a bio costs a whole extra
	// getChat call that Telegram gives no other way to make (see
	// tabchibio.go). It runs where the extra call is actually earned: a
	// group that opted into acting on Tabchi verdicts, or a honeypot,
	// where every arrival is suspicious by construction and the volume is
	// tiny. Backgrounded so the join path — welcome, captcha, join-gate —
	// never waits on a Telegram round trip.
	if punitiveOK && settingsErr == nil && snap != nil && (snap.Settings.BlockTabchi || snap.Settings.TabchiHoneypot) {
		userID, groupID := event.UserID, event.ChatID
		firstName, username := event.FirstName, event.Username
		go func() {
			bgCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), profileCheckTimeout)
			defer cancel()
			m.checkProfileLinks(bgCtx, userID, groupID, firstName, username)
		}()
	}

	// تله تبچی (2026-08-18): this group exists purely as bait, so anyone
	// walking into it did so by harvesting a link rather than by being
	// invited — see Settings.TabchiHoneypot. Pure evidence, no action:
	// a trap join contributes no groups_hit, and ScoreTabchi refuses any
	// status below MinGroups, so this can never ban anyone on its own.
	//
	// Recorded after the ban gate above so a Tabchi already confirmed
	// elsewhere is dealt with first, and only for real users — a bot join
	// is handleBotJoinedByMember's business and returned long ago.
	if punitiveOK && settingsErr == nil && snap != nil && snap.Settings.TabchiHoneypot {
		if _, _, err := m.pg.RecordTabchiEvidence(ctx, event.UserID,
			pgstore.TabchiEvidenceHoneypotJoin, event.ChatID, "joined honeypot group",
			pgstore.DefaultTabchiThresholds()); err != nil {
			m.log.Warn("tabchi: honeypot evidence failed", logger.Error(err),
				logger.Int64("user_id", event.UserID), logger.Int64("group_id", event.ChatID))
		} else {
			m.log.Info("tabchi: honeypot join recorded",
				logger.Int64("user_id", event.UserID), logger.Int64("group_id", event.ChatID))
			// This evidence can be the one that tips the user over into
			// "confirmed" (message-analyzer's TabchiShouldBan cache-aside,
			// tabchicache.go) — invalidate rather than let a stale
			// "not confirmed" answer ride out its TTL.
			if m.redis != nil {
				if err := m.redis.ClearTabchiStatusCache(ctx, event.UserID); err != nil {
					m.log.Debug("tabchi: status cache invalidation failed", logger.Error(err),
						logger.Int64("user_id", event.UserID))
				}
			}
		}
	}

	// Record which invite link this join came through (prog.md §34) — only
	// ever set when Telegram's chat_member update carried one.
	if event.InviteLink != "" {
		if err := m.pg.RecordInviteJoin(ctx, event.InviteLink, event.ChatID, event.InviteLinkCreatorID); err != nil {
			m.log.Warn("failed to record invite join", logger.Error(err),
				logger.Int64("group_id", event.ChatID))
		}
	}

	// settings/welcome/governed derived from the snap fetched above instead
	// of a second round-trip per feature.
	welcome := m.newMemberWelcome
	lang := locale.DefaultLang
	var settings groupsettings.Settings
	var governed bool
	joinGated := false
	if settingsErr == nil {
		settings = snap.Settings
		lang = locale.Lang(settings.Language)
		governed = snap.Version > 0
		if governed {
			welcome = settings.WelcomeEnabled
		}
	}

	// Record who added this member — for /info's "تعداد اد" stat. A
	// self-join via invite link has AddedBy == UserID and doesn't count.
	if event.AddedBy != 0 && event.AddedBy != event.UserID {
		if err := m.pg.RecordMemberAdd(ctx, event.ChatID, event.AddedBy, event.UserID, event.UpdateID); err != nil {
			m.log.Warn("failed to record member add", logger.Error(err),
				logger.Int64("adder_id", event.AddedBy), logger.Int64("group_id", event.ChatID))
		} else if governed && settings.ForcedAddEnabled {
			// The adder may have just crossed their own required threshold
			// — this write is the only event that can change their count,
			// so this is the one place that needs to re-check it.
			m.checkForcedAddSatisfied(ctx, event.ChatID, event.AddedBy, resolveForcedAddCount(settings.ForcedAddCount))
		}
	}

	// ── Join-gate subsystem (phase 3H): captcha, forced-join, forced-add.
	// All three independently mute the new member on join (harmless if
	// more than one applies — see AddPendingGate/RemovePendingGate's
	// combined-gate coordination) and are only ever configured once a
	// group has actually run /setup.
	if governed && punitiveOK {
		// Emergency/Under-Attack mode (plan 008 §9.4) supersedes every
		// other join-gate: admitting a member conditionally on a captcha
		// during an active raid is still admitting them, which is exactly
		// what emergency mode exists to prevent (§9.4's own state-machine
		// note: "emergency اولویت بالاتر دارد").
		if m.redis != nil {
			if active, _, err := m.redis.EmergencyStatus(ctx, event.ChatID); err == nil && active {
				m.applyEmergencyJoinPolicy(ctx, event.ChatID, event.UserID, lang, settings.EmergencyJoinPolicy)
				return
			}
		}
		if settings.ForcedAddEnabled {
			if _, total, err := m.pg.GetMemberAddCounts(ctx, event.ChatID, event.UserID); err != nil {
				// Found 2026-08-15: this used to only set joinGated (suppress
				// the welcome message) without actually muting the member —
				// a Postgres error meant the gate silently failed open, and
				// the new member could post immediately. Fail closed instead:
				// an unknown add-count is treated the same as "0 adds yet."
				m.startForcedAdd(ctx, event.ChatID, event.UserID, lang, resolveForcedAddCount(settings.ForcedAddCount))
				joinGated = true
			} else if total < int64(resolveForcedAddCount(settings.ForcedAddCount)) {
				m.startForcedAdd(ctx, event.ChatID, event.UserID, lang, resolveForcedAddCount(settings.ForcedAddCount))
				joinGated = true
			}
		}
		if settings.ForcedJoinChannel != "" {
			if member, err := m.isChannelMember(ctx, settings.ForcedJoinChannel, event.UserID); err != nil {
				// Found 2026-08-15: same fail-open bug as forced-add above —
				// a Telegram API error (rate limit, bot not admin in the
				// target channel, transient outage) used to only suppress
				// the welcome message, never mute the member. Fail closed:
				// an unconfirmed membership is treated the same as "not a
				// member yet."
				m.startForcedJoin(ctx, event.ChatID, event.UserID, lang, settings.ForcedJoinChannel)
				joinGated = true
			} else if !member {
				m.startForcedJoin(ctx, event.ChatID, event.UserID, lang, settings.ForcedJoinChannel)
				joinGated = true
			}
		}
		if settings.CaptchaEnabled && !(settings.SkipVerifiedUsers && m.isGloballyVerified(ctx, event.UserID)) {
			kickSecs := m.captchaKickSecs
			if settings.CaptchaKickSecs != nil {
				kickSecs = *settings.CaptchaKickSecs
			}
			m.startCaptcha(ctx, event.ChatID, event.UserID, lang, kickSecs, settings.CaptchaType)
			joinGated = true
		}
		// A gated member is not fully admitted yet. Do not also send a normal
		// welcome message: that contradicts the gate and can be emitted beside
		// a mute/prompt action. The same policy applies to all gate types.
		if joinGated {
			welcome = false
		}
	}

	// Welcome message — explicitly Low priority (prog.md §19's own example):
	// it is a plain notification and must never queue
	// behind a critical action like a ban.
	if shouldSendWelcome(welcome, event.IsBot, joinGated) {
		vars := groupsettings.TemplateVars{FirstName: event.FirstName, Username: event.Username, UserID: event.UserID}
		if governed && !settings.WelcomeTemplate.IsEmpty() {
			m.publishTemplate(ctx, event.ChatID, settings.WelcomeTemplate, vars, models.PriorityLow)
		} else {
			// Default (un-customized) welcome — redesigned 2026-08-27 at
			// explicit user request to greet by name, name the actual
			// group, and show the join moment's date/time, instead of the
			// old one-size-fits-all "به جمع ما خوش آمدید" line with no
			// variables at all. getChatTitle is best-effort: a lookup
			// failure renders the same message minus the group-name
			// clause rather than blocking the welcome entirely — see
			// em.welcome_message_untitled below.
			now := time.Now()
			mention := locale.Mention(event.UserID, event.FirstName)
			date := formatGroupWeekdayDate(lang, now)
			clock := formatGroupTime(lang, now)
			key := "em.welcome_message"
			var text string
			if title, err := m.getChatTitle(ctx, event.ChatID); err == nil && title != "" {
				text = locale.TSafeHTML(lang, key, mention, title, clock, date)
			} else {
				text = locale.TSafeHTML(lang, key+"_untitled", mention, clock, date)
			}
			req := models.ActionRequest{
				GroupID:  event.ChatID,
				UserID:   event.UserID,
				Action:   models.ActionSendMessage,
				Reason:   text,
				Priority: models.PriorityLow,
			}
			m.emit(ctx, req.ActionSubject(), req)
		}
	}
}

// shouldSendWelcome is the single policy boundary for join notifications.
// Bots and members still under any admission gate must never receive the
// ordinary welcome side effect alongside a lock/prompt action.
func shouldSendWelcome(welcome, isBot, gated bool) bool {
	return welcome && !isBot && !gated
}

// handleBotJoinedByMember enforces قفل ورود ربات (kick an unwhitelisted
// bot added to the group) and قفل اد کننده ربات (punish whoever added it)
// — both per-group toggles, falling back to the global KICK_UNKNOWN_BOTS
// env var for a group that's never run /setup.
func (m *Manager) handleBotJoinedByMember(ctx context.Context, event models.ChatActionEvent) {
	if _, allowed := m.botWhitelist[event.UserID]; allowed {
		m.log.Debug("whitelisted bot joined via member add — ok", logger.Int64("bot_id", event.UserID))
		return
	}
	// One of our own configured bots (see IsKnownBot's own doc comment for
	// the real incident this closes: a bot re-added to a group after a DB
	// reset used to ban itself here, since BOT_WHITELIST_IDS is for OTHER
	// trusted bots and was never meant to also list our own bot's ID).
	if known, err := m.pg.IsKnownBot(ctx, event.UserID); err != nil {
		m.log.Warn("known-bot check failed — proceeding as unknown", logger.Error(err), logger.Int64("bot_id", event.UserID))
	} else if known {
		m.log.Debug("own bot joined via member add — ok", logger.Int64("bot_id", event.UserID))
		return
	}

	_ = m.pg.UpsertGroup(ctx, event.ChatID, "", "")

	blockUnknownBots := sharedcfg.Bool("KICK_UNKNOWN_BOTS", false)
	blockBotAdder := false
	lang := locale.DefaultLang
	snap, settingsErr := m.settings.Get(ctx, event.ChatID)
	if settingsErr == nil && snap != nil {
		lang = locale.Lang(snap.Settings.Language)
		if snap.Version > 0 {
			blockUnknownBots = snap.Settings.BlockUnknownBots
			blockBotAdder = snap.Settings.BlockBotAdder
		}
	}

	m.log.Warn("unknown bot joined via member add",
		logger.Int64("bot_id", event.UserID),
		logger.Int64("group_id", event.ChatID),
		logger.Int64("added_by", event.AddedBy),
	)

	// Producer gate: dry-run or an unknown settings read suppresses the
	// ban (the audit row below still records the join).
	if blockUnknownBots {
		req := models.ActionRequest{
			GroupID:  event.ChatID,
			UserID:   event.UserID,
			Action:   models.ActionBan,
			Reason:   "unauthorized bot removed automatically",
			RuleName: "unknown_bot",
			Producer: "events-manager/unknown-bot",
		}
		if m.punitiveAllowed(ctx, snap, settingsErr, event.UserID, req) {
			m.emit(ctx, req.ActionSubject(), req)
		} else {
			blockUnknownBots = false
		}
	}

	if blockBotAdder && event.AddedBy != 0 {
		req := models.ActionRequest{
			GroupID: event.ChatID,
			UserID:  event.AddedBy,
			Action:  models.ActionSendMessage,
			Reason:  locale.T(lang, "em.bot_adder_warning"),
		}
		m.emit(ctx, req.ActionSubject(), req)
	}

	m.writeAuditEvent(ctx, pgstore.AuditEntry{
		GroupID:  event.ChatID,
		TargetID: event.UserID,
		ActorID:  event.AddedBy,
		Action:   "unknown_bot_joined",
		Reason:   "bot added to group by a member",
		Metadata: map[string]any{"kicked": blockUnknownBots, "adder_punished": blockBotAdder},
	})
}

// ── Leave ─────────────────────────────────────────────────────────────────────

func (m *Manager) handleLeave(ctx context.Context, event models.ChatActionEvent) {
	m.log.Debug("user left",
		logger.Int64("user_id", event.UserID),
		logger.Int64("group_id", event.ChatID),
	)
	// Clean up flood counter for this user in this group
	// (Redis key expires naturally but explicit cleanup is cleaner)
	_, _ = m.redis.IncrFlood(ctx, event.ChatID, event.UserID, 1*time.Millisecond) // reset via tiny TTL

	// Goodbye message (plan 008 §8.5) — same Low-priority reasoning as
	// welcome: a plain notification, never worth queuing behind a
	// critical action.
	if snap, err := m.settings.Get(ctx, event.ChatID); err == nil && snap.Version > 0 &&
		snap.Settings.GoodbyeEnabled && !snap.Settings.GoodbyeTemplate.IsEmpty() {
		vars := groupsettings.TemplateVars{FirstName: event.FirstName, Username: event.Username, UserID: event.UserID}
		m.publishTemplate(ctx, event.ChatID, snap.Settings.GoodbyeTemplate, vars, models.PriorityLow)
	}
}

// ── Kicked ────────────────────────────────────────────────────────────────────

func (m *Manager) handleKicked(ctx context.Context, event models.ChatActionEvent) {
	m.log.Info("user kicked",
		logger.Int64("user_id", event.UserID),
		logger.Int64("group_id", event.ChatID),
	)
	m.writeAuditEvent(ctx, pgstore.AuditEntry{
		GroupID:  event.ChatID,
		TargetID: event.UserID,
		Action:   "kicked",
		Reason:   "removed from group",
	})
}

// ── Pin ───────────────────────────────────────────────────────────────────────

func (m *Manager) handlePin(ctx context.Context, event models.ChatActionEvent) {
	m.log.Debug("message pinned",
		logger.Int64("by_user", event.UserID),
		logger.Int64("group_id", event.ChatID),
	)

	// Found live 2026-09-06 testing /pin: when THIS bot pins a message via
	// its own pinChatMessage call (e.g. command-handler's /pin, already
	// gated on PermPin before it ever publishes ActionPin), Telegram's own
	// pinned-message service message reports the pinner as the bot's own
	// account — never a group_admins entry, since bots aren't tracked
	// there. CanManageSettings therefore always said "not an admin" for
	// our own pin, and this handler immediately published ActionUnpin
	// right back, undoing the pin moments after every single /pin command
	// with no visible error. IsKnownBot (any row in `bots`, fleet Bot-API
	// bots included — see its own doc comment) recognizes "this pinner is
	// one of ours" and skips the check entirely: a pin this fleet's own
	// action-worker performed was already permission-checked by whichever
	// command or feature requested it, so re-checking the bot's own
	// identity here can only ever be wrong.
	if isBot, err := m.pg.IsKnownBot(ctx, event.UserID); err != nil {
		m.log.Warn("known-bot check for pin failed — proceeding with admin check", logger.Error(err))
	} else if isBot {
		return
	}

	// Check if pinner is an admin — non-admins shouldn't be able to pin
	// (Telegram normally enforces this, but double-check for safety).
	// CanPin, not CanManageSettings: /pin's own registry entry
	// (shared/commands.Pin) gates on PermPin, so a human who pinned
	// directly in the Telegram client is held to the same bit, not the
	// unrelated, stricter "can manage settings" capability.
	isAdmin, err := m.settings.CanPin(ctx, event.ChatID, event.UserID)
	if err != nil {
		m.log.Warn("admin check for pin failed", logger.Error(err))
		return
	}

	if !isAdmin {
		m.log.Warn("non-admin pinned a message — unpinning",
			logger.Int64("user_id", event.UserID),
			logger.Int64("group_id", event.ChatID),
		)
		req := models.ActionRequest{
			GroupID:  event.ChatID,
			UserID:   event.UserID,
			Action:   models.ActionUnpin,
			Reason:   "unauthorized pin attempt",
			RuleName: "pin",
			Producer: "events-manager/pin",
		}
		m.emit(ctx, req.ActionSubject(), req)
	}
}

// ── Bot added ─────────────────────────────────────────────────────────────────

// defaultBotCapabilities matches the platform's assumption that a bot added
// to a group is given full admin rights (the DigiAnti-style bots this
// project models require it to function). Telegram's chat_member update
// does carry the bot's real per-capability admin rights, but dispatcher's
// rawChatMember doesn't parse them yet (same tracked simplification as
// defaultPromotedPermissions below) — not built now.
const (
	defaultBotCanBan      = true
	defaultBotCanMute     = true
	defaultBotCanDelete   = true
	defaultBotCanRestrict = true
)

func (m *Manager) handleBotAdded(ctx context.Context, event models.ChatActionEvent) {
	m.log.Info("bot added to group",
		logger.Int64("bot_id", event.UserID),
		logger.Int64("group_id", event.ChatID),
	)

	// bot_group_permissions has an FK on groups(id) — a bot can be added to a
	// group before any human message ever triggers handleJoin's own
	// UpsertGroup, so it must be ensured here too or the insert below fails.
	_ = m.pg.UpsertGroup(ctx, event.ChatID, "", "")

	// event.UserID is this bot's own Telegram ID here (bot_added is only
	// classified from isMyChatMember updates) — record it in the Bot
	// Registry so action-worker can select this bot as an Action Bot
	// candidate for this group.
	if m.bots != nil {
		if err := m.bots.RecordGroupMembership(ctx, event.UserID, event.ChatID,
			defaultBotCanBan, defaultBotCanMute, defaultBotCanDelete, defaultBotCanRestrict); err != nil {
			m.log.Warn("failed to record bot group membership", logger.Error(err),
				logger.Int64("bot_id", event.UserID), logger.Int64("group_id", event.ChatID))
		}
	}

	// Check if bot is in whitelist
	if _, allowed := m.botWhitelist[event.UserID]; allowed {
		m.log.Debug("whitelisted bot added — ok", logger.Int64("bot_id", event.UserID))
		return
	}

	// Unknown bot — log and optionally kick
	m.log.Warn("unknown bot added to group",
		logger.Int64("bot_id", event.UserID),
		logger.Int64("group_id", event.ChatID),
	)

	m.writeAuditEvent(ctx, pgstore.AuditEntry{
		GroupID:  event.ChatID,
		TargetID: event.UserID,
		Action:   "bot_added",
		Reason:   "unknown bot added — review required",
		Metadata: map[string]any{"bot_id": event.UserID, "whitelisted": false},
	})

	// Auto-kick unknown bots (configurable). bot_added is classified from
	// my_chat_member updates, so event.UserID is normally one of OUR bots
	// — never ban it (A-06). The group's own BlockUnknownBots setting
	// governs a governed group; the env var is only the ungoverned
	// fallback, and dry-run/unknown settings suppress the ban.
	if known, err := m.pg.IsKnownBot(ctx, event.UserID); err == nil && known {
		return
	}
	blockUnknownBots := sharedcfg.Bool("KICK_UNKNOWN_BOTS", false)
	snap, settingsErr := m.settings.Get(ctx, event.ChatID)
	if settingsErr == nil && snap != nil && snap.Version > 0 {
		blockUnknownBots = snap.Settings.BlockUnknownBots
	}
	if blockUnknownBots {
		req := models.ActionRequest{
			GroupID:  event.ChatID,
			UserID:   event.UserID,
			Action:   models.ActionBan,
			Reason:   "unauthorized bot removed automatically",
			RuleName: "unknown_bot",
			Producer: "events-manager/unknown-bot",
		}
		if m.punitiveAllowed(ctx, snap, settingsErr, event.UserID, req) {
			m.emit(ctx, req.ActionSubject(), req)
		}
	}
}

// ── Bot removed ───────────────────────────────────────────────────────────────

func (m *Manager) handleBotRemoved(ctx context.Context, event models.ChatActionEvent) {
	botRemovedTotal.Inc()
	m.log.Warn("bot removed from group",
		logger.Int64("group_id", event.ChatID),
	)

	// event.UserID is this bot's own Telegram ID here (see handleBotAdded).
	if m.bots != nil {
		if err := m.bots.RemoveGroupMembership(ctx, event.UserID, event.ChatID); err != nil {
			m.log.Warn("failed to remove bot group membership", logger.Error(err),
				logger.Int64("bot_id", event.UserID), logger.Int64("group_id", event.ChatID))
		}
	}

	// Clear group pause key — bot can't act anyway, no point keeping it paused
	_ = m.redis.PauseGroup(ctx, event.ChatID, 1*time.Millisecond)

	m.writeAuditEvent(ctx, pgstore.AuditEntry{
		GroupID: event.ChatID,
		Action:  "bot_removed",
		Reason:  "bot was removed from group",
	})
}

// handleBotPromotion records the Bot Registry's view of this bot's own admin
// rights in a group changing (member <-> administrator). It is distinct from
// handlePromotion (which tracks a *human* admin in group_admins/Mongo) —
// classifyMemberChange routes a bot's own membership change here specifically
// so it never gets mistaken for, and recorded as, a human admin.
func (m *Manager) handleBotPromotion(ctx context.Context, event models.ChatActionEvent, promoted bool) {
	m.log.Info("bot admin status changed",
		logger.Bool("promoted", promoted),
		logger.Int64("bot_id", event.UserID),
		logger.Int64("group_id", event.ChatID),
	)

	if m.bots == nil {
		return
	}

	// See handleBotAdded — bot_group_permissions has an FK on groups(id).
	_ = m.pg.UpsertGroup(ctx, event.ChatID, "", "")

	canBan, canMute, canDelete, canRestrict := false, false, false, false
	if promoted {
		canBan, canMute, canDelete, canRestrict = defaultBotCanBan, defaultBotCanMute, defaultBotCanDelete, defaultBotCanRestrict
	}
	if err := m.bots.RecordGroupMembership(ctx, event.UserID, event.ChatID, canBan, canMute, canDelete, canRestrict); err != nil {
		m.log.Warn("failed to record bot promotion", logger.Error(err),
			logger.Int64("bot_id", event.UserID), logger.Int64("group_id", event.ChatID))
	}
}

// ── Promotion / Demotion ──────────────────────────────────────────────────────

// permissionsForPromotion derives a freshly-promoted admin's permission
// bitmask (plan 074's fix) — a group creator gets every bit this project
// defines (Telegram's "creator" status carries no individual can_*
// rights fields at all, unlike "administrator"); a regular administrator
// gets exactly what their own Telegram rights map onto, via
// groupsettings.PermissionsFromTelegramRights. Previously this was a
// single hardcoded Ban+Mute+Delete constant for every promotion — a
// "deliberate, tracked simplification" whose severity (real admins could
// never open /panel at all) had never actually been checked until this
// fix; see plans/074-admin-permission-bootstrap-gap-FLAGGED.md.
func permissionsForPromotion(event models.ChatActionEvent) int {
	if event.IsCreator {
		return groupsettings.FullPermissions
	}
	return groupsettings.PermissionsFromTelegramRights(groupsettings.TelegramAdminRights{
		CanDeleteMessages:  event.CanDeleteMessages,
		CanRestrictMembers: event.CanRestrictMembers,
		CanPromoteMembers:  event.CanPromoteMembers,
		CanChangeInfo:      event.CanChangeInfo,
		CanPinMessages:     event.CanPinMessages,
		CanManageChat:      event.CanManageChat,
	})
}

func (m *Manager) handlePromotion(ctx context.Context, event models.ChatActionEvent, promoted bool) {
	action := "demoted"
	if promoted {
		action = "promoted"
	}

	m.log.Info("admin status changed",
		logger.String("action", action),
		logger.Int64("user_id", event.UserID),
		logger.Int64("group_id", event.ChatID),
	)

	// Keep group_admins (MongoDB, via groupsettings) in sync with Telegram's
	// own promote/demote events — without this, admin permissions are never
	// populated and every admin-gated command silently denies everyone.
	if promoted {
		if _, err := m.settings.AddAdmin(ctx, event.ChatID, groupsettings.Admin{
			UserID:      event.UserID,
			Permissions: permissionsForPromotion(event),
			Source:      "telegram_promotion",
		}); err != nil {
			m.log.Warn("failed to record admin promotion", logger.Error(err),
				logger.Int64("user_id", event.UserID), logger.Int64("group_id", event.ChatID))
		}
	} else {
		if _, err := m.settings.RemoveAdmin(ctx, event.ChatID, event.UserID); err != nil {
			m.log.Warn("failed to record admin demotion", logger.Error(err),
				logger.Int64("user_id", event.UserID), logger.Int64("group_id", event.ChatID))
		}
	}

	m.writeAuditEvent(ctx, pgstore.AuditEntry{
		GroupID:  event.ChatID,
		TargetID: event.UserID,
		Action:   action,
		Metadata: map[string]any{"promoted": promoted},
	})
}

// ── Restricted ────────────────────────────────────────────────────────────────

func (m *Manager) handleRestricted(ctx context.Context, event models.ChatActionEvent) {
	m.log.Debug("user restricted",
		logger.Int64("user_id", event.UserID),
		logger.Int64("group_id", event.ChatID),
	)
	m.writeAuditEvent(ctx, pgstore.AuditEntry{
		GroupID:  event.ChatID,
		TargetID: event.UserID,
		Action:   "restricted",
	})
}

// writeAuditEvent is the one audit sink for the chat-action event
// handlers (unknown_bot_joined, kicked, bot_added, bot_removed,
// promoted/demoted, restricted). A failed write is never swallowed and
// never reported as recorded: it logs at Error with the origin
// (producer events-manager/<action>), the group/target/actor and the
// honest outcome audit_write_failed, and returns the error so no caller
// can mistake the event for audited. An unwired Postgres store is an
// error too, not a silent success.
func (m *Manager) writeAuditEvent(ctx context.Context, entry pgstore.AuditEntry) error {
	var err error
	switch {
	case m.auditWrite != nil:
		err = m.auditWrite(ctx, entry)
	case m.pg != nil:
		err = m.pg.WriteAuditLog(ctx, entry)
	default:
		err = fmt.Errorf("audit store unavailable")
	}
	if err != nil {
		if m.log != nil {
			m.log.Error("audit log write failed — event NOT recorded in audit log",
				logger.Error(err),
				logger.String("producer", "events-manager/"+entry.Action),
				logger.String("action", entry.Action),
				logger.String("outcome", "audit_write_failed"),
				logger.Int64("group_id", entry.GroupID),
				logger.Int64("target_id", entry.TargetID),
				logger.Int64("actor_id", entry.ActorID),
			)
		}
		return err
	}
	return nil
}

// ── Helpers ───────────────────────────────────────────────────────────────────

// parseWhitelist parses "123456,789012" → map[int64]struct{}
func parseWhitelist(raw string) map[int64]struct{} {
	m := map[int64]struct{}{}
	if raw == "" {
		return m
	}
	for _, s := range splitTrim(raw, ",") {
		var id int64
		if _, err := fmt.Sscanf(s, "%d", &id); err == nil {
			m[id] = struct{}{}
		}
	}
	return m
}

func splitTrim(s, sep string) []string {
	parts := make([]string, 0)
	for _, p := range splitString(s, sep) {
		if t := trimSpace(p); t != "" {
			parts = append(parts, t)
		}
	}
	return parts
}

func splitString(s, sep string) []string {
	var result []string
	start := 0
	for i := 0; i <= len(s)-len(sep); i++ {
		if s[i:i+len(sep)] == sep {
			result = append(result, s[start:i])
			start = i + len(sep)
			i += len(sep) - 1
		}
	}
	result = append(result, s[start:])
	return result
}

func trimSpace(s string) string {
	for len(s) > 0 && (s[0] == ' ' || s[0] == '\t' || s[0] == '\n') {
		s = s[1:]
	}
	for len(s) > 0 && (s[len(s)-1] == ' ' || s[len(s)-1] == '\t' || s[len(s)-1] == '\n') {
		s = s[:len(s)-1]
	}
	return s
}

// NewWithConfig creates a Manager driven by a typed Config.
func NewWithConfig(
	js jetstream.JetStream,
	pub *publisher.Publisher,
	redis *redisstore.Store,
	pg *pgstore.Store,
	settings settingsStore,
	bots *botregistry.Store,
	cfg sharedcfg.NATSConfig,
	acfg Config,
	log *logger.Logger,
) *Manager {
	return &Manager{
		js:               js,
		pub:              pub,
		redis:            redis,
		pg:               pg,
		settings:         settings,
		bots:             bots,
		cfg:              cfg,
		log:              log,
		newMemberWelcome: acfg.WelcomeNewMembers,
		botWhitelist:     parseWhitelist(acfg.BotWhitelistIDs),
	}
}
