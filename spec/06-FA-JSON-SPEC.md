# fa.json Specification

## Namespaces
common.*, commands.*, errors.*, permissions.*, moderation.*, locks.*, users.*, groups.*, captcha.*, welcome.*, raid.*, ai.*, stats.*, system.*

هر key باید unique و referenced باشد و placeholderهای دقیقاً یکسان داشته باشد.

برای هر action:
- confirm
- success
- failure
- permission_denied
- target_not_found
- invalid_input
- already_applied
- unknown_outcome

نمونه:
```json
{
  "moderation.mute.success": "🔇 {user} به‌مدت {duration} بی‌صدا شد."
}
```
