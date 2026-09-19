# Lock Catalog

## Structural
FILE: فایل را detect و طبق policy حذف/محدود می‌کند.
PHOTO: عکس.
VIDEO: ویدیو.
GIF: GIF/animation.
STICKER: sticker.
VOICE: voice.
AUDIO: music/audio.
VIDEO_NOTE: video note.
POLL: poll.
CONTACT: contact.
LOCATION: location.
TELEGRAM_SERVICE: service messages.
BOT_JOIN: ورود bot.
BOT_ADDED: اضافه‌شدن bot.
COMMAND: commandهای ممنوع/عمومی.

## Content
FORWARD: forwarded message.
INLINE_BOT: inline bot.
CYRILLIC: متن Cyrillic.
ENGLISH: متن انگلیسی طبق threshold.
PERSIAN: policy زبان فارسی.
ZALGO: combining-mark abuse.
EMOJI_FLOOD: emoji density.
MENTION: mention abuse.

## AntiSpam
LINK: URL؛ allowlist و blocklist.
INVITE: Telegram invite.
HASHTAG: hashtag block/count.
FLOOD: rate per user/group.
REPEATED_MESSAGE: exact normalized hash و TTL.
LONG_TEXT: طول بیش از threshold.
PROFANITY: کلمه/عبارت ممنوع با boundary.
ADVERTISEMENT: commercial intent + URL + reputation + optional AI.
SPAM: aggregate score.
CROSS_GROUP_SPAM: exact hash + SimHash + domain signature.
PHONE: international/Persian/Arabic phone.
EMAIL: email.
SCAM: heuristic/reputation/AI.
PHISHING: link/domain/reputation.
FAKE_ACCOUNT: behavior/reputation؛ نه صرفاً username.
BOT: bot message policy.
USERNAME: username/impersonation.
BIO: profile bio policy.
ZERO_WIDTH: invisible-character abuse.
UNICODE_BYPASS: mixed-script/obfuscation.
NSFW: media/profile classifier.
AI_SPAM: AI classification برای موارد uncertain.

## Default philosophy
content -> DELETE
flood/repeated -> DELETE + escalation
confirmed phishing/scam -> DELETE + stronger escalation
raid -> CAPTCHA/LOCKDOWN طبق policy
language locks -> فقط وقتی explicitly enabled
