# Message Engine

Pipeline:
raw update -> normalize -> extract -> cheap rules -> fingerprint -> distributed state if needed -> Rule Engine -> Decision Engine.

MessageContext شامل ChatID/UserID/MessageID/Text/Normalized/Language/URLs/Mentions/Hashtags/Fingerprint/Features است.

Analyzer نباید action اجرا کند.
