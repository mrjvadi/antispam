// Package executor runs a validated command Definition end to end for the
// one shape Phase 0 needs: a "plain ActionType" command (ban's shape,
// exactly matching services/command-handler/cmdhandler/handler.go's own
// generic tail — resolveTarget -> isProtectedTarget -> build
// models.ActionRequest -> publish -> confirm -> audit). A registered Go
// step-function for bespoke commands (settitle, scheduledpost, ...) is a
// later-phase concern, not built here.
//
// Every real side effect (resolving a target, checking protected-target
// status, publishing, writing the audit log, rendering confirmation text)
// is injected via Deps rather than called directly, because the real
// implementations are methods on services/command-handler/cmdhandler's
// Handler, which this package must not import — services depend on
// shared, never the reverse (see resolver's own doc comment for the full
// explanation of this specific cycle). cmdhandler wires its own bound
// method values in at the call site (see
// services/command-handler/cmdhandler/commandengine.go), so every
// behavior below is backed by the exact same, already-tested code the old
// generic tail uses — this package only sequences the calls.
package executor

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/mrjvadi/antispamV2/shared/commandengine/parser"
	"github.com/mrjvadi/antispamV2/shared/commandengine/registry"
	"github.com/mrjvadi/antispamV2/shared/commandengine/resolver"
	"github.com/mrjvadi/antispamV2/shared/commands"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
	"github.com/mrjvadi/antispamV2/shared/safeobs"
)

// Deps are every side effect Execute needs, each one a bound method value
// (or equivalent) from the caller's own service layer. Every field is
// required for a real, non-test call; Execute fails closed (returns an
// error before doing anything user-visible) if a required field the
// current Definition actually needs is nil, rather than panicking.
type Deps struct {
	// ResolveTarget matches cmdhandler's (*Handler).resolveTarget exactly.
	ResolveTarget resolver.TargetFunc
	// IsProtectedTarget matches cmdhandler's (*Handler).isProtectedTarget.
	IsProtectedTarget func(ctx context.Context, groupID, actorID, targetID int64) (blocked, isCreator bool, err error)
	// IsImmune is the full shared immunity check (creator/admin/VIP/
	// exempt in the destination group, fix-COURT.md §1.2). When wired
	// it gates every punitive action this executor publishes —
	// ban/kick/mute/warn/delete/purge — regardless of whether the
	// command's YAML declares protected_targets, because a missing
	// declaration must not become a hole. kind names the protection
	// ("creator"/"admin"/"vip"/"exempt"); an error means immunity is
	// unknown and the action is refused (fail-closed).
	IsImmune func(ctx context.Context, groupID, targetID int64) (immune bool, kind string, err error)
	// IsDemoteProtected gates demote only: the creator is absolute and
	// a fellow admin may only be demoted by the creator. Demote is
	// step one of the court's two-step route (remove immunity, then
	// punish), so it must NOT use the full immunity check or it would
	// deadlock against admin immunity.
	IsDemoteProtected func(ctx context.Context, groupID, actorID, targetID int64) (blocked, isCreator bool, err error)
	// IsDryRun reads the destination group's current dry-run flag
	// (fix-COURT.md category 6): a manual punitive command (demote
	// included) must not execute in a dry-run group; it is refused with
	// a clear reply and a dry_run audit row. An error means the setting
	// is unknown and the action is refused (fail-closed). Production
	// (cmdhandler) always wires it; a nil value is a legacy/test caller
	// and action-worker's final dry-run gate remains the backstop.
	IsDryRun func(ctx context.Context, groupID int64) (bool, error)
	// IsFleetAccount matches pgstore.(*Store).IsFleetAccount — 2026-09-01
	// fix for a real gap found live ("وقتی ادمین نباشه یکی از userbot ها
	// botapi میتونه سکوت و همه چیز روش انجام بده"): handler.go's own
	// generic tail has carried an identical fleet-account guard since plan
	// 090, but every command already migrated to this declarative engine
	// (ban/kick/mute/warn — config/commands/moderation/*.yaml) runs
	// through Execute instead of ever reaching that tail, so none of them
	// had it. A userbot account is only ever safe from this BECAUSE
	// Telegram itself refuses to let a non-admin bot mute/ban/kick a
	// fellow admin — the instant a userbot hasn't been promoted yet (or
	// lost admin) in a given group, that natural protection is gone and
	// this check is the only thing left guarding it.
	IsFleetAccount func(ctx context.Context, targetID int64) (bool, error)
	// Publish is the real action-queue publish (h.pub.Publish) — errors
	// here are retryable (the caller decides whether to Nak).
	Publish func(ctx context.Context, subject string, req models.ActionRequest) error
	// PublishBestEffort is h.publishBestEffort — used for the two
	// fire-and-forget deletes (target message cleanup, command message
	// cleanup) and the protected-target denial reply, exactly matching
	// the old generic tail's own use of it.
	PublishBestEffort func(ctx context.Context, subject string, req models.ActionRequest)
	// ConfirmText is h.modActionConfirmText — deliberately reused rather
	// than re-derived from the Definition's own messages.success key, so
	// the two can never drift (see ban.yaml's own doc comment on this).
	ConfirmText func(ctx context.Context, event models.CommandEvent, action models.ActionType, targetID int64, duration int) string
	// WriteAuditLog is h.pg.WriteAuditLog.
	WriteAuditLog func(ctx context.Context, entry pgstore.AuditEntry) error
	// OnAuditError receives audit-write failures that must not be
	// swallowed but also must not undo a fail-closed refusal (the
	// refusal audit row). Production wires it to the service log.
	OnAuditError func(err error)
	// RecordEvidence is h.recordModerationEvidence — optional (nil-safe):
	// a command whose Definition has no protected_targets skips this
	// entirely, matching the old manualModerationActions gate.
	RecordEvidence func(ctx context.Context, groupID, targetID, adminID int64, action string)
	// Lang is h.langFor — used only for the protected-target denial
	// reply's locale text.
	Lang func(ctx context.Context, groupID int64) locale.Lang
	// ParseDuration is the existing, unmodified
	// cmdhandler.ParseDuration(args string) int — the actual seconds
	// value fed to the live moderation action. Deliberately NOT this
	// package's own parser.DurationSeconds — see parser's doc comment for
	// why byte-identical-to-today behavior requires reusing the old
	// function for the number that really reaches action-worker.
	ParseDuration func(args string) int
	// SplitArgsRemainder is cmdhandler's own splitCommandArgs, reduced to
	// the one thing Execute needs from it: given the raw args string for
	// a command with NO reply target (event.TargetID == 0, so the target
	// itself is a token somewhere inside args, exactly like resolveTarget
	// resolves it), return args with that target token removed.
	//
	// Found during manual review of a real admin example ("بن 2426443
	// بخاطر تبلیغات" — ban by bare numeric id, no reply, followed by a
	// reason): resolver.Resolve correctly extracts 2426443 as the target
	// via resolveTarget's own splitCommandArgs-backed logic, but Execute
	// was separately calling parser.Parse on the UNTOUCHED event.Args —
	// which has no idea a leading bare number was already claimed as the
	// target, and (matching parser's own documented "bare number is a
	// duration" rule) would misread 2426443 as a multi-year duration in
	// minutes instead of leaving duration empty and reason as "بخاطر
	// تبلیغات". This is exactly the class of bug commandargs.go's own doc
	// comment describes fixing once already (two independent parsers
	// disagreeing about which token is the target) — the fix here is the
	// same one: route both decisions through the single existing
	// splitCommandArgs, never let parser.Parse guess independently.
	//
	// Not needed (and not called) when event.TargetID != 0 — a reply
	// target never occupies a token in Args, so Args is already pure
	// duration/reason text in that case (see TestExecute_WithDurationAndReason).
	SplitArgsRemainder func(args string) string
	// TitleFromArgs computes an optional ActionRequest.CustomTitle for an
	// action that supports one — only models.ActionPromote today. Bound to
	// cmdhandler's existing, unmodified promoteTitleFromArgs
	// (modconfirm.go), deliberately NOT re-derived from this package's own
	// generic parser output: promoteTitleFromArgs's reply-target branch
	// uses the raw argument text verbatim (preserving original spacing and
	// digit forms), while parser.Parse's "text" argument handler always
	// tokenizes on whitespace and normalizes Persian/Arabic digits before
	// rejoining (see parser.Parse's own doc comment) — reusing the old
	// function is what keeps the actual Telegram-facing custom title
	// byte-identical to before this migration. See promote.yaml's own doc
	// comment for why it still declares a "title" argument anyway (purely
	// for audit-metadata capture, via the generic per-argument loop below).
	//
	// nil-safe and only ever consulted for models.ActionPromote — every
	// other action's ActionRequest.CustomTitle stays its zero value,
	// matching the old generic tail exactly (only the Promote branch ever
	// set it there either).
	TitleFromArgs func(event models.CommandEvent) string
}

// DenyReason names why Execute stopped short of publishing an action —
// every one of these matches an existing, already-live failure mode in
// handler.go's generic tail, not a new behavior.
type DenyReason string

const (
	DenyNone             DenyReason = ""
	DenyTargetNotFound   DenyReason = "target_not_found"
	DenyProtectedOwner   DenyReason = "protected_owner"
	DenyProtectedAdmin   DenyReason = "protected_admin"
	DenyProtectedFleet   DenyReason = "protected_fleet"
	DenyPublishFailed    DenyReason = "publish_failed"
	DenyUnknownAction    DenyReason = "unknown_action"
	DenyUnknownPermCheck DenyReason = "protected_target_check_failed"
	DenyInvalidDuration  DenyReason = "invalid_duration"
	DenyProtectedTarget  DenyReason = "protected_target"
	DenyImmunityUnknown  DenyReason = "immunity_unknown"
	DenyDryRun           DenyReason = "dry_run"
	DenyDryRunUnknown    DenyReason = "dry_run_unknown"
)

// Result reports what Execute actually did — callers (cmdhandler's own
// commandengine.go) use it to decide Ack vs Nak, exactly mirroring the
// old generic tail's own control flow.
type Result struct {
	Deny     DenyReason
	TargetID int64
	Action   models.ActionType
	Duration int
	Request  models.ActionRequest
	// ParsedArgs is this pilot's new, additive capability: reason (and
	// duration, redundantly) extracted by the generic parser — the old
	// system had no equivalent, it discarded any trailing text after the
	// duration entirely.
	ParsedArgs parser.Values
}

// Execute runs def against event using deps. Only the "plain ActionType"
// shape is supported — a Definition with a bespoke step-function
// (execution.action not in registry's actionSymbols table) is a
// registry-load-time error today (Phase 0 has none), so Execute itself
// never needs to distinguish the two shapes.
func Execute(ctx context.Context, deps Deps, def *registry.Definition, event models.CommandEvent) (Result, error) {
	action, err := def.Action()
	if err != nil {
		return Result{Deny: DenyUnknownAction}, fmt.Errorf("commandengine/executor: %w", err)
	}

	var targetID int64
	if !def.TargetsGroup() {
		resolved, err := resolver.Resolve(ctx, deps.ResolveTarget, event)
		if err != nil {
			// Court category 7: the caller passed the admin gate, so
			// this is a known admin owed a short reason, not silence.
			replyDeny(ctx, deps, event, targetNotFoundText(langOf(ctx, deps, event.ChatID)))
			return Result{Deny: DenyTargetNotFound}, nil
		}
		targetID = resolved
	}

	// When the target came from a bare token inside Args (no reply — see
	// resolver.Resolve above), that token must be stripped before the
	// generic parser ever sees the string, or a leading numeric user id
	// ("بن 2426443 بخاطر تبلیغات") gets misread as a multi-year duration
	// in minutes instead of leaving duration empty — see
	// SplitArgsRemainder's own doc comment for the full story. A reply
	// target never occupies a token in Args, so it needs no stripping.
	argsForParsing := event.Args
	if event.TargetID == 0 && deps.SplitArgsRemainder != nil {
		argsForParsing = deps.SplitArgsRemainder(event.Args)
	}

	// Parse structurally FIRST — isolating the duration token from any
	// trailing free-text reason — before converting it to seconds. The
	// old cmdhandler.ParseDuration was never designed to see a reason
	// argument's text at all (ban had no such concept before this pilot):
	// feeding it event.Args whole would make "2h spamming again" parse as
	// duration 0 (the trailing words break its own regex/Go-duration
	// fallbacks), silently losing the duration the instant a command
	// gains a reason argument. Isolating the duration substring first and
	// converting ONLY that keeps the numeric conversion byte-identical to
	// today for every input shape ban already supported ("2h" alone), while
	// correctly supporting the new reason argument alongside it.
	parsedArgs, _ := parser.Parse(def.Arguments, argsForParsing)

	// Found live 2026-09-06: an EXPLICIT "0" or negative duration ("سکوت
	// 0", "سکوت -5") was silently accepted as a PERMANENT mute/ban — the
	// exact same outcome as typing no duration at all. ParseDuration's own
	// "bare number means minutes" fast path only fires for n > 0, and its
	// Go-duration fallback treats a bare "0" (no unit) as a valid zero and
	// a bare negative integer (no unit) as a parse failure — both land back
	// on 0, indistinguishable from "not specified." An admin who typed an
	// explicit non-positive number almost certainly did not mean "forever"
	// (a typo, or testing what happens) — check the raw token BEFORE
	// ParseDuration ever collapses that distinction away, and refuse
	// outright instead of silently doing the most drastic possible thing.
	rawDuration, hasDurationArg := parsedArgs["duration"]
	if !hasDurationArg {
		rawDuration = argsForParsing
	}
	if explicitNonPositiveDuration(rawDuration) {
		if deps.Lang != nil && deps.PublishBestEffort != nil {
			lang := deps.Lang(ctx, event.ChatID)
			reply := models.ActionRequest{GroupID: event.ChatID, Action: models.ActionSendMessage, Reason: locale.T(lang, "cmd.invalid_duration")}
			deps.PublishBestEffort(ctx, reply.ActionSubject(), reply)
			deps.PublishBestEffort(ctx, cleanupRequest(event).ActionSubject(), cleanupRequest(event))
		}
		return Result{Deny: DenyInvalidDuration, TargetID: targetID, Action: action}, nil
	}

	var duration int
	if deps.ParseDuration != nil {
		duration = deps.ParseDuration(rawDuration)
	}
	// A mute with no duration argument means permanent, exactly like ban —
	// duration simply stays 0 here (models.ValidateDuration's own doc
	// comment: "0 is the explicit permanent sentinel"), and action-worker's
	// ActionMute handler treats Duration == 0 as "no until_date", i.e.
	// forever. A prior revision of this function force-substituted an
	// unspecified mute duration to 3600s (1h) here (a
	// defaultMuteDurationSeconds constant, gated on action ==
	// models.ActionMute && duration == 0) — that was a genuine bug, live
	// user report: "سکوت" with no duration must be indefinite, not a
	// silent 1-hour mute. Removed rather than kept dead.

	// Immunity + fleet gate, keyed on the action itself (immunity.go):
	// creator/admin/VIP/exempt refuse, unknown refuses, demote gets
	// the hierarchy gate. A YAML definition that forgot
	// protected_targets cannot open a hole.
	if proceed, deny := gateTarget(ctx, deps, def, event, action, targetID); !proceed {
		return Result{Deny: deny, TargetID: targetID, Action: action}, nil
	}

	req := models.ActionRequest{
		GroupID:   event.ChatID,
		UserID:    targetID,
		MessageID: event.MessageID,
		Action:    action,
		Reason:    fmt.Sprintf("cmd:%s by admin:%d", event.Command, event.UserID),
		Duration:  duration,
		// ActorID (plan 090): the admin who issued this command — see
		// models.ActionRequest.ActorID's own doc comment for why
		// action-worker's Anti-Betrayal hook needs this to distinguish a
		// genuine admin ban/mute from an automated one.
		ActorID:    event.UserID,
		Producer:   producerManual,
		AuthorID:   targetID,
		DecisionID: fmt.Sprintf("cmd:%d:%d:%s", event.ChatID, event.MessageID, event.Command),
	}
	// «ارتقا پشمک شمشیری» — promote-and-set-title in one command, matching
	// the old generic tail's own `if action == models.ActionPromote`
	// branch exactly (handler.go). See Deps.TitleFromArgs' own doc comment
	// for why this reuses the old promoteTitleFromArgs rather than
	// deriving CustomTitle from parsedArgs["title"] directly.
	if action == models.ActionPromote && deps.TitleFromArgs != nil {
		req.CustomTitle = deps.TitleFromArgs(event)
	}
	if deps.ConfirmText != nil {
		req.ConfirmText = deps.ConfirmText(ctx, event, action, targetID, duration)
	}

	// Audit metadata, built before publishing so a punitive/demote
	// action can write its intent row first (below).
	meta := map[string]any{
		"command":      event.Command,
		"args":         safeobs.SafeString("args", event.Args).Val,
		"duration":     duration,
		"engine":       "commandengine",
		"engine_event": def.Audit.Event,
		"producer":     producerManual,
		"outcome":      "queued",
	}
	for _, spec := range def.Arguments {
		if spec.Type == parser.ArgDuration {
			continue
		}
		if v, ok := parsedArgs[spec.Name]; ok {
			meta[spec.Name] = v
		}
	}
	auditEntry := pgstore.AuditEntry{
		GroupID: event.ChatID, TargetID: targetID, ActorID: event.UserID,
		Action: string(action), Reason: req.Reason, Metadata: meta,
	}
	// No audit writer wired is an audit failure, not a silent skip:
	// nothing is published unaudited.
	if deps.WriteAuditLog == nil {
		err := fmt.Errorf("commandengine/executor: audit writer not configured, action not published")
		if deps.OnAuditError != nil {
			deps.OnAuditError(err)
		}
		return Result{Deny: DenyPublishFailed, TargetID: targetID, Action: action, Duration: duration, Request: req}, err
	}
	// Punitive/demote: audit intent BEFORE publishing. If the audit
	// write fails, nothing is published and the caller Naks — an
	// unaudited punishment must never report success (court
	// categories 3 and 7). Execution outcome is action-worker's row.
	if punitiveAction(action) || action == models.ActionDemote {
		if err := deps.WriteAuditLog(ctx, auditEntry); err != nil {
			if deps.OnAuditError != nil {
				deps.OnAuditError(err)
			}
			return Result{Deny: DenyPublishFailed, TargetID: targetID, Action: action, Duration: duration, Request: req},
				fmt.Errorf("commandengine/executor: audit write failed, action not published: %w", err)
		}
	}

	if deps.Publish == nil {
		return Result{Deny: DenyPublishFailed}, fmt.Errorf("commandengine/executor: no Publish dependency configured")
	}
	if err := deps.Publish(ctx, req.ActionSubject(), req); err != nil {
		return Result{Deny: DenyPublishFailed, TargetID: targetID, Action: action, Duration: duration, Request: req}, err
	}

	if punitiveAction(action) && deps.RecordEvidence != nil {
		deps.RecordEvidence(ctx, event.ChatID, targetID, event.UserID, string(action))
	}

	if deps.PublishBestEffort != nil {
		if punitiveAction(action) && event.ReplyToID != 0 {
			del := models.ActionRequest{GroupID: event.ChatID, UserID: targetID, MessageID: event.ReplyToID, Action: models.ActionDelete, Reason: fmt.Sprintf("cmd:%s target message cleanup", event.Command), ActorID: event.UserID, Producer: producerManual, AuthorID: targetID}
			deps.PublishBestEffort(ctx, del.ActionSubject(), del)
		}
		cleanup := cleanupRequest(event)
		deps.PublishBestEffort(ctx, cleanup.ActionSubject(), cleanup)
	}

	// Remaining (non-punitive) actions audit after publishing; the
	// error is returned, never swallowed into a fake success.
	if !(punitiveAction(action) || action == models.ActionDemote) {
		if err := deps.WriteAuditLog(ctx, auditEntry); err != nil {
			if deps.OnAuditError != nil {
				deps.OnAuditError(err)
			}
			return Result{TargetID: targetID, Action: action, Duration: duration, Request: req, ParsedArgs: parsedArgs},
				fmt.Errorf("commandengine/executor: audit write failed: %w", err)
		}
	}

	return Result{TargetID: targetID, Action: action, Duration: duration, Request: req, ParsedArgs: parsedArgs}, nil
}

// explicitNonPositiveDuration reports whether raw is a plain "0" or a
// negative integer (Persian digits normalized first) — see this
// function's own call site for why these two specific shapes need
// rejecting ahead of ParseDuration rather than being left to it. Anything
// else (empty string, "5", "5m", free text) is not this function's
// concern — it returns false and lets ParseDuration's own established
// behavior handle it exactly as before.
func explicitNonPositiveDuration(raw string) bool {
	raw = strings.TrimSpace(commands.NormalizeDecimalDigits(raw))
	if raw == "" {
		return false
	}
	n, err := strconv.Atoi(raw)
	return err == nil && n <= 0
}

func cleanupRequest(event models.CommandEvent) models.ActionRequest {
	return models.ActionRequest{
		GroupID:   event.ChatID,
		UserID:    event.UserID,
		MessageID: event.MessageID,
		Action:    models.ActionDelete,
		Reason:    "command message cleanup",
		Producer:  "service:command-cleanup",
		AuthorID:  event.UserID,
	}
}
