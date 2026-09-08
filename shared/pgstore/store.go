package pgstore

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	_ "github.com/lib/pq"
	"github.com/mrjvadi/antispamV2/shared/logger"

	sharedcfg "github.com/mrjvadi/antispamV2/shared/config"
)

type Store struct {
	db  *sql.DB
	log *logger.Logger
}

func New(log *logger.Logger) (*Store, error) {
	dsn := fmt.Sprintf(
		"host=%s port=%s user=%s password=%s dbname=%s sslmode=%s",
		sharedcfg.Env("POSTGRES_HOST", "localhost"),
		sharedcfg.Env("POSTGRES_PORT", "5432"),
		sharedcfg.Env("POSTGRES_USER", "tgmod"),
		sharedcfg.Env("POSTGRES_PASSWORD", ""),
		sharedcfg.Env("POSTGRES_DB", "tgmod"),
		sharedcfg.Env("POSTGRES_SSLMODE", "disable"),
	)

	db, err := sql.Open("postgres", dsn)
	if err != nil {
		return nil, fmt.Errorf("sql.Open: %w", err)
	}

	db.SetMaxOpenConns(sharedcfg.Int("PG_MAX_OPEN_CONNS", 20))
	db.SetMaxIdleConns(sharedcfg.Int("PG_MAX_IDLE_CONNS", 5))
	db.SetConnMaxLifetime(sharedcfg.Duration("PG_CONN_MAX_LIFETIME", 30*time.Minute))

	return &Store{db: db, log: log}, nil
}

func (s *Store) Ping(ctx context.Context) error { return s.db.PingContext(ctx) }
func (s *Store) Close() error                   { return s.db.Close() }

// ── Blacklist ─────────────────────────────────────────────────────────────────

func (s *Store) IsBlacklisted(ctx context.Context, userID int64) (bool, error) {
	var exists bool
	err := s.db.QueryRowContext(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM blacklist
			WHERE user_id = $1 AND is_active = true
			AND (expires_at IS NULL OR expires_at > NOW())
		)`, userID,
	).Scan(&exists)
	return exists, err
}

// AddToBlacklist upserts a global blacklist entry. Defensively ensures
// both userID and bannedBy (when known) already exist in users(id) first
// — blacklist.user_id/banned_by are real foreign keys, and this is called
// from executeGlobalBan with a target user who may never have triggered
// any other Postgres write (a global ban can fire on a user's very first
// ever message). Before this fix, a zero-valued bannedBy (the common case
// — automated global bans have no human actor) was passed to the INSERT
// literally instead of through nullInt64, meaning banned_by=0 referenced a
// users(id) that can never exist (Telegram ids are always positive) —
// every single global-ban insert failed its foreign key, silently,
// forever, since callers discarded the error.
func (s *Store) AddToBlacklist(ctx context.Context, userID, bannedBy int64, reason, evidence string, expiresAt *time.Time) error {
	if err := s.UpsertUser(ctx, userID, "", "", "", false); err != nil {
		return fmt.Errorf("ensure blacklisted user exists: %w", err)
	}
	if bannedBy != 0 {
		if err := s.UpsertUser(ctx, bannedBy, "", "", "", false); err != nil {
			return fmt.Errorf("ensure banned_by user exists: %w", err)
		}
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO blacklist (user_id, reason, banned_by, evidence, expires_at, is_active)
		VALUES ($1, $2, $3, $4, $5, true)
		ON CONFLICT (user_id) DO UPDATE SET
			reason = EXCLUDED.reason, banned_by = EXCLUDED.banned_by,
			evidence = EXCLUDED.evidence, expires_at = EXCLUDED.expires_at, is_active = true
	`, userID, reason, nullInt64(bannedBy), evidence, expiresAt)
	return err
}

// RemoveFromBlacklist reverses AddToBlacklist — /globalunban's write path
// (found missing entirely 2026-08-28: this project had no unblacklist
// mechanism at all, so a globally-unbanned user kept getting re-caught by
// IsBlacklisted's join-time and message-time checks on their very next
// join or message). Soft-delete (UPDATE ... SET is_active = false), not a
// hard DELETE: blacklist.is_active/expires_at already exist specifically
// to represent "was banned, no longer is" while preserving the audit trail
// (reason, evidence, banned_by, created_at) — IsBlacklisted/ListBlacklist
// already gate on is_active rather than row presence, and AddToBlacklist's
// own ON CONFLICT DO UPDATE SET is_active = true expects to "revive" the
// same row on a re-ban rather than fight a duplicate key on user_id's
// UNIQUE constraint. A hard DELETE would throw away who banned this user,
// why, and when, for no benefit — this project consistently prefers a
// queryable history over destructive deletes for exactly this kind of
// moderation record (see ListRecentGlobalBans' own comment on why bans are
// modeled as an append-only log rather than mutated state). No-op, not an
// error, when the user was never blacklisted to begin with — same
// idempotent-removal convention as RemoveExemption/RemoveLatestWarn.
func (s *Store) RemoveFromBlacklist(ctx context.Context, userID int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE blacklist SET is_active = false WHERE user_id = $1`, userID)
	return err
}

// BlacklistEntry is one active global-blacklist row — backs /banlist
// (plan 008 §8.3).
type BlacklistEntry struct {
	UserID    int64
	Reason    string
	BannedBy  int64
	ExpiresAt *time.Time
	CreatedAt time.Time
}

// CountActiveBlacklist is a cheap count for /panel's «لیست‌ها» stats
// header (2026-08-29) — global, same "no group_id" scope as ListBlacklist
// itself, and the real unbounded total rather than a listedUsersLimit-capped
// row count.
func (s *Store) CountActiveBlacklist(ctx context.Context) (int64, error) {
	var count int64
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM blacklist WHERE is_active = true AND (expires_at IS NULL OR expires_at > NOW())`).Scan(&count)
	return count, err
}

// ListBlacklist returns currently-active blacklist entries, newest first,
// capped at limit — /banlist is deliberately global (the blacklist itself
// has no group_id), not per-group.
func (s *Store) ListBlacklist(ctx context.Context, limit int) ([]BlacklistEntry, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT user_id, reason, banned_by, expires_at, created_at
		FROM blacklist
		WHERE is_active = true AND (expires_at IS NULL OR expires_at > NOW())
		ORDER BY created_at DESC
		LIMIT $1
	`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var entries []BlacklistEntry
	for rows.Next() {
		var e BlacklistEntry
		var bannedBy *int64
		if err := rows.Scan(&e.UserID, &e.Reason, &bannedBy, &e.ExpiresAt, &e.CreatedAt); err != nil {
			return nil, err
		}
		if bannedBy != nil {
			e.BannedBy = *bannedBy
		}
		entries = append(entries, e)
	}
	return entries, rows.Err()
}

// ── Warns ─────────────────────────────────────────────────────────────────────

// AddWarn inserts a warn and returns the running 30-day total for this
// user in this group. Defensively ensures groups(id), users(id) for the
// warned user, and — when known — users(id) for warnedBy all exist first:
// warns.group_id/user_id/warned_by are all real foreign keys, and /warn
// accepts a bare numeric id or an @username resolved only from Redis's
// cache (see resolveTarget), neither of which guarantees a Postgres
// users(id) row exists — a warn against a user's very first-ever
// interaction with this bot would otherwise fail its foreign key. Likewise
// warned_by=0 (an automated/system warn with no human actor) must go
// through nullInt64, exactly like AddToBlacklist's bannedBy handling —
// users(id)=0 can never exist since Telegram ids are always positive.
func (s *Store) AddWarn(ctx context.Context, groupID, userID, warnedBy int64, reason string) (int64, error) {
	if err := s.UpsertGroup(ctx, groupID, "", ""); err != nil {
		return 0, fmt.Errorf("ensure group exists: %w", err)
	}
	if err := s.UpsertUser(ctx, userID, "", "", "", false); err != nil {
		return 0, fmt.Errorf("ensure user exists: %w", err)
	}
	if warnedBy != 0 {
		if err := s.UpsertUser(ctx, warnedBy, "", "", "", false); err != nil {
			return 0, fmt.Errorf("ensure warned_by user exists: %w", err)
		}
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	if _, err = tx.ExecContext(ctx,
		`INSERT INTO warns (group_id, user_id, reason, warned_by) VALUES ($1, $2, $3, $4)`,
		groupID, userID, reason, nullInt64(warnedBy),
	); err != nil {
		return 0, err
	}

	var count int64
	if err = tx.QueryRowContext(ctx, `SELECT warn_count($1, $2)`, groupID, userID).Scan(&count); err != nil {
		return 0, err
	}
	return count, tx.Commit()
}

// GetWarnCount is a read-only lookup of the same rolling-30-day warn count
// AddWarn returns after inserting — used by /info, which only displays the
// count without adding a new warn.
func (s *Store) GetWarnCount(ctx context.Context, groupID, userID int64) (int64, error) {
	var count int64
	err := s.db.QueryRowContext(ctx, `SELECT warn_count($1, $2)`, groupID, userID).Scan(&count)
	return count, err
}

// WarnEntry is one warn row — backs /warns (plan 008 §8.3).
type WarnEntry struct {
	Reason    string
	WarnedBy  int64
	CreatedAt time.Time
}

// ListWarns returns a user's warns in a group within the same rolling
// 30-day window warn_count() itself uses, newest first.
func (s *Store) ListWarns(ctx context.Context, groupID, userID int64, limit int) ([]WarnEntry, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT reason, warned_by, created_at
		FROM warns
		WHERE group_id = $1 AND user_id = $2 AND created_at > NOW() - INTERVAL '30 days'
		ORDER BY created_at DESC
		LIMIT $3
	`, groupID, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var entries []WarnEntry
	for rows.Next() {
		var e WarnEntry
		var warnedBy *int64
		if err := rows.Scan(&e.Reason, &warnedBy, &e.CreatedAt); err != nil {
			return nil, err
		}
		if warnedBy != nil {
			e.WarnedBy = *warnedBy
		}
		entries = append(entries, e)
	}
	return entries, rows.Err()
}

// ClearWarns deletes every warn for (groupID, userID) — /clearwarns's full
// reset, unlike /unwarn's RemoveLatestWarn which only undoes the single
// most recent one. Returns how many rows were removed.
func (s *Store) ClearWarns(ctx context.Context, groupID, userID int64) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM warns WHERE group_id = $1 AND user_id = $2`, groupID, userID)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// RemoveLatestWarn deletes /unwarn's target: the single most recent warn
// for (groupID, userID) — warns has no admin-facing per-warn identifier, so
// "undo the last warning" (Rose's own /unwarn semantics) is the only well-
// defined target. Returns the new rolling 30-day count and whether a row
// was actually removed (false, count 0, when the user had none to begin
// with — not an error).
func (s *Store) RemoveLatestWarn(ctx context.Context, groupID, userID int64) (newCount int64, removed bool, err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, false, err
	}
	defer tx.Rollback()

	res, err := tx.ExecContext(ctx, `
		DELETE FROM warns WHERE id = (
			SELECT id FROM warns
			WHERE group_id = $1 AND user_id = $2
			ORDER BY created_at DESC
			LIMIT 1
		)
	`, groupID, userID)
	if err != nil {
		return 0, false, err
	}
	rows, err := res.RowsAffected()
	if err != nil {
		return 0, false, err
	}
	if rows == 0 {
		return 0, false, tx.Commit()
	}

	if err = tx.QueryRowContext(ctx, `SELECT warn_count($1, $2)`, groupID, userID).Scan(&newCount); err != nil {
		return 0, false, err
	}
	return newCount, true, tx.Commit()
}

// RecordMemberAdd logs that adderID added addedUserID to groupID — never
// call this for a self-join (adderID == addedUserID), that's not an "add".
// Idempotent per (groupID, updateID) — plan 001's redelivery-safety fix. A
// retried chat-action event (events-manager Naks and re-runs handleJoin on a
// publish failure) calling this a second time with the same updateID is a
// no-op instead of a second row.
func (s *Store) RecordMemberAdd(ctx context.Context, groupID, adderID, addedUserID, updateID int64) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO member_adds (group_id, adder_id, added_user_id, update_id) VALUES ($1, $2, $3, $4)
		 ON CONFLICT (group_id, update_id) WHERE update_id IS NOT NULL DO NOTHING`,
		groupID, adderID, addedUserID, updateID,
	)
	return err
}

// GetMemberAddCounts returns how many members adderID has added to groupID:
// today (since local midnight UTC) and all-time.
func (s *Store) GetMemberAddCounts(ctx context.Context, groupID, adderID int64) (today, total int64, err error) {
	err = s.db.QueryRowContext(ctx, `
		SELECT
			COUNT(*) FILTER (WHERE added_at >= date_trunc('day', now())),
			COUNT(*)
		FROM member_adds
		WHERE group_id = $1 AND adder_id = $2`,
		groupID, adderID,
	).Scan(&today, &total)
	return today, total, err
}

// ── Invite tracking (prog.md §34) ──────────────────────────────────────────────

// RecordInviteJoin upserts the invite_links row for link, incrementing its
// join count. creatorID is only stored on first sight — Telegram sends the
// same creator on every join through a given link, so later joins pass it
// again but it's never expected to change.
func (s *Store) RecordInviteJoin(ctx context.Context, link string, groupID, creatorID int64) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO invite_links (link, group_id, creator_id, join_count, updated_at)
		VALUES ($1, $2, $3, 1, now())
		ON CONFLICT (link) DO UPDATE SET
			join_count = invite_links.join_count + 1,
			updated_at = now()`,
		link, groupID, creatorID,
	)
	return err
}

// GetInviteJoinCount returns how many recorded joins went through link (0,
// false if the link has never been seen).
func (s *Store) GetInviteJoinCount(ctx context.Context, link string) (count int64, found bool, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT join_count FROM invite_links WHERE link = $1`, link).Scan(&count)
	if err == sql.ErrNoRows {
		return 0, false, nil
	}
	return count, err == nil, err
}

// FlagInviteLink marks link as flagged (e.g. attributed to a raid by
// sybil-detection) — a manual/administrative signal, never cleared
// automatically.
func (s *Store) FlagInviteLink(ctx context.Context, link string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE invite_links SET flagged = TRUE, updated_at = now() WHERE link = $1`, link)
	return err
}

// ── Audit log ─────────────────────────────────────────────────────────────────

type AuditEntry struct {
	GroupID  int64
	TargetID int64
	ActorID  int64
	Action   string
	Reason   string
	Metadata map[string]any
	// Explainability fields (prog.md §23) — all optional. A direct admin
	// command has no Rule/Confidence; RuleName/RuleVersion are set only
	// when an automated Rule (message-analyzer/nsfw-scanner) produced the
	// underlying decision.
	RuleName          string
	RuleVersion       string
	Confidence        *float64
	SelectedActionBot int64
	TelegramAPIResult string
	TraceID           string
	// CreatedAt is only populated on read (ListRecentAuditLog) — WriteAuditLog
	// never sets it, the DB's own DEFAULT NOW() does.
	CreatedAt time.Time
}

func (s *Store) WriteAuditLog(ctx context.Context, e AuditEntry) error {
	var meta *string
	if e.Metadata != nil {
		b, _ := json.Marshal(e.Metadata)
		str := string(b)
		meta = &str
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO audit_log (
			group_id, target_id, actor_id, action, reason, metadata,
			rule_name, rule_version, confidence, selected_action_bot, telegram_api_result, trace_id
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
	`,
		e.GroupID, e.TargetID, e.ActorID, e.Action, e.Reason, meta,
		nullString(e.RuleName), nullString(e.RuleVersion), e.Confidence, nullInt64(e.SelectedActionBot), nullString(e.TelegramAPIResult), nullString(e.TraceID),
	)
	return err
}

// nullString returns nil for an empty string so it's stored as SQL NULL
// rather than an empty string — keeps "not applicable" distinct from
// "explicitly blank" for these optional explainability columns.
func nullString(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// ListRecentAuditLog returns the most recent audit_log rows across every
// group, newest first — /superpanel's fleet-wide audit viewer (no per-group
// view existed before this; only a single group's own history was ever
// reachable). Same LIMIT/OFFSET pagination idiom as ListPendingReviewQueue
// and the group picker, backed by idx_audit_log_time (created_at DESC,
// already present since migration 001) so this needs no new index.
func (s *Store) ListRecentAuditLog(ctx context.Context, limit, offset int) ([]AuditEntry, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT group_id, target_id, actor_id, action, reason, rule_name, created_at
		FROM audit_log
		ORDER BY created_at DESC
		LIMIT $1 OFFSET $2
	`, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var entries []AuditEntry
	for rows.Next() {
		var e AuditEntry
		var groupID, targetID, actorID *int64
		var ruleName *string
		if err := rows.Scan(&groupID, &targetID, &actorID, &e.Action, &e.Reason, &ruleName, &e.CreatedAt); err != nil {
			return nil, err
		}
		if groupID != nil {
			e.GroupID = *groupID
		}
		if targetID != nil {
			e.TargetID = *targetID
		}
		if actorID != nil {
			e.ActorID = *actorID
		}
		if ruleName != nil {
			e.RuleName = *ruleName
		}
		entries = append(entries, e)
	}
	return entries, rows.Err()
}

// CountAuditLog returns the total row count in audit_log — used by the
// fleet-wide audit viewer to render "page X of Y" the same way
// renderSuperAdminGroupPicker does from len(groupIDs).
func (s *Store) CountAuditLog(ctx context.Context) (int, error) {
	var count int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM audit_log`).Scan(&count)
	return count, err
}

// GlobalBanEntry is one row of the fleet-wide "recent ban actions" viewer —
// a chronological log entry, deliberately NOT deduplicated to "who is
// CURRENTLY banned" (see ListRecentGlobalBans' own comment for why).
type GlobalBanEntry struct {
	GroupID   int64
	UserID    int64
	ActorID   int64
	Reason    string
	CreatedAt time.Time
}

// ListRecentGlobalBans returns the most recent ban/global_ban audit_log
// rows across every group, newest first — v1 of a fleet-wide ban view.
//
// This is deliberately the chronological log, not deduplicated "currently
// banned" state: computing net state from audit_log alone means, per
// (group_id, target_id), finding the latest ban action and checking no
// later unban followed it — a self-join or window-function query across
// an append-only, unbounded table, for every row on every page. That's a
// real query (a LATERAL join keyed on (group_id, target_id, created_at),
// or a materialized view refreshed periodically) rather than a five-line
// SELECT, and this codebase doesn't have an active_bans-style table to
// borrow from instead (checked: no such table in shared/pgstore or
// shared/mongostore — grepped for "active_ban", "current_ban",
// "is_banned"; only per-group active_mutes exists, no ban equivalent).
// Shipping this as "recent ban actions" now, with "who is CURRENTLY
// banned fleet-wide" flagged as a follow-up needing that heavier query,
// matches how ListActiveMutes exists for mutes but bans never got the
// equivalent table.
func (s *Store) ListRecentGlobalBans(ctx context.Context, limit, offset int) ([]GlobalBanEntry, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT group_id, target_id, actor_id, reason, created_at
		FROM audit_log
		WHERE action IN ('ban', 'global_ban')
		ORDER BY created_at DESC
		LIMIT $1 OFFSET $2
	`, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var entries []GlobalBanEntry
	for rows.Next() {
		var e GlobalBanEntry
		var groupID, userID, actorID *int64
		if err := rows.Scan(&groupID, &userID, &actorID, &e.Reason, &e.CreatedAt); err != nil {
			return nil, err
		}
		if groupID != nil {
			e.GroupID = *groupID
		}
		if userID != nil {
			e.UserID = *userID
		}
		if actorID != nil {
			e.ActorID = *actorID
		}
		entries = append(entries, e)
	}
	return entries, rows.Err()
}

// CountRecentGlobalBans mirrors CountAuditLog for the ban-action-only
// subset, so the ban viewer can page the same way the audit viewer does.
func (s *Store) CountRecentGlobalBans(ctx context.Context) (int, error) {
	var count int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM audit_log WHERE action IN ('ban', 'global_ban')`).Scan(&count)
	return count, err
}

func nullInt64(n int64) *int64 {
	if n == 0 {
		return nil
	}
	return &n
}

// ── Group & User upsert ───────────────────────────────────────────────────────
// `groups` holds only bare identity now — settings and admin permissions live
// in MongoDB (see shared/groupsettings), per the project's data-store split.

// UpsertGroup records/refreshes a group's bare identity. title/username
// pass "" in every "just ensure this FK target exists" call site across
// the codebase (dispatcher's recordGroupMember, the defensive upserts
// inside AddWarn/AddToBlacklist/AddReviewQueueEntry below, ...) — the
// COALESCE(NULLIF(...)) here means an empty value never overwrites a
// previously-known real one, only a genuinely fresh non-empty value does.
// Before this, every caller passing "" (which was all of them until
// events-manager/dispatcher started passing real values) permanently
// blanked title/username back to empty on every single call — a real bug,
// not a hypothetical one.
func (s *Store) UpsertGroup(ctx context.Context, id int64, title, username string) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO groups (id, title, username) VALUES ($1, $2, $3)
		ON CONFLICT (id) DO UPDATE SET
			title = COALESCE(NULLIF(EXCLUDED.title, ''), groups.title),
			username = COALESCE(NULLIF(EXCLUDED.username, ''), groups.username)
	`, id, title, username)
	return err
}

// UpsertUser records/refreshes a user's bare identity — same
// never-blank-a-known-value-with-empty convention as UpsertGroup, for the
// exact same reason (this is also called defensively with "" fields just
// to satisfy a foreign key, not only with real Telegram data).
func (s *Store) UpsertUser(ctx context.Context, id int64, username, firstName, lastName string, isBot bool) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO users (id, username, first_name, last_name, is_bot) VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (id) DO UPDATE SET
			username = COALESCE(NULLIF(EXCLUDED.username, ''), users.username),
			first_name = COALESCE(NULLIF(EXCLUDED.first_name, ''), users.first_name),
			last_name = COALESCE(NULLIF(EXCLUDED.last_name, ''), users.last_name),
			is_bot = EXCLUDED.is_bot,
			updated_at = NOW()
	`, id, username, firstName, lastName, isBot)
	return err
}

// ── Group membership registry (db/migrations/010_group_members.sql) ───────────
// Populated opportunistically by dispatcher (see its recordGroupMember) —
// there's no Telegram API that hands over a full member list, only
// individual sightings via messages/joins.

// UpsertGroupMember records that userID has been seen in groupID —
// first_seen set only on insert, last_seen refreshed on every call. Caller
// must ensure both groups(id) and users(id) already exist first
// (UpsertGroup/UpsertUser) — same FK-safety convention RecordMemberAdd's
// callers already follow.
func (s *Store) UpsertGroupMember(ctx context.Context, groupID, userID int64) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO group_members (group_id, user_id) VALUES ($1, $2)
		ON CONFLICT (group_id, user_id) DO UPDATE SET last_seen = now()
	`, groupID, userID)
	return err
}

// UpsertGroupMemberBatch combines UpsertGroup + UpsertUser + UpsertGroupMember
// into a single *sql.Tx (plan 091 phase 3, item 1) — dispatcher's
// recordGroupMember previously paid for three sequential round trips (one
// connection checkout each) to record one message's own sighting; this
// collapses that to one connection checkout wrapping the same three
// statements, in the same order (group, then user, then membership —
// UpsertGroupMember's own FK-safety doc comment requires both parent rows to
// exist first). The SQL for each statement is copy-identical to its
// individual method above — no ON CONFLICT/column behavior changes, only the
// number of round trips. Any statement's error rolls back the whole
// transaction (including any earlier statement already run in this same
// call) and is returned immediately — the later statement(s) are never
// attempted, matching recordGroupMember's pre-existing
// stop-on-first-failure/log-and-swallow contract at its call site.
//
// Superseded in production by UpsertGroupMemberBatchMulti below (plan 091
// phase 3 item 4): recordGroupMember no longer calls this method directly
// — it now publishes a models.GroupMemberSeenEvent instead, and a
// dedicated NATS batch consumer calls UpsertGroupMemberBatchMulti with N
// sightings collected across messages, not just this one message's own
// three statements. Left in place (untouched, per that task's own
// instructions) as a still-correct single-sighting helper and because its
// own tests (tests/integration/upsertgroupmemberbatch_test.go) document
// the FK-safety property UpsertGroupMemberBatchMulti's per-row savepoints
// still depend on.
func (s *Store) UpsertGroupMemberBatch(ctx context.Context, groupID int64, groupTitle, groupUsername string, userID int64, username, firstName, lastName string, isBot bool) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO groups (id, title, username) VALUES ($1, $2, $3)
		ON CONFLICT (id) DO UPDATE SET
			title = COALESCE(NULLIF(EXCLUDED.title, ''), groups.title),
			username = COALESCE(NULLIF(EXCLUDED.username, ''), groups.username)
	`, groupID, groupTitle, groupUsername); err != nil {
		return fmt.Errorf("upsert group: %w", err)
	}

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO users (id, username, first_name, last_name, is_bot) VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (id) DO UPDATE SET
			username = COALESCE(NULLIF(EXCLUDED.username, ''), users.username),
			first_name = COALESCE(NULLIF(EXCLUDED.first_name, ''), users.first_name),
			last_name = COALESCE(NULLIF(EXCLUDED.last_name, ''), users.last_name),
			is_bot = EXCLUDED.is_bot,
			updated_at = NOW()
	`, userID, username, firstName, lastName, isBot); err != nil {
		return fmt.Errorf("upsert user: %w", err)
	}

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO group_members (group_id, user_id) VALUES ($1, $2)
		ON CONFLICT (group_id, user_id) DO UPDATE SET last_seen = now()
	`, groupID, userID); err != nil {
		return fmt.Errorf("upsert group member: %w", err)
	}

	return tx.Commit()
}

// GroupMemberBatchLockTimeout bounds how long each row processed by
// UpsertGroupMemberBatchMulti waits to acquire a row lock on groups/users
// before that one row gives up and moves on (see the SET LOCAL lock_timeout
// call at the top of that method) — a single hot/contended row must not
// stall an entire cross-message batch of otherwise-independent sightings
// indefinitely. A row that times out is rolled back to its own SAVEPOINT
// and reported as failed (its NATS message gets Nak'd, so JetStream
// redelivers it — the upserts are idempotent, so redelivery is always
// safe, just slightly delayed). Exported (a var, not a const) so tests can
// shorten it to make lock contention reproducible quickly; production code
// should leave it at its default.
var GroupMemberBatchLockTimeout = 3 * time.Second

// GroupMemberSighting is one row for UpsertGroupMemberBatchMulti — the
// cross-message batch-write counterpart to UpsertGroupMemberBatch's own
// single-sighting-per-call version above. Field-for-field identical to
// models.GroupMemberSeenEvent (shared/models/models.go); pgstore does not
// import shared/models (no reverse dependency), so this is its own
// duplicate of that shape rather than a shared type — the batch consumer
// that unmarshals the NATS event is what maps one onto the other.
type GroupMemberSighting struct {
	GroupID       int64
	GroupTitle    string
	GroupUsername string
	UserID        int64
	Username      string
	FirstName     string
	LastName      string
	IsBot         bool
}

// upsertGroupMemberRow runs the exact same three INSERT...ON CONFLICT
// statements UpsertGroupMemberBatch above uses — copied verbatim rather
// than shared via a common helper only because UpsertGroupMemberBatch
// predates this method and the task that introduced
// UpsertGroupMemberBatchMulti explicitly keeps UpsertGroupMemberBatch's own
// body untouched. If the underlying groups/users/group_members schema or
// column set ever changes, both copies need updating together.
func upsertGroupMemberRow(ctx context.Context, tx *sql.Tx, sight GroupMemberSighting) error {
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO groups (id, title, username) VALUES ($1, $2, $3)
		ON CONFLICT (id) DO UPDATE SET
			title = COALESCE(NULLIF(EXCLUDED.title, ''), groups.title),
			username = COALESCE(NULLIF(EXCLUDED.username, ''), groups.username)
	`, sight.GroupID, sight.GroupTitle, sight.GroupUsername); err != nil {
		return fmt.Errorf("upsert group: %w", err)
	}

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO users (id, username, first_name, last_name, is_bot) VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (id) DO UPDATE SET
			username = COALESCE(NULLIF(EXCLUDED.username, ''), users.username),
			first_name = COALESCE(NULLIF(EXCLUDED.first_name, ''), users.first_name),
			last_name = COALESCE(NULLIF(EXCLUDED.last_name, ''), users.last_name),
			is_bot = EXCLUDED.is_bot,
			updated_at = NOW()
	`, sight.UserID, sight.Username, sight.FirstName, sight.LastName, sight.IsBot); err != nil {
		return fmt.Errorf("upsert user: %w", err)
	}

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO group_members (group_id, user_id) VALUES ($1, $2)
		ON CONFLICT (group_id, user_id) DO UPDATE SET last_seen = now()
	`, sight.GroupID, sight.UserID); err != nil {
		return fmt.Errorf("upsert group member: %w", err)
	}
	return nil
}

// UpsertGroupMemberBatchMulti is the cross-message batching counterpart to
// UpsertGroupMemberBatch: instead of one sighting per call (one message's
// own event), it takes N sightings collected across possibly many messages
// by the NATS batch consumer (services/dispatcher/dispatcher/
// groupmemberbatch.go) — "instead of sending 10 update requests to the
// database per second, send one batched request, then find out which ones
// succeeded/failed" (this task's own founding requirement).
//
// All N rows run inside a single *sql.Tx, but each row gets its own
// SAVEPOINT: a row that fails (e.g. it times out waiting for a lock — see
// GroupMemberBatchLockTimeout above) is rolled back to its own SAVEPOINT
// and marked failed in the returned slice; every other row's SAVEPOINT is
// released and stays part of the same transaction, committed together by
// the single COMMIT at the end. This is the property a plain "wrap
// everything in one transaction with no savepoints" version would not
// have: one bad row would abort the entire transaction, corresponding
// exactly. Per this task's own explicit requirement, one bad message must
// never sink the whole batch's worth of otherwise-good sightings.
//
// Returns (succeeded, nil) on a normal run, where succeeded[i] tells the
// caller whether sightings[i] committed (Ack its NATS message) or was
// rolled back to its savepoint (Nak it — JetStream redelivers, and the
// underlying upserts are idempotent, so redelivery is always safe). If err
// is non-nil (BeginTx failed, e.g. Postgres unreachable, or the final
// Commit itself failed), succeeded is nil and the caller must treat every
// message in the batch as failed — Nak the whole batch, per this task's
// explicit "do not silently drop, redeliver the whole batch" requirement.
//
// # Optimistic bulk fast path, pessimistic per-row fallback
//
// The original implementation (still below, as upsertGroupMemberBatchPerRow)
// ran one SAVEPOINT + three single-row INSERTs + one RELEASE SAVEPOINT per
// sighting, all inside one *sql.Tx. That collapsed N sightings' worth of
// round trips/connection-checkouts into one connection checkout (a real win
// over the pre-batching code, which paid for a full round trip per
// sighting), but it did nothing to shrink the actual number of SQL
// statements Postgres has to plan and execute — a batch of 200 sightings
// still sent ~600 individual statements, just inside one transaction
// instead of 200. Under load this made dispatcher-groupmember-batch's own
// Postgres-side execution time the slowest stage in the pipeline, behind
// the very batching meant to speed it up.
//
// UpsertGroupMemberBatchMulti now tries a bulk fast path first: three
// multi-row `INSERT ... VALUES (...),(...),... ON CONFLICT ... DO UPDATE`
// statements — one for groups, one for users, one for group_members — each
// carrying every (deduplicated) row in the batch in a single round trip to
// Postgres, run inside one transaction and committed together. This is a
// constant number of statements regardless of batch size, which is the
// actual fix for the measured bottleneck.
//
// The cost of that speed is the per-row failure isolation the SAVEPOINT
// design bought: a single bad row anywhere in a multi-row INSERT aborts
// that whole statement (and, by extension, the whole bulk transaction) —
// there is no per-row rollback inside one multi-row VALUES list. Since a
// bulk failure is expected to be rare in practice (these are simple,
// idempotent upserts from Telegram's own well-formed data — the only
// realistic failure mode is Postgres being briefly unreachable or a lock
// timeout on a hot row, not a malformed value), the fix keeps correctness
// by treating any bulk failure as "start over": roll back the whole bulk
// attempt and fall back to upsertGroupMemberBatchPerRow's existing
// SAVEPOINT-per-row logic for this one batch, so a single bad sighting
// still only costs that one row's own Nak/redelivery — never the rest of
// the batch's good rows. The fallback is expected to be rare; when it does
// trigger, it is exactly as correct (and exactly as slow) as the batch
// write always was before this change.
func (s *Store) UpsertGroupMemberBatchMulti(ctx context.Context, sightings []GroupMemberSighting) ([]bool, error) {
	if len(sightings) == 0 {
		return nil, nil
	}

	succeeded, bulkErr := s.upsertGroupMemberBatchBulk(ctx, sightings)
	if bulkErr == nil {
		return succeeded, nil
	}

	s.log.Warn("group member batch: bulk fast path failed, falling back to per-row savepoint processing",
		logger.Error(bulkErr), logger.Int("batch_size", len(sightings)))
	return s.upsertGroupMemberBatchPerRow(ctx, sightings)
}

// upsertGroupMemberBatchBulk is the optimistic fast path described in
// UpsertGroupMemberBatchMulti's own doc comment above: exactly three
// multi-row INSERT...ON CONFLICT statements (groups, users, group_members),
// each carrying every row of the batch, run inside one transaction. It
// either lands every sighting or lands none — a non-nil error here always
// means the caller must roll the whole attempt back and retry via the
// per-row fallback; there is no partial-success return from this path.
//
// Rows are deduplicated per target table before building each statement's
// VALUES list: Postgres rejects a multi-row INSERT ... ON CONFLICT DO
// UPDATE whose VALUES list names the same conflict target twice ("ON
// CONFLICT DO UPDATE command cannot affect row a second time"), and a real
// batch collected across many messages from the same busy group very
// plausibly contains multiple sightings that share a group_id, a user_id,
// or a full (group_id, user_id) pair. Dedup policy is last-sighting-wins:
// sightings are processed in their original (arrival) order, and for each
// key (group id / user id / (group id, user id) pair) the last sighting
// seen for that key supplies the row's values — the same "most recent
// wins" intuition as UpsertGroupMemberBatch's own COALESCE(NULLIF(...))
// upsert semantics already apply across separate calls, just applied
// within one batch before it is even sent.
func (s *Store) upsertGroupMemberBatchBulk(ctx context.Context, sightings []GroupMemberSighting) ([]bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback() // no-op once Commit has succeeded below

	// Same lock_timeout rationale as the per-row path — see
	// GroupMemberBatchLockTimeout's own doc comment. A bulk multi-row
	// statement can still block on a lock held by some unrelated writer
	// (e.g. a concurrent single-sighting UpsertGroupMemberBatch call); if
	// so, this whole bulk attempt times out and falls back rather than
	// hanging the batch consumer indefinitely.
	lockTimeoutSQL := fmt.Sprintf("SET LOCAL lock_timeout = '%dms'", GroupMemberBatchLockTimeout.Milliseconds())
	if _, err := tx.ExecContext(ctx, lockTimeoutSQL); err != nil {
		return nil, fmt.Errorf("set lock_timeout: %w", err)
	}

	groupOrder, groupLatest := dedupeGroupRows(sightings)
	if err := bulkUpsertGroups(ctx, tx, groupOrder, groupLatest); err != nil {
		return nil, fmt.Errorf("bulk upsert groups: %w", err)
	}

	userOrder, userLatest := dedupeUserRows(sightings)
	if err := bulkUpsertUsers(ctx, tx, userOrder, userLatest); err != nil {
		return nil, fmt.Errorf("bulk upsert users: %w", err)
	}

	memberOrder := dedupeGroupMemberRows(sightings)
	if err := bulkUpsertGroupMembers(ctx, tx, memberOrder); err != nil {
		return nil, fmt.Errorf("bulk upsert group members: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit: %w", err)
	}

	succeeded := make([]bool, len(sightings))
	for i := range succeeded {
		succeeded[i] = true
	}
	return succeeded, nil
}

// groupUserKey identifies one group_members row's conflict target
// ((group_id, user_id), the table's own PK/unique constraint).
type groupUserKey struct {
	groupID int64
	userID  int64
}

// dedupeGroupRows collapses sightings to at most one row per GroupID,
// last-sighting-wins, preserving each key's first-occurrence position so
// the generated statement's row order is stable/deterministic across runs
// of the same input (not semantically required, just easier to reason
// about and test).
func dedupeGroupRows(sightings []GroupMemberSighting) ([]int64, map[int64]GroupMemberSighting) {
	order := make([]int64, 0, len(sightings))
	latest := make(map[int64]GroupMemberSighting, len(sightings))
	for _, s := range sightings {
		if _, exists := latest[s.GroupID]; !exists {
			order = append(order, s.GroupID)
		}
		latest[s.GroupID] = s
	}
	return order, latest
}

// dedupeUserRows is dedupeGroupRows' counterpart keyed by UserID.
func dedupeUserRows(sightings []GroupMemberSighting) ([]int64, map[int64]GroupMemberSighting) {
	order := make([]int64, 0, len(sightings))
	latest := make(map[int64]GroupMemberSighting, len(sightings))
	for _, s := range sightings {
		if _, exists := latest[s.UserID]; !exists {
			order = append(order, s.UserID)
		}
		latest[s.UserID] = s
	}
	return order, latest
}

// dedupeGroupMemberRows collapses sightings to distinct (group_id, user_id)
// pairs. The group_members row itself carries no columns beyond that pair
// (last_seen is set to now() by the statement, not from sighting data), so
// there is no "latest wins" value to pick here — only the key needs
// deduplicating.
func dedupeGroupMemberRows(sightings []GroupMemberSighting) []groupUserKey {
	order := make([]groupUserKey, 0, len(sightings))
	seen := make(map[groupUserKey]bool, len(sightings))
	for _, s := range sightings {
		k := groupUserKey{groupID: s.GroupID, userID: s.UserID}
		if !seen[k] {
			order = append(order, k)
			seen[k] = true
		}
	}
	return order
}

// bulkUpsertGroups runs one multi-row INSERT ... ON CONFLICT for every
// group in order/latest. Column list and ON CONFLICT/COALESCE(NULLIF(...))
// semantics are copy-identical to UpsertGroup/upsertGroupMemberRow's own
// single-row groups statement above — only the number of rows per
// statement changes.
func bulkUpsertGroups(ctx context.Context, tx *sql.Tx, order []int64, latest map[int64]GroupMemberSighting) error {
	if len(order) == 0 {
		return nil
	}
	var sb strings.Builder
	sb.WriteString("INSERT INTO groups (id, title, username) VALUES ")
	args := make([]any, 0, len(order)*3)
	for i, groupID := range order {
		sight := latest[groupID]
		if i > 0 {
			sb.WriteString(",")
		}
		n := i * 3
		fmt.Fprintf(&sb, "($%d,$%d,$%d)", n+1, n+2, n+3)
		args = append(args, sight.GroupID, sight.GroupTitle, sight.GroupUsername)
	}
	sb.WriteString(`
		ON CONFLICT (id) DO UPDATE SET
			title = COALESCE(NULLIF(EXCLUDED.title, ''), groups.title),
			username = COALESCE(NULLIF(EXCLUDED.username, ''), groups.username)
	`)
	_, err := tx.ExecContext(ctx, sb.String(), args...)
	return err
}

// bulkUpsertUsers is bulkUpsertGroups' counterpart for the users table —
// same column list and ON CONFLICT/COALESCE(NULLIF(...)) semantics as
// UpsertUser/upsertGroupMemberRow's own single-row users statement above.
func bulkUpsertUsers(ctx context.Context, tx *sql.Tx, order []int64, latest map[int64]GroupMemberSighting) error {
	if len(order) == 0 {
		return nil
	}
	var sb strings.Builder
	sb.WriteString("INSERT INTO users (id, username, first_name, last_name, is_bot) VALUES ")
	args := make([]any, 0, len(order)*5)
	for i, userID := range order {
		sight := latest[userID]
		if i > 0 {
			sb.WriteString(",")
		}
		n := i * 5
		fmt.Fprintf(&sb, "($%d,$%d,$%d,$%d,$%d)", n+1, n+2, n+3, n+4, n+5)
		args = append(args, sight.UserID, sight.Username, sight.FirstName, sight.LastName, sight.IsBot)
	}
	sb.WriteString(`
		ON CONFLICT (id) DO UPDATE SET
			username = COALESCE(NULLIF(EXCLUDED.username, ''), users.username),
			first_name = COALESCE(NULLIF(EXCLUDED.first_name, ''), users.first_name),
			last_name = COALESCE(NULLIF(EXCLUDED.last_name, ''), users.last_name),
			is_bot = EXCLUDED.is_bot,
			updated_at = NOW()
	`)
	_, err := tx.ExecContext(ctx, sb.String(), args...)
	return err
}

// bulkUpsertGroupMembers is bulkUpsertGroups' counterpart for the
// group_members table — same ON CONFLICT semantics as
// UpsertGroupMember/upsertGroupMemberRow's own single-row group_members
// statement above.
func bulkUpsertGroupMembers(ctx context.Context, tx *sql.Tx, pairs []groupUserKey) error {
	if len(pairs) == 0 {
		return nil
	}
	var sb strings.Builder
	sb.WriteString("INSERT INTO group_members (group_id, user_id) VALUES ")
	args := make([]any, 0, len(pairs)*2)
	for i, k := range pairs {
		if i > 0 {
			sb.WriteString(",")
		}
		n := i * 2
		fmt.Fprintf(&sb, "($%d,$%d)", n+1, n+2)
		args = append(args, k.groupID, k.userID)
	}
	sb.WriteString(` ON CONFLICT (group_id, user_id) DO UPDATE SET last_seen = now()`)
	_, err := tx.ExecContext(ctx, sb.String(), args...)
	return err
}

// upsertGroupMemberBatchPerRow is the original SAVEPOINT-per-row
// implementation (unchanged in behavior — see git history for
// UpsertGroupMemberBatchMulti before this fallback was introduced), now
// used only as the fallback path when upsertGroupMemberBatchBulk above
// fails. All N rows run inside a single *sql.Tx, but each row gets its own
// SAVEPOINT: a row that fails (e.g. it times out waiting for a lock — see
// GroupMemberBatchLockTimeout above) is rolled back to its own SAVEPOINT
// and marked failed in the returned slice; every other row's SAVEPOINT is
// released and stays part of the same transaction, committed together by
// the single COMMIT at the end. This is the property the bulk multi-row
// path above does not have: one bad row inside a multi-row VALUES list
// aborts that whole statement, which is exactly why a bulk failure falls
// all the way back here instead of trying to salvage anything from the
// failed bulk attempt.
func (s *Store) upsertGroupMemberBatchPerRow(ctx context.Context, sightings []GroupMemberSighting) ([]bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback() // no-op once Commit has succeeded below

	// SET LOCAL only applies for the lifetime of this transaction — see
	// GroupMemberBatchLockTimeout's own doc comment for why this exists.
	// Formatted directly (not a placeholder) because SET LOCAL does not
	// accept bind parameters in Postgres; the value is our own duration,
	// never user input, so this carries no injection risk.
	lockTimeoutSQL := fmt.Sprintf("SET LOCAL lock_timeout = '%dms'", GroupMemberBatchLockTimeout.Milliseconds())
	if _, err := tx.ExecContext(ctx, lockTimeoutSQL); err != nil {
		return nil, fmt.Errorf("set lock_timeout: %w", err)
	}

	succeeded := make([]bool, len(sightings))
	for i, sight := range sightings {
		savepoint := fmt.Sprintf("gm_batch_%d", i)
		if _, err := tx.ExecContext(ctx, "SAVEPOINT "+savepoint); err != nil {
			// Can't even open a savepoint — the transaction itself is in a
			// bad state (e.g. connection dropped mid-batch). Fatal for the
			// whole batch, not just this row: return an error so the
			// caller Naks everything, same as a BeginTx failure above.
			return nil, fmt.Errorf("savepoint %s: %w", savepoint, err)
		}

		if rowErr := upsertGroupMemberRow(ctx, tx, sight); rowErr != nil {
			s.log.Warn("group member batch: row failed, rolling back to its savepoint",
				logger.Error(rowErr),
				logger.Int64("group_id", sight.GroupID),
				logger.Int64("user_id", sight.UserID),
			)
			if _, rbErr := tx.ExecContext(ctx, "ROLLBACK TO SAVEPOINT "+savepoint); rbErr != nil {
				// Rolling back a savepoint should never itself fail; if it
				// does, the transaction is unrecoverable — fail the whole
				// batch rather than risk committing a corrupted tx.
				return nil, fmt.Errorf("rollback to savepoint %s after row error (%w): %w", savepoint, rowErr, rbErr)
			}
			succeeded[i] = false
			continue
		}

		if _, err := tx.ExecContext(ctx, "RELEASE SAVEPOINT "+savepoint); err != nil {
			return nil, fmt.Errorf("release savepoint %s: %w", savepoint, err)
		}
		succeeded[i] = true
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit: %w", err)
	}
	return succeeded, nil
}

// GetGroupsForUser returns every group userID has ever been seen active in
// — /finduser's primary signal (services/command-handler/cmdhandler/
// finduser.go).
func (s *Store) GetGroupsForUser(ctx context.Context, userID int64) ([]int64, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT group_id FROM group_members WHERE user_id = $1`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// GetGroupMembers returns every user known to be in groupID, most recently
// seen first — for a future per-group "who do we know about" feature
// (e.g. tagging every known member); not consumed anywhere yet.
func (s *Store) GetGroupMembers(ctx context.Context, groupID int64, limit int) ([]int64, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT user_id FROM group_members WHERE group_id = $1 ORDER BY last_seen DESC LIMIT $2
	`, groupID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// CountGroupMembers is a cheap count for a future لیست‌ها-style stats line,
// without materializing the full member list.
func (s *Store) CountGroupMembers(ctx context.Context, groupID int64) (int64, error) {
	var count int64
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM group_members WHERE group_id = $1`, groupID).Scan(&count)
	return count, err
}

// CountGroups returns the total number of groups this bot has ever known
// about (rows in the "groups" table — same table groupsettings/handler
// code already writes to on /setup). Backs superpanel's dashboard "تعداد
// گروه‌ها" tile (spec/02-GLOBAL-ADMIN-PANEL.md) — a plain COUNT(*), same
// convention as CountGroupMembers above.
func (s *Store) CountGroups(ctx context.Context) (int64, error) {
	var count int64
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM groups`).Scan(&count)
	return count, err
}

// CountUsers returns the total number of distinct Telegram users this bot
// has ever recorded (rows in the "users" table). Backs superpanel's
// dashboard "تعداد کاربران" tile.
func (s *Store) CountUsers(ctx context.Context) (int64, error) {
	var count int64
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM users`).Scan(&count)
	return count, err
}

// CountGroupMembersTotal returns the fleet-wide row count of group_members
// — every (group, user) pair the bot has ever seen active, across every
// group. Backs superpanel's dashboard "total members" health-snapshot line
// (2026-08-25 task): reuses the existing group_members registry (see this
// file's CountGroupMembers, the per-group version already used by لیست‌ها)
// rather than inventing a new cross-table aggregate — plain COUNT(*), same
// convention as CountGroups/CountUsers above. Note this counts distinct
// (group, user) sightings, not a live Telegram member count, so it
// undercounts members who were never active since this table started being
// written (see db/migrations/010_group_members.sql's own doc comment).
func (s *Store) CountGroupMembersTotal(ctx context.Context) (int64, error) {
	var count int64
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM group_members`).Scan(&count)
	return count, err
}

// CountActiveBots returns how many rows in "bots" (see UpsertBotRegistry
// below) are currently marked is_active — the closest real, already-stored
// signal for superpanel's dashboard "bot health" tile, without inventing a
// new Prometheus metric for it.
func (s *Store) CountActiveBots(ctx context.Context) (int64, error) {
	var count int64
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM bots WHERE is_active`).Scan(&count)
	return count, err
}

// ── Bot registry (V2 multi-bot gateway) ───────────────────────────────────────

// UpsertBotRegistry records/updates a managed bot's identity and ingestion mode.
// id is the Telegram numeric bot id (resolved via getMe before calling this),
// label is the logical name ('bot1'..'bot10'). token_hash is sha256(token) —
// the plaintext token itself is never persisted.
func (s *Store) UpsertBotRegistry(ctx context.Context, id int64, label, username, tokenHash, mode, webhookPath string) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO bots (id, label, username, token_hash, mode, webhook_path, is_active)
		VALUES ($1, $2, $3, $4, $5, $6, true)
		ON CONFLICT (id) DO UPDATE SET
			label = EXCLUDED.label, username = EXCLUDED.username,
			token_hash = EXCLUDED.token_hash, mode = EXCLUDED.mode,
			webhook_path = EXCLUDED.webhook_path, is_active = true
	`, id, label, username, tokenHash, mode, webhookPath)
	return err
}

// UserbotPresentInGroup reports whether any bots row with mode='userbot'
// (services/userbot-pool's real MTProto accounts, distinct from the Bot-API
// bots the rest of this table otherwise holds) has recorded membership of
// groupID via RecordGroupMembership. Used by action-worker's /ping handler
// (2026-08-31 explicit user request: "اگه userbot داخل اون گروه هم بود
// باید مثل همون جواب api bot بیاد جواب بده" — if the userbot is also in
// that group, it should reply too, the same way the Bot-API bot's reply
// does) to decide whether to also relay the ping result through the
// userbot. Answers only presence, not which account — every caller today
// assumes the single "default" services/userbot-pool slot, same as
// cmdhandler/purge.go's own userbotPurgeSlot constant; nothing yet persists
// a bot_id → slot mapping for when a second account exists.
func (s *Store) UserbotPresentInGroup(ctx context.Context, groupID int64) (bool, error) {
	var found bool
	err := s.db.QueryRowContext(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM bot_group_permissions p
			JOIN bots b ON b.id = p.bot_id
			WHERE b.mode = 'userbot' AND p.group_id = $1
		)
	`, groupID).Scan(&found)
	return found, err
}

// GetBotUsername returns a bots row's recorded @username (found=false if
// the row doesn't exist, or exists with no username on file). Used by
// services/userbot-pool to resolve which real Telegram user to add to a
// group it just joined (2026-08-31, adding the fleet's own Bot-API bot to
// the support group every userbot account now always joins) — a userbot's
// real MTProto session can add any resolvable @username to a channel it's
// in, something no Bot-API call can ever do for itself.
func (s *Store) GetBotUsername(ctx context.Context, botID int64) (username string, found bool, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT username FROM bots WHERE id = $1`, botID).Scan(&username)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return username, username != "", nil
}

// TouchBotSeen updates last_seen_at for a bot label — called by the gateway
// whenever it successfully processes an update from that bot.
func (s *Store) TouchBotSeen(ctx context.Context, label string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE bots SET last_seen_at = NOW() WHERE label = $1`, label)
	return err
}

// IsKnownBot reports whether id belongs to one of our own configured bots
// (the `bots` table gateway populates via UpsertBotRegistry at startup for
// every BOT_TOKEN_<LABEL> it manages) — not a third-party bot.
//
// Found 2026-08-19 on a real deployment: a bot removed and re-added to a
// group (e.g. after a database reset wiped its per-group registration)
// generates both the expected my_chat_member "bot_added" update AND a
// regular new_chat_members message entry for itself (Telegram sends both
// when a human adds a bot visibly in-chat) — the latter routes through
// events-manager's handleBotJoinedByMember exactly like a THIRD-PARTY
// bot joining would, and with BOT_WHITELIST_IDS empty (its own ID was
// never in there — that env var is for other trusted bots, not self),
// the bot ended up banning itself via its own "قفل ورود ربات" (unknown
// bot) protection. This lets that check recognize "this bot ID is one of
// mine" without requiring an operator to manually whitelist their own
// bot's ID.
func (s *Store) IsKnownBot(ctx context.Context, id int64) (bool, error) {
	var exists bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM bots WHERE id = $1)`, id).Scan(&exists)
	return exists, err
}

// GetAllGroupIDs returns all active group IDs managed by the bot.
// Used by global ban to fan out across all groups.
// GetAuditGroupsForUser returns every group where an admin action has ever
// been taken against targetID (audit_log.target_id, already indexed —
// db/migrations/001_initial_schema.sql) — one of /finduser's three signals
// for "which groups is this user relevant to" (see
// services/command-handler/cmdhandler/finduser.go), alongside live
// getChatMember membership and groupsettings.GroupsForAdmin.
func (s *Store) GetAuditGroupsForUser(ctx context.Context, targetID int64) ([]int64, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT group_id FROM audit_log WHERE target_id = $1`, targetID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (s *Store) GetAllGroupIDs(ctx context.Context) ([]int64, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM groups`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// WarnedUser is one row of a group's "who currently has warnings" list.
type WarnedUser struct {
	UserID int64
	Count  int64
	Latest time.Time
}

// CountWarnedUsers is a cheap count of ListWarnedUsers' same rolling
// 30-day window — /panel's «لیست‌ها» stats header (2026-08-29) and
// «تنظیمات پیشرفته»'s live status summary both need the real distinct-user
// total, not a listedUsersLimit-capped row count.
func (s *Store) CountWarnedUsers(ctx context.Context, groupID int64) (int64, error) {
	var count int64
	err := s.db.QueryRowContext(ctx, `
		SELECT COUNT(DISTINCT user_id) FROM warns
		WHERE group_id = $1 AND created_at > NOW() - INTERVAL '30 days'
	`, groupID).Scan(&count)
	return count, err
}

// ListWarnedUsers returns everyone in a group who holds at least one warning
// inside the same rolling 30-day window warn_count() uses, most-warned
// first.
//
// Added 2026-08-22 for /panel's لیست‌ها. Every other list in that menu had a
// query behind it already; warnings only had the per-user ListWarns, which
// answers "what did this person do" rather than "who is in trouble here" —
// the question an admin opening a list is actually asking.
func (s *Store) ListWarnedUsers(ctx context.Context, groupID int64, limit int) ([]WarnedUser, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT user_id, COUNT(*) AS warn_count, MAX(created_at) AS latest
		FROM warns
		WHERE group_id = $1 AND created_at > NOW() - INTERVAL '30 days'
		GROUP BY user_id
		ORDER BY warn_count DESC, latest DESC
		LIMIT $2
	`, groupID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []WarnedUser
	for rows.Next() {
		var w WarnedUser
		if err := rows.Scan(&w.UserID, &w.Count, &w.Latest); err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}
