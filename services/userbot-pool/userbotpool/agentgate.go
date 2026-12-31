package userbotpool

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/gotd/td/tg"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
	"github.com/mrjvadi/antispamV2/shared/userbotagent"
)

// agentgate.go is the final immunity gate for this account's punitive
// agent ops — delete_messages and purge_user — plus the read-only
// message_authors op purge author resolution depends on
// (fix-INSPECTOR.md P0-1, LAW-ANTISPAM-DETECT-01 / USERBOT-03 /
// DRYRUN-01). Before this file, any caller on the bus could delete any
// message of any author (VIP, exempt, admin, creator) in any chat this
// account could reach, with no caller identity, no chat allowlist and
// no structured audit — the one ungated execution path left in the
// system. Now every such op passes, in order:
//
//  1. Caller identity: the envelope Identity (shared/userbotagent) must
//     name a caller on the closed per-op allowlist below, with a reason
//     and a decision id; manual callers must also name the human actor.
//     No identity or an unlisted caller is a recorded refusal and
//     deletes nothing.
//  2. Chat allowlist: this account must be registered as a member of
//     the chat with delete rights (bot_group_permissions, written on
//     join) — an op naming a chat outside that registry is refused.
//  3. Dry-run / unknown: a group in dry-run, or whose settings snapshot
//     cannot be read or is degraded, refuses — unknown is never
//     "not immune" and never "not dry-run".
//  4. Per-author immunity: delete_messages resolves every message's
//     author itself over MTProto (the caller supplies ids only, never
//     authors it could lie about) and holds back every message whose
//     author is immune (VIP/exempt/admin/creator/anonymous-admin, the
//     shared three-state decision plus a live participant-standing
//     supplement for a creator/admin missing from the snapshot) or
//     whose author/immunity is unknown. purge_user refuses outright
//     when its target is immune or unknown.
//  5. Audit before delete: a structured audit row (producer, actor,
//     decision, reason, counts) is written before any deletion and its
//     failure blocks the delete; a second row records the outcome.
//     Refusals are audited too.
//
// Identity is a recorded claim inside the trusted bus, not a
// cryptographic credential — it closes accidental/unnamed misuse and
// makes every deletion attributable; authenticating bus callers remains
// the NATS deployment's job (reported as a boundary, not silently
// claimed solved here).

// gatedCaller is one allowlisted caller of a gated op. actorRequired
// marks a manual path that must name the human admin behind it; the
// named system scheduler is the one caller allowed actor 0.
type gatedCaller struct {
	actorRequired bool
}

// gatedOpCallers is the closed caller allowlist per gated op. A caller
// not listed here — including an empty identity — is refused. Adding a
// caller is a deliberate, reviewed change to this table, never a
// substring or prefix claim.
var gatedOpCallers = map[string]map[string]gatedCaller{
	"delete_messages": {
		"command-handler/purge":   {actorRequired: true},
		"scheduler/group-cleanup": {},
		// The live simulator's own cleanup of messages it sent into its
		// authorized test group (LAW-ANTISPAM-USERBOT-05); still gated
		// per-author like every other caller.
		"userbot-pool/simulate": {},
	},
	"purge_user": {
		"command-handler/delete": {actorRequired: true},
	},
	"message_authors": {
		"command-handler/purge": {actorRequired: true},
	},
}

// agentGateDeps is the gate's injectable surface: production defaults
// read the real stores and MTProto client (agentGateDepsFor), tests
// substitute fakes so the VIP/admin/creator cases run directly against
// dispatchAgentOp with no live Telegram, Postgres or Mongo.
type agentGateDeps struct {
	// chatAllowed reports whether this account is registered in chatID
	// (and, when requireDelete, with delete rights).
	chatAllowed func(ctx context.Context, chatID int64, requireDelete bool) (bool, error)
	// dryRun reports the group's dry-run state; an unreadable or
	// degraded snapshot is an error (unknown), never false.
	dryRun func(ctx context.Context, chatID int64) (bool, error)
	// immunity is the shared three-state decision for one author.
	immunity func(ctx context.Context, chatID, userID int64) (groupsettings.ImmunityResult, error)
	// standing is the live participant supplement (creator/admin/...).
	standing func(ctx context.Context, chatID, userID int64) (string, error)
	// authors resolves message id -> author id; absence means unknown.
	authors func(ctx context.Context, chatID int64, ids []int) (map[int]int64, error)
	// deleteMessages executes the already-filtered delete.
	deleteMessages func(ctx context.Context, chatID int64, ids []int) (int, error)
	// searchUserMessages finds a purge_user target's message ids.
	searchUserMessages func(ctx context.Context, chatID, userID int64, limit int) ([]int, error)
	// audit writes one structured audit row.
	audit func(ctx context.Context, entry pgstore.AuditEntry) error
}

// agentGateDepsFor builds the production deps, applying any test
// overrides from s.gate field by field.
func (s *Service) agentGateDepsFor(client *Client) agentGateDeps {
	resolve := func(ctx context.Context, chatID int64) (*tg.InputChannel, error) {
		return client.ResolveChannel(ctx, channelIDFromChatID(chatID))
	}
	deps := agentGateDeps{
		chatAllowed: func(ctx context.Context, chatID int64, requireDelete bool) (bool, error) {
			if s.pg == nil {
				return false, fmt.Errorf("chat allowlist store unavailable")
			}
			perms, err := s.pg.GetBotGroupPermissions(ctx, chatID)
			if err != nil {
				return false, err
			}
			for _, p := range perms {
				if p.BotID != client.SelfID() {
					continue
				}
				return !requireDelete || p.CanDelete, nil
			}
			return false, nil
		},
		dryRun: func(ctx context.Context, chatID int64) (bool, error) {
			if s.settings == nil {
				return false, fmt.Errorf("settings store unavailable")
			}
			snap, err := s.settings.Get(ctx, chatID)
			if err != nil {
				return false, err
			}
			if snap == nil || snap.Degraded || snap.GroupID != chatID {
				return false, fmt.Errorf("settings snapshot degraded or mismatched")
			}
			return snap.Settings.DryRunEnabled, nil
		},
		immunity: func(ctx context.Context, chatID, userID int64) (groupsettings.ImmunityResult, error) {
			if s.settings == nil {
				return groupsettings.ImmunityResult{State: groupsettings.ImmunityUnknown, Reason: groupsettings.ImmunityReasonUnknown},
					fmt.Errorf("settings store unavailable")
			}
			return s.settings.CheckImmunity(ctx, chatID, userID)
		},
		standing: func(ctx context.Context, chatID, userID int64) (string, error) {
			ref, err := resolve(ctx, chatID)
			if err != nil {
				return "", err
			}
			return client.ParticipantStanding(ctx, ref, userID)
		},
		authors: func(ctx context.Context, chatID int64, ids []int) (map[int]int64, error) {
			ref, err := resolve(ctx, chatID)
			if err != nil {
				return nil, err
			}
			return client.MessageAuthors(ctx, ref, chatID, ids)
		},
		deleteMessages: func(ctx context.Context, chatID int64, ids []int) (int, error) {
			ref, err := resolve(ctx, chatID)
			if err != nil {
				return 0, err
			}
			return client.DeleteMessages(ctx, ref, ids)
		},
		searchUserMessages: func(ctx context.Context, chatID, userID int64, limit int) ([]int, error) {
			ref, err := resolve(ctx, chatID)
			if err != nil {
				return nil, err
			}
			return client.SearchUserMessageIDs(ctx, ref, userID, limit)
		},
		audit: func(ctx context.Context, entry pgstore.AuditEntry) error {
			if s.pg == nil {
				return fmt.Errorf("audit store unavailable")
			}
			return s.pg.WriteAuditLog(ctx, entry)
		},
	}
	if s.gate != nil {
		if s.gate.chatAllowed != nil {
			deps.chatAllowed = s.gate.chatAllowed
		}
		if s.gate.dryRun != nil {
			deps.dryRun = s.gate.dryRun
		}
		if s.gate.immunity != nil {
			deps.immunity = s.gate.immunity
		}
		if s.gate.standing != nil {
			deps.standing = s.gate.standing
		}
		if s.gate.authors != nil {
			deps.authors = s.gate.authors
		}
		if s.gate.deleteMessages != nil {
			deps.deleteMessages = s.gate.deleteMessages
		}
		if s.gate.searchUserMessages != nil {
			deps.searchUserMessages = s.gate.searchUserMessages
		}
		if s.gate.audit != nil {
			deps.audit = s.gate.audit
		}
	}
	return deps
}

// validateGatedIdentity checks the envelope identity against the
// closed allowlist for op. It returns a refusal outcome code, or ""
// when the identity may proceed.
func validateGatedIdentity(op string, id userbotagent.Identity) string {
	callers, gated := gatedOpCallers[op]
	if !gated {
		return "refused_unknown_op"
	}
	caller, ok := callers[strings.TrimSpace(id.Caller)]
	if !ok {
		return "refused_caller_not_allowlisted"
	}
	if strings.TrimSpace(id.Reason) == "" || strings.TrimSpace(id.DecisionID) == "" {
		return "refused_identity_incomplete"
	}
	if caller.actorRequired && id.ActorID == 0 {
		return "refused_actor_required"
	}
	return ""
}

// agentAudit writes one structured audit row for a gated op. Metadata
// always carries producer/decision/actor/outcome so a refusal or a
// deletion is attributable without guessing from the op name.
func (s *Service) agentAudit(ctx context.Context, deps agentGateDeps, req userbotagent.Request, chatID, targetID int64, outcome string, extra map[string]any) error {
	meta := map[string]any{
		"producer":    req.Identity.Caller,
		"decision_id": req.Identity.DecisionID,
		"actor_id":    req.Identity.ActorID,
		"outcome":     outcome,
		"op":          req.Op,
	}
	for k, v := range extra {
		meta[k] = v
	}
	reason := req.Identity.Reason
	if reason == "" {
		reason = outcome
	}
	return deps.audit(ctx, pgstore.AuditEntry{
		GroupID:  chatID,
		TargetID: targetID,
		ActorID:  req.Identity.ActorID,
		Action:   "userbot_" + req.Op,
		Reason:   reason,
		Metadata: meta,
	})
}

// refuseGatedOp records a refusal (audit + structured log) and returns
// the error response. The refusal stands even if its audit write fails
// — failing closed is the safe side — but that failure is logged
// loudly, never swallowed.
func (s *Service) refuseGatedOp(ctx context.Context, deps agentGateDeps, req userbotagent.Request, chatID, targetID int64, outcome string, extra map[string]any) userbotagent.Response {
	if err := s.agentAudit(ctx, deps, req, chatID, targetID, outcome, extra); err != nil && s.log != nil {
		s.log.Error("userbot-pool agent: audit write failed for refused gated op",
			logger.Error(err), logger.String("op", req.Op), logger.String("outcome", outcome),
			logger.Int64("chat_id", chatID))
	}
	if s.log != nil {
		s.log.Warn("userbot-pool agent: gated op refused",
			logger.String("op", req.Op), logger.String("outcome", outcome),
			logger.String("caller", req.Identity.Caller),
			logger.Int64("actor_id", req.Identity.ActorID),
			logger.String("decision_id", req.Identity.DecisionID),
			logger.Int64("chat_id", chatID), logger.Int64("target_id", targetID))
	}
	return errResponse(fmt.Sprintf("op %q refused: %s", req.Op, outcome))
}

// gatedPrecheck runs identity, chat-allowlist and (for punitive ops)
// dry-run checks. It returns a refusal response, or nil to proceed.
func (s *Service) gatedPrecheck(ctx context.Context, deps agentGateDeps, req userbotagent.Request, chatID, targetID int64, punitive bool) *userbotagent.Response {
	if outcome := validateGatedIdentity(req.Op, req.Identity); outcome != "" {
		resp := s.refuseGatedOp(ctx, deps, req, chatID, targetID, outcome, nil)
		return &resp
	}
	allowed, err := deps.chatAllowed(ctx, chatID, punitive)
	if err != nil || !allowed {
		extra := map[string]any{}
		if err != nil {
			extra["error"] = err.Error()
		}
		resp := s.refuseGatedOp(ctx, deps, req, chatID, targetID, "refused_chat_not_allowlisted", extra)
		return &resp
	}
	if punitive {
		dry, err := deps.dryRun(ctx, chatID)
		if err != nil {
			resp := s.refuseGatedOp(ctx, deps, req, chatID, targetID, "refused_immunity_unknown",
				map[string]any{"error": err.Error()})
			return &resp
		}
		if dry {
			resp := s.refuseGatedOp(ctx, deps, req, chatID, targetID, "refused_dry_run", nil)
			return &resp
		}
	}
	return nil
}

// authorImmune decides one author's immunity: the shared three-state
// decision first, then — only when it says not-immune — the live
// participant supplement, because the snapshot's admin list is
// event-driven and creator-blind. Unknown at either layer is unknown:
// the author's messages are held, never deleted on a guess.
func authorImmune(ctx context.Context, deps agentGateDeps, chatID, authorID int64) (immune bool, kind string, unknown bool) {
	res, err := deps.immunity(ctx, chatID, authorID)
	if err != nil || res.State == groupsettings.ImmunityUnknown {
		return false, groupsettings.ImmunityReasonUnknown, true
	}
	if res.State == groupsettings.ImmunityImmune {
		return true, res.Reason, false
	}
	standing, err := deps.standing(ctx, chatID, authorID)
	if err != nil {
		return false, groupsettings.ImmunityReasonUnknown, true
	}
	switch standing {
	case "creator":
		return true, groupsettings.ImmunityReasonCreator, false
	case "administrator":
		return true, groupsettings.ImmunityReasonAdmin, false
	case "member", "left", "kicked", "not_participant":
		return false, groupsettings.ImmunityReasonNotImmune, false
	default:
		return false, groupsettings.ImmunityReasonUnknown, true
	}
}

// gatedDeleteMessages is delete_messages behind the final gate: authors
// resolved here, immune/unknown-author messages held back, audit
// written before the delete and blocking it on failure.
func (s *Service) gatedDeleteMessages(ctx context.Context, client *Client, req userbotagent.Request) userbotagent.Response {
	var p struct {
		ChatID     int64 `json:"chat_id"`
		MessageIDs []int `json:"message_ids"`
	}
	if err := json.Unmarshal(req.Payload, &p); err != nil || p.ChatID == 0 || len(p.MessageIDs) == 0 {
		return errResponse(`invalid payload: need {"chat_id": ..., "message_ids": [...]}`)
	}
	deps := s.agentGateDepsFor(client)
	if refusal := s.gatedPrecheck(ctx, deps, req, p.ChatID, 0, true); refusal != nil {
		return *refusal
	}

	authors, err := deps.authors(ctx, p.ChatID, p.MessageIDs)
	if err != nil {
		return s.refuseGatedOp(ctx, deps, req, p.ChatID, 0, "refused_author_resolution_failed",
			map[string]any{"error": err.Error(), "requested": len(p.MessageIDs)})
	}

	verdicts := map[int64]string{} // author -> held kind, "" = may delete
	heldKinds := map[string]int{}
	var toDelete []int
	held := 0
	for _, id := range p.MessageIDs {
		authorID, known := authors[id]
		if !known || authorID == 0 {
			held++
			heldKinds["author_unknown"]++
			continue
		}
		kind, seen := verdicts[authorID]
		if !seen {
			immune, k, unknown := authorImmune(ctx, deps, p.ChatID, authorID)
			if immune || unknown {
				kind = k
			}
			verdicts[authorID] = kind
		}
		if kind != "" {
			held++
			heldKinds[kind]++
			continue
		}
		toDelete = append(toDelete, id)
	}

	// Audit BEFORE any deletion; its failure blocks the delete.
	if err := s.agentAudit(ctx, deps, req, p.ChatID, 0, "started", map[string]any{
		"requested": len(p.MessageIDs), "to_delete": len(toDelete),
		"held_back": held, "held_kinds": heldKinds,
	}); err != nil {
		if s.log != nil {
			s.log.Error("userbot-pool agent: pre-delete audit failed — delete blocked",
				logger.Error(err), logger.Int64("chat_id", p.ChatID))
		}
		return errResponse("op \"delete_messages\" refused: audit_unavailable")
	}

	deleted := 0
	if len(toDelete) > 0 {
		var derr error
		deleted, derr = deps.deleteMessages(ctx, p.ChatID, toDelete)
		if derr != nil {
			_ = s.agentAudit(ctx, deps, req, p.ChatID, 0, "failed", map[string]any{
				"requested": len(p.MessageIDs), "held_back": held, "error": derr.Error(),
			})
			return errResponse(derr.Error())
		}
	}
	if err := s.agentAudit(ctx, deps, req, p.ChatID, 0, "succeeded", map[string]any{
		"requested": len(p.MessageIDs), "deleted": deleted,
		"held_back": held, "held_kinds": heldKinds,
	}); err != nil && s.log != nil {
		s.log.Error("userbot-pool agent: outcome audit failed after delete",
			logger.Error(err), logger.Int64("chat_id", p.ChatID), logger.Int("deleted", deleted))
	}
	if s.log != nil {
		s.log.Info("userbot-pool agent: gated delete_messages done",
			logger.String("caller", req.Identity.Caller),
			logger.Int64("actor_id", req.Identity.ActorID),
			logger.String("decision_id", req.Identity.DecisionID),
			logger.Int64("chat_id", p.ChatID),
			logger.Int("requested", len(p.MessageIDs)),
			logger.Int("deleted", deleted), logger.Int("held_back", held))
	}
	return okResponse(map[string]any{
		"deleted": deleted, "held_back": held, "requested": len(p.MessageIDs),
	})
}

// gatedPurgeUser is purge_user behind the final gate: an immune or
// unknown-immunity target refuses outright with zero deletions.
func (s *Service) gatedPurgeUser(ctx context.Context, client *Client, req userbotagent.Request) userbotagent.Response {
	var p struct {
		ChatID int64 `json:"chat_id"`
		UserID int64 `json:"user_id"`
		Limit  int   `json:"limit"`
	}
	if err := json.Unmarshal(req.Payload, &p); err != nil || p.ChatID == 0 || p.UserID == 0 || p.Limit <= 0 {
		return errResponse(`invalid payload: need {"chat_id": ..., "user_id": ..., "limit": ...}`)
	}
	deps := s.agentGateDepsFor(client)
	if refusal := s.gatedPrecheck(ctx, deps, req, p.ChatID, p.UserID, true); refusal != nil {
		return *refusal
	}
	immune, kind, unknown := authorImmune(ctx, deps, p.ChatID, p.UserID)
	if unknown {
		return s.refuseGatedOp(ctx, deps, req, p.ChatID, p.UserID, "refused_immunity_unknown", nil)
	}
	if immune {
		return s.refuseGatedOp(ctx, deps, req, p.ChatID, p.UserID, "refused_immune",
			map[string]any{"immunity_kind": kind})
	}

	ids, err := deps.searchUserMessages(ctx, p.ChatID, p.UserID, p.Limit)
	if err != nil {
		return s.refuseGatedOp(ctx, deps, req, p.ChatID, p.UserID, "failed",
			map[string]any{"error": err.Error()})
	}
	if err := s.agentAudit(ctx, deps, req, p.ChatID, p.UserID, "started", map[string]any{
		"requested": p.Limit, "to_delete": len(ids),
	}); err != nil {
		if s.log != nil {
			s.log.Error("userbot-pool agent: pre-delete audit failed — purge blocked",
				logger.Error(err), logger.Int64("chat_id", p.ChatID))
		}
		return errResponse("op \"purge_user\" refused: audit_unavailable")
	}
	deleted := 0
	if len(ids) > 0 {
		var derr error
		deleted, derr = deps.deleteMessages(ctx, p.ChatID, ids)
		if derr != nil {
			_ = s.agentAudit(ctx, deps, req, p.ChatID, p.UserID, "failed", map[string]any{
				"requested": p.Limit, "error": derr.Error(),
			})
			return errResponse(derr.Error())
		}
	}
	if err := s.agentAudit(ctx, deps, req, p.ChatID, p.UserID, "succeeded", map[string]any{
		"requested": p.Limit, "deleted": deleted,
	}); err != nil && s.log != nil {
		s.log.Error("userbot-pool agent: outcome audit failed after purge",
			logger.Error(err), logger.Int64("chat_id", p.ChatID), logger.Int("deleted", deleted))
	}
	return okResponse(map[string]any{"deleted": deleted, "held_back": 0, "requested": p.Limit})
}

// gatedMessageAuthors is the read-only author-resolution op behind the
// same identity + chat-allowlist gate (no dry-run block: reading
// authors punishes nobody, and purge needs it to decide). It exists so
// command-handler's purge can filter every immune author in a range
// before publishing per-author requests to action-worker's final gate,
// instead of holding back only the reply anchor.
func (s *Service) gatedMessageAuthors(ctx context.Context, client *Client, req userbotagent.Request) userbotagent.Response {
	var p struct {
		ChatID     int64 `json:"chat_id"`
		MessageIDs []int `json:"message_ids"`
	}
	if err := json.Unmarshal(req.Payload, &p); err != nil || p.ChatID == 0 || len(p.MessageIDs) == 0 {
		return errResponse(`invalid payload: need {"chat_id": ..., "message_ids": [...]}`)
	}
	deps := s.agentGateDepsFor(client)
	if refusal := s.gatedPrecheck(ctx, deps, req, p.ChatID, 0, false); refusal != nil {
		return *refusal
	}
	authors, err := deps.authors(ctx, p.ChatID, p.MessageIDs)
	if err != nil {
		return s.refuseGatedOp(ctx, deps, req, p.ChatID, 0, "failed",
			map[string]any{"error": err.Error(), "requested": len(p.MessageIDs)})
	}
	out := make(map[string]int64, len(authors))
	for id, authorID := range authors {
		out[fmt.Sprintf("%d", id)] = authorID
	}
	if err := s.agentAudit(ctx, deps, req, p.ChatID, 0, "succeeded", map[string]any{
		"requested": len(p.MessageIDs), "resolved": len(out),
	}); err != nil && s.log != nil {
		s.log.Error("userbot-pool agent: message_authors audit failed",
			logger.Error(err), logger.Int64("chat_id", p.ChatID))
	}
	return okResponse(map[string]any{"authors": out})
}
