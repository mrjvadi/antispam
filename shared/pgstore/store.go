package pgstore

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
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
