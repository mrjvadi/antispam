# Action Engine

Actions:
DELETE_MESSAGE, WARN_USER, MUTE_USER, UNMUTE_USER, BAN_USER, UNBAN_USER, KICK_USER, PROMOTE_USER, DEMOTE_USER, PIN_MESSAGE, UNPIN_MESSAGE, CAPTCHA, RESTRICT.

Flow:
Decision -> Idempotency -> Bot Scheduler -> Telegram -> Outcome -> Audit

Timeout ممکن است UNKNOWN باشد.
