# Lock Policy Details

## LINK
URL detection؛ invite جدا؛ allowlist/blocklist.
Default: DELETE.

## INVITE
Telegram group/channel invite.
Default: DELETE.

## ADVERTISEMENT
commercial keywords + URL + CTA + contact + reputation + optional AI.
Default: DELETE when confidence high.

## PHONE
+98/0098/Persian/Arabic digits and international patterns.
Default: DELETE.

## EMAIL
Email detector.
Default: DELETE.

## MEDIA
Photo/video/GIF/sticker/voice/audio/document independent.

## FILE
Extension/size rules؛ executable/archive می‌تواند policy سخت‌گیرانه‌تر داشته باشد.

## FORWARD
Forward detection؛ channel forward می‌تواند policy جدا داشته باشد.

## MENTION
Threshold per message/time window.

## HASHTAG
Blocked tags یا maximum count.

## ZERO_WIDTH
Obfuscation detector؛ legitimate ZWNJ نباید بی‌دلیل حذف شود.

## UNICODE_BYPASS
Mixed scripts/combining abuse/lookalikes.

## FLOOD
Per-user/per-group counter in Dragonfly. Example 5/10s.
Escalation: delete -> warn -> mute.

## REPEATED_MESSAGE
Normalized exact hash + TTL؛ optional SimHash.

## LONG_TEXT
Configurable threshold.

## PROFANITY
Boundary-aware + normalized.

## SPAM
Aggregate findings + optional AI.

## CROSS_GROUP_SPAM
Exact hash + SimHash + domain signature.

## RAID
Join burst + similarity + captcha failure + reputation.
State: NORMAL/UNDER_ATTACK/RECOVERY.

## NSFW
Optional classifier؛ policy must be explicit.

## AI_SPAM
AI for unresolved/uncertain messages.
