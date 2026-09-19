# Current-State Mapping (2026-08-25)

> `43-REFERENCE-NOTES.md` says this collection is Target Architecture and "must be mapped against the current code before implementation." This is that mapping — every claim below is checked against the actual code in this repository, not assumed. Grade legend: **Done** (behavior matches or exceeds spec), **Partial** (mechanism exists, shape differs from spec), **Not built** (no code found).

---

## 1. Panels (§02, §03, §40)

**Group Admin Panel** — real, but a different menu shape than §03/§40 describe. The live `/panel` home is: قفل‌ها (Locks), تنظیمات پیشرفته (Advanced), لیست‌ها (Lists, 12 sub-views), راهنما (Help), صف بازبینی (Review Queue), پیشنهادهای هوشمند (Recommendations), and a lifetime/cleanup section — not the spec's two-column ضد اسپم/قفل‌ها/کاربران/اخطارها/ضد رید/هوش مصنوعی/کپچا/قوانین/خوشامد/آمار/ابزار مدیر/تنظیمات grid. The functionality mostly exists (warnings, users, welcome, stats are all reachable, just organized differently), reorganizing to match the spec's grid is cosmetic, not a new feature.

**Global Admin Panel** (§02) — **Partial**. `/superpanel` exists with bot management, group listing, global ban/mute/exempt/title, cross-group and honeypot toggles, super-admin add/remove. **Not present**: a Dashboard with live messages/sec, spam-detections/sec, queue depth, NATS/Dragonfly/DB health tiles; per-bot force-health-check; group ownership transfer; global keyword/domain rule editing from the panel (word lists exist in code, not panel-editable).

**Role hierarchy** (§02: `Owner > SuperAdmin > OperationsAdmin > SupportAdmin > Moderator > ReadOnly`) — **Not built**. The real model is a 15-bit permission mask (`PermBan/PermMute/PermDelete/PermWarn/PermConfig/PermManageLocks/PermManageAdmins/PermPin/...`) plus three fixed tiers: root super admin (env-configured), group owner (asked live from Telegram, not stored), group admin (bit-based). This is capability-based, not a named 6-rung ladder — closer in spirit but not the same shape. Building the spec's literal hierarchy would mean layering named roles on top of the existing bits, not replacing them.

---

## 2. UX/Text templates (§04, §40)

**Partial.** The tone/emoji conventions (✅/❌/⛔/⏳/📭, confirmation-before-destructive) are already the house style throughout `settings/fa.json`. The exact template strings in §04 (`👤 {user}\n⚠️ اخطار: {warn_count}...`) are **not** verbatim in the catalog — current templates use `{mention}` (a typed token resolved by `locale.Mention`, not a raw `{user}` placeholder) and somewhat different wording per command. Given `06-FA-JSON-SPEC.md`'s own contract requirement (identical placeholders across languages, unique keys), reusing the existing `{mention}`/`%[n]` machinery is correct — literally adopting `{user}`/`{duration}` as spec'd would regress the two guard tests described in the mapping's Engines section below.

---

## 3. fa.json contract (§05, §06)

**Done — and enforced more strictly than the spec asks.** §06 wants: unique keys, matching placeholders, and per-action confirm/success/failure/permission_denied/target_not_found/invalid_input/already_applied/unknown_outcome variants. What actually exists:
- `localeargs_test.go` — AST-based, checks every `locale.T` call site's argument count *and type* against its template, including that a `{mention}` token has a real `locale.Mention()` argument (not just a count match — this is stricter than "placeholders match," it catches a same-count-wrong-type bug that occurred live on 2026-08-22).
- `shared/locale/rendercheck_test.go` — renders every catalog string with real arguments and checks for Go format errors, unbalanced HTML (which makes Telegram reject the whole send), leftover `{mention}`/`{emoji:x}` tokens, and the 4096-byte Telegram limit.
- The per-action variant set (§06) is **not** uniformly present — most commands have success/permission-denied/not-found text; `already_applied`/`unknown_outcome` user-facing copy is inconsistent (the backend state exists per `27-IDEMPOTENCY.md`'s mapping below, but not every action surfaces it to the user).

---

## 4. Message Engine / Persian Text Engine (§07, §08)

**Partial** — this section is nearly identical to `ANTISPAM_V2_REFACTOR (1).md` §5/§7, already fully audited there. Restated: digit normalization is centralized (`shared/commands/numbers.go`); Persian/Arabic character folding exists but is scoped to `services/message-analyzer/msganalyzer/normalizer/` only, not shared with command parsing; ZWNJ policy is explicit and correct in `shared/inputguard/text.go` (§08's own zero-width requirement is already met). §08's fuzz test list (`میخوام/می‌خوام/ميخوام/...`, `سکوت ۳ ساعت @user` in six orderings) has **no automated fuzz corpus** — the order-independence itself is unit-tested (`commandargs_test.go`), the *parser-never-panics* invariant is not yet fuzz-verified.

---

## 5. Command Engine / Command Catalog (§09, §10)

**Partial.** `shared/commands` is the single registry (859 lines, trigger words + permission + routing, `Resolve`/`ResolveText`/`ResolveForLanguages`). Target/duration order-independence is solved for moderation commands (`splitCommandArgs`, fixed after the live "سکوت ۳ ساعت @user" bug). §09's "handlers must not `strings.Fields` raw args" is **almost** true — two remain (`nightmode.go`, `commandwords.go`), both non-destructive.

§10's command list is close to accurate against the live registry, with these differences: `/backup`/`/restore` are **not built** (no matching command found); `/verifystats`/`/unverify` are **not built**; the rest (moderation, info, rules, welcome, warns, invite links, exemption, notes, filters, settings, emergency, federation, scheduling, nightmode) all exist and match. Two commands exist that §10 doesn't list: `/start` (private-chat onboarding with language picker, added 2026-08-21) and `تنظیم اخطار`/`warnset` (warn-limit configuration, added 2026-08-22).

---

## 6. Lock Engine / Lock Catalog / Lock Policy Details (§11, §12, §41)

**Partial**, and this is the largest real gap in the whole spec set. The live system has **61 panel toggles** across four tables (`lockToggles`, `textLockToggles`, `serviceLockToggles`, `advToggles`+`ownerToggles`), each provably wired end-to-end (`lockaudit_test.go`: every toggle writes a real field, round-trips, is reachable, and — for content locks — resolves to a real `PolicyKey` with a working action-mode row: پاک‌کردن/اخطار/سکوت/مسدود).

**Locks with a direct real match**: FILE, PHOTO, VIDEO, GIF, STICKER, VOICE, AUDIO, VIDEO_NOTE, POLL, CONTACT, LOCATION, TELEGRAM_SERVICE (`tgservice`), BOT_JOIN (`botjoin`), BOT_ADDED (`botadder`), FORWARD (`fwd`), INLINE_BOT (`inline`), CYRILLIC, ENGLISH, PERSIAN, ZALGO, EMOJI_FLOOD (`emoji`), MENTION, LINK, HASHTAG, PROFANITY, FLOOD (Rule Engine `content.flood`, not a panel toggle by that exact name but the mechanism exists), REPEATED_MESSAGE (`dup_msg`), LONG_TEXT (Rule Engine, per-group threshold, not yet panel-exposed — same precedent as `MaxLinksAllowed`), CROSS_GROUP_SPAM (`CrossGroupRule`, deliberately **detection-only, no action** per 2026-08-18 design — see §41's own CROSS_GROUP_SPAM entry, which should be corrected to say this).

**Locks with no match anywhere in the codebase** — genuinely new, unbuilt: ADVERTISEMENT (commercial-intent classifier), AI_SPAM (no AI integration exists at all — see §7 below), BIO (profile-bio scanning), EMAIL, FAKE_ACCOUNT (as a distinct behavioral classifier — Tabchi detection is adjacent but scoped specifically to auto-advertising accounts, not general fake-account detection), PHONE (a dedicated phone-number-in-text detector — `numbers` lock blocks digit sequences generally, not specifically phone-shaped ones), PHISHING, SCAM, USERNAME (impersonation/lookalike-username detection), ZERO_WIDTH (as a *lock a group can toggle* — today zero-width handling is sanitization policy in `inputguard`, not a group-configurable lock with its own on/off state), UNICODE_BYPASS (mixed-script/lookalike detection beyond the existing per-script locks), INVITE (a lock specifically for *posted* Telegram invite links in message text — `join_via_link`/`member_added` cover join *events*, not invite links appearing in a message).

§41's default-action philosophy (`content -> DELETE`, `raid -> policy-driven`, `language locks -> only when explicitly enabled`) already matches the live default: `BuildActionsFromViolations` defaults to delete-only unless a group configures a policy (2026-08-22 guarantee, tested by `TestUnconfiguredLockOnlyDeletes`/`TestNoSeverityEverProducesABan`).

---

## 7. Rule Engine / Decision Engine / Action Engine / Escalation (§13–16)

**Partial**, closely matching `ANTISPAM_V2_REFACTOR (1).md`'s already-audited findings — restated for this file's own numbering:
- Rule Engine already produces findings (`Violation{Type, Severity, Confidence, Detail, ...}`) without executing actions — the plugin registry (`rules/registry.go`) is exactly this boundary.
- Decision → Action separation exists (`BuildActionsFromViolations` decides, `action-worker` executes) but is not a literally separate service — same "don't rename working services" conclusion as the other spec file.
- §16's numeric escalation ladder (`1 delete, 2 delete+warn, 3 mute 10m, 4 mute 1h, 5 ban`) does **not** exist as written. What exists instead: per-lock action mode (پاک‌کردن/اخطار/سکوت/مسدود, admin-chosen, 2026-08-22) plus a separate warn-count escalation (`WarnLimit` + `WarnLimitAction`, defaulting to mute — **never auto-ban**, a deliberate 2026-08-22 policy reversal from an earlier design that did auto-ban). §16's ladder should be read as superseded by the admin-configured model, not as an open gap to build.

---

## 8. AI / Qwen (§20)

**Not built.** Zero references to any AI/LLM classification path anywhere in `shared` or `services`. This is the single largest genuinely-missing subsystem in the whole spec collection — everything downstream that assumes it (§12 AI_SPAM, §41 ADVERTISEMENT's "optional AI" clause, §20 itself) is aspirational, not partially-built.

---

## 9. Anti-Raid / Captcha (§18, §19)

**Anti-Raid — Partial.** `services/sybil-detection` does join-burst counting with a raid-detected/reopen cycle (auto-reopen is scheduled via `shared/scheduler`) — this is the practical equivalent of §18's `NORMAL → UNDER_ATTACK → RECOVERY`, though not under that literal state-name vocabulary. `/underattack` command exists (`commands.UnderAttack`, gated by `PermEmergencyMode`) and `EmergencyJoinPolicy` is a real per-group setting. Similar-username detection and shared-fingerprint raid attribution (§18's signal list) are not confirmed built.

**Captcha — Done.** `services/events-manager/eventsmanager/captcha.go` implements button-mode captcha with mute-on-join, TTL, auto-kick via scheduled task, and (per session history) a combined-gate coordination layer so a user gated by *both* captcha and forced-join isn't prematurely unmuted by satisfying only one — this directly answers §19's "تا همه gateهای فعال پاس نشوند، user از restriction خارج نشود" requirement.

---

## 10. Reputation / Allowlist-Blocklist / Warnings (§21–23)

**Reputation — Partial.** `behavior-analyzer` tracks `user_group_behavior`/`user_behavior_profiles` (violation counts, risk score) without storing raw message text in the hot path (§21's own requirement) — global (cross-group) risk aggregation is not confirmed.

**Allowlist/Blocklist — Partial.** Global scope exists (`pgstore.ListBlacklist`, fleet-wide — no groupID parameter). Per-group scope exists (`groupsettings.Exemptions`). Domain/keyword scope exists narrowly (link-lock allowlist, filter words) but **not** as one unified scoped-and-precedence-documented system per §22 — each mechanism has its own precedence today, undocumented as a single contract.

**Warnings — Done**, and ahead of spec in one respect: §23 doesn't mention an admin-configurable warn-limit *action* — the live system has `تنظیم اخطار` (warn-limit + escalation action, 2026-08-22) which §23 should be updated to reference.

---

## 11. Infra sections (§24–30, §33–36) — cross-reference

These sections (NATS, Dragonfly, DB Schema, Idempotency, Concurrency, Error Handling, Retry, Observability, Testing, Load/Chaos) describe almost exactly the same target as `ANTISPAM_V2_REFACTOR (1).md` §30–44, which was independently audited in full on 2026-08-24. Rather than re-deriving it, the grades carry over directly:

| Spec file | Real status |
|---|---|
| §24 NATS Architecture | **Partial** — single stream, `Replicas: 1`, not the 6 separated streams listed; consumer idempotency and ack/backoff/DLQ are real (`shared/deadletter`). |
| §25 Dragonfly Architecture | **Partial-to-done** — native-command-preferred is actually **stricter** than spec: every Redis op, even single GET/SET, goes through Lua (deliberate project rule, stricter than "Lua only for multi-step atomicity"). Namespacing/TTL discipline is real. |
| §26 Database Schema | **Done**, and larger than spec's entity list — 26 real Postgres tables (see the other spec doc's Data Model section for the full list), plus 10 Mongo collections. |
| §27 Idempotency | **Partial** — `PENDING/EXECUTING/SUCCESS` plus an `already_applied` outcome class exist; the literal `UNKNOWN` state name is not used, though the behavior (don't release a claim on an uncertain outcome) is honored via `action_executions`. |
| §28 Concurrency | **Done** — bounded worker pools everywhere, `shared/bootstrap` graceful shutdown, `go test -race ./...` is a standing pre-deploy gate. |
| §29 Error Handling | **Not built as literal typed/sentinel errors.** Failure behavior (fail-open cache reads, fail-closed permission checks, retryable vs. not) is real and consistently applied per-call, just not centralized into the nine named error types §29 lists. |
| §30 Retry Strategy | **Partial** — exponential backoff exists (`shared/deadletter`, `shared/scheduler`); explicit "these error classes never retry" enumeration is implicit in code, not a documented table. |
| §33 Observability | **Done** — Prometheus + OTel wired per service; most named metrics exist under project-specific names (e.g. `dispatcher_commands_routed_total` rather than `commands_total`) — a naming audit against §33's exact list would be a cheap follow-up, not a build task. |
| §34 Testing | **Partial** — race suite is standing practice; the per-command test matrix (valid/missing-target/invalid-duration/protected-target/permission-denied/Telegram-failure/duplicate-event) is not uniformly applied to every command, though the moderation-critical ones (warn, mute, ban, lock modes) are well covered per `lockaudit_test.go` and `commandargs_test.go`. |
| §35/§36 Load/Chaos | **Not built as a repeatable suite** — one ad-hoc 50-client load test ran 2026-08-17 (found and fixed two real bottlenecks); no checked-in harness, no chaos suite. |

---

## Summary: what to actually build, in priority order

Given `39-MIGRATION-PLAN.md`'s own "no big-bang rewrite" rule and this project's standing foundation-first priority, the genuinely new work (as opposed to re-labeling existing mechanisms) is:

1. **AI/Qwen integration (§20)** — entirely unbuilt, and every other "AI-assisted" clause in this spec set (§12 AI_SPAM, §41 ADVERTISEMENT) depends on it. Needs its own design pass before touching code: what triggers a call, cost/latency budget, fallback when the AI is unavailable (per §29, "DependencyUnavailable" must not silently change security policy).
2. **The five detection-only locks with no code at all**: PHONE, EMAIL, PHISHING, SCAM, USERNAME/BIO impersonation. Each is a self-contained Rule Engine plugin, matching the exact pattern already proven by every other content lock — lowest-risk items on this list.
3. **Global Admin Panel dashboard** (live metrics tiles) — UI work over metrics that mostly already exist (Prometheus), not new detection logic.
4. **Role hierarchy** (§02) — a real design decision, not just code: does this replace the bit-mask model or layer on top of it? Needs a plan of its own before implementation, per `prog.md`'s mandated structure.
5. **Bot×method×group rate-limit scoping, in-process settings cache, NATS stream separation** — identical to Phases A/B/G in `ANTISPAM_V2_REFACTOR (1).md`; do not duplicate that plan, reference it.

Everything else in this 44-file collection describes, in different words, a system that is already built and running.
