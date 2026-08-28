# antispamV2 — Text/Copy Audit & UX Rewrite Catalog (2026-08-27)

Scope: `settings/fa.json` and `settings/en.json` (842 keys each, verified 1:1
parallel — see Executive Summary). Read-only investigation also touched
`settings/enums.json`, `settings/emoji.json`, `shared/locale/locale.go`,
`shared/locale/mention.go`, `shared/locale/emoji_registry.go`, and the
`services/*/**.go` call sites cited inline. **No production code or JSON was
edited by this report** — every proposal below is a recommendation for a
later execution phase.

`em.welcome_message` / `em.welcome_message_untitled` are the just-completed
quality bar (structured, `{mention}` + real group title + localized
`<code>` date/time) and are **not** touched again here.

---

## Executive Summary

| Category | Count | Notes |
|---|---|---|
| Total keys audited (fa.json / en.json) | 842 / 842 | Confirmed byte-exact 1:1 key sets — **no missing/orphaned keys**, contrary to what the brief expected me to find. |
| `%[N]s`/`%[N]d` / `{emoji:name}` / `{mention}` token mismatches between fa/en for the same key | **0** | Scripted check (see Methodology) across all 842 keys — mechanically clean. This is good news: no "%!s(BADINDEX)"-class drift currently exists in the catalog itself. |
| Job 1 — genuine translation/meaning issues found | 14 | Untranslatable jargon, semantic loss in EN, register mismatches, one cross-surface naming inconsistency, one internal typography inconsistency. |
| Job 2 — Tier 1 (first-impression / high-stakes) rewrites proposed | 7 | `/start`, captcha, forced-join, ban/mute/kick/warn confirmations, panel header. |
| Job 2 — Tier 2 (wall-of-text → button) opportunities | 4 | Concrete button(s) named, callback shape sketched, verified against real handler code. |
| Job 2 — Tier 3 categories flagged for a closer batch pass (not itemized) | 6 | help-topic descriptions, settingsui_domain/status pairs, superpanel dashboard labels, lottery/points/fun copy, federation copy, duration/enum strings. |

**Methodology for the "0 mismatches" result:** wrote a one-off Python script
(not committed) that, for every key present in both files, extracted the
sorted list of `%[N]verb` tokens, `{emoji:name}` tokens, and the count of
`{mention}` occurrences, and diffed fa vs en. Zero rows differed. This means
the risk called out in the brief ("a mismatched arg count/order is a real
production bug this project has hit before") is **not currently present in
the catalog** — the historical bugs referenced in code comments (e.g.
`modconfirm.go`'s temp-ban-duration fix, `automatedwarn.go`'s missing-warn-
count fix) were logic bugs in the Go call sites, not catalog drift. Any
rewrite below that adds/removes/reorders a placeholder says so explicitly
and names the exact Go call site that must change in lockstep.

---

## Job 1 — Meaning / Translation-Quality Findings

### 1. `auto.tabchi_banned`, `cmd.superpanel_tabchi_btn`, `cmd.feat_tabchi`, `cmd.panel_toggle_tabchi` — "Tabchi" is meaningless in English

- FA: `auto.tabchi_banned` = `{emoji:denied} کاربر {mention} به‌عنوان <b>اکانت تبلیغاتی خودکار (تبچی)</b> شناسایی و مسدود شد.`
- EN: `auto.tabchi_banned` = `{emoji:denied} {mention} was identified as a <b>Tabchi automated ad account</b> and banned.`
- **Why it's wrong:** "تبچی" (tabchi) is Persian-Telegram-community slang for an account that auto-posts ads/spam across many groups — it has zero currency outside Farsi-speaking admins. Leaving it untranslated and *capitalized like a product name* in the English string ("Tabchi automated ad account") reads as a proper noun a non-Persian admin has never heard of, with no clue what it means. This is exactly the "کلمه‌ای که تو زبان دیگه معنی نداره" case the brief called out.
- **Proposed fix (EN only, FA unchanged — it's correct for its audience):**
  - `auto.tabchi_banned`: `{emoji:denied} {mention} was identified as an <b>automated ad-spam account</b> and banned.`
  - `cmd.superpanel_tabchi_btn`: `"Ad-Spam Bots"` (was `"Tabchi Accounts {emoji:captcha}"` → keep the emoji: `"Ad-Spam Bots {emoji:captcha}"`)
  - `cmd.feat_tabchi`: `"Ad-Spam Auto-ban Engine"` (was `"Tabchi Auto-ban Engine"`)
  - `cmd.panel_toggle_tabchi`: `"Ad-spam detection"` (was `"Tabchi detection"`)
  - Same pattern applies to `cmd.tabchi_header`, `cmd.help_lock_tabchi` (EN already says "verified ad bots (Tabchi)" — drop the parenthetical or replace with "(internally: Tabchi)" only if internal ops docs reference the codename; otherwise drop entirely), and `cmd.tabchi_entry_line`.
  - No placeholder changes — these are plain-string swaps.

### 2. `cmd.help_lock_tgservice` — EN drops half the described behavior

- FA: `{emoji:lock}` help text (actually `cmd.help_lock_tgservice`) = `"پاکسازی اعلان‌های رویداد تلگرام نظیر پین شدن پیام یا پیام‌های ورود/خروج."` — literally "…pin events **or join/leave messages**."
- EN: `"Auto-cleans Telegram service notices (pins, member joins, etc.)."`
- **Why it's wrong:** this isn't a style quibble, it's a content loss — FA explicitly says "ورود/خروج" (join **and leave**), EN only says "member joins," silently dropping "leaves" from the description of what the lock actually cleans. An English-reading admin would not know this lock also cleans "member left" service messages.
- **Proposed fix (EN):** `"Auto-cleans Telegram service notices (pins, member joins/leaves, etc.)."`

### 3. `cmd.settingsui_domain_dice` vs `cmd.panel_toggle_dice` — same lock, two contradictory names, worst in EN

- `cmd.settingsui_domain_dice`: FA `"{emoji:lock} تاس و بازی"` ("dice **and games**") / EN `"{emoji:lock} Interactive Emojis"`
- `cmd.panel_toggle_dice`: FA `"تاس"` ("dice") / EN `"Dice"`
- **Why it's wrong:** these two keys back the *same* underlying lock (Telegram's 🎲/🎯/🏀/🎳/🎰 "dice" message type) in two different UI surfaces (the newer `settingsui_*` domain/status pilot screen vs. the live `panel_toggle_*` screen), but use unrelated names — and in English the drift is total: "Interactive Emojis" vs "Dice" don't obviously refer to the same feature at all. A user who toggles it off in one panel and checks status in the other could reasonably think they are different settings.
- **Proposed fix:** standardize both surfaces on one name. English: `"Dice & Game Emojis"` (keeps the accurate "these are Telegram's interactive dice/dart/bowling emoji, not board games" nuance while staying recognizable next to the plain `"Dice"` toggle). Persian: `"تاس و ایموجی‌های تعاملی"` in both places. Apply to `cmd.settingsui_domain_dice`, `cmd.settingsui_status_dice`, `cmd.panel_toggle_dice` uniformly.

### 4. `cmd.panel_toggle_dry_run` — English is engineer-jargon where Persian is plain

- FA: `"حالت آزمایشی (بدون اقدام)"` — literally "test mode (no action)", plain language any admin understands.
- EN: `"Dry Run (Audit Mode)"` — stacks two software-engineering idioms ("dry run" + "audit mode") that a non-technical Telegram group admin (this bot's actual EN-speaking demographic) is unlikely to know either term for, let alone both.
- **Why it's wrong:** this is the *reverse* of the usual pattern in this catalog — here English is the awkward calque of engineering vocabulary while Persian already got the plain-language version right.
- **Proposed fix (EN):** `"Test Mode (No Action Taken)"`. Apply the same simplification everywhere `dry_run` is surfaced, e.g. `cmd.help_adv_text`'s `"Dry Run Mode: Audit & telemetry logging without punishments"` → `"Test Mode: Logs what it *would* do, without punishing anyone"`.

### 5. `cmd.settingsui_pilot_menu` / `cmd.settingsui_pilot_home_header` — EN adds marketing hype absent from FA

- FA: `"{emoji:dry_run} پیش‌نمایش پنل جدید"` — plain "preview of the new panel."
- EN: `"{emoji:dry_run} Preview Next-Gen Dashboard"` — "Next-Gen" is unearned marketing language not present in the Persian at all.
- **Proposed fix (EN):** `"{emoji:dry_run} Preview: New Dashboard"`.

### 6. Internal percent-sign inconsistency inside `settings/fa.json` itself (not a fa/en mismatch, but a real Persian-copy defect)

- `cmd.learn_rule_false_positive`: `...(%.0[4]f%% در %[5]d روز اخیر)` — uses Latin `%%`.
- `cmd.learn_coverage_gap`: `...(%.0[4]f٪)؛ پیشنهاد می‌شود...` — uses the Arabic percent sign `٪`.
- **Why it's wrong:** two sibling keys in the same "learning-worker recommendation" family render a percentage two different ways in the same language. Persian typography convention also places `٪` *before* the number (`٪۵۰`), not after — so the second key isn't even internally consistent with correct Persian style, only "less wrong" than the first.
- **Proposed fix:** standardize all Persian percentage renders in this catalog on `%[N]d٪` (Arabic sign, no space, before the number is ideal but after is acceptable given these are Sprintf templates with the number already positioned; the priority is consistency). Concretely: `cmd.learn_rule_false_positive` → replace `%%` with `٪`; audit `cmd.rec_entry_line` (`%.0[4]f%%`) for the same fix.

### 7. `cmd.tabchi_clear_btn` — EN drops the "and unban" half of the action

- FA: `"تبرئه و لغو مسدودیت"` = "acquit **and lift the ban**."
- EN: `"Dismiss / Mark Safe"` — never says the account gets *unbanned*, only that the flag is dismissed.
- **Why it matters:** this button is pressed by a Super Admin reviewing a suspected-Tabchi account that may already be globally banned; an English-reading operator could reasonably believe "Mark Safe" only clears the suspicion flag without realizing it also lifts an active ban — a meaningfully different, higher-stakes action than the label suggests.
- **Proposed fix (EN):** `"Not Spam — Unban"`.

### 8. `auto.action_warn_count` — missing `{mention}` that every sibling automated-action message has

- FA: `"{emoji:warn} پیام شما به علت نقض قوانین حذف شد و اخطار دریافت کردید. (<b>%[1]d/%[2]d</b>)"` — no `{mention}`.
- EN: `"{emoji:warn} Your message was removed for breaking rules and you received a warning. (<b>%[1]d/%[2]d</b>)"` — no `{mention}`.
- Compare to its sibling `auto.action_warn` (same family, no count) which **does** open with `{emoji:warn} کاربر گرامی {mention}، ...` / `{emoji:warn} {mention}, ...`, and to the group-visible `auto.warn_limit_public_*` keys, which all include `{mention}`.
- **Why it's a real, fixable inconsistency, not just style:** this is the exact "moderation-action messages should always mention the affected user via `{mention}`" rule the project has now adopted, and this one key is the sole holdout among the warn-family messages. It is not a fa/en drift (both languages agree — that's why the scripted check didn't catch it), it's a same-language completeness gap.
- **Verified call site:** `services/action-worker/actionworker/automatedwarn.go:89` — `w.notifyOffender(ctx, client, req, locale.T(lang, "auto.action_warn_count", count, limit))`. Adding a mention requires (a) the template to gain a `{mention}` token, and (b) the call site to change to `locale.T(lang, "auto.action_warn_count", locale.Mention(req.UserID, ""), count, limit)`. Flagging the exact call site here since this is a "propose don't implement" pass — the fix touches one line of Go plus both catalog strings.
- **Proposed fix:** FA → `"{emoji:warn} کاربر گرامی {mention}، پیام شما به علت نقض قوانین حذف شد و اخطار دریافت کردید. (<b>%[1]d/%[2]d</b>)"`; EN → `"{emoji:warn} {mention}, your message was removed for breaking rules and you received a warning. (<b>%[1]d/%[2]d</b>)"`.

### 9–14. Shorter-form findings (batched for space)

| # | Key(s) | Issue | Proposed fix |
|---|---|---|---|
| 9 | `cmd.tabchi_status_watching` | FA `"تحت نظر"` (under active observation) vs EN `"Observing"` — "Observing" alone, as a status *value* shown next to a username with no other context, reads ambiguously (observing what?). | EN → `"Under Watch"` |
| 10 | `cmd.superpanel_dash_health_redis` | FA `"سرویس ذخیره‌سازی سریع"` ("fast storage service") avoids the loanword "cache" while EN says `"Fast cache service"` — not wrong, but an inconsistent register choice project-wide (FA elsewhere is comfortable with loanwords like "پنل", "کپچا"). Low priority, noted only because it's symptomatic of no shared glossary. | No change needed urgently; flag for the glossary work in Tier 3. |
| 11 | `cmd.chatstatus_seconds` / `settings.value.seconds` | FA `"%[1]d ثانیه"` / `"%[1]s ثانیه"` — fine — but confirm during execution phase that both keys are used consistently (one takes `%d`, the other `%s`); a future edit that copy-pastes between them will silently break formatting since Go's `%s` vs `%d` verbs are not interchangeable. Documentation-only finding, not a current bug. | No text change; add a code comment at the two call sites cross-referencing each other. |
| 12 | `cmd.help_lock_email` / `cmd.help_lock_phone` | FA/EN both accurate and parallel — used here as a **positive control**: confirms the audit isn't just pattern-matching "looks short" as a defect. | No change. |
| 13 | `cmd.settingsui_exceptions_placeholder` | FA `"مدیریت استثناها به‌زودی اضافه می‌گردد."` / EN `"Exception policies editor will be available in the upcoming release."` — EN is noticeably more formal/verbose than the terse FA. Not wrong, but if this ships to real users it over-promises a specific "release" timeline FA doesn't commit to. | EN → `"Exception management is coming soon."` (matches FA's non-committal tone) |
| 14 | `cmd.superpanel_dash_unknown` | FA `"نامشخص"` ("unknown") vs EN `"unavailable"` — subtly different meanings: "unknown" implies the value was never determined, "unavailable" implies it exists but can't be fetched right now. For a live dashboard metric that failed to load, "unavailable" is actually the *more correct* word — recommend changing **FA to match EN's better meaning**, not the reverse. | FA → `"در دسترس نیست"` |

---

## Job 2 — Prioritized UX/Copy Rewrite Catalog

### Tier 1 — First-impression & high-stakes moments

#### T1-A. `cmd.start_welcome` / `cmd.start_welcome_nolink` — the bot's actual first impression (DM `/start`)

- **Current FA/EN:** a 12-bullet wall of generic marketing checkmarks (`{emoji:success} پاسخ‌دهی سریع به دستورات` / "Fast response to commands", `{emoji:success} عملکرد بی‌نقص...` / "Flawless performance...", etc.) followed by 3 numbered setup steps.
- **What's weak:** this is the single highest-visibility string in the whole product — it's what every new user sees before they've done anything — and it currently reads like an App Store listing instead of a product introduction. Twelve bullet points is too many to skim; nothing distinguishes the 2-3 things that actually differentiate this bot (Tabchi/ad-spam detection, federations, the learning-worker recommendations) from generic Persian moderation bots. There's also no inline button — the group-add link is a plain `<a href>` inside body text, which on mobile Telegram is far less discoverable/tappable than an inline keyboard button.
- **Proposed direction (not final copy, but the shape):**
  - Cut to 4–5 bullets max, lead with what's actually distinctive (ad-spam/Tabchi detection, cross-group federation bans, AI-assisted recommendations) rather than generic claims every bot makes ("fast", "stable", "secure").
  - Replace the inline `<a href="%[2]s">کلیک کنید</a>` / `<a href="%[2]s">click here</a>` with a real Telegram inline keyboard button (`➕ افزودن به گروه` / `➕ Add to Group`) using the same URL — this is the button Tier 2 would also recommend; named here because it's the same fix.
  - Keep the 3 numbered setup steps — they're genuinely useful and already good.
- **Placeholder check:** `%[1]s` (user's first name) and `%[2]s` (group-add URL) are both still needed; `cmd.start_welcome_nolink` (no `%[2]s`, used when no deep-link URL is configured) must keep its 1-arg shape. Verified via `services/command-handler/cmdhandler/start.go` (grep-confirmed both keys are read there); a button-based redesign moves `%[2]s` out of body text into `ReplyMarkup`, which is a call-site change, not just a catalog edit — flag for execution-phase Go changes.

#### T1-B. `em.captcha_prompt` / `em.captcha_muted` — functional but generic

- **Current:** `"{emoji:captcha} کاربر گرامی، لطفاً جهت بازگشایی چت، دکمهٔ زیر را بزنید:"` / `"{emoji:captcha} Please tap the verification button below to start chatting:"`.
- **What's weak:** correct and clear, but doesn't tell the new member *why* (spam prevention) or *what happens if they don't* (kick after timeout — that information only exists in `em.captcha_failed`, shown after the fact). A first-time group joiner sees a bare button with no stakes explained.
- **Proposed rewrite (keeping the exact same placeholder shape — none):**
  - FA: `"{emoji:captcha} کاربر گرامی، برای جلوگیری از اسپم، لطفاً ظرف چند دقیقه دکمهٔ زیر را بزنید تا امکان ارسال پیام برای شما باز شود؛ در غیر این صورت از گروه اخراج خواهید شد."`
  - EN: `"{emoji:captcha} To keep this group spam-free, please tap the button below within a few minutes to unlock chatting — you'll be removed automatically if you don't."`
  - This surfaces the timeout consequence up front instead of only after the fact, which is a real UX improvement for a high-stakes, one-shot moment (a confused new member who doesn't click in time gets kicked with no warning under the current copy).

#### T1-C. `em.forced_join_prompt` — button label vs body text redundancy

- **Current:** `"{emoji:megaphone} جهت ادامهٔ فعالیت، در کانال زیر عضو شده و دکمهٔ تأیید را بزنید:\n{emoji:pointer} %[1]s"` (FA) with a separate button `em.forced_join_button` = `"عضو کانال شدم {emoji:success}"` ("I have joined").
- **What's weak:** minor but real — the body text says "دکمهٔ تأیید را بزنید" ("tap the confirm button") while the actual button text is "عضو کانال شدم" ("I have joined"), a mismatched cross-reference between the message and the control it's describing. A user scanning for a button labeled "تأیید" (confirm) may hesitate.
- **Proposed fix:** align the body text's description with the actual button label instead of a generic "confirm" reference — FA: `"...و روی «عضو کانال شدم» بزنید:"`; EN: `"...then tap “I have joined” below:"`. No placeholder changes.

#### T1-D. Ban/mute/kick/unban confirmations — add the numeric ID as `<code>` per the project's own new standard

- **Current (`cmd.mod_ban_done`, `cmd.mod_ban_done_temp`, `cmd.mod_mute_done`, `cmd.mod_kick_done`, `cmd.mod_unban_done`, `cmd.mod_unmute_done`):** all already correctly use `{mention}` (fixed 2026-08-10 per the map's own comment in `handler.go`), but **none show the numeric user ID**. For a moderation log/audit trail, or for an admin who needs to reference the ID in a support ticket or `/unban <id>` command elsewhere, the ID is currently invisible.
- **Verified call site:** `services/command-handler/cmdhandler/modconfirm.go:62-82` (`modActionConfirmText`) already has `targetID int64` in scope for every one of these calls — adding `<code>%[N]d</code>` to each template requires **zero new plumbing**, just adding `targetID` as an extra `locale.T`/`TSafeHTML` argument at each of the ~7 call sites in that function, and adding a `%[2]d` (mention is pulled out separately, so it becomes argument 1 of the *remaining* args per the project's own numbering convention) to each template.
- **Proposed rewrite, e.g. `cmd.mod_ban_done`:**
  - FA: `"{emoji:denied} <b>مسدودسازی کاربر</b>\n{emoji:arrow_right} کاربر {mention} (<code>%[1]d</code>) برای همیشه از گروه <b>مسدود (بن)</b> شد."`
  - EN: `"{emoji:denied} <b>User Permanently Banned</b>\n{emoji:arrow_right} {mention} (<code>%[1]d</code>) has been permanently <b>banned</b>."`
  - Same pattern for `cmd.mod_ban_done_temp` (ID becomes `%[2]d` there since `%[1]s` is already the duration — **verify final numbering against the real Sprintf call**, this is exactly the "BADINDEX" risk the brief warned about, so the execution phase must update `modconfirm.go`'s argument list and the template's `%[N]` indices together, in the same commit), `cmd.mod_mute_done`, `cmd.mod_kick_done`, `cmd.mod_unban_done`, `cmd.mod_unmute_done`.

#### T1-E. `cmd.warn_notice` — same ID treatment, plus the reason should be visually separated

- **Current:** `"{emoji:warn} <b>ثبت اخطار رسمی</b>\n{emoji:arrow_right} کاربر {mention} یک اخطار دریافت نمود. (<b>%[1]d/%[2]d</b>)\n%[3]s"` — `%[3]s` is the (possibly-empty) reason string, appended as a bare trailing line with no label, so when a reason *is* given it looks like a stray sentence, and when it's empty it just leaves a blank line.
- **Proposed fix:** label the reason line explicitly and conditionally (Go-side change to only include the line when non-empty — already implementable since the caller builds the string via `fmt.Sprintf`-backed `locale.T`, so an execution-phase change would branch on `reason == ""` in `warn.go` and select between a with-reason and without-reason key, OR the reason line can gain a bullet prefix so an empty `%[3]s` at least degrades to a harmless empty trailing line rather than looking broken):
  - FA: `"{emoji:warn} <b>ثبت اخطار رسمی</b>\n{emoji:arrow_right} کاربر {mention} (<code>%[1]d</code>) یک اخطار دریافت نمود. (<b>%[2]d/%[3]d</b>)%[4]s"` where the Go call site prefixes the reason with `"\n{emoji:arrow_right} علت: "` only when non-empty, else passes `""`.
  - Mirrors in EN.
  - Flag for execution phase: this needs a small `warn.go` change (the caller `services/command-handler/cmdhandler/warn.go:77`, already grepped) to build the conditional suffix before calling `locale.T`.

#### T1-F. `cmd.panel_header` — functional but doesn't orient a first-time admin

- **Current:** `"{emoji:panel} <b>داشبورد مدیریت و تنظیمات گروه</b>\n<i>جهت اعمال پیکربندی، بخش موردنظر را انتخاب فرمایید:</i>"` / `"{emoji:panel} <b>Group Security Dashboard</b>\n<i>Select a category to customize:</i>"`.
- **What's weak:** low priority relative to the above, but noted because it's the entry point to the entire settings surface. Currently identical wording regardless of whether the group has 0 configured locks (brand new) or 20 (mature). A first-time admin opening `/panel` right after `/setup` has no indication of "here's what's already on by default" vs. what's their choice to make.
- **Proposed direction (Tier 1 because of visibility, but genuinely optional — do not block on this):** consider a one-line dynamic status under the header (e.g. "۸ قفل فعال · ۲ توصیه در دسترس" / "8 locks active · 2 recommendations available") reusing data the panel already computes for `cmd.panel_menu_recommendations`'s `%[1]d` count. This is a scope call for the execution phase, not a pure copy fix — flagging as a direction, not a locked-in rewrite.

### Tier 2 — Wall-of-text → inline button opportunities

#### T2-A. Review Queue entries (`cmd.rq_entry_line`) — add a "Reveal" button next to Approve/Dismiss

- **Current:** each pending violation renders via `censorDetail()` (`services/command-handler/cmdhandler/censor.go`), which masks profanity with `*` characters before display — `cmd.rq_entry_line`: `"{emoji:bullet} <b>#%[1]d</b> %[2]s — <i>%[3]s</i> (کاربر: {mention})"`, and gets a 2-button row today: `cmd.rq_approve_btn` / `cmd.rq_dismiss_btn` (verified in `services/command-handler/cmdhandler/reviewqueue.go:24-31` — each entry already produces its own `[]inlineButton` row keyed by `e.ID`).
- **What's weak:** this is exactly the wall-of-masked-text case named in the brief — an admin reviewing a profanity flag sees `کلمه فیلترشده: ***` and has no way to judge whether the automated flag was correct without already knowing what was said.
- **Proposed button:** add a third button, `cmd.rq_reveal_btn` (new key), e.g. FA `"نمایش متن اصلی {emoji:eye}"` / EN `"Reveal Original {emoji:eye}"` (note: `eye`/`spoiler` fallback emoji `👁` already exists in `settings/emoji.json` as `spoiler` — reuse that registered name rather than adding a new emoji entry), added to the same button row as Approve/Dismiss in `reviewqueue.go`. **Callback behavior (shape only, not full wiring):** a new callback prefix (parallel to `panelReviewApprovePrefix`/`panelReviewDismissPrefix`) that re-renders the same row with the uncensored `e.Detail` substituted in-place — an ephemeral reveal (e.g. via `answerCallbackQuery`'s alert/toast, so the plaintext appears only to the admin who tapped it, not broadcast to the whole panel view) is the safer UX than editing the shared panel message text, since multiple admins may be looking at the same panel.
- Same treatment applies to `cmd.warns_line`'s use of `censorReason()` (`services/command-handler/cmdhandler/lists.go:57`) if warn reasons are ever profanity-derived — lower priority since warns list is a read-only view with no existing per-row button row to extend.

#### T2-B. `cmd.help_locks_text` — comma-dump of ~25 lock names

- **Current:** `"{emoji:bullet} <b>رسانه‌ها:</b> عکس، فیلم، گیف، استیکر، ویس، آهنگ، فیلم سلفی، فایل، نظرسنجی، مخاطب، لوکیشن\n{emoji:bullet} <b>متنی:</b> انگلیسی، فارسی، حروف سیریلیک، متون زالگو، اموجی مکرر، منشن، فحش\n{emoji:bullet} <b>سیستمی:</b> ..."` — three long comma-separated lists.
- **What's weak:** this is pure documentation text (not a settings screen — the actual toggles already live in `/panel`'s button-driven lock menus, confirmed via `panel.go`'s `serviceLockToggles`/`textLockToggles`-style toggle arrays), so a full button redesign is lower-value here than in T2-A. Still, `cmd.help_locks_index` already exists as a "tap any lock to see detail" entry point (`cmd.help_lock_detail` is a per-lock templated card) — the comma-dump in `help_locks_text` appears to be a **redundant, older summary view sitting alongside the newer per-lock button index**, likely a leftover from before `help_locks_index` was built.
- **Proposed fix:** shorten `cmd.help_locks_text` to a one-line pointer instead of restating all ~25 names as prose, since `cmd.help_locks_index` already provides the interactive/button version of the same information: FA → `"{emoji:lock} <b>مرکز راهنمای قفل‌ها</b>\n─── ❖ ───\nقفل‌ها به سه دسته تقسیم می‌شوند: رسانه، متن و سیستمی. برای دیدن جزئیات هر قفل، از فهرست زیر یکی را انتخاب کنید."` EN mirrors. This turns a 6-line wall of comma-separated words into a 2-line pointer toward the button-based `help_locks_index`, which the code already supports.

#### T2-C. `cmd.setup_locks_block` — 8-line static bullet list confirming defaults

- **Current:** 8 lines, each `"{emoji:success} <lock name> فعال شد"` / `"<lock name> enabled"`, sent once at `/setup` time.
- **What's weak:** correct information, but delivered as inert text right when the new admin has the most reason to want to *act* on it (e.g. immediately turn one of these off, or jump to the panel to see more). No call-to-action.
- **Proposed button:** append a single inline button row under this message: `cmd.setup_open_panel_btn` (new key) — FA `"باز کردن پنل تنظیمات {emoji:panel}"` / EN `"Open Settings Panel {emoji:panel}"` — wired to the same panel-open flow `/panel` already uses. Converts a dead-end confirmation into a one-tap path into configuration.

#### T2-D. `cmd.help_topic_auto_lock` / `cmd.help_topic_character` / `cmd.help_topic_flood` etc. — command-syntax-as-prose

- **Current pattern (repeated across ~15 `cmd.help_topic_*` keys):** e.g. `cmd.help_topic_character`: `"...{emoji:arrow_right} تنظیم: <code>حداکثر کاراکتر ۱۰۰</code>\n{emoji:arrow_right} حذف: <code>حداکثر کاراکتر off</code>"` — teaches the admin a raw text command to type, with a hardcoded example value (100).
- **What's weak:** functional (Telegram groups are text-first, so teaching the raw command is not wrong), but for the handful of these that are pure on/off or numeric-value settings **already exposed as toggles in `/panel`** (character limit, flood threshold, captcha timeout — confirmed present in `settings.label.*` and the toggle panels), the help text could point at the panel control instead of, or in addition to, the raw command — consistent with how `cmd.help_adv_text` already does (`"مدیریت از طریق: پنل ← تنظیمات پیشرفته"`).
- **Recommendation:** flag as a Tier 3 batch item (see below) rather than rewriting each of the ~15 keys individually here — the fix is mechanical (append a "یا از پنل: ..." pointer) and best done as one pass across the whole `cmd.help_topic_*` family for consistency, not key-by-key.

### Tier 3 — Batched categories for a closer pass (not itemized in this report)

1. **`cmd.help_topic_*` family (~30 keys)** — as T2-D notes, decide project-wide whether each topic should also point at its panel equivalent; currently inconsistent (some do, most don't).
2. **`cmd.settingsui_domain_*` / `cmd.settingsui_status_*` pairs (~28+28 keys)** — the T1/Job-1 "dice" naming collision (Finding #3) suggests this whole pilot-panel vocabulary should be diffed against the live `cmd.panel_toggle_*` vocabulary key-by-key before this "next-gen" panel ships, not just for dice.
3. **`cmd.superpanel_dash_*` labels (~15 keys)** — dashboard metric labels (`"Messages/sec"`, `"AI latency (ms)"`, `"Fast cache service"`) are written for an engineer, not the Super Admin operator persona the rest of the catalog targets; worth a dedicated pass to decide the right technical-depth register for this one screen.
4. **Lottery/points/fun-command copy (`cmd.lottery_*`, `cmd.points_result`, `cmd.leaderboard_*`, `util.price_*`/`util.rate_*`/`util.weather_*`)** — functionally fine, generally the lowest-stakes surface in the bot; batch for a lighter tone/emoji pass rather than line-by-line rewrites.
5. **Federation copy (`cmd.fed*`, `cmd.newfed_*`, `cmd.joinfed_*`)** — consistent and correct; only worth revisiting if/when federations get a button-driven panel to match moderation's.
6. **`duration.*` and enum plural strings** — verified correct (Persian numerals don't inflect, English one/other pair is correctly split); no action needed, listed only so the execution phase doesn't re-audit them.

---

## Files referenced (read-only)

- `/home/javad/Desktop/my projct/git/home/claude/antispam/settings/fa.json`
- `/home/javad/Desktop/my projct/git/home/claude/antispam/settings/en.json`
- `/home/javad/Desktop/my projct/git/home/claude/antispam/settings/emoji.json`
- `/home/javad/Desktop/my projct/git/home/claude/antispam/settings/enums.json`
- `/home/javad/Desktop/my projct/git/home/claude/antispam/shared/locale/locale.go`
- `/home/javad/Desktop/my projct/git/home/claude/antispam/services/command-handler/cmdhandler/modconfirm.go`
- `/home/javad/Desktop/my projct/git/home/claude/antispam/services/command-handler/cmdhandler/handler.go`
- `/home/javad/Desktop/my projct/git/home/claude/antispam/services/command-handler/cmdhandler/reviewqueue.go`
- `/home/javad/Desktop/my projct/git/home/claude/antispam/services/command-handler/cmdhandler/censor.go`
- `/home/javad/Desktop/my projct/git/home/claude/antispam/services/command-handler/cmdhandler/warn.go`
- `/home/javad/Desktop/my projct/git/home/claude/antispam/services/command-handler/cmdhandler/panel.go`
- `/home/javad/Desktop/my projct/git/home/claude/antispam/services/command-handler/cmdhandler/panellockmode.go`
- `/home/javad/Desktop/my projct/git/home/claude/antispam/services/action-worker/actionworker/automatedwarn.go`
- `/home/javad/Desktop/my projct/git/home/claude/antispam/services/events-manager/eventsmanager/captcha.go`
- `/home/javad/Desktop/my projct/git/home/claude/antispam/services/events-manager/eventsmanager/forcedjoin.go`
