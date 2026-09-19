# Lock Engine

هر Lock دارای detector و policy است.

Detector -> Finding -> Rule Engine -> Decision -> Action

Policy:
enabled, action, severity, threshold, exceptions, cooldown, escalation, allowlist, blocklist, dry_run.

Exceptions می‌توانند Owner/Admin/Exempt/VIP/trusted باشند.

اگر چند Lock روی یک پیام trigger شدند، یک Decision ساخته شود تا یک action چندبار اجرا نشود.
