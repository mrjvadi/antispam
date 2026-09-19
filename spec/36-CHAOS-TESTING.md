# Chaos Testing

Simulate:
Dragonfly outage, NATS node loss, DB slowdown/outage, Telegram 429, Telegram timeout, duplicate delivery, worker restart, shutdown during action.

Expected:
no duplicate destructive action, no silent critical loss, no goroutine leak, recovery.
