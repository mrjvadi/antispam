# Database Schema

PostgreSQL: durable relational state.
MongoDB: archive/evidence where needed.
Dragonfly: ephemeral state/cache.

Entities:
groups, users, memberships, policies, lock_policies, warnings, actions, audit_events, bots, bot_memberships, federations, scheduled_posts, notes, filters.

Per-message durable writes در hot path ممنوع مگر ضرورت مشخص.
