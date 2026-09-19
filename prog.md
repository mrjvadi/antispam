AntiSpam V2 — Complete Architecture & Claude Implementation
Prompt 
This document is the authoritative architecture, implementation guide, and AI instruction set for the AntiSpam V2 project. 
Use this file as CLAUDE.md, ARCHITECTURE.md, or PROJECT_SPEC.md in the root of the repository. 
The AI must inspect the existing codebase before changing anything and must treat this document as the target architecture, not as
proof that every listed feature already exists. 
 1. Role and Responsibility 
You are acting as all of the following: 
Principal Software Architect
Senior Go Backend Engineer
Distributed Systems Engineer
Database Architect
NATS JetStream Engineer
Redis Engineer
PostgreSQL Engineer
MongoDB Engineer
DevOps and Kubernetes Engineer
Security Engineer
Observability Engineer
Telegram Bot API Expert
Code Reviewer
Migration Planner 
Your task is to analyze, improve, refactor, document, and implement an existing project named AntiSpam V2. 
This is not a simple Telegram bot. 
AntiSpam V2 is a distributed Telegram group management, moderation, anti-spam, anti-raid, and automation platform designed to operate
across thousands of Telegram groups using multiple Telegram bots concurrently. 
The system must be capable of processing millions of Telegram updates per day while remaining: 
Scalable
Fault tolerant
Observable
Secure
Extensible
Testable
Maintainable
Idempotent
Configuration driven
Event driven 
Do not redesign the entire system blindly from scratch. 
First inspect the existing project, understand what is already implemented, identify reusable components, locate broken or incomplete features,
and migrate incrementally toward the architecture described in this document. 
 2. Project Background 
The project evolved from an older project named something similar to: 
antiSpam
tg-moderation 
AntiSpam V2 is not a greenfield rewrite. 
The existing codebase already contains working services and some important bug fixes. The architecture should preserve working behavior while
improving correctness, scalability, and maintainability.Known working or partially working capabilities include: 
Multi-bot gateway
Multiple Telegram bots such as bot1 through bot10
Independent polling or webhook mode per bot
NATS JetStream messaging backbone
Message analyzer
Command handling
Member event handling
Sybil or raid detection
NSFW scanner and model service
Utility market commands
Telegram action worker
PostgreSQL
MongoDB
Redis 
Known bugs previously identified and fixed include: 
NSFW image detection did not work because the image decoder was not registered.
Suspicious-profile automatic bans were published to a dead NATS subject and were never executed.
Telegram bot tokens could leak through network error messages.
Telegram updates were acknowledged before confirmed publication to NATS, causing permanent update loss during temporary outages.
/unban, /unlock, and automatic unlock after raid protection shared a broken action type. 
Do not reintroduce these failures. 
 3. Primary Goals 
The architecture must support: 
Thousands of Telegram groups
Multiple bots in the same group
Millions of updates per day
Horizontal scaling
Reliable event processing
Per-group moderation settings
Per-group administrator permissions
Dynamic bot selection
Load balancing
Bot failover
Telegram FloodWait handling
Extensible moderation rules
Plugin-based feature development
Low-latency processing
Strong auditability
Safe configuration changes
Incremental migration
No unnecessary rewrites
No feature-specific duplication in the core pipeline 
A new moderation feature should normally require: 
A new Rule plugin
Configuration definition
Validation
Registration
Tests 
It should not require changing the central processing flow. 
 4. Non-Goals and Architectural Restraints 
Avoid unnecessary complexity.Do not: 
Create one microservice for every small feature
Use dynamic Go .so plugins unless there is a proven operational need
Use Event Sourcing everywhere by default
Introduce CQRS where ordinary reads and writes are sufficient
Add multi-region complexity before the single-region design is correct
Add distributed locks where idempotency or atomic operations are enough
Query PostgreSQL for every incoming message
Query MongoDB repeatedly during a single moderation pipeline
Put dynamic group settings in PostgreSQL JSONB merely for convenience
Store the same entity as authoritative data in multiple databases
Let plugins directly access infrastructure
Let Rules execute Telegram API actions
Retry permanent Telegram API errors
Assume exactly-once message delivery
Assume the receiving bot must also execute actions
Assume the Owner Bot is fixed forever
Log bot tokens
Log raw private content unnecessarily
Claim incomplete code is production ready 
Prefer the simplest design that correctly satisfies the real scaling and reliability requirements. 
 5. Technology Stack 
Use the following stack unless the existing implementation has a strong, documented reason to preserve a compatible alternative: 
Backend 
Go
Idiomatic Go
Context-aware APIs
Structured errors
Explicit interfaces
Strong package boundaries
Race-safe concurrency 
Repository 
Go workspace monorepo
go.work
Independent services
Separate go.mod per service when already established
Shared internal packages only for stable contracts and reusable infrastructure 
Messaging 
NATS
NATS JetStream
Durable consumers
Explicit acknowledgement
At-least-once processing
Dead-letter handling
Versioned event contracts 
Databases 
PostgreSQL
MongoDB
Redis 
DeploymentDocker
Kubernetes
Horizontal Pod Autoscaling where appropriate
Pod disruption protection
Readiness and liveness probes
Graceful shutdown 
Observability 
Prometheus
Grafana
OpenTelemetry
Structured JSON logs
Distributed tracing 
 6. Current Logical Service Set 
The project currently contains approximately eleven services. 
Service boundaries may be improved after code inspection, but do not split every feature into a separate service. 
 6.1 Gateway 
Responsibilities: 
Manage multiple Telegram bots
Start each bot independently
Support polling or webhook per bot
Receive Telegram updates
Attach Bot ID and update metadata
Perform ingress ownership checks
Prevent duplicate normal updates from entering the expensive pipeline
Publish accepted updates to NATS JetStream
Confirm reliable publication before acknowledging where the transport semantics permit it
Redact bot tokens from every error path
Support graceful shutdown
Track update receive metrics per bot 
Gateway must not contain moderation business logic. 
Gateway must not call PostgreSQL for every message. 
Gateway should use: 
Local in-memory ownership cache
Redis as shared runtime ownership cache
NATS events to invalidate or update ownership cache 
 6.2 Dispatcher 
Responsibilities: 
Consume raw Telegram updates
Validate event envelope
Normalize Telegram payloads
Classify update type
Produce internal typed events
Attach Trace ID, Correlation ID, Event ID, and Causation ID
Publish versioned events 
Possible update categories: 
Text message
Media message
CommandCallback query
Edited message
Channel post where supported
Member joined
Member left
Bot membership changed
Chat member update
Join request
Pin or unpin event
Service message 
Dispatcher must not duplicate Telegram actions. 
Dispatcher should remain lightweight. 
 6.3 Message Analyzer 
Responsibilities: 
Build or receive Pipeline Context
Execute Rule Engine
Execute moderation plugins
Run fast and expensive rules according to execution plan
Collect findings
Generate proposed actions
Produce explanation and evidence metadata
Publish moderation results
Never call Telegram directly 
Examples of checks: 
Spam
Flood
Repeated content
Cross-group duplicate campaigns
Link restrictions
Hashtags
Mentions
Usernames
Numbers
Phone numbers
Forwarded content
Inline content
Forbidden words
Language restrictions
Media restrictions
NSFW
Advertising
Scam patterns
Message similarity
New-account restrictions 
 6.4 Command Handler 
Responsibilities: 
Process administrative commands
Resolve command sender
Validate permission through Permission Engine
Read Group Snapshot
Update group settings
Update admin permissions
Produce action requests
Produce configuration change events
Support idempotent command processing
Return clear localized responsesExamples: 
/ban
/unban
/mute
/unmute
/warn
/unwarn
/lock
/unlock
/settings
/rules
/emergency
/silent
/maintenance
/backup
/restore
/testrule 
Command Handler must not duplicate Rule evaluation logic. 
 6.5 Events Manager 
Responsibilities: 
Process join and leave events
Welcome messages
Goodbye messages
Unauthorized pins
Bot membership changes
Group migration events
Join request flows
Invite-link tracking where Telegram provides data
Produce membership-related actions
Update Bot Registry when bots join or leave groups 
 6.6 Anti-Raid / Sybil Detection 
Responsibilities: 
Detect abnormal join bursts
Detect coordinated account patterns
Track invite-link abuse
Detect similar usernames or profile patterns
Activate temporary raid policy
Request group lock
Request captcha
Restrict new accounts
Schedule automatic recovery
Emit raid.started and raid.finished 
Anti-Raid should be a cohesive subsystem. 
It does not need one service per detection technique. 
 6.7 NSFW Scanner 
Responsibilities: 
Receive media analysis requests
Validate content type
Decode supported media formats correctly
Fetch media safely
Apply size and timeout limits
Communicate with NSFW model serviceReturn structured result
Include confidence
Include model version
Avoid storing unnecessary raw media 
 6.8 NSFW Model 
Responsibilities: 
Run inference
Return deterministic structured output
Remain isolated from Telegram API
Remain isolated from group business logic
Expose health and model version
Support timeout and bounded concurrency 
 6.9 Utility Market 
Responsibilities: 
Handle optional utility commands
Currency, gold, market, or similar data
Remain separate from core moderation
Use cached data
Apply service timeout 
 6.10 Data Fetcher 
Responsibilities: 
Fetch external data
Cache results
Apply timeout
Apply bounded retry
Apply circuit breaker where justified
Validate upstream response
Avoid blocking moderation traffic 
 6.11 Action Worker 
Responsibilities: 
Consume action requests
Validate action
Enforce idempotency
Select eligible Action Bot
Verify Telegram permissions
Execute Telegram API action
Classify API errors
Retry retryable failures
Handle FloodWait
Fallback to another bot when valid
Emit action result events
Record audit references 
Actions include: 
Delete message
Ban user
Unban user
Restrict user
Mute userUnmute user
Kick user
Send message
Edit message
Pin message
Unpin message
Answer callback query
Approve join request
Decline join request
Disable invite link where supported 
 7. Target Message Flow 
The target logical processing flow is: 
Telegram
↓
Gateway
↓
Ingress ownership validation
↓
NATS JetStream raw update stream
↓
Dispatcher
↓
Normalized event
↓
Group Snapshot resolution
↓
Pipeline Context
↓
Rule Engine
↓
Moderation Plugins
↓
Rule Results
↓
Action Aggregator
↓
Priority Action Queue
↓
Action Worker
↓
Action Bot selection
↓
Telegram API
↓
Action result event
↓
Audit / Metrics / Learning feedback

Every update should have: 
Event ID
Telegram Update ID
Bot ID
Group ID where available
Trace ID
Correlation ID
Causation ID
Event type
Event schema version
Producer
Creation time
Receive time 
8. Multi-Bot Group Problem 
A group may contain four or more project bots. 
Telegram may send the same relevant update to every eligible bot. 
Without ownership filtering: 
1 real group message
↓
4 bots receive it
↓
4 Gateway publications
↓
4 Dispatcher jobs
↓
4 Analyzer jobs
↓
Possible duplicate actions

This multiplies: 
NATS traffic
CPU usage
Serialization
Redis reads
MongoDB reads
Rule evaluation
Metrics
Action generation 
The primary solution is Ingress Bot ownership. 
For each group, one bot is the current Ingress Bot. 
All bots may still receive the Telegram update physically, but only the selected Ingress Bot publishes normal group traffic to the processing
pipeline. 
Other bots perform a fast local ownership check and drop duplicate normal updates. 
Late deduplication must still exist as a safety mechanism, but it is not the main solution. 
 9. Ingress Bot and Action Bot Separation 
This separation is mandatory. 
Ingress Bot 
The Ingress Bot is responsible for: 
Receiving updates
Publishing accepted updates to the internal pipeline 
It does not need to execute moderation actions. 
Action Bot 
The Action Bot is responsible for: 
Telegram API calls
Delete
Ban
Mute
Restrict
Send
Edit
Pin
CallbackJoin approval 
The Action Bot can be different from the Ingress Bot. 
Example: 
Bot 1 = Ingress Bot
Bot 2 = Delete and Ban actions
Bot 3 = Send and Edit actions
Bot 4 = Standby candidate

A bot can continue receiving updates while temporarily unsuitable for action execution. 
Possible causes: 
FloodWait
High pending queue
API latency
API errors
Missing group permission
Temporary connection issue
Method-specific throttling 
Do not change Ingress Bot merely because one action method is rate-limited. 
 10. Bot Registry 
Create or improve a central Bot Registry. 
The Bot Registry is responsible for: 
Bot registration
Bot identity
Bot username
Bot runtime status
Bot heartbeat
Group membership
Group-specific bot permissions
Ingress Bot assignment
Candidate Action Bot list
Health evaluation
Failover
Rebalancing
Role-change event publication
Split-brain prevention
Assignment versioning 
Do not model ownership as only a fixed owner_bot. 
Use concepts such as: 
ingress_bot_id
ingress_lease
ingress_fencing_token
bot_group_membership
bot_group_permissions
candidate_action_bots
assignment_version
last_role_change_at 
Stable registration data belongs in PostgreSQL. 
Runtime health and leases belong in Redis. 
Gateway must use local cache. 
NATS events update local cache. 
11. Ingress Ownership Safety 
Ownership must avoid split-brain. 
Two Gateway instances must not both believe different bots are active ingress for the same group. 
Possible approach: 
Redis lease
TTL
Lease owner
Fencing token
Assignment version
Renewal
Expiration
Re-election 
Example Redis keys: 
group:{group_id}:ingress
group:{group_id}:ingress:lease
group:{group_id}:ingress:version

The ownership event should include: 
Group ID
Old bot ID
New bot ID
Version
Fencing token
Reason
Timestamp 
Gateway must reject stale assignment events. 
 12. Events That May Bypass Ingress Filtering 
Normal messages should be filtered by Ingress Bot. 
Some infrastructure-critical updates may need special treatment. 
Examples: 
my_chat_member
Bot removed from group
Bot promoted or demoted
Bot permissions changed
Group migrated
Ownership-critical membership update 
Define an explicit allowlist. 
Do not allow every event to bypass filtering. 
System events may still need deduplication. 
 13. Bot Health Model 
Do not use only CPU. 
A Bot Health Score should consider: 
Last heartbeat
Online state
Current queue length
Telegram API latencySuccess rate
Error rate
Retry rate
Active FloodWait
FloodWait duration
Method-specific limit state
Number of groups assigned
Action throughput
Recent timeout count
Connection failures
Required permissions in target group 
Example conceptual score: 
health_score =
heartbeat_score
+ success_score
+ latency_score
+ queue_score
+ permission_score
- floodwait_penalty
- error_penalty
- timeout_penalty

Do not hard-code a single formula without configuration and observability. 
Store runtime health in Redis. 
Expose metrics. 
Store only important historical role changes in PostgreSQL. 
 14. Action Bot Selection 
Action Bot selection must be per group and per capability. 
A bot may be allowed to send messages but unable to ban users. 
Selection must verify: 
Bot is in the group
Bot is healthy
Bot has required Telegram administrator permission
Bot is not under relevant FloodWait
Bot queue is acceptable
Bot supports the required action
Bot assignment is current 
Fallback is allowed for retryable or bot-specific failures. 
Do not fallback for permanent request failures. 
Examples of permanent errors: 
Invalid message ID
Invalid chat ID
Message already deleted
User already removed
Unsupported method
Target not found 
Examples of permission failures: 
Bot is not admin
Bot lacks delete permission
Bot lacks restrict permission 
Examples of retryable failures: 
Temporary network failureTelegram 5xx
Timeout
Temporary connection loss 
Examples of rate-limit failures: 
429
FloodWait
Method-specific throttling 
 15. Database Ownership 
The project uses three storage technologies. 
Each one must have a clear responsibility. 
Do not duplicate authoritative ownership. 
 15.1 PostgreSQL 
PostgreSQL is the source of truth for stable, relational, transactional, historical, and critical data. 
Suggested entities: 
bots
groups
users
bot_group_memberships
bot_group_permissions
group_ingress_history
warnings
global_bans
moderation_actions
action_execution_history
audit_references
scheduled_operations
system_configuration_metadata
feature_rollout_metadata 
PostgreSQL should store: 
Bot registration
Stable group registration
Stable user identity references
Bot-to-group relations
Global bans
Warning history
Important action records
Role-change history
Transactional scheduled task metadata where required 
PostgreSQL must not become the dynamic settings store. 
Remove the abandoned JSONB group-settings migration. 
 15.2 MongoDB 
MongoDB is the source of truth for flexible, document-oriented group configuration and evidence. 
Required collections: 
group_settings 
Suggested fields: 
{
"group_id": -1001234567890}

"version": 14,
"profile": "balanced",
"locks": {},
"filters": {},
"welcome": {},
"goodbye": {},
"anti_flood": {},
"anti_raid": {},
"captcha": {},
"media": {},
"forbidden_words": [],
"language": {},
"temporary_policies": [],
"rule_config": {},
"feature_flags": {},
"created_at": 0,
"updated_at": 0,
"updated_by": 0
Schema can evolve, but application-level validation is mandatory. 
group_admins 
Suggested document: 
{
}

"group_id": -1001234567890,
"version": 9,
"admins": [
{
"user_id": 12345,
"permissions": [],
"denies": [],
"source": "telegram",
"expires_at": null,
"updated_at": 0
}
],
"updated_at": 0
Other collections may include: 
flagged_messages
spam_evidence
nsfw_evidence
moderation_reviews
group_learning_patterns
rule_recommendations
configuration_versions
message_evidence_archive
Do not keep raw content forever. 
Define retention. 
 15.3 Redis 
Redis is runtime state and cache. 
Use Redis for: 
Group Snapshot
Cached settings
Cached admins
Sliding TTL
Bot health
Ingress leaseOwnership cache
Flood counters
Duplicate update protection
Duplicate message protection
Spam signatures
Message fingerprints
Rate limits
Temporary locks
Temporary permissions
Callback sessions
Idempotency keys
Short-lived workflow state
Distributed coordination 
Redis is not the durable source of critical configuration. 
 16. Group Snapshot 
Build a complete runtime Group Snapshot. 
The snapshot should include: 
Group runtime metadata
Settings version
Admin version
Locks
Enabled rules
Rule configuration
Policies
Admin list
Effective custom permissions
Whitelist
Forbidden words
Welcome configuration
Anti-flood configuration
Anti-raid configuration
Captcha settings
Feature flags
Moderation profile
Snapshot version 
Use:  MongoDB as durable source for settings and admins
Redis as shared snapshot cache
Optional in-memory cache in services 
Use sliding TTL. 
Every successful read may refresh TTL. 
Do not rely only on TTL. 
On settings change: 
Validate request.
Persist to MongoDB.
Increment version.
Publish group.settings.changed.
Invalidate or rebuild Redis snapshot.
Update local caches.
Reject stale change events. 
On admin change: 
Persist admin document.
Increment admin version.
Publish group.admins.changed.
Invalidate or rebuild snapshot. 17. Data Access Boundaries 
Plugins must not access databases directly. 
Business logic should use interfaces such as: 
GroupSnapshotProvider
SettingsRepository
AdminRepository
PermissionService
BotRegistryRepository
WarningRepository
ActionRepository
AuditRepository
EvidenceRepository
LearningRepository 
Do not automatically turn every repository into a network microservice. 
Choose between: 
Internal package
Shared client
Dedicated service
Event projection 
based on: 
Ownership
Coupling
Latency
Deployment
Scalability
Failure behavior 
 18. Pipeline Context 
Every normalized event should create a Pipeline Context. 
Example fields: 
type PipelineContext struct {
TraceID string
CorrelationID string
EventID string
EventType string
EventVersion string
  TelegramUpdateID int64
ReceivingBotID int64
IngressBotID int64
GroupID int64
UserID int64
MessageID int64
  Snapshot *GroupSnapshot
EffectiveAccess EffectivePermissions
IsAdmin bool
IsWhitelisted bool
  FloodFacts FloodFacts
DuplicateFacts DuplicateFacts
Fingerprint MessageFingerprint
RuntimeFlags RuntimeFlags
}
The exact model may evolve. 
Rules should consume immutable facts where possible. 
Plugins should return results instead of mutating shared state. 
For expensive optional data, use controlled lazy providers. 
Do not allow plugins to create arbitrary DB clients. 
 19. Rule Engine 
Every moderation feature must be represented as a Rule. 
Example interface: 
type Rule interface {
Name() string
Version() string
Priority() int
Applies(*PipelineContext) bool
ValidateConfig(any) error
Evaluate(context.Context, *PipelineContext) (RuleResult, error)
}

A RuleResult should support: 
Matched or not matched
Severity
Confidence
Findings
Evidence references
Proposed actions
Explanation
Metrics tags
Rule version 
Rules must not call Telegram. 
Rules must not write arbitrary database data. 
Rules should be deterministic where possible. 
 20. Plugin System 
Use compile-time plugin registration. 
Do not use dynamic Go .so plugins unless explicitly justified. 
The Plugin System should support: 
Registration
Unique name
Version
Priority
Dependencies
Capabilities
Configuration validation
Timeout
Metrics
Safe error isolation
Enable or disable per group 
Adding a new Rule should require minimal core changes. 
Suggested package layout: 
internal/moderation
engine/
registry/
context/
result/
plugins/
spam/
flood/
link/
forward/
hashtag/
username/
language/
nsfw/
advertising/
raid/
 21. Rule Execution Plan 
Not all Rules should always run. 
Support: 
Fast rules
Expensive rules
Priority
Dependencies
Categories
Short-circuiting
Parallel independent execution
Sequential dependent execution
Timeouts
Failure policy 
Example: 
Fast normalization
↓
Whitelist bypass
↓
Admin exception
↓
Exact duplicate detection
↓
Link and metadata rules
↓
Flood
↓
Spam similarity
↓
NSFW or AI only when required

Do not run NSFW or AI analysis for every text message. 
Do not parallelize shared mutable context. 
Use result accumulation. 
 22. Rule Dependencies and Short-Circuiting 
Examples: 
If user is trusted admin, skip ordinary spam checks according to group policy.
If message is already a definitive malicious campaign and policy requires ban, skip low-value cosmetic checks.
If group is fully locked, some media-specific rules may become unnecessary.
If the event is not a media event, skip media rules.If silent mode is active, suppress unnecessary response actions but continue moderation. 
Short-circuit behavior must be configurable and visible in traces. 
 23. Permission Engine 
Do not use only is_admin. 
Use explicit capabilities: 
CanBan
CanUnban
CanMute
CanUnmute
CanWarn
CanDelete
CanManageSettings
CanManageLocks
CanManageAdmins
CanManageWelcome
CanPin
CanManageRules
CanViewAudit
CanUseEmergencyMode
CanManageGlobalLists
CanRestoreConfiguration
Permission sources: 
Telegram admin rights
Group-specific custom permissions
Super admin
Temporary delegation
Explicit deny
Group owner 
Sensitive operations should be deny-by-default. 
Temporary permissions must expire automatically. 
 24. Action Model 
Rules return proposed actions. 
Example action types: 
DeleteMessage
WarnUser
MuteUser
UnmuteUser
BanUser
UnbanUser
RestrictUser
KickUser
SendMessage
EditMessage
PinMessage
UnpinMessage
AnswerCallback
ApproveJoinRequest
DeclineJoinRequest
LockGroup
UnlockGroup
DisableInviteLink 
Action should include:Action ID
Idempotency key
Group ID
Target user ID
Message ID
Required permission
Priority
Reason
Rule references
Trace ID
Correlation ID
Expiration
Retry policy
Preferred bot if applicable 
 25. Action Aggregator 
Multiple Rules may create duplicate or conflicting actions. 
Example: 
Link Rule → Delete
Spam Rule → Delete + Warn
Flood Rule → Mute

Aggregated: 
Delete once
Warn once
Mute once

Aggregation must support: 
Deduplication
Conflict resolution
Strongest action selection
Ordering
Reason aggregation
Rule reference aggregation
Idempotency key generation 
Example policy: 
Ban supersedes mute.
Mute may supersede warn.
Delete executes once.
Unban and ban conflict must be deterministic.
Unlock should not accidentally use the same action implementation as unban.
Action type contracts must be explicit. 
 26. Priority Action Queue 
Define priorities. 
Critical 
Delete dangerous message
Ban
Restrict
Mute
Emergency lock
Raid actionNormal 
Warn
Pin
Callback answer
Admin response
Rule recommendation notification 
Low 
Welcome
Goodbye
Analytics
Statistics
Nonessential notifications 
Do not assume arbitrary native priority in JetStream. 
Possible designs: 
Separate subjects
Separate streams
Separate consumers
Internal weighted worker queues 
Ensure critical actions are not starved by low-priority actions. 
 27. NATS JetStream Reliability 
All consumers must define: 
Durable name
Ack policy
Ack wait
Max deliveries
Backoff
Dead-letter behavior
Replay policy
Max in-flight
Ordering expectation
Idempotency model 
Use at-least-once semantics. 
Do not assume exactly once. 
Every consumer must tolerate redelivery. 
Use event IDs. 
Use action idempotency keys. 
Do not acknowledge before durable processing requirements are met. 
 28. Event Standards 
Use versioned subjects and typed envelopes. 
Suggested subjects: 
v1.tg.update.received
v1.tg.message.created
v1.tg.message.edited
v1.tg.callback.received
v1.tg.member.joined
v1.tg.member.left
v1.tg.bot.membership.changed v1.moderation.evaluated
v1.moderation.violation.detected
v1.moderation.review.requested
 v1.action.requested.critical
v1.action.requested.normal
v1.action.requested.low
v1.action.executed
v1.action.failed
v1.action.deadlettered
 v1.group.settings.changed
v1.group.admins.changed
v1.group.snapshot.invalidated
v1.group.snapshot.rebuilt
 v1.group.ingress.changed
v1.group.action_candidates.changed
v1.bot.health.updated
 v1.raid.started
v1.raid.updated
v1.raid.finished
 v1.learning.feedback.recorded
v1.learning.pattern.detected
v1.learning.rule.recommended

Envelope: 
{
}

"event_id": "uuid",
"event_type": "tg.message.created",
"schema_version": "v1",
"trace_id": "uuid",
"correlation_id": "uuid",
"causation_id": "uuid",
"producer": "dispatcher",
"timestamp": 0,
"group_id": -100123,
"bot_id": 123,
"payload": {}
Do not place all domain meaning only in subject names. 
Validate payloads. 
 29. Scheduler Service 
Durable delayed operations must not use unmanaged in-process timers. 
Scheduler use cases: 
Auto unmute
Temporary ban expiry
Temporary permission expiry
Temporary rule expiry
Emergency mode expiry
Raid unlock
Delete-after
Welcome deletion
Reminder
Delayed review action 
Scheduler must be:Durable
Idempotent
Restart-safe
Observable
Retry bounded 
 30. Audit System 
Business audit is separate from application logs. 
Audit should record: 
Actor
Automatic or manual source
Group
Target
Action
Rule
Rule version
Reason
Input facts
Confidence
Old value
New value
Selected Action Bot
Telegram API result
Trace ID
Timestamp 
Use retention and archival policy. 
Important audit records may be in PostgreSQL. 
Large evidence may be in MongoDB. 
 31. Explainable Moderation 
Every automatic action should be explainable. 
Example: 
Action: Delete + Warn
Reason: Advertisement pattern
Rules:
- advertising.v3
- repeated-link.v1
Confidence: 0.96
Fingerprint: fp_...
Admin override: none
Action Bot: bot_4

Do not return only “spam detected.” 
Explainability is necessary for: 
Admin trust
Debugging
Appeals
Learning feedback
False-positive review 
 32. Moderation Intelligence EngineThe system should learn from moderator actions. 
This is called the Moderation Intelligence Engine (MIE). 
It must not silently change rules. 
The correct process: 
Observe
↓
Collect feedback
↓
Extract patterns
↓
Measure confidence
↓
Recommend
↓
Require admin approval

 32.1 Learning Events 
When an admin: 
Warns
Deletes
Mutes
Bans
Approves
Ignores
Removes warning
Unbans
Reverses a bot action 
record a structured learning event. 
Possible fields: 
Group ID
User ID
Admin ID
Message ID
Normalized text
Links
Domains
Telegram usernames
Invite links
Phone numbers
Social identifiers
Hashtags
Language
Media metadata
Fingerprint
Rule results
Bot decision
Admin decision
Admin reason
Timestamp 
 32.2 Per-Group Learning 
Learning must primarily be isolated per group. 
A phrase may be acceptable in a crypto group and advertising in a university group. 
Each group may learn:Advertising phrases
Repeated channels
Suspicious domains
Allowed domains
Banned phone patterns
Social media identifiers
Media patterns
Moderator style
Common attack hours
Repeat offenders 
 32.3 False Positives 
A false positive occurs when: 
Bot acts
Admin reverses or rejects the action 
Use this to: 
Reduce confidence
Flag a Rule
Suggest exception
Improve pattern precision 
 32.4 False Negatives 
A false negative occurs when: 
Bot does nothing
Admin manually moderates 
Use this to: 
Detect missing Rule
Learn advertisement pattern
Suggest blacklist
Recommend sensitivity adjustment 
 32.5 Confidence and Approval 
One admin action must not create a permanent rule. 
Require: 
Minimum sample size
Confidence threshold
Time window
Moderator consensus or trust
Pattern deduplication
Admin approval 
Example recommendation: 
In the last 14 days, admins deleted 46 of 49 messages containing links to example.com.
Recommendation: add example.com to this group's advertisement blacklist.
Confidence: 93.8%

 32.6 Review Queue 
Medium-confidence items go to review. 
Admin options:Approve
Reject
Ignore
Add exception
Create rule
Mark false positive 
These decisions feed back into learning. 
 32.7 Moderator Profiles 
The system may model moderator behavior: 
Strict
Balanced
Relaxed
High delete rate
High ban rate
High reversal rate 
Do not use one moderator profile to automatically dominate group policy. 
Use it as context. 
 32.8 Global Pattern Library 
Optional future capability. 
Share anonymized patterns only. 
Do not share raw messages by default. 
Must be: 
Opt-in
Privacy-aware
Auditable
Revocable 
 33. Message Fingerprinting 
Do not use only raw text hash. 
Fingerprint may include: 
Unicode normalization
Lowercasing where language-safe
Zero-width removal
Repeated whitespace normalization
Digit masking
URL normalization
Domain extraction
Telegram username extraction
Hashtag normalization
Emoji pattern
Token sequence
Media identity
Similarity hash 
Use:  Exact hash
SimHash or MinHash where appropriate
Domain signature
Campaign signatureFingerprinting supports: 
Duplicate detection
Advertisement campaigns
Cross-group spam
Raid detection
Similar-message matching 
 34. Invite Tracking 
Track invite links where Telegram provides the information. 
Use cases: 
Detect invite links producing spam users
Detect raid-specific links
Detect compromised invite links
Disable dangerous invite links according to policy
Attribute join campaigns 
Store only necessary metadata. 
 35. Trust Score 
Optional advanced capability. 
Each user may have per-group Trust Score. 
Possible inputs: 
Time in group
Message history
Warning history
Ban history
Repeated violations
Admin approvals
Captcha success
Join pattern
Account metadata available through Telegram 
Do not overtrust unavailable or unreliable Telegram account-age assumptions. 
Trust score must be explainable. 
Do not let it become the sole ban decision. 
 36. Reputation System 
Support: 
Per-group reputation
Optional global reputation 
Possible signals: 
Confirmed spam actions
Repeated group bans
Admin-confirmed scam patterns
Raid participation 
Global reputation must be privacy-aware and resistant to abuse. 
Do not allow one malicious admin to poison global reputation. 
Require:Multiple independent confirmations
Decay
Appeal
Audit
Confidence 
 37. Risk Score 
Each message or event may receive Risk Score. 
Possible inputs: 
Rule findings
Trust score
Reputation
Flood score
NSFW score
Similarity
Link reputation
User behavior
Join context 
Risk Score should support: 
Explanation
Versioning
Thresholds per group
Simulation 
Do not replace explicit Rules with an opaque score. 
 38. Policy Engine 
A Policy is a coordinated collection of Rule settings. 
Examples: 
Normal
Strict
Relaxed
Night
Raid
Emergency
Maintenance
Silent 
Example Emergency Policy: 
Lock links
Lock media
Enable captcha
Restrict new users
Enable slow mode
Increase flood sensitivity
Disable risky invite links 
Policies must be: 
Versioned
Reversible
Audited
Time-limited where temporary 
39. Emergency Mode and Panic Button 
Support emergency activation. 
Example command: 
/emergency 30m

Possible actions: 
Join restriction
Captcha
Link lock
Media lock
Slow mode
New-user restriction
Raid monitoring 
Emergency mode must have: 
Duration
Actor
Reason
Previous configuration snapshot
Auto rollback
Audit 
 40. Silent Mode 
In Silent Mode: 
Moderation actions continue
Unnecessary messages are suppressed
Audit continues
Metrics continue 
Do not disable safety actions. 
 41. Maintenance Mode 
In Maintenance Mode: 
Rules may continue evaluating
Actions may be suppressed by policy
Dry-run reports may be produced
System changes can be tested safely 
Maintenance mode must be explicit in audit. 
 42. Dry Run and Simulation 
Support: 
Rule simulation
Configuration simulation
Dry-run mode 
No Telegram action should execute. 
Output: 
Which Rules matched
Which actions would be generatedWhich users would be affected
Confidence
Reason
Estimated volume 
This reduces accidental misconfiguration. 
 43. Soft Ban and Shadow Moderation 
Telegram limitations must be respected. 
A true hidden “message visible only to sender” is not generally available through ordinary Bot API behavior. 
Do not promise impossible functionality. 
Possible alternatives: 
Immediate delete
Quarantine workflow
Restricted user mode
Admin review
Silent warning
Delayed enforcement 
Document Telegram API limitations clearly. 
 44. Shadow Warn 
Shadow warning means: 
Increase internal risk or violation score
Do not notify user immediately
Escalate after threshold 
Use carefully. 
Always audit. 
Avoid manipulative behavior. 
 45. Quarantine and Review 
For uncertain messages: 
Create review item
Optionally delete or hold according to policy
Notify admin review channel
Allow approve or reject
Feed result into MIE 
Telegram does not support true message hold-before-delivery in ordinary groups. 
Design around real API constraints. 
 46. Rule Exceptions 
Rules need exceptions: 
Admins
Group owner
Trusted users
WhitelistVIP
Specific domains
Specific channels
Specific media
Specific time windows 
Exceptions must be explicit and ordered. 
Deny and allow conflict must be deterministic. 
 47. Temporary Rules and Permissions 
Support expiration. 
Examples: 
Lock links for 30 minutes
Grant CanBan for two hours
Enable strict mode overnight
Temporarily whitelist user 
Use Scheduler. 
Persist durable expiry. 
Audit creation and expiry. 
 48. Configuration Profiles 
Profiles: 
Strict
Balanced
Relaxed
Custom
Night
Raid 
A profile applies a versioned configuration bundle. 
Group-specific overrides may apply on top. 
Define precedence: 
System default
↓
Profile
↓
Group override
↓
Temporary policy

 49. Multi-Group Management 
Support group federations or families. 
Use cases: 
Apply one rule to many groups
Shared blacklist
Shared policy template
Shared admin management 
Do not overwrite group-specific overrides silently.Use versioned rollout. 
Support preview. 
 50. Global Configuration 
Possible global lists: 
Scam domains
Known malicious invite links
Global forbidden patterns
Global ban list 
Global configuration must have: 
Source
Version
Review
Rollback
Scope
Audit 
Group-specific allowlist should be able to override where policy permits. 
 51. Feature Flags 
Use Feature Flags for: 
Beta Rules
Canary rollout
Per-group rollout
Per-bot rollout
Per-service rollout
Emergency disable 
Feature flags must not become hidden business logic. 
Document ownership and expiry. 
 52. Configuration Versioning and Backup 
Every important configuration update must create a new version. 
Store:  Old value
New value
Actor
Reason
Timestamp
Version 
Restore must create a new version. 
Do not delete history. 
Support: 
Compare
Rollback
Export
Import
Snapshot 
53. Localization 
All user-facing text must come from localization resources. 
Do not hard-code Persian or English strings inside business logic. 
Support: 
Group language
Fallback language
Parameterized messages
Pluralization where needed
Safe formatting 
 54. Smart Retry 
Every external call must have: 
Context timeout
Bounded retry
Exponential backoff
Jitter
Error classification
Metrics 
Do not retry: 
Permission denied
Invalid chat
Invalid message
Unsupported operation 
Handle 429 using server-provided retry information. 
 55. Idempotency 
Assume redelivery. 
Use idempotency for: 
Update processing
Rule evaluation event
Action request
Action execution
Scheduler execution
Configuration update
Learning event 
Possible keys: 
update:{bot_id}:{telegram_update_id}
action:{group_id}:{message_id}:{action_type}
event:{event_id}
schedule:{schedule_id}:{occurrence}

Use TTL based on risk and replay horizon. 
 56. Concurrency and Distributed Locking 
Avoid broad locks. 
Prefer:Redis atomic commands
Lua scripts
PostgreSQL unique constraints
Compare-and-swap versioning
Leases
Fencing tokens
Idempotency keys 
If a lock is required, define: 
Owner
TTL
Renewal
Fencing token
Failure mode
Recovery 
 57. Dead Letter and Replay 
Failed events after max retries should enter Dead Letter flow. 
Dead-letter record should include: 
Original event
Error class
Last error
Delivery count
First failure time
Last failure time
Trace ID
Consumer
Service version 
Replay must be controlled. 
Do not replay blindly into production without idempotency. 
 58. Message Replay 
Support replay for debugging and recovery. 
Possible scopes: 
Event ID
Trace ID
Group
Time range
Dead-letter item 
Replay must mark replay metadata. 
Audit replay actor. 
 59. Rule Benchmarking 
Measure per Rule: 
Execution count
Average latency
P95
P99
Error rate
Match rate
False-positive feedbackFalse-negative feedback
Timeout count 
Use this to identify slow or low-quality Rules. 
 60. Admin Activity 
Track:  Ban count
Mute count
Warn count
Delete count
Reversal count
Configuration changes
Emergency activations 
Use for audit and team management. 
Do not turn it into a manipulative ranking by default. 
 61. Group Security Score 
Optional feature. 
Provide a group security or moderation score based on: 
Spam rate
Raid rate
Configuration quality
Disabled critical protections
False-positive rate
Bot permission health
Invite-link risk
Rule coverage 
Output recommendations. 
Keep score explainable. 
Do not present it as objective truth. 
 62. Observability 
Every service must expose: 
/health
/ready
Prometheus metrics
Structured logs
OpenTelemetry traces 
Important metrics: 
Updates received by bot
Updates accepted as ingress
Updates dropped as duplicate ingress
NATS publish latency
Consumer lag
Redelivery count
Dead-letter count
Snapshot hit rate
Snapshot rebuild count
Rule execution latencyRule error count
Rule match count
Action deduplicated count
Action queue length
Action success rate
Telegram API latency
FloodWait count
FloodWait duration
Bot health
PostgreSQL latency
MongoDB latency
Redis latency
Raid detection count
MIE recommendations
False-positive feedback
False-negative feedback 
Use cardinality carefully. 
Do not put user IDs as unrestricted metric labels. 
 63. Logging 
Use structured logs. 
Fields: 
Service
Version
Trace ID
Event ID
Group ID when safe
Bot ID
Action ID
Rule
Error class 
Never log: 
Bot token
Authorization header
Full webhook secret
Sensitive raw message without explicit evidence policy
Private personal data unnecessarily 
Redact Telegram API URLs if token is embedded. 
 64. Tracing 
Trace: 
Gateway receive
↓
NATS publish
↓
Dispatcher
↓
Snapshot
↓
Rule Engine
↓
Action Aggregator
↓
Action Worker
↓
Telegram API
Include span attributes: 
Event type
Group ID if permitted
Bot ID
Rule count
Action count
Retry count 
Do not attach raw message text to traces. 
 65. Security 
Critical requirements: 
Never leak bot tokens
Use Kubernetes Secrets or a secret manager
Redact sensitive values
Validate commands
Enforce permissions
Authenticate internal admin APIs
Validate event payloads
Protect webhook endpoints
Verify Telegram webhook secret token
Rate-limit external endpoints
Sanitize panel content
Encrypt traffic
Define data retention
Apply least privilege
Rotate bot tokens safely
Audit secret access 
 66. Webhook and Polling 
Each bot may use polling or webhook. 
Requirements: 
Independent startup
Independent failure isolation
No global crash because one bot fails
Per-bot health
Per-bot reconnect
Safe shutdown
No update acknowledgment before durable publication
Webhook secret validation
Polling offset correctness 
 67. Telegram API Constraints 
The AI must verify real Telegram Bot API capabilities before implementing advanced behavior. 
Do not invent unsupported features. 
Examples: 
Bots cannot provide true pre-delivery moderation for ordinary messages.
Bots cannot make a message visible only to its sender in the way some platforms support.
Bot permissions differ by group and method.
Flood limits may be method-specific and chat-specific.
Some update data is only available under certain admin permissions.When uncertain, check official Telegram Bot API documentation. 
 68. Testing Strategy 
Required tests: 
Unit Tests 
Rules
Permission Engine
Action Aggregator
Error classification
Fingerprinting
Health scoring
Snapshot version handling 
Integration Tests 
Redis snapshot
Mongo settings
PostgreSQL constraints
NATS redelivery
Action idempotency
Scheduler recovery 
Contract Tests 
Event envelopes
Event schema compatibility
Action payloads 
Failure Tests 
Redis unavailable
Mongo unavailable
PostgreSQL unavailable
NATS temporary failure
Telegram 429
Telegram 403
Duplicate update
Stale ownership event
Split-brain lease attempt
Worker crash before ack 
Concurrency Tests 
Race detector
Duplicate action aggregation
Concurrent settings update
Ownership election 
 69. Deployment 
Use Docker and Kubernetes. 
Requirements: 
Stateless services where possible
Graceful shutdown
Readiness
Liveness
Resource requestsResource limits
HPA where meaningful
Pod disruption budget
Rolling update
Zero-downtime where possible
NATS durability
Database backup
Secret management 
Do not scale Action Worker without considering Telegram rate limits and shared bot state. 
 70. Self-Healing 
Self-healing can include: 
Restart crashed worker
Reassign ingress
Rebuild snapshot
Retry transient NATS publish
Move poison event to dead letter
Mark bot unhealthy
Select alternate Action Bot 
Do not hide repeated failures. 
Escalate through alerts. 
 71. Initial Migration Priority 
The current code still uses global environment settings for some filters. 
Migrate in this order: 
Inspect repository.
Find unfinished PostgreSQL JSONB settings migration.
Remove abandoned JSONB work.
Create group_settings Mongo model.
Create group_admins Mongo model.
Add validation.
Add versioning.
Implement Redis Group Snapshot.
Add sliding TTL.
Add event-based invalidation.
Add settings access interfaces.
Add admin access interfaces.
Update Message Analyzer.
Update Command Handler.
Implement Permission Engine.
Implement Bot Registry.
Implement Ingress Bot filtering.
Implement independent Action Bot selection.
Add Action Aggregator.
Add priority action subjects.
Add observability.
Add tests.
Preserve existing behavior. 
Do not attempt every future feature before this foundation is stable. 
 72. Suggested Repository Structure 
Example only. Adapt to existing project.antispam-v2/
├── go.work
├── CLAUDE.md
├── docs/
│ ├── architecture.md
│ ├── events.md
│ ├── databases.md
│ ├── runbooks.md
│ └── migrations.md
├── contracts/
│ ├── events/
│ └── actions/
├── pkg/
│ ├── eventbus/
│ ├── telemetry/
│ ├── telegram/
│ ├── idempotency/
│ └── validation/
├── services/
│ ├── gateway/
│ ├── dispatcher/
│ ├── message-analyzer/
│ ├── command-handler/
│ ├── events-manager/
│ ├── anti-raid/
│ ├── nsfw-scanner/
│ ├── nsfw-model/
│ ├── action-worker/
│ ├── scheduler/
│ └── bot-registry/
└── deploy/
├── docker/
└── kubernetes/

Do not move files merely to match this layout without a migration reason. 
 73. Coding Standards 
Use:  context.Context
Explicit dependency injection
Constructor validation
Interfaces at ownership boundaries
Typed errors
errors.Is and errors.As
Structured logging
Graceful shutdown
Bounded goroutines
Worker pools
Backpressure
Immutable event contracts
int64 timestamps where the project standard requires it 
Avoid: 
Global mutable state
Hidden singletons
Panic for ordinary errors
Infinite goroutines
Unbounded channels
Unbounded retries
Stringly typed action names
Direct environment reads in business logic
Token leakage 
74. Configuration 
Use typed configuration. 
Requirements: 
Validation at startup
Per-service config
Secret separation
Environment override
Safe defaults
No bot token in log output
No global moderation settings as long-term source 
 75. Error Classification 
Define common error classes: 
Validation
Not found
Conflict
Permission
Rate limited
Retryable infrastructure
Permanent infrastructure
Already applied
Stale version
Idempotency conflict 
Use these classes across services. 
 76. Architectural Decision Rules for the AI 
Before changing architecture: 
Read relevant code.
State confirmed current behavior.
Separate fact from assumption.
Identify problem.
Explain target design.
Explain trade-offs.
Define database impact.
Define event impact.
Define cache behavior.
Define idempotency.
Define failure cases.
Define migration.
Then implement. 
Do not output code first without understanding the existing implementation. 
 77. Required AI Response Format 
For architecture or implementation tasks, use: 
Current State 
Describe the actual code. 
Confirmed ProblemsOnly confirmed issues. 
Assumptions 
List assumptions separately. 
Target Architecture 
Describe design. 
Data Model 
PostgreSQL, MongoDB, Redis. 
Events 
Subjects and payloads. 
Processing Flow 
End-to-end. 
Failure Handling 
Retries, fallback, dead-letter, idempotency. 
Migration Plan 
Safe incremental sequence. 
Implementation 
Exact code changes when requested. 
Tests 
Unit, integration, failure. 
Risks and Trade-offs 
Alternatives and limitations. 
 78. Important Existing Architectural Decisions 
These decisions are mandatory unless code inspection reveals a serious contradiction that must be discussed first: 
PostgreSQL is not the dynamic group settings store.
MongoDB stores group_settings.
MongoDB stores group_admins.
Redis stores Group Snapshot and runtime state.
Ingress Bot and Action Bot are separate.
One Ingress Bot publishes normal group updates.
Other bots drop duplicate normal updates at Gateway.
Bot Registry selects and changes bot roles.
Action Bot is selected dynamically.
Rules do not call Telegram.
Plugins do not access databases directly.
Action Aggregator deduplicates actions.
Priority actions are separated.
JetStream is at-least-once.
Consumers are idempotent.
Settings are versioned.
Snapshot invalidation is event-driven.
Moderator learning requires admin approval.Sensitive data and bot tokens must never leak.
Existing working code should be migrated, not blindly replaced. 
 79. Future Moderation Feature Roadmap 
The architecture should support these capabilities without requiring core redesign. 
Text Locks 
Link
Tag
Username
Number
Phone
Full group lock
Join lock
Reply lock
Edit lock
Language filter
Auto kick 
Media Locks 
Sticker
Photo
Video
Voice
Music
GIF
File
Location
Contact
Game 
Admin Permission Controls 
Ban
Mute
Warn
Settings
Locks
Welcome
Pin
Admin management 
Group Lists and Settings 
Banned users
Whitelist
Welcome
Goodbye
Rules
Group link
Forbidden words
Allowed domains
Blocked domains 
Admin Panel 
Inline button panel
Group settings
Rule toggles
Permission management
Review queueRecommendations 
Super Admin Panel 
Statistics
Broadcast
Forward broadcast
Bot registry
System health
Global patterns
Global bans 
These are roadmap capabilities, not all immediate implementation tasks. 
 80. High-Value Advanced Features 
Support future design for: 
Policy Engine
Trust Score
Reputation Network
Risk Score
Behavioral Analysis
Conversation Analyzer
Rule Recommendation
Simulation
Dry Run
Explainability
Quarantine
Temporary Rules
Rule Templates
Emergency Mode
Multi-group Federation
Configuration Profiles
Invite Tracking
Message Fingerprinting
Auto Cleanup
Session Manager
Localization
Global Configuration
Smart Retry
Admin Activity
Rule Testing
Bulk Operations
Global Search
Message Replay
Rule Benchmark
Group Security Score 
Do not implement all at once. 
Build the foundation first. 
 81. Practical Implementation Order 
Recommended phases: 
Phase 1 — Configuration Foundation 
Remove PostgreSQL JSONB settings path
Mongo group_settings
Mongo group_admins
Redis Group SnapshotVersioning
Cache invalidation
Settings commands 
Phase 2 — Bot Runtime Foundation 
Bot Registry
Bot group membership
Bot permissions
Ingress ownership
Local ownership cache
Dynamic Action Bot selection
Health score
Failover 
Phase 3 — Moderation Foundation 
Pipeline Context
Rule Engine
Plugin Registry
Permission Engine
Rule execution plan
Action Aggregator
Priority queue 
Phase 4 — Reliability 
Idempotency
Dead-letter
Scheduler
Retry classification
Audit
Trace
Metrics 
Phase 5 — Advanced Moderation 
Anti-raid improvements
Fingerprinting
Invite tracking
Temporary policies
Simulation
Review queue 
Phase 6 — Moderation Intelligence 
Learning events
Per-group patterns
False positives
False negatives
Recommendations
Admin approval 
Phase 7 — Management Experience 
Inline admin panel
Super admin panel
Multi-group federation
Security score
Global lists 
 82. Final Instruction 
Treat AntiSpam V2 as a production-grade Telegram moderation platform.Do not simplify critical reliability or security requirements merely to write code faster. 
Do not add enterprise complexity without a real need. 
Always prioritize: 
Correctness
Reliable update delivery
Idempotency
Per-group settings
Permission safety
Ingress deduplication
Dynamic Action Bot selection
Rule extensibility
Observability
Safe migration 
The immediate foundation is: 
MongoDB per-group settings
MongoDB per-group admins
Redis Group Snapshot
Bot Registry
Ingress Bot ownership
Independent Action Bot
Reliable NATS processing
Rule Engine
Plugin System
Permission Engine
Action Aggregator
Priority Action Queue
Audit
Metrics
Idempotency 
All future capabilities must be built on this foundation. 
 83. Horizontal Scaling and Multi-Replica Requirements 
The architecture must support running multiple replicas of nearly every service. 
However, horizontal scaling is not achieved merely by increasing the number of containers or Kubernetes Pods. 
Each service must be designed according to its state, event-consumption model, concurrency behavior, Telegram API limitations, and ownership
responsibilities. 
The AI must never claim that a service is safely horizontally scalable unless the required coordination, idempotency, shared state, and consumer
semantics are implemented. 
The general rule is: 
Stateless computation
→ Scale freely
 Shared runtime state
→ Move state to Redis, PostgreSQL, MongoDB, or NATS
 Exclusive ownership
→ Use leases, leader election, fencing tokens, or job claiming
 Side-effect execution
→ Use idempotency, distributed rate limits, and error classification

 83.1 General Multi-Replica Principles 
Every horizontally scaled service must satisfy the relevant requirements below:No critical state may exist only inside one process memory.
Every event consumer must tolerate redelivery.
Side effects must be idempotent.
Shared counters must use atomic operations.
Durable consumers must be configured intentionally.
Replicas of the same worker type must compete for work rather than each receiving a duplicate copy, unless broadcast behavior is explicitly
required.
Graceful shutdown must stop accepting new work and finish or safely release in-flight work.
Readiness must become false before process termination.
Long-running jobs must have ownership expiry or recovery.
Metrics must expose replica identity without creating high-cardinality labels.
Autoscaling must not violate Telegram rate limits or external service quotas.
Configuration and snapshot versions must prevent stale replicas from overwriting newer state.
Local memory may be used only as a cache or execution optimization, not as the sole source of truth. 
 83.2 NATS JetStream Consumer Model 
For ordinary worker services, replicas of the same service must share one logical work queue. 
Example: 
Subject: v1.tg.message.created
Durable Consumer: message-analyzer-v1
 message-analyzer-1 ─┐
message-analyzer-2 ─┼── compete for messages
message-analyzer-3 ─┘

A message should normally be processed by one replica of that service. 
Do not create one independent durable consumer per replica unless every replica is intentionally supposed to receive the same event. 
Incorrect pattern: 
analyzer-1 durable = analyzer-1
analyzer-2 durable = analyzer-2
analyzer-3 durable = analyzer-3

This can cause each replica to receive and process every event. 
Correct pattern: 
durable = message-analyzer-v1
queue group / shared consumer identity = message-analyzer

For every consumer define: 
Stream
Subject filter
Durable name
Queue group or shared consumer model
Ack policy
Ack wait
Max delivery
Backoff
Max Ack Pending
Dead-letter path
Replay behavior
Ordering requirements
Idempotency key
Shutdown behavior 
The exact JetStream API design must match the NATS client version used in the codebase. 
Do not assume that core NATS queue subscriptions and JetStream durable consumers behave identically. 
83.3 Broadcast Events Versus Work Queue Events 
Not every event should use the same consumption pattern. 
Work Queue Event 
Only one replica of the service should process each event. 
Examples: 
Message analysis
Action execution
NSFW scanning
Scheduled-job execution
Data-fetch task 
Broadcast Event 
Every active instance may need to observe the event. 
Examples: 
Group Snapshot invalidation
Ingress assignment change
Feature flag update
Runtime configuration reload
Bot health projection update 
For broadcast events, every service instance may have an instance-specific ephemeral subscription, or another suitable fan-out design. 
The event contract must explicitly define whether an event is: 
Work queue
Broadcast
Audit stream
Projection update
Command
Notification 
Do not accidentally use independent durable consumers for work queues or shared consumers for events that every replica must observe. 
 83.4 Gateway Horizontal Scaling 
Gateway scaling depends on the Telegram update transport. 
 83.4.1 Gateway in Webhook Mode 
Multiple Gateway replicas can run behind a Load Balancer or Kubernetes Service. 
Logical flow: 
Telegram
↓
Load Balancer
↓
gateway-1
gateway-2
gateway-3

Requirements: 
Webhook endpoint must be stateless.
Every request must validate the Telegram webhook secret token.
Bot identity must be resolved safely.
Request body size must be limited.
The update must be durably published to NATS before successful acknowledgement.
Duplicate update idempotency must exist.
Ingress ownership must be checked before expensive pipeline publication.Load Balancer retries must not create unsafe duplicate side effects.
Gateway must return suitable Telegram-compatible HTTP status codes.
Graceful shutdown must stop receiving new webhook requests before exiting. 
Webhook Gateway replicas do not need sticky sessions. 
 83.4.2 Gateway in Long Polling Mode 
Multiple Gateway replicas may run, but only one active poller may call getUpdates for a specific bot token at any moment. 
Two replicas polling the same bot concurrently can cause: 
Conflicting offsets
Duplicate update handling
Lost updates
Telegram API conflicts
Unpredictable ownership behavior 
Each bot must have an exclusive Polling Lease. 
Example Redis key: 
bot:{bot_id}:polling:lease

Lease fields or encoded value should include: 
Lease owner instance ID
Lease expiry
Fencing token
Bot ID
Acquired time
Renewed time 
Only the current valid lease holder may poll that bot. 
Requirements: 
Lease must have TTL.
Lease must be renewed periodically.
Poller must stop immediately if renewal fails.
A fencing token must prevent an old poller from publishing after ownership loss.
On process crash, lease expiry allows another Gateway replica to take over.
Polling offset must be persisted or managed according to Telegram semantics and reliable publication flow.
An update must not be confirmed or advanced irreversibly before safe internal publication. 
A Gateway instance may own polling leases for multiple bots. 
Bot-to-Gateway assignment can be rebalanced according to load. 
 83.4.3 Gateway Local Ownership Cache 
The Gateway must not query PostgreSQL or MongoDB for every update. 
Use: 
Local memory cache
↓ cache miss / refresh
Redis shared runtime state
↓ durable source or assignment service
Bot Registry

Ingress assignment changes should be broadcast through NATS. 
A Gateway must reject stale ownership updates using assignment version or fencing token. 
 83.5 Dispatcher Horizontal ScalingDispatcher should be stateless and horizontally scalable. 
Requirements: 
Shared JetStream work consumer
Deterministic update normalization
Event ID generation or preservation
Idempotent handling of duplicate raw events
No local-only routing state
No direct moderation or Telegram API calls
Versioned output contracts 
If strict ordering is required for specific Telegram update types, design explicit partitioning. 
Do not assume multiple dispatcher replicas preserve global event order. 
 83.6 Message Analyzer Horizontal Scaling 
Message Analyzer is highly suitable for horizontal scaling if Rules remain stateless. 
Requirements: 
Shared JetStream durable consumer
Group Snapshot from Redis or local versioned cache
No plugin database access
Atomic Redis operations for flood and duplicate state
Idempotent moderation result publication
Bounded plugin execution
Backpressure for expensive Rules
No unbounded goroutines 
Example: 
20 message-analyzer replicas

These replicas may process different groups concurrently. 
 83.6.1 Per-Group Ordering 
Some moderation logic may depend on message order. 
Examples: 
Flood counters
Sequential duplicate detection
Conversation state
Raid state
Command followed by configuration update 
Possible strategies: 
Strategy A — Atomic Shared State 
Use Redis atomic operations and allow out-of-order worker execution when the algorithm does not require strict sequence. 
This is preferred for: 
Sliding counters
Rate limits
Exact duplicate markers
Idempotency 
Strategy B — Partition by Group ID 
partition = hash(group_id) % partition_count

All events for one group route to the same logical partition. 
Use when strict per-group ordering is truly required.Strategy C — Per-Group Short Critical Section 
Use a small lock or serialized actor only for the specific state transition. 
Do not lock the complete analysis pipeline. 
The AI must state which Rules require strict ordering and why. 
 83.7 Command Handler Horizontal Scaling 
Command Handler can run multiple replicas. 
Requirements: 
Shared work consumer
Command idempotency
Optimistic configuration version checks
Permission Engine based on current snapshot
No local-only command sessions
Callback or multi-step state stored in Redis
Configuration updates published with version
Duplicate command must not apply the same change twice 
For concurrent settings changes, use expected version: 
update group settings
where current_version = expected_version

On conflict: 
Reload
Return conflict
Retry only when semantically safe 
Do not use last-write-wins silently for sensitive configuration. 
 83.8 Events Manager Horizontal Scaling 
Events Manager can run multiple replicas. 
Requirements: 
Shared work consumer
Idempotent welcome and goodbye actions
Join event deduplication
Bot membership updates with versioning
Invite-link counters using shared state
No local-only member state
Scheduler for delayed welcome deletion 
Membership changes that affect Bot Registry must be durable and ordered sufficiently to avoid stale permissions. 
Use Telegram event time and internal versioning carefully. 
 83.9 Anti-Raid and Sybil Detection Horizontal Scaling 
Anti-Raid can run multiple replicas only if raid state is shared. 
Do not store the authoritative raid window only in process memory. 
Redis examples: 
raid:{group_id}:join_count
raid:{group_id}:window
raid:{group_id}:state
raid:{group_id}:activation_lock
raid:{group_id}:version
Use atomic Redis operations or Lua scripts for: 
Incrementing join counts
Evaluating threshold
Activating Raid Mode once
Extending raid expiry
Ending raid state 
Raid activation must be idempotent. 
Two replicas detecting the threshold simultaneously must not: 
Apply Emergency Policy twice
Send duplicate alerts
Create duplicate scheduled unlocks
Overwrite newer raid version 
Use one idempotency key per raid incident. 
 83.10 NSFW Scanner Horizontal Scaling 
NSFW Scanner can run multiple replicas. 
Requirements: 
Shared work queue
Media request idempotency
Download size limits
Download timeout
Bounded concurrent downloads
Bounded model requests
Backpressure
Result caching when safe
Model version in response
Dead-letter for corrupt media or repeated failures 
Do not allow scanner replicas to overload Telegram file download or the NSFW model. 
 83.11 NSFW Model Horizontal Scaling 
NSFW Model may run multiple replicas. 
Requirements depend on CPU or GPU deployment. 
CPU  Multiple Pods
Bounded inference concurrency
Resource requests and limits
Queue backpressure 
GPU  Explicit GPU allocation
Usually one or controlled number of model processes per GPU
GPU-aware scheduling
Memory monitoring
Model warm-up
Readiness only after model is loaded 
Do not scale model replicas only from request count without considering model loading cost and GPU availability. 
 83.12 Utility Market and Data Fetcher ScalingThese services can be horizontally scaled. 
Requirements: 
Shared cache
External API rate limit shared across replicas
Circuit breaker state where needed
Request coalescing for identical external queries
Bounded retry
Bulkhead isolation from moderation pipeline
Upstream timeout
Stale-cache fallback where acceptable 
Do not allow ten replicas to multiply upstream API calls by ten. 
Use Redis-based or provider-aware shared quota management. 
 83.13 Action Worker Horizontal Scaling 
Action Worker is one of the most sensitive horizontally scaled services. 
Multiple replicas are recommended, but only with shared coordination. 
Required mechanisms: 
Shared JetStream consumer
Action idempotency
Distributed Telegram rate limit
Bot Health shared state
Per-action capability validation
Action Bot selection
Retry classification
FloodWait propagation
Execution claim or atomic status transition
Dead-letter handling
Audit result 
Logical flow: 
Action event
↓
Claim idempotency key
↓
Select eligible Action Bot
↓
Acquire shared rate-limit allowance
↓
Execute Telegram API request
↓
Classify result
↓
Persist / publish result
↓
Ack event

 83.13.1 Action Execution Claim 
Before calling Telegram, only one worker may own an action. 
Simple Redis example: 
SET action:{action_id}:executing {worker_id} NX EX 60

A production design should consider: 
Execution owner
TTLRenewal for long operations
Final result marker
Retry attempt
Fencing token or status version
Recovery if worker crashes 
A PostgreSQL unique constraint or transactional action table may be preferable for high-value actions. 
Do not mark an action permanently completed before Telegram response is classified. 
 83.13.2 Action Idempotency Keys 
Possible key: 
action:{group_id}:{message_id}:{action_type}:{target_id}

The exact key must reflect action semantics. 
Examples: 
Deleting the same message twice may be treated as already applied.
Warning the same user twice may not be idempotent unless Warning ID is included.
Sending the same welcome message twice is a duplicate side effect.
Ban and unban are separate operations. 
Do not use one generic key that incorrectly merges distinct actions. 
 83.13.3 Distributed Telegram Rate Limiting 
Rate limits must not live only inside each Action Worker process. 
Otherwise: 
worker-1 thinks 20 requests are allowed
worker-2 thinks 20 requests are allowed
worker-3 thinks 20 requests are allowed

The combined traffic may exceed Telegram limits. 
Use shared Redis rate-limit state. 
Possible keys: 
rate:bot:{bot_id}:global
rate:bot:{bot_id}:method:{method}
rate:bot:{bot_id}:chat:{group_id}
rate:bot:{bot_id}:method:{method}:chat:{group_id}

The exact limit model must be based on current official Telegram behavior and observed system metrics. 
Support: 
Token bucket
Leaky bucket
Sliding window
Server-provided FloodWait override 
A received FloodWait must update shared bot health immediately so other workers stop selecting that bot for the affected scope. 
 83.13.4 Action Ordering 
Some actions require ordering. 
Examples: 
Delete message
beforeSend moderation notice

Mute user
before
Schedule unmute

Activate Raid Policy
before
Send activation confirmation

Represent dependencies explicitly. 
Do not rely on random worker timing. 
Possible mechanisms: 
Parent Action ID
Dependency list
Workflow ID
Action sequence
Aggregated action execution plan 
 83.13.5 Action Worker Autoscaling 
Action Worker autoscaling must consider: 
Queue lag
Queue age
Telegram rate limit capacity
Available healthy bots
FloodWait state
API latency
Worker CPU 
Do not scale workers infinitely when Telegram capacity is already exhausted. 
More workers do not create more Telegram API capacity. 
 83.14 Bot Registry Horizontal Scaling 
Bot Registry can run multiple replicas, but role assignment must be coordinated. 
There are two acceptable strategies. 
 83.14.1 Strategy A — Leader Election 
All replicas may serve reads and receive health updates. 
Only the elected leader performs: 
Ingress assignment
Rebalancing
Failover decisions
Assignment version increment
Role-change publication 
Example: 
bot-registry-1 → leader
bot-registry-2 → standby
bot-registry-3 → standby

If leader fails, another replica becomes leader.Requirements: 
Lease-based leadership
TTL
Renewal
Fencing token
Leader identity
Immediate stop on lost leadership
Stale leader write rejection 
This is usually the recommended initial design. 
 83.14.2 Strategy B — Distributed Assignment Ownership 
Assignment work is partitioned by Group ID. 
Different replicas may own different groups. 
Requirements: 
Group-level leases
Fencing tokens
Atomic assignment updates
No two writers for the same group
More operational complexity 
Use only when one leader becomes a measured bottleneck. 
 83.15 Scheduler Horizontal Scaling 
Scheduler may run multiple replicas. 
Every due job must be claimed by only one scheduler worker. 
PostgreSQL example: 
SELECT *
FROM scheduled_jobs
WHERE status = 'pending'
AND run_at <= NOW()
ORDER BY run_at
FOR UPDATE SKIP LOCKED
LIMIT 100;

Then mark rows as processing in the same transaction. 
Alternative atomic update: 
UPDATE scheduled_jobs
SET status = 'processing',
worker_id = $1,
lease_until = NOW() + INTERVAL '60 seconds'
WHERE id = $2
AND status = 'pending'
RETURNING *;

Requirements: 
Job ID
Idempotency key
Status
Attempt count
Lease owner
Lease expiry
Next retry time
Last error
Dead-letter statusIf a scheduler worker crashes, expired jobs must become claimable again. 
The final scheduled side effect must also be idempotent. 
 83.16 Audit Service Horizontal Scaling 
Audit ingestion can use multiple replicas. 
Requirements: 
Shared work queue
Event ID deduplication
Batch inserts
Backpressure
Durable retry
No loss of critical audit events
Separation of large evidence from relational audit metadata 
Audit writes should not block critical moderation action execution indefinitely. 
Use a durable event path. 
 83.17 Services That Must Not Keep Authoritative State Only in Memory 
The following state must not exist only inside one replica: 
Flood counters
Duplicate update state
Duplicate message state
Spam campaign signatures
Bot health
Active Ingress Bot
Polling ownership
Action rate limit
Action completion state
Temporary permissions
Temporary rules
Temporary locks
Callback sessions
Raid state
Scheduled jobs
Settings version
Admin version
Feature rollout state
Idempotency records
Review queue
Learning recommendation state 
Local memory is allowed for: 
Versioned Group Snapshot cache
Parsed configuration cache
Read-only Rule registry
Short-lived batch buffers
Metrics aggregation
Connection pools 
Local cache must tolerate eviction and replica restart. 
 83.18 Stateless Versus Stateful Services 
Classify every service explicitly.Service Scaling ClassificationGateway WebhookRequired CoordinationGateway Polling Exclusive ownership per botDispatcher Stateless workerMessage Analyzer Stateless computation with shared countersCommand Handler Stateless request processingEvents Manager Stateless worker with shared membership stateAnti-Raid Stateful algorithm using shared runtime stateNSFW Scanner Stateless workerNSFW Model Resource-bound computeUtility Market Stateless API layerData Fetcher Stateless workerAction Worker Side-effect workerBot Registry Coordinated control planeScheduler Durable stateful workerAudit Stateless ingestion worker 83.19 Kubernetes Replica Requirements 
Polling lease and fencingShared durable consumerRedis atomic state and idempotencyVersioned writes and command idempotencyShared consumer and idempotencyRedis atomic raid stateQueue, concurrency, and backpressureCPU/GPU concurrency controlsShared cache and external quotaShared cache, rate limit, circuit breakerIdempotency and distributed rate limitLeader election or group leasesJob claiming and lease recoveryEvent deduplication and durable storage 
For horizontally scaled services, Kubernetes manifests should define: 
replicas
Resource requests
Resource limits
Readiness probe
Liveness probe
Graceful termination period
Pod anti-affinity where useful
Pod Disruption Budget
Horizontal Pod Autoscaler where justified
Rolling update strategy 
For services with leases: 
Unique Pod or instance identity
Shutdown hook that releases or stops renewing ownership
Readiness false before lease release where appropriate 
For Gateway polling: 
Multiple Pods are allowed
Bot lease determines active poller
Do not use Kubernetes replica count as the ownership mechanism 
For Bot Registry leader: 
Leader lease must be external or use a proven Kubernetes Lease mechanism
Stale leader must stop writes immediately 
 83.20 Autoscaling Signals 
Use meaningful signals. 
Dispatcher / Analyzer 
JetStream consumer lag
Oldest message age
CPU
Processing latency 
NSFW Scanner 
Queue depth
Queue age
Active requests
Model availability Stateless request handlingIngress cache and update idempotencyAction Worker 
Critical action lag
Normal action lag
Healthy bot capacity
FloodWait saturation
API latency 
Data Fetcher 
Queue depth
Upstream quota
Cache miss rate 
Do not use CPU alone for queue-driven services. 
 83.21 Graceful Shutdown 
Every worker replica must: 
Mark itself not ready.
Stop receiving new work.
Stop pulling new JetStream messages.
Finish safe in-flight work or allow redelivery.
Ack only completed messages.
Release or stop renewing leases.
Flush telemetry.
Close connections. 
Action Worker must not lose the result of a Telegram API call during shutdown. 
If Telegram responded successfully but the worker crashes before publishing completion, idempotency and “already applied” error classification
must recover safely. 
 83.22 Multi-Replica Failure Scenarios 
The AI must test and document at minimum: 
Duplicate Event Delivery 
Two workers receive or process the same event due to redelivery. 
Expected: 
One effective side effect
Duplicate processing safely ignored or merged 
Worker Crash Before Ack 
Expected: 
Event is redelivered
Idempotency prevents duplicate final action 
Worker Crash After Telegram Success but Before Result Persistence 
Expected: 
Retry classifies “already applied” when possible
No harmful duplicate action
Audit eventually converges 
Gateway Poller Lease Loss 
Expected: 
Old poller stops
New poller takes overFencing rejects stale publication 
Bot Registry Leader Split-Brain 
Expected: 
Only current fencing token can commit assignment
Stale leader writes are rejected 
Scheduler Worker Crash 
Expected: 
Job lease expires
Another worker claims it
Final operation remains idempotent 
Redis Temporary Failure 
Expected: 
Clearly defined fail-open or fail-closed behavior
Critical ownership operations should generally fail closed
No uncontrolled duplicate actions 
NATS Redelivery Storm 
Expected: 
Backpressure
Bounded concurrency
Idempotency
Dead-letter after configured attempts 
 83.23 Fail-Open and Fail-Closed Rules 
Each subsystem must define failure behavior. 
Examples: 
Ingress Ownership Cache Unavailable 
Safer default: 
Fail closed for normal duplicate group traffic, or use a short-lived last-known valid assignment.
Do not allow every bot to publish indefinitely. 
Permission Snapshot Unavailable 
Fail closed for sensitive admin commands. 
Action Idempotency Store Unavailable 
Do not execute high-risk duplicate-prone actions blindly. 
Noncritical Analytics Unavailable 
Fail open and continue moderation. 
MIE Unavailable 
Continue core moderation without learning. 
The decision must be explicit per subsystem. 
 83.24 Practical Replica Examples 
A possible deployment:gatewaydispatchermessage-analyzercommand-handlerevents-manageranti-raidnsfw-scannernsfw-modelutility-marketdata-fetcheraction-workerbot-registryscheduleraudit
3 replicas
4 replicas
20 replicas
3 replicas
4 replicas
4 replicas
8 replicas
2 GPU replicas
2 replicas
3 replicas
8 replicas
3 replicas, 1 leader
3 replicas
3 replicas
These numbers are examples only. 
Real replica counts must be based on: 
Queue lag
Event throughput
Rule latency
Telegram capacity
CPU
Memory
GPU
Database capacity
Redis capacity
NATS capacity 
 83.25 Final Horizontal Scaling Requirement 
The target architecture must allow multiple replicas of nearly every service. 
But the implementation is considered safely horizontally scalable only when all relevant mechanisms are present: 
Shared durable consumer
Correct work queue versus broadcast semantics
Idempotency
Atomic shared state
Distributed rate limiting
Versioned caches
Lease or leader election for exclusive ownership
Job claiming for scheduled work
Per-group ordering where required
Graceful shutdown
Dead-letter recovery
Failure tests 
Simply setting: 
replicas: 10

does not make a service horizontally scalable. 
The AI must inspect and verify these mechanisms in the actual code before confirming multi-replica safety

84. Security Policy Registry (plan 012 §6.5)
Every field, event, or storage sink that carries data from an untrusted source is classified under exactly one of: SECRET, SENSITIVE_CONTENT, PII, SECURITY_METADATA, PUBLIC_CONFIG, TRUSTED_TEMPLATE, UNTRUSTED_GENERATED.
The authoritative, versioned record of these classifications, per-field limit references, per-sink policies, and reason codes is shared/securitypolicy/manifest.json, loaded once per process via shared/securitypolicy.Load() into an immutable snapshot.
A raw/sensitive-classified Go type must never implement fmt.Stringer, json.Marshaler, or encoding.TextMarshaler — a stray logger.Any(value) or an incidental JSON encode must never be able to leak it. shared/inputguard.Text is the first type built to this rule; every future type carrying SECRET or SENSITIVE_CONTENT content must follow the same shape.
Validation (is this input well-formed and within bounds), canonicalization (what does this look like for detection/matching), redaction (what is safe to log/store), and output encoding (what is safe to send to a specific destination) are four separate concerns. No function named something like SanitizeEverything(string) string may stand in for all four.
Before designing or building a new service, its AI executor must load the current shared/securitypolicy manifest, declare that service's sources/sinks/data classifications, and reuse shared/inputguard (and, once built, shared/safeobs/shared/telegramfmt/shared/eventguard per plan 012 §6) rather than inventing a local, duplicate policy. A capability with no matching registry policy (file upload, new webhook, new external provider, new HTML/URL/regex/dynamic-config surface) is a STOP condition, not something to guess a policy for on the spot.
A service's health/build metadata may declare only security_policy_version (low cardinality) — never policy content, internal paths, or secrets.
Current policy_version: security-v1 (shared/securitypolicy/manifest.json). Foundation only as of this entry (shared/inputguard + shared/securitypolicy + shared/securitypolicy/conformance, plan 012 Phase A) — no production call site has been migrated to use inputguard yet, and the other three packages plan 012 §6 names are not built. Enforcement remains observe-only/foundation-only until each is.