# Message style guide (plan 091)

This is the first written style guide for `config/locale/fa.yaml` /
`config/locale/en.yaml`. It didn't exist before 2026-08-30 — the
conventions below are extracted from what the ~99 best-formatted keys in
the catalog were already doing organically; this document just makes
them a rule instead of an accident, so new keys stay consistent with old
ones without having to reverse-engineer the pattern from examples every
time.

Referenced from both `fa.yaml`'s and `en.yaml`'s own header doc-comments.
`fa` is authoritative (Persian-first project, `locale.DefaultLang = Fa`);
`en` mirrors its structure and meaning, not necessarily a literal
translation.

## The two message shapes

Every user-facing reply is one of exactly two shapes. Pick by what the
message *is*, not by which command produced it.

### 1. Card — a result (status, lookup, list)

```
{emoji:X} <b>Title</b>

─── ❖ ───

body
```

The divider is written as its own block-scalar line with a blank line
before and after (`'...\n\n─── ❖ ───\n\n...'`) in an ordinary
`ActionSendMessage` reply, where a real `\n` renders as a line break.

**Exception — rich-message (`ActionSendRichMessage`) content**: a bare
`\n` inside one `<p>...</p>` block does *not* start a new line in a
Bot-API-10.1 rich message (confirmed live against this project's own
server — see `currentsettings.go`'s own comment on this); a literal
`<br>` is required instead. `cmd.currentsettings_header`/
`cmd.currentsettings_none_active` correctly use `<br>` for exactly this
reason — that is not a style inconsistency to fix, it's a technical
requirement of the transport their key is rendered through. Only use
`<br>` for content that actually gets sent as a rich message; every
plain-`ActionSendMessage` card uses a real block-scalar `\n`.

Use this for: status commands (`/ping`, `/bot`, `/botstatus`, `/id`,
`/info`, `/chatstatus`), any list output (`/admins`, `/banlist`,
`/mutelist`, `/warns`, `/notes`, `/filters`, `/invitelinks`,
`/violations`), `/panel`'s home screen, `/warnsettings`, `/help`'s index.

A **list body** — more than a couple of names/rows — should be a real
Telegram Bot-API-10.1 `<table>` via `shared/telegramfmt.Table` (see
`services/command-handler/cmdhandler/currentsettings.go` for the first
production example) sent as `models.ActionSendRichMessage`, not lines
joined with `\n`. A short 1-2 item body (e.g. "no admins" or a single
row) can stay plain text inside the card shape above — a table with one
row buys nothing.

### 2. Confirmation — an action just happened

```
› <scope>

›› <what changed>
```

Two lines, always in that order: line 1 names *what this action was
about* (a user via `{mention}`, or the literal word "گروه" for a
group-wide setting change); line 2 states the new state in present tense,
ending in `شد!` / `فعاله` / `است` — never a bare past-tense sentence with
no arrow prefix. This is already how `cmd.exempt_confirm`,
`cmd.addvip_confirm`, and every `lock`/`unlock` confirmation read; it now
applies to every settings-change reply, including the ones that used to
be a single unstructured sentence (`cmd.disable_done`,
`cmd.enable_done`, etc.).

Anything that is neither a card nor a confirmation — a plain usage hint,
an inline validation error — stays a single short sentence, optionally
led by `{emoji:idea}` (hint) or `{emoji:denied}` (rejection). Don't force
either shape onto a one-line error; the two shapes above are for
*results* and *state changes*, not every possible reply.

## Emoji

`{emoji:name}` (resolved against `emoji.yaml`, 74+ registered names) is
the only way to put an icon in a message. A literal Unicode glyph typed
directly into a locale string is **not allowed** except where a
documented technical reason forces it — today that's exactly one place:
`currentsettings.go`'s `actionEmoji()`, which picks a glyph *at runtime*
per lock's enforcement mode and has no premium custom-emoji asset
registered for it. Anywhere else a literal glyph shows up in the catalog
(e.g. `cmd.ping_result`'s hardcoded `🏓`) gets converted to a registry
token, adding one to `emoji.yaml` first if the exact glyph isn't already
registered.

- Section/card headers: `{emoji:X}` matching the command's theme
  (`{emoji:lock}` for lock-related, `{emoji:warn}` for warn-related,
  etc.) — reuse an existing themed token before adding a new one.
- List bullets: `{emoji:bullet}` (plain item) or `{emoji:arrow_right}`
  (a suggested next action / usage example).
- Tips and hints: `{emoji:idea}`.
- Rejections/errors: `{emoji:denied}`.

## HTML

- `<b>` — titles and labels only (card headers, table column headers via
  `telegramfmt.Table`'s own escaping, the bold part of a confirmation's
  scope line if it names a setting).
- `<code>` — literal values: usage patterns (`/joinlottery <id>`),
  example commands, exact setting values.
- `<i>` — asides / secondary notes only. Rare; don't reach for it as a
  second bold.
- Never hand-roll escaping in a locale string or in Go string-building —
  route dynamic content through `shared/telegramfmt.EscapeHTML` (or
  `locale.TSafeHTML` at the call site, which already does this for
  Sprintf args). A locale *template* itself is trusted, authored text and
  needs no escaping of its own literal `<b>`/`<code>` tags.

## Tone

Casual, direct Persian — the voice already dominant in the catalog
("تو لیست فیلترها بود", "همین حالا هم فعاله"), not formal/bureaucratic
Persian. Confirmations end in present-tense certainty: "...شد!",
"...فعاله", never a hedge like "احتمالاً انجام شد". English mirrors the
same directness, not a literal translation of Persian idiom.

## What this does not cover

The ~90 `cmd.help_lock_*` one-line lock descriptions and other reference
text read as a glossary, not a card or a confirmation — they get a
lighter pass (a leading themed `{emoji:X}` + sentence-case cleanup where
missing, per this guide's emoji rule) rather than being restructured into
either shape above.
