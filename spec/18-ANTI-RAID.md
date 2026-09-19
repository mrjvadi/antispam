# Anti Raid

Signals:
join burst, similar names, captcha failures, reputation, message flood, shared fingerprints.

States:
NORMAL -> UNDER_ATTACK -> RECOVERY

Under Attack:
- new-member policy mute/kick/reject
- captcha according to explicit policy
- suspicious invite marking
- TTL recovery
