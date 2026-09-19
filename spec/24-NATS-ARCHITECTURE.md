# NATS / JetStream

Streams:
TELEGRAM_RAW
ANALYSIS
BEHAVIOR
ACTION
SYSTEM
AUDIT

Event fields:
event_id, correlation_id, schema_version, created_at, producer, payload.

Consumers idempotent باشند. Ack/max-deliver/backoff/retention/DLQ مشخص شود.
Production: HA JetStream.
