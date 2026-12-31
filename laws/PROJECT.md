# برگه پروژه: antispam (tg-moderation)

- تاریخ: 2026-12-31 — این برگه از خود کد نوشته شده است (commit f49e6c6)، نه از `prog.md` و `spec/`؛ اختلاف سند با کد در `LAWS.md` و `reports/` ثبت شده است.
- مدل از pack-models: مدل 4، پروژه کامل چندبخشی (ربات تلگرام + سرویس‌های بک‌اند + پنل داخل ربات).
- قانون‌های حاکم: قوانین کلی `../rules-skill/laws/GENERAL-LAWS.md` و 97 قانون خاص همین پروژه در `LAWS.md` (78 approved و 19 draft) و گراف `GRAPH.md`/`GRAPH.json`.

## پروژه چیست و چه کار می‌کند
سیستم تعدیل و آنتی‌اسپم گروه‌های تلگرام با Go: یک باینری و یک image، ولی هر سرویس ماژول مستقل در workspace است و با متغیر SERVICE انتخاب می‌شود. چند ربات می‌توانند به یک ناوگان وصل شوند؛ تنظیمات per-group است و ادمین گروه از فرمان و پنل داخل ربات مدیریت می‌کند. پرداخت و پول در کد نیست؛ امتیاز و قرعه‌کشی سرگرمی بدون پول است.

## کاربرها
- ادمین گروه: setup، پنل، قفل‌ها، گیت ورود، مدیریت اعضا، فدراسیون، نوت و فیلتر، پست زمان‌بندی.
- عضو گروه: پیام می‌فرستد، از گیت ورود (کپچا و عضویت اجباری و اد اجباری) رد می‌شود، فرمان عمومی محدود دارد.
- مالک ناوگان (superadmin و root): superpanel، ربات‌ها و یوزربات‌ها، تنظیمات سراسری، broadcast.
- حساب یوزربات: حساب واقعی تلگرام که از pool فرمان می‌گیرد؛ مرز اعتمادش تصمیم مالک و P0 باز است.

## بخش‌ها و سرویس‌ها (18 سرویس)
- ورودی و رویداد: `services/gateway` (webhook و polling، فقط در ورودی)، `services/dispatcher` (نرمال‌سازی و قفل ساختاری، بدون اجرا)، `services/events-manager` (عضویت و گیت ورود)، `services/orchestrator` (سوکت Docker، فقط 3 عملیات).
- تحلیل و تشخیص: `services/message-analyzer` (قانون و قفل و آنتی‌اسپم)، `services/behavior-analyzer`، `services/group-intelligence`، `services/learning-worker`، `services/sybil-detection` (ضد رید عضویت)، `services/nsfw-model` و `services/nsfw-scanner`.
- فرمان و پنل و متن: `services/command-handler` (34 تعریف فرمان، پنل inline، فدراسیون 9 فرمان)، متن fa/en از کاتالوگ `config/locale` و `shared/locale`.
- اجرا و یوزربات و داده بیرونی: `services/action-worker` (صف action)، `services/userbot-pool` و `services/userbot-login`، `services/data-fetcher` و `services/utility-market` (قیمت و هوا و نرخ)، `services/locale-service`.
- داده و امنیت و تنظیمات: `shared/pgstore` و `shared/mongostore` و `shared/redisstore` و `shared/groupsettings` و `shared/securitypolicy` و `shared/inputguard` و migrationهای `db/migrations` (001 تا 032).
- زیرساخت: docker compose و Caddy و grafana در `infra/`، manifest در `k8s/` (قابل اعمال نیست و مسیر تحویل رسمی تصمیم مالک است)، CI در `.github/workflows/ci.yml`.

## سفر کامل
1. آپدیت تلگرام از gateway وارد می‌شود (webhook با secret یا polling) و خام روی NATS JetStream منتشر می‌شود؛ برای هر گروه فقط ربات صاحب lease ورودی منتشر می‌کند.
2. dispatcher آپدیت را dedup و به رویداد تایپ‌دار ترجمه می‌کند و قفل ساختاری را همان‌جا اعمال می‌کند، ولی خودش روی تلگرام اجرا نمی‌کند.
3. events-manager عضویت و گیت ورود را نگه می‌دارد: عضو تازه mute می‌شود تا همه گیت‌های فعال (کپچا و عضویت اجباری و اد اجباری) تمام شوند.
4. message-analyzer پیام را با قانون و قفل و fingerprint بین‌گروهی می‌سنجد؛ کم‌اطمینان به صف بازبینی می‌رود و dry-run دامنه‌اش تصمیم مالک است.
5. فرمان و کلیک پنل در command-handler با capability نام‌دار مجاز می‌شود و پنل ویرایش همان پیام است.
6. action روی صف action-worker اجرا می‌شود؛ اجرای مستقیم بیرون صف در چند سرویس دیگر هم هست و استثنای نام‌دار قانون ACTION-01 است.
7. داده: Postgres و Mongo منبع حقیقت‌اند و Redis کش و حالت runtime است؛ چند جا Redis منبع حقیقت شده و اشتباه ثبت‌شده است.

## پنل و دکمه
پنل داخل خود ربات است (inline، در گروه و پی‌وی)، نه وب و نه Mini App؛ Mini App در کد نیست و ساختنش تصمیم مالک است. جدول کامل صفحه و دکمه و callback از کد در برگه منشی بخش C استخراج شده و خلاصه‌اش در قانون‌های PANEL-01 تا PANEL-04 و CMD-01 تا CMD-03 است. پنل هر گروه با همان گروه است و superpanel سطح مالک جداست.

## پول
پرداخت، اشتراک و مبلغ در کد نیست و برایش قانون اختراع نشده است. اگر روزی پول بیاید، مدلش تصمیم تازه مالک و دادگاه تازه می‌خواهد.

## مدرک و محدودیت این برگه
- استخراج: 6 برگه منشی روی 937 فایل از 939 فایل مخزن؛ بدنه تک‌تک 299 فایل تست و متن بلند همه کلیدهای locale خط‌به‌خط خوانده نشد و دو فایل log commit‌شده باز نشدند.
- هیچ تست Go اجرا نشد چون go در محیط استخراج نصب نبود؛ «تست موجود» در قانون‌ها یعنی وجود فایل تست، نه سبز بودنش.
- محصول با 14 گروه P0 و 18 گروه P1 ثبت‌شده در `reports/court-report.md` آماده انتشار و فروش نیست.
- تصمیم‌های مالک: 40 تصمیم با گزینه در `reports/owner-decisions.md`.
