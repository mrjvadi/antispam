package pgstore

import (
	"context"
	"database/sql"
	"time"
)

// InviteLinkEntry is one invite_links row — backs /invitelinks, /newlink,
// /revokelink, /linkstats (plan 008 §8.8). Name/ExpiresAt/MemberLimit/
// JoinRequest/Revoked are only meaningful for links this bot itself
// created via /newlink; a link only ever observed through a join (never
// created by us) leaves them at their zero value.
type InviteLinkEntry struct {
	ID          int64
	Link        string
	GroupID     int64
	CreatorID   int64
	JoinCount   int64
	Flagged     bool
	Name        string
	ExpiresAt   *time.Time
	MemberLimit *int
	JoinRequest bool
	Revoked     bool
	CreatedAt   time.Time
}

// RecordCreatedInviteLink upserts a link's full metadata right after
// Telegram's createChatInviteLink call confirms it — distinct from
// RecordInviteJoin, which only ever increments join_count for a link seen
// via a join event and never sets these richer fields.
func (s *Store) RecordCreatedInviteLink(ctx context.Context, link string, groupID, creatorID int64, name string, expiresAt *time.Time, memberLimit *int, joinRequest bool) error {
	if err := s.UpsertGroup(ctx, groupID, "", ""); err != nil {
		return err
	}
	if err := s.UpsertUser(ctx, creatorID, "", "", "", false); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO invite_links (link, group_id, creator_id, join_count, name, expires_at, member_limit, creates_join_request, updated_at)
		VALUES ($1, $2, $3, 0, $4, $5, $6, $7, now())
		ON CONFLICT (link) DO UPDATE SET
			name = EXCLUDED.name, expires_at = EXCLUDED.expires_at,
			member_limit = EXCLUDED.member_limit, creates_join_request = EXCLUDED.creates_join_request,
			updated_at = now()
	`, link, groupID, creatorID, nullString(name), expiresAt, memberLimit, joinRequest)
	return err
}

// ListInviteLinks returns a group's known links (created or observed via
// join), newest first, capped at limit.
func (s *Store) ListInviteLinks(ctx context.Context, groupID int64, limit int) ([]InviteLinkEntry, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, link, group_id, creator_id, join_count, flagged, COALESCE(name, ''), expires_at, member_limit, creates_join_request, revoked, created_at
		FROM invite_links
		WHERE group_id = $1
		ORDER BY created_at DESC
		LIMIT $2
	`, groupID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var entries []InviteLinkEntry
	for rows.Next() {
		var e InviteLinkEntry
		if err := rows.Scan(&e.ID, &e.Link, &e.GroupID, &e.CreatorID, &e.JoinCount, &e.Flagged, &e.Name, &e.ExpiresAt, &e.MemberLimit, &e.JoinRequest, &e.Revoked, &e.CreatedAt); err != nil {
			return nil, err
		}
		entries = append(entries, e)
	}
	return entries, rows.Err()
}

// GetInviteLinkByID looks up one link by its short numeric handle —
// /revokelink and /linkstats take this id rather than requiring an admin
// to paste the full Telegram URL.
func (s *Store) GetInviteLinkByID(ctx context.Context, groupID, id int64) (InviteLinkEntry, bool, error) {
	var e InviteLinkEntry
	err := s.db.QueryRowContext(ctx, `
		SELECT id, link, group_id, creator_id, join_count, flagged, COALESCE(name, ''), expires_at, member_limit, creates_join_request, revoked, created_at
		FROM invite_links
		WHERE group_id = $1 AND id = $2
	`, groupID, id).Scan(&e.ID, &e.Link, &e.GroupID, &e.CreatorID, &e.JoinCount, &e.Flagged, &e.Name, &e.ExpiresAt, &e.MemberLimit, &e.JoinRequest, &e.Revoked, &e.CreatedAt)
	if err == sql.ErrNoRows {
		return InviteLinkEntry{}, false, nil
	}
	return e, err == nil, err
}

// GetInviteLinkByLink looks up a link by its raw URL alone, with no group_id
// filter — unlike GetInviteLinkByID, the caller doesn't know the group yet;
// resolving which group a pasted link belongs to is the whole point (2026-
// 09-01, /jointolink self-healing: knowing the target group_id lets it check
// whether the userbot attempting to join is banned there and unban it,
// rather than only ever guessing at why a join failed). found=false for any
// link we never created/observed ourselves (e.g. a link belonging to a
// group we don't manage) — that's an expected, not exceptional, case.
func (s *Store) GetInviteLinkByLink(ctx context.Context, link string) (InviteLinkEntry, bool, error) {
	var e InviteLinkEntry
	err := s.db.QueryRowContext(ctx, `
		SELECT id, link, group_id, creator_id, join_count, flagged, COALESCE(name, ''), expires_at, member_limit, creates_join_request, revoked, created_at
		FROM invite_links
		WHERE link = $1
	`, link).Scan(&e.ID, &e.Link, &e.GroupID, &e.CreatorID, &e.JoinCount, &e.Flagged, &e.Name, &e.ExpiresAt, &e.MemberLimit, &e.JoinRequest, &e.Revoked, &e.CreatedAt)
	if err == sql.ErrNoRows {
		return InviteLinkEntry{}, false, nil
	}
	return e, err == nil, err
}

// MarkInviteLinkRevoked records that a link was revoked (the Telegram-side
// revokeChatInviteLink call is the caller's responsibility — this only
// updates our own bookkeeping so /invitelinks and /linkstats reflect it).
func (s *Store) MarkInviteLinkRevoked(ctx context.Context, groupID, id int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE invite_links SET revoked = TRUE, updated_at = now() WHERE group_id = $1 AND id = $2`, groupID, id)
	return err
}
