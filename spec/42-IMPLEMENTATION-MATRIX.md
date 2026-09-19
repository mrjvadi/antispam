# Implementation Matrix

| Feature | UI | Command | Service | State | Event | Audit | Tests |
|---|---|---|---|---|---|---|---|
| Ban | ✓ | ✓ | Action | DB/Cache | ACTION | ✓ | ✓ |
| Mute | ✓ | ✓ | Action | Cache/DB | ACTION | ✓ | ✓ |
| Warn | ✓ | ✓ | Moderation | DB | VIOLATION | ✓ | ✓ |
| Link Lock | ✓ | config | Rule | Cache | FINDING | ✓ | ✓ |
| Flood | ✓ | config | Message | Dragonfly | FINDING | ✓ | ✓ |
| AntiRaid | ✓ | /underattack | Raid | Dragonfly | RAID | ✓ | ✓ |
| AI Spam | ✓ | config | AI | Queue | AI_DECISION | ✓ | ✓ |
| Welcome | ✓ | ✓ | Welcome | DB | WELCOME | ✓ | ✓ |

Feature بدون این contract کامل محسوب نمی‌شود.
