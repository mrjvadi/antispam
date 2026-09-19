# Global Admin Panel

این پنل برای کنترل کل سرویس است و هیچ تنظیمی را به‌صورت پیش‌فرض از Group Panel به ارث نمی‌برد.

## منوی اصلی
```text
👑 NILGuard Control

📊 داشبورد
🤖 Botها
👥 گروه‌ها
👤 کاربران
🛡 قوانین سراسری
🧠 هوش مصنوعی
📡 NATS
⚡ Dragonfly
🗄 دیتابیس
📋 Audit
🔐 امنیت
⚙️ سیستم
```

## Dashboard
نمایش:
- تعداد گروه‌ها و کاربران
- messages/sec
- spam detections
- actions/sec
- queue depth
- bot health
- NATS/Dragonfly/DB health
- AI latency

## Bot Management
- list/health
- latency/error/429
- permissions
- owned groups
- enable/disable
- transfer groups
- force health check

## Group Management
- search
- details
- owner/admins
- bot
- policy version
- risk
- open Group Panel
- emergency mode

## User Management
- global profile
- reputation
- global ban/unban
- whitelist
- recent violations

## Global Rules
- blocked/allowed domains
- keywords
- spam patterns
- default lock policies
- AI thresholds

## Security Roles
Owner > SuperAdmin > OperationsAdmin > SupportAdmin > Moderator > ReadOnly

هر action باید permission مستقل داشته باشد.
