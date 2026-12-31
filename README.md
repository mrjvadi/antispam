# tg-moderation — Go Workspace Monorepo

برای راهنمای توسعه و اجرای agentها به `AGENTS.md` و برای معماری مرجع به
`prog.md` مراجعه کنید.

Enterprise-scale Telegram anti-spam system.  
یه binary، یه image، ولی هر سرویس **module مستقل** با `go.work`.

## قابلیت‌ها

همه‌ی تنظیمات **per-group** هستن (MongoDB منبع حقیقت، Redis کش Snapshot).
یه گروه با `/setup` راه‌اندازی میشه و بقیه‌ی تنظیمات از `/panel` مدیریت میشن.

- **قفل‌ها (۲۳ مورد)** — دو مکانیزم مجزا:
  - *ساختاری* (در dispatcher، قبل از انتشار به pipeline حذف میشه): فایل،
    عکس، فیلم، گیف، استیکر، ویس، آهنگ، فیلم‌سلفی، نظرسنجی، مخاطب، مکان،
    سرویس تلگرام، ورود ربات، اد‌کننده‌ی ربات، دستورات عمومی.
  - *محتوایی* (Rule Engine، با severity → action): فوروارد، ربات اینلاین،
    سیریلیک، متن انگلیسی، متن فارسی، متن گلیچ (zalgo)، شلوغی ایموجی، منشن.
- **آنتی‌اسپم** — flood، لینک، هشتگ، فحش، متن طولانی، پیام تکراری درون‌گروهی،
  و اسپم بین‌گروهی با fingerprint (هش دقیق + SimHash + امضای دامنه).
- **گیت ورود** — کپچا (دکمه‌ای، عدد، ریاضی، چندگزینه‌ای، با auto-kick زمان‌دار)،
  عضویت اجباری در کانال، اد اجباری، و کپچای join-request (پیام خصوصی به
  درخواست‌دهنده، تایید/رد از همان ربات). چند گیت هم‌زمان با هماهنگی در Redis
  کار می‌کنن (تا وقتی همه‌ی گیت‌های فعال ارضا نشن، کاربر از سکوت خارج نمیشه).
  کاربر تاییدشدهٔ سراسری (`/verifystats`، `/unverify`) می‌تونه با
  `SkipVerifiedUsers` از کپچای گروه‌های دیگه هم رد بشه.
- **حالت اضطراری (Under Attack)** — `/underattack [مدت]`/`/noattack`: هنگام رِید،
  عضو جدید طبق `EmergencyJoinPolicy` (mute/kick/reject) مدیریت میشه و گیت‌های
  عادی (کپچا و غیره) دور زده میشن؛ وضعیت با TTL در Redis و منقضی‌شدن با
  scheduler اطلاع‌رسانی میشه.
- **ضد رِید** — تشخیص هجوم عضو (burst + الگوی نام مشابه) و قفل خودکار گروه با
  بازگشایی زمان‌بندی‌شده؛ لینک دعوت مقصر هم علامت‌گذاری میشه.
- **معافیت** — کاربر معاف از اقدامات خودکار مصون میشه بدون گرفتن اختیار مدیریتی.
- **نوت و فیلتر** — پاسخ ذخیره‌شده (دستی) و پاسخ خودکار روی کلمه‌ی کلیدی.
- **صف بازبینی** — یافته‌های کم‌اطمینان به‌جای اقدام خودکار برای تایید ادمین
  نگه داشته میشن (`REVIEW_CONFIDENCE_THRESHOLD`).
- **پیشنهادها** — نرخ واقعی رد شدن هر قفل در همون گروه محاسبه میشه و قفلی که
  مدام اشتباه می‌گیره پیشنهاد خاموش‌شدن میده. هیچ‌وقت خودکار اعمال نمیشه.
- **حالت آزمایشی (dry run)** — قوانین اجرا و لاگ می‌شن ولی هیچ اقدام واقعی
  انجام نمیشه.
- **هوش رفتاری (Behavior Intelligence)** — رفتار هر کاربر هم per-group و هم سراسری
  تجمیع میشه (`behavior-analyzer`، بدون ذخیره‌ی متن خام پیام) و در `/finduser` به
  شکل امتیاز ریسک + آمار + رخدادهای اخیر نمایش داده میشه.
- **NSFW** — اسکن تصاویر و پروفایل با مدل ONNX.
- **کاربردی** — قیمت ارز/طلا، نرخ، آب‌وهوا.

### دستورات

منبع حقیقتِ نام دستورها `shared/commands` است — هر دستور یک `ID`
زبان‌مستقل دارد (`commands.go`) و چند trigger (fa/en) که از
`shared/commands/triggers.json` میاد، نه از کد (جزئیات کامل: «کلمه‌های
فرمان» بالاتر). جدول زیر خلاصه است، نه جایگزین رجیستری.

| دسته | دستورها |
|---|---|
| نصب و تنظیم | `/setup` (راه‌اندازی)، `/panel` (پنل — داخل گروه یا پی‌وی، جزئیات پایین‌تر) |
| مدیریت | `/ban` (بن)، `/kick` (اخراج — بن+آنبن فوری، برخلاف بن دائمی)، `/unban`، `/mute` (سکوت)، `/unmute`، `/warn` (اخطار)، `/unwarn`، `/del` (پاک — روی پیام Replyشده یا آیدی عددی، هرگز پیام خود دستور)، `/pin`، `/unpin` (بدون Reply یعنی همه‌ی پین‌ها)، `/purge`، `/spurge` (پاکسازی گروهی، حداکثر ۱۰۰ پیام)، `/promote`، `/demote`، `/admins` |
| اطلاعات | `/info` (اطلاعات)، `/id` (آیدی)، `/settitle` (لقب) |
| قوانین و گزارش | `/rules` (نمایش قوانین گروه — عمومی)، `/setrules`/`/clearrules` (متن + دکمه، با Reply به عکس هم کار میکنه)، `/report` (گزارش پیام Replyشده به ادمین‌ها — عمومی) |
| خوش‌آمد/بدرود | `/setwelcome`/`/clearwelcome`، `/setgoodbye`/`/cleargoodbye` (متن با placeholder مثل `{mention}`،`{group_title}` + دکمه) |
| سیاست فرمان‌ها | `/disable <فرمان>`، `/enable <فرمان>`، `/disabled` (لیست) |
| پشتیبان‌گیری | `/backup`، `/restore` (پیش‌نمایش، با Reply به پشتیبان)، `/restore confirm` (اعمال) |
| مدیریت اخطار/تخلف | `/warns` (اخطارهای کاربر)، `/clearwarns`، `/banlist` (لیست بن سراسری)، `/mutelist`، `/violations`، `/resolveviolation`، `/ignoreviolation` |
| لینک دعوت | `/invitelinks`، `/newlink [نام] [expire=مدت] [limit=عدد] [jr]`، `/revokelink <id>`، `/linkstats <id>` |
| معافیت | `/exempt` (معاف)، `/unexempt` |
| نوت | `/save` (ذخیره)، `/get` (دریافت)، `/notes` (نوت‌ها)، `/clear` (پاک‌کن) |
| فیلتر | `/filter` (فیلتر)، `/stop` (توقف)، `/filters` (فیلترها) |
| تنظیمات مقداری | `/setforward`، `/sethashtag`، `/setinline`، `/setautodelete`، `/setbotmessagededup`، `/setcommandcleanup` و `/setlogchannel`؛ همهٔ مقادیر به‌صورت مستقل برای هر گروه در دیتابیس ذخیره می‌شوند. |
| حالت اضطراری | `/underattack [مدت]` (فعال‌سازی lockdown موقت — mute/kick/reject روی عضو جدید طبق `EmergencyJoinPolicy`)، `/noattack` (غیرفعال‌سازی زودهنگام) |
| کاربران تاییدشده سراسری | `/verifystats` (تعداد کل)، `/unverify` (لغو تایید یک کاربر) |
| فدراسیون | `/newfed <نام>`، `/renamefed`، `/joinfed <شناسه>`، `/leavefed`، `/fedinfo`، `/fedadmins`، `/addfedadmin`، `/removefedadmin`، `/fban`، `/unfban`، `/fedbans` |
| پست زمان‌بندی‌شده | `/schedulepost <مدت یا every مدت> <متن>`، `/listposts`، `/pausepost <id>`، `/resumepost <id>`، `/cancelpost <id>` |
| حالت شب | `/nightmode <ساعت شروع> <ساعت پایان> [منطقه زمانی]`، `/nightmode off` |
| امتیاز و سطح (اختیاری) | `/points`، `/leaderboard [daily\|weekly\|monthly]`، `/checkin`، `/addpoints` |
| قرعه‌کشی (اختیاری) | `/lottery <مدت> <تعداد‌برنده> <متن جایزه>`، `/joinlottery <id>`، `/endlottery`، `/cancellottery` |
| کاربردی | `/price` (قیمت)، `/weather` (هوا)، `/rate` (نرخ)، `/gold` (طلا) |

دسترسی هر دستور با یک capability نام‌دار کنترل میشه (`CanBan`،
`CanManageSettings`، `CanManageLocks`، ...) — نه یک چک عمومی `is_admin`.

## متن چندزبانه (i18n)

هر متنی که این پروژه به کاربر نشون میده از `shared/locale` میاد
(`locale.T(lang, key, args...)`) — هیچ متن فارسی/انگلیسی مستقیم داخل
کد سرویس‌ها نوشته نمیشه. کاتالوگ سه لایه داره:

1. **پایه (embedded)** — `shared/locale/lang/fa.json` و `en.json`، با
   `//go:embed` داخل باینری کامپایل میشن. یعنی ربات با صفر کانفیگ درست
   کار می‌کنه؛ این تضمین هیچ‌وقت زیر پا گذاشته نمیشه.
2. **override اختیاری از دیسک** — یک سرویس مستقل و تک‌نمونه به اسم
   **`locale-service`** پوشه‌ی `config/locale/` رو زیر نظر می‌گیره
   (۲۰۲۶-۰۸-۲۹: قبلاً `settings/` + متغیر `LOCALE_LANG_DIR` بود؛ «قوانین
   داخل config» — کاملاً منتقل شد، این تنها سرویسیه که `config/` رو زنده
   bind-mount می‌کنه به‌جای فقط baked-into-image خوندنش، دقیقاً برای همین):
   - `<dir>/fa.yaml`، `<dir>/en.yaml` — override تک‌تک کلیدهای یک زبان
     شناخته‌شده؛ کلیدی که در فایل نباشه همون مقدار پیش‌فرض embedded رو داره.
   - `<dir>/extra/<code>.yaml` — یک زبان کاملاً جدید، فقط با گذاشتن فایل
     خودکار شناسایی میشه (مثلاً `extra/tr.yaml` → بلافاصله `tr` یک زبان
     فعال میشه)، بدون تغییر کد Go و بدون ریستارت دستی.
3. **توزیع با NATS (نه polling در هر سرویس)** — `locale-service` تنها
   سرویسیه که دیسک رو می‌خونه؛ هر بار که کاتالوگ واقعاً عوض بشه (مقایسه‌ی
   hash، نه هر tick)، کاتالوگ کامل رو یک‌بار روی یک **JetStream KV bucket**
   (`locale-catalog`) می‌نویسه. ۱۱ سرویس دیگه فقط `locale.Watch(ctx, js, log)`
   رو صدا می‌زنن (همین الان در `shared/bootstrap.Run` سیم‌کشی شده، پس
   خودکار روی همه اعمال میشه) — به محض publish شدن، آپدیت رو می‌گیرن، بدون
   نیاز به mount کردن `config/` روی خودشون و بدون منتظر ماندن برای تیک
   بعدی. یک سرویس تازه‌استارت‌شده هم چون KV Watch مقدار «فعلی» رو
   بلافاصله (نه فقط تغییرات بعدی) تحویل میده، از همون لحظه‌ی اول آخرین
   کاتالوگ رو داره.

نتیجه: تغییر یک متن روی دیسک (یا ConfigMap در k8s) معمولاً در حد یک ثانیه
به همه‌ی سرویس‌ها می‌رسه، نه تا ۱۵ دقیقه که `LOCALE_RELOAD_INTERVAL` بهش
اجازه میده — آن مقدار فقط سقف «بدترین حالت» برای خودِ `locale-service`ه.
هر لایه fail-open است: اگه دایرکتوری نباشه، فایل خراب باشه، یا NATS در
دسترس نباشه، همون کاتالوگ قبلی (حداقل نسخه‌ی embedded) بدون توقف سرویس
سرو میشه.

### ایموجی داخل متن و دکمه‌ها، بدون تغییر کد

هر رشته‌ی کاتالوگ می‌تونه یک placeholder به شکل `{emoji:name}` داشته باشه —
مثلاً `"cmd.panel_header": "{emoji:panel} <b>تنظیمات گروه</b>"`. این
`name` از یک رجیستری جدا میاد که دقیقاً همون سه‌لایه‌ی بالا رو داره:

- **پایه (embedded)** — `shared/locale/lang/emoji.json`، نگاشت
  `name → {fallback, premium_id}` (مثلاً `"lock": {"fallback": "🔒"}`).
  `premium_id` اختیاریه و توی baseline embedded همیشه خالیه — چون شناسه‌ی
  ایموجی پرمیوم مال یک ربات/عملیات خاصه، نه یک پیش‌فرض عمومی برای هر
  دیپلوی.
- **override اختیاری** — `config/locale/emoji.yaml` (۲۰۲۶-۰۸-۲۹: قبلاً
  `<LOCALE_LANG_DIR>/emoji.json`، «قوانین داخل config»؛ زنده‌بودنش حفظ
  شده)؛ اینجاست که `premium_id` واقعی رو ست می‌کنی، مثلاً:
  ```yaml
  toggle_on: {fallback: 🟢, premium_id: "5983064643633943612"}
  ```
  یک override کل entry رو جایگزین می‌کنه (نه فیلد به فیلد) — اگه هم
  `fallback` هم `premium_id` می‌خوای، هر دو رو بنویس. برخلاف زبان‌ها پوشه‌ی
  `extra/` نداره چون لازم نیست: اضافه‌کردن یک `name` کاملاً جدید همین‌جوری
  هم فقط ویرایش YAMLه — همون فایل + استفاده از `{emoji:name-جدید}` در
  `fa.yaml`/`en.yaml`، بدون هیچ تغییر کد.
- **توزیع با NATS KV** — روی bucket جدای `locale-emoji`
  (`locale.PublishEmojiRegistry`/`locale.WatchEmoji`)، مستقل از bucket متن
  (`locale-catalog`) تا ویرایش یکی، watcherِ اون یکی رو بی‌جهت تکون نده.

هر `{emoji:name}` در لحظه‌ی رندر با `locale.Emoji(name, fallback)` جایگزین
میشه: اگه برای اون `name` یک `premium_id` ثبت شده باشه به شکل `<tg-emoji>`
رندر میشه، وگرنه همون ایموجی یونیکدِ رجیستری. یک `name` ناشناخته عمداً به
شکل متن خام (`{emoji:xxx}`) باقی می‌مونه تا تایپوی یک ادیت YAML فوراً توی
خروجی واقعی ربات دیده بشه، نه این‌که بی‌صدا خالی بشه.

**روی دکمه‌ها** (که HTML/entity اصلاً پشتیبانی نمی‌کنن) این مکانیزم فرق
داره: از فوریه‌ی ۲۰۲۶، Bot API 9.4 یک فیلد جدا به دکمه‌ها اضافه کرد —
`icon_custom_emoji_id` (ایموجی پرمیوم کنار متن دکمه) و `style`
(`primary`/`success`/`danger`، رنگ واقعی دکمه). `/panel` از هر دو استفاده
می‌کنه: هر toggle فعال رنگ سبز می‌گیره (`style: "success"`)، و اگه
`emoji.yaml`ی name به اسم `"toggle_on"` یک `premium_id` داشته باشه، همون
ایموجی هم کنار متنش نشون داده میشه (`locale.PremiumEmojiID("toggle_on")`).
دکمه‌های ناوبری خالص (برگشت، صفحه‌ی قبل/بعد، بستن) رنگ قرمز می‌گیرن
(`style: "danger"`)؛ بقیه‌ی دکمه‌ها (منوهای بخش، تایید/رد صف بازبینی، ...)
بدون رنگ خاص (پیش‌فرض کلاینت) می‌مونن.
⚠️ `premium_id` فقط از رباتی قبول میشه که روی Fragment یوزرنیم خریده یا
صاحبش پرمیوم داره — در غیر این صورت **کل ارسال رد میشه**، نه فقط ایموجی
حذف بشه؛ تا مطمئن نیستید این فیلد رو خالی نگه دارید.

رنگ دکمه هم دقیقاً همون‌جا (`emoji.yaml`، همون name) تنظیم میشه —
`locale.ButtonStyle(name)` مقدار `style` رو از entry همون name می‌خونه،
دقیقاً کنار `fallback`/`premium_id`ش. یعنی برای عوض کردن رنگ دکمه‌ی
برگشت، کافیه توی `config/locale/emoji.yaml`:
```yaml
back: {fallback: 🔙, style: primary}
```
بدون هیچ تغییر کدی. هر سه چیزِ یک دکمه — آیکون، آیکون پرمیوم، رنگ — زیر
یک name، توی یک فایل.

**`T` در برابر `TPlain`**: چون متن پیام و متن دکمه دو تا قید متفاوت دارن
(اولی HTML/entity قبول می‌کنه، دومی اصلاً نه)، همون `{emoji:name}` رو دو
تابع متفاوت resolve می‌کنن — `locale.T(...)` (پیام) با `Emoji()` (اگه
`premium_id` باشه، تگ `<tg-emoji>` می‌سازه)، `locale.TPlain(...)` (دکمه و
toast های `answerCallbackQuery`) با `PlainEmoji()` (همیشه یونیکدِ ساده،
حتی اگه `premium_id` ثبت شده باشه). خودِ کاتالوگ فرقی نمی‌کنه — هر جا لازم
باشه از همون سینتکس `{emoji:name}` استفاده می‌کنه؛ تصمیم «کدوم امن‌تره»
کاملاً دست کدِ Goه (کدوم تابع رو صدا می‌زنه)، نه محتوای YAML.

## کلمه‌های فرمان (`shared/commands`) — YAML سراسری + override هر گروه از ردیس

مثل کاتالوگ متن، **کلمه‌های فعال‌ساز هر فرمان** (`/ban`، `بن`، `kick`، ...)
هم دیگه داخل کد Go نیستن:

- **پایه (embedded)** — `shared/commands/triggers.json`، نگاشت
  `command_id → {lang: [کلمه‌ها]}`. `ID`/`Route`/`Perm` هر فرمان همچنان Go
  constant می‌مونن (منطق مسیریابی/دسترسیه، نه متن)، فقط خودِ کلمه‌ها JSON شدن.
- **override اختیاری** — `config/locale/commands.yaml` (۲۰۲۶-۰۸-۲۹: قبلاً
  `<LOCALE_LANG_DIR>/commands.json`، «قوانین داخل config»؛ زنده‌بودنش حفظ
  شده)، به همون شکل گروه‌بندی‌شده‌ی شیء+عملیات (شناسه‌ی واقعی همیشه فیلد
  `id` است): `{ban: {set: {id: ban, fa: [بزن]}}}` یعنی «بزن» هم مثل «بن»
  فرمان بن رو صدا می‌زنه، برای همه‌ی گروه‌ها.
- **توزیع با NATS KV** — bucket جدای `command-triggers`
  (`commands.PublishTriggers`/`commands.Watch`)، همون الگوی متن/ایموجی —
  `locale-service` تنها ناظر دیسکه، بقیه فقط `commands.Watch` رو صدا می‌زنن.

### سفارشی‌سازی هر گروه از ردیس (`/setcommandword`)

جدا از کاتالوگ سراسری بالا، هر گروه می‌تونه برای خودش یک کلمه‌ی اختصاصی
هم اضافه کنه — این لایه مستقیم توی **Redis** ذخیره میشه (نه Mongo، چون
دیتای سبک و کم‌تغییره)، نه JSON/NATS:

```
/setcommandword ban بزن       ← "بزن" هم برای این گروه فرمان بن رو صدا می‌زنه
/setcommandword ban reset     ← حذف override، برگشت به کلمه‌های پیش‌فرض
```

پیاده‌سازی: `shared/redisstore`'s `SetGroupCommandTrigger`/
`ResolveGroupCommandTrigger`/`DeleteGroupCommandTrigger` دو hash نگه
می‌دارن (`cmd:trigger_id:<group>` برای resolve سریع، `cmd:trigger_word:<group>`
برای پیدا کردن/جایگزینی کلمه‌ی قبلی). `commands.ResolveForGroup(ctx, redis,
groupID, raw)` اول کاتالوگ سراسری (in-memory، بدون I/O) رو چک می‌کنه و فقط
وقتی raw شناخته‌شده **نباشه** سراغ Redis می‌ره — یعنی تشخیص یک فرمان معمولی
هیچ هزینه‌ی اضافه‌ای نداره. این فقط در دو نقطه‌ی واقعی resolve متن خام
کاربر در `dispatcher` سیم‌کشی شده (پیام معمولی + callback query)، نه داخل
پیش‌فیلتر «آیا این اصلاً یک فرمان بدون پیشونده» — چون اون پیش‌فیلتر روی
**هر** پیام بدون `/` هر گروه اجرا میشه و یک Redis round-trip اونجا هزینه‌ی
واقعی داشت. نتیجه‌ی این تصمیم: کلمه‌ی سفارشی یک گروه فقط وقتی با پیشوند
(`/بزن` یا `@bot بزن`) نوشته بشه کار می‌کنه، نه به شکل فارسیِ بدون پیشوند —
محدودیت v1، آگاهانه‌ست نه فراموش‌شده.

## `/panel` در پی‌وی (چت خصوصی با ربات)

دو راه برای رسیدن به پنل در پی‌وی:

### ۱. از داخل گروه: `/panel pv` (یا «پنل پی‌وی»)

ادمین داخل خودِ گروه می‌نویسه `پنل پی‌وی` (یا `pv`/`پیوی`/`پی‌وی` به‌عنوان
آرگومان) — پنلِ **همون گروه** به‌جای اینکه توی خودِ گروه فرستاده بشه، به
پیام خصوصی همون ادمین ارسال میشه؛ توی گروه هم یک تأیید کوتاه («✅ پنل رو
براتون در پیام خصوصی فرستادم») نشون داده میشه و پیام دستور پاک میشه. این
راه اصلیه — گروه از قبل مشخصه، نیازی به انتخاب گروه نیست.

### ۲. مستقیم از پی‌وی: نوشتن `پنل` توی چت خصوصی با ربات (بدون بودن داخل گروهی)

اگه کسی مستقیم به ربات پی‌وی بده (بدون اینکه از داخل یک گروه اومده باشه)،
ربات پنلِ یکی از گروه‌هایی که اون شخص توش دسترسی مدیریت تنظیمات داره رو
نشون می‌ده:

- **صفر گروه** → پیام «شما در هیچ گروهی دسترسی مدیریت تنظیمات ندارید».
- **دقیقاً یک گروه** → همون خانه‌ی پنل معمولی، مستقیم.
- **چند گروه** → یک لیست انتخاب (عنوان هر گروه با `getChat` زنده گرفته
  میشه، best-effort — اگه نشد شماره‌ی گروه نشون داده میشه)، با یک دکمه‌ی
  «🔙 لیست گروه‌ها» هم روی صفحه‌ی خانه‌ی هر گروه برای برگشت.

### زیرساخت مشترک هر دو راه

هر دکمه‌ی پنل پی‌وی روی گروه مشخصی کار می‌کنه، پس callback_data باید
خودِ groupID رو حمل کنه: `pnl:locks` (داخل گروه) میشه
`pnv:<group_id>:locks` (پی‌وی). تمام رندر/منطق پنل (`renderHome`،
`renderPanelRoute`، toggle ها، صف بازبینی، پیشنهادها، راهنما، لیست‌ها)
دقیقاً همونیه که داخل گروه استفاده میشه — کاملاً بی‌خبر از اینکه پی‌وی
وجود داره؛ فقط چند تابع کوچیک تو `panelpv.go` قبل/بعد از صداکردنش
callback_data رو بین این دو شکل تبدیل می‌کنن — یعنی هر دو راهِ بالا، از
همون لحظه که پنل توی پی‌وی باز شد، دقیقاً یک مکانیزم رو به اشتراک
می‌ذارن.

نکات امنیتی/فنی:

- روی **هر** کلیک دکمه‌ی پی‌وی، `CanManageSettings(ctx, groupID, userID)`
  دوباره چک میشه — groupID داخل callback_data هیچ‌وقت به تنهایی معتبر
  فرض نمیشه (دقیقاً مثل پنل داخل گروه).
- شناسایی «کدوم ربات» باید جواب بده — یک محدودیتِ خودِ تلگرامه، نه چیزی
  که این پروژه بتونه دورش بزنه: رباتی که هیچ‌وقت باهاش پی‌وی نزدی
  نمی‌تونه بهت پیام بده.
  - راه ۱ (از داخل گروه): از `h.botToken` («هر رباتِ کانفیگ‌شده‌ای»، همون
    که `/info`'s `getChatMember` هم ازش استفاده می‌کنه) استفاده میشه —
    اگه ادمین قبلاً با اون ربات پی‌وی نزده باشه، ارسال ساکت fail میشه
    (best-effort، مثل بقیه‌ی ارسال‌های این پروژه).
  - راه ۲ (مستقیم از پی‌وی): چون پیام از همون چتیه که باید جواب بره،
    `dispatcher` شناسه‌ی رباتِ گیرنده رو با `BotLabel` (از subject خودِ
    NATS، مثل `bot1`) روی رویداد می‌ذاره؛ `command-handler` از
    `BOT_TOKEN_<LABEL>` (فرمت مستند تلگرام `<bot_id>:<secret>`) شناسه‌ی
    عددی رباتُ درمیاره — بدون نیاز به یک تماس اضافه‌ی `getMe`.
  - کلیک‌های دکمه‌ی پنل (هر دو راه) نیازی به این ندارن: از
    `callback_query.message.from.id` (خودِ پیام پنل) میان، دقیقاً همون
    مکانیزم پنل داخل گروه.
- «کدوم گروه‌ها» (فقط راه ۲) از `shared/mongostore.GetAdminGroups`
  (کوئری معکوسِ `group_admins`) + `shared/groupsettings.GroupsForAdmin`
  (فیلتر روی `PermConfig`) میاد.

## ساختار workspace

```
tg-moderation/
├── go.work                    ← workspace root (go 1.25)
├── go.mod                     ← root module
│
├── shared/                    ← مشترک بین همه سرویس‌ها
│   ├── go.mod                 ← module: .../shared
│   ├── models/                ← event structs + NATS subjects + action types
│   ├── config/                ← env helpers
│   ├── bootstrap/             ← infra wiring + /healthz + /readyz
│   ├── natsclient/            ← NATS connect + stream bootstrap
│   ├── publisher/             ← generic NATS publish (trace headers)
│   ├── deadletter/            ← terminal-Nak payloads → Postgres
│   ├── scheduler/             ← durable scheduled tasks (Postgres)
│   ├── redisstore/            ← dedup, flood, cross-group, cache, join-gates
│   ├── pgstore/               ← PostgreSQL queries (audit, warns, review queue)
│   ├── mongostore/            ← settings, admins, evidence, notes/filters
│   ├── groupsettings/         ← per-group settings + Redis Group Snapshot
│   ├── botregistry/           ← ingress lease + Action Bot selection
│   ├── commands/              ← canonical command registry (triggers/perms)
│   ├── locale/                ← i18n catalog: embedded fa/en baseline + optional
│   │                            file override (lang/) + NATS KV distribution (kv.go)
│   ├── redact/                ← strips bot tokens from errors
│   ├── logger/                ← stdlib slog wrapper (zero deps)
│   └── tracer/                ← OpenTelemetry tracing + NATS propagation
│
├── services/                  ← هر سرویس go.mod جداگانه دارد
│   ├── gateway/go.mod         ← module: .../gateway
│   ├── dispatcher/go.mod
│   ├── message-analyzer/go.mod
│   ├── command-handler/go.mod
│   ├── events-manager/go.mod
│   ├── sybil-detection/go.mod
│   ├── nsfw-scanner/go.mod
│   ├── nsfw-model/go.mod
│   ├── utility-market/go.mod
│   ├── data-fetcher/go.mod
│   ├── action-worker/go.mod
│   ├── locale-service/go.mod  ← catalog owner; see «متن چندزبانه» below
│   └── behavior-analyzer/go.mod ← global/per-group behavior aggregation (plan 008 §7)
│
├── db/
│   ├── go.mod                 ← migration runner module
│   ├── runner/                ← SQL migration runner
│   └── migrations/            ← 001_initial_schema.sql, ...
│
├── tests/
│   ├── go.mod                 ← test module
│   ├── unit/                  ← actionworker, analyzer, botregistry, cmdhandler,
│   │                            commands, dispatcher, gateway, locale, rules, sybil
│   └── integration/           ← pipeline/aggregation/invite/publisher (needs infra;
│                                هر تست بدون infra خودش SKIP میشه)
│
├── work.go                    ← monolithic entrypoint (همه سرویس‌ها)
└── Makefile
```

## چرا go.work؟

| بدون `go.work` | با `go.work` |
|---|---|
| یه `go.mod` برای همه | هر سرویس module مستقل |
| تغییر shared → rebuild همه | IDE فقط سرویس مرتبط رو rebuild میکنه |
| dependency conflict بین سرویس‌ها | هر سرویس version خودش رو داره |
| `go build ./...` همه رو میگیره | `go build ./services/gateway/...` فقط gateway |

## اجرای local

```bash
# یه‌بار بعد از clone
make setup

# infra + همه سرویس‌ها
cp .env.example .env  # و BOT_TOKEN رو پر کن
make dev

# یه سرویس خاص: باینری یکپارچه با SERVICE انتخاب میشه
SERVICE=gateway    make worker
SERVICE=dispatcher make worker

# تست
make test              # همه unit tests با race detector
make test-v            # verbose
make test-cover        # HTML coverage report
make test-integration  # نیاز به infra بالا (make infra)
```

> `SERVICE` خالی یعنی همه‌ی سرویس‌ها داخل یک پروسه اجرا می‌شن (حالت dev).
> لیست کامل target ها: `make help`.

## build

```bash
# compile همه service packages
make build

# binary یکپارچه (SERVICE env تعیین میکنه کدوم اجرا بشه)
make worker

# مستقیم
(cd services/gateway && go build ./...)
```

## go.work commands

```bash
# sync workspace (بعد از اضافه کردن module جدید)
make work-sync

# اطلاعات workspace
make work-info

# ساخت vendor اختیاری از workspace
make work-vendor
```

## اضافه کردن سرویس جدید

```bash
# 1. دایرکتوری بساز
mkdir -p services/my-service/myservice

# 2. go.mod بساز
cat > services/my-service/go.mod << 'GOMOD'
module github.com/mrjvadi/antispamV2/services/my-service
   go 1.25
GOMOD

# 3. به go.work اضافه کن
echo "\t./services/my-service" >> go.work

# 4. Service interface رو implement کن (Name() + Start())

# 5. به work.go اضافه کن
```

## env variables

برای Kubernetes، Secret با نام `tg-moderation-runtime` باید خارج از git ساخته
شود و حداقل `TELEGRAM_SECRET_TOKEN`، tokenهای فعال `BOT_TOKEN_BOT1` تا
`BOT_TOKEN_BOT10` و `BOT_TOKENS` برای action-worker را داشته باشد. مقدار واقعی credentialها نباید داخل manifest
یا repository قرار بگیرد.

| Variable | Default | Description |
|---|---|---|
| `SERVICE` | (همه) | کدوم سرویس اجرا بشه |
| `TELEGRAM_SECRET_TOKEN` | **required** | webhook secret |
| `BOT_TOKEN` | **required** | bot token |
| `BOT_TOKENS` | — | چند bot با کاما جدا |
| `NATS_URL` | `nats://localhost:4222` | |
| `REDIS_ADDR` | `localhost:6379` | |
| `POSTGRES_HOST` | `localhost` | |
| `MONGO_URI` | `mongodb://localhost:27017` | evidence/settings archive |
| `MONGO_DB` | `antispam` | Mongo database name |
| `GATEWAY_POOL_WORKERS` | `32` | worker pool size |
| `GATEWAY_POOL_QUEUE` | `4096` | queue buffer size |
| `TELEGRAM_API_BASE` | `https://api.telegram.org` | برای Bot API سلف‌هاست |
| `LOCALE_RELOAD_INTERVAL` | `15m` | فقط `locale-service`: سقف فاصله‌ی بازخوانی `config/locale/` (`fa.yaml`/`en.yaml`/`extra/`/`emoji.yaml`/`commands.yaml`)؛ توزیع به بقیه سرویس‌ها با NATS فوریه |
| `CROSS_GROUP_THRESHOLD` | `3` | groups before global ban |
| `RAID_THRESHOLD` | `10` | joins/window before lockdown |
| `REVIEW_CONFIDENCE_THRESHOLD` | `0.7` | زیر این مقدار → صف بازبینی به‌جای اقدام خودکار |
| `CAPTCHA_KICK_SECS` | `300` | مهلت کپچا قبل از kick (قابل override per-group) |
| `CAPTCHA_MAX_ATTEMPTS` | `3` | تعداد تلاش غلط مجاز در کپچای عدد/ریاضی/چندگزینه‌ای قبل از kick فوری (قابل override per-group) |
| `DUPLICATE_MSG_TTL` | `10m` | پنجره‌ی تشخیص پیام تکراری درون‌گروهی |
| `REDIS_DEDUP_TTL` | `120s` | پنجره‌ی dedup پیام/رویداد |
| `GROUP_SETTINGS_CACHE_TTL` | `30m` | TTL کش Group Snapshot |
| `ACTION_AGGREGATION_WINDOW` | `300ms` | پنجره‌ی ادغام اکشن‌ها |
| `WELCOME_NEW_MEMBERS` | `false` | fallback سراسری برای گروه‌های setup‌نشده |
| `KICK_UNKNOWN_BOTS` | `false` | fallback سراسری برای گروه‌های setup‌نشده |
| `PROFANITY_LIST_PATH` | — | فایل لیست کلمات رکیک |
| `SUPPORT_GROUP_LINK` | — | لینکی که در پیام `/setup` نمایش داده میشه |

این جدول فقط knob های پرکاربرد است. مجموعه‌ی کامل (~۹۵ متغیر، شامل تنظیمات
per-consumer مثل `*_ACK_WAIT` / `*_MAX_DELIVER`) در `.env.example` و در
`sharedcfg.Env/Int/Bool/Duration` هر سرویس آمده.

## Observability and deployment

Local Docker Compose starts NATS, Redis, PostgreSQL, MongoDB, Jaeger,
Prometheus and Grafana. Grafana anonymous access is disabled by default;
provide `GRAFANA_ADMIN_PASSWORD` in `.env` for the local dashboard.

The Kubernetes reference manifests are in `k8s/base/deployments.yaml`. They
expect infrastructure services and the `tg-moderation-runtime` Secret to be
provisioned separately. Do not apply the manifest until that Secret contains
the required Telegram credentials.

The manifest includes PDBs for gateway, events-manager, and action-worker, and
CPU-based HPAs for gateway and action-worker. Message-analyzer uses its KEDA
JetStream scaler and therefore requires KEDA to be installed in the target
cluster.

Create the runtime Secret through the cluster's approved secret manager or
ExternalSecrets integration; never commit its values:

```bash
kubectl -n tg-moderation create secret generic tg-moderation-runtime \
  --from-literal=TELEGRAM_SECRET_TOKEN='REDACTED' \
  --from-literal=BOT_TOKENS='REDACTED'
```

Add the active `BOT_TOKEN_BOT1` through `BOT_TOKEN_BOT10` keys required by the
gateway. During rotation, create/update the external Secret, restart the
gateway and action-worker deployments, verify their rollouts, then revoke the
old Telegram tokens. Do not print token values in logs or CI output. Run
`make check-k8s-secrets` before applying manifests.

The `/panel` inline keyboard exposes the implemented lock and advanced boolean
settings, review queue, recommendations, admin/exemption lists, and help
pages. It does not expose value-based settings such as forced-join channel,
maximum text length, or numeric thresholds; use the corresponding setup/config
commands for those values. Every panel callback is re-authorized, audited for
state changes, and pinned to the callback's originating bot/message.

Gateway ingress ownership is checked directly against Redis (a single atomic
Lua script, `shared/redisstore`'s ingress acquire-or-renew) on every accepted
update — no local per-instance cache sits in front of it, so every gateway
instance always sees the current lease holder rather than a possibly-stale
memoized answer.

For a live integration run:

```bash
make infra
make test-integration
```

## قوانین پروژه و گراف (RulesSkill)

بسته قوانین RulesSkill داخل خود پروژه است و پروژه به مخزن جدا نیاز ندارد:
`rules-skill/` (قوانین کلی، 9 اسکیل pack-*، قالب‌ها و سازنده گراف، از
commit 6660b44 مخزن RulesSkill). قوانین خاص همین پروژه از خود کد نوشته شده‌اند
و در `laws/` هستند: `laws/PROJECT.md` برگه پروژه، `laws/LAWS.md` رجیستری
97 قانون (78 approved و 19 draft)، گراف `laws/GRAPH.md` و `laws/GRAPH.json`
و گزارش منشی و دادگاه و تصمیم‌های مالک در `laws/reports/`.

قبل از هر کار گراف و قوانین حاکم خوانده می‌شوند. ساخت و پرس‌وجوی گراف از
ریشه مخزن:

```bash
python3 rules-skill/tools/graph_build.py --project laws --skills rules-skill/skills
python3 rules-skill/tools/graph_query.py --project laws "گیت ورود کپچا"
python3 rules-skill/tools/graph_query.py --project laws "join gate captcha"
```
