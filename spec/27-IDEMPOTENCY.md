# Idempotency

Key example:
group_id:user_id:message_id:action:policy_version

States:
PENDING, EXECUTING, SUCCESS, FAILED, UNKNOWN.

UNKNOWN قبل از retry unsafe باید reconcile شود.
