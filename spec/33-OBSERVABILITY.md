# Observability

Metrics:
messages_total
spam_detected_total
command_parse_failures_total
command_ambiguity_total
lock_hits_total
actions_total
telegram_429_total
redis_latency
nats_publish_latency
action_latency
queue_depth
ai_latency

Trace:
Telegram -> Gateway -> NATS -> Analyzer -> Decision -> Action -> Telegram
