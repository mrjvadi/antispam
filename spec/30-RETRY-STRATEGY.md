# Retry Strategy

Exponential backoff + jitter.

Retry فقط برای operationهای idempotent یا reconcileable.

PermissionDenied/InvalidTarget/MalformedCommand retry نشوند.

Telegram timeout = UNKNOWN تا زمانی که reconcile انجام شود.
