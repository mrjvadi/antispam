# رجیستری قوانین پروژه: antispam (tg-moderation)

قوانین خاص این پروژه از خود کد نوشته شده‌اند، نه از `prog.md` و `spec/`؛ سندها فقط برای پیدا کردن اختلاف با کد مقابله شده‌اند و اختلاف‌ها در مدخل هر قانون به‌عنوان «اشتباه نیازمند اصلاح» آمده‌اند. قوانین کلی در بسته vendored یعنی `../rules-skill/laws/GENERAL-LAWS.md` است و این‌جا تکثیر نشده‌اند؛ هر مدخل به آن‌ها ارجاع می‌دهد.

## پروفایل پروژه
- نام پروژه: antispam (tg-moderation)، سیستم تعدیل و آنتی‌اسپم گروه‌های تلگرام
- مدل: مدل 4 بسته، پروژه کامل چندبخشی (ربات تلگرام + سرویس‌های بک‌اند Go + پنل داخل ربات)؛ هر بخش مدل خودش را داخل آن اجرا می‌کند
- زبان گزارش: فارسی؛ قالب رقم: 123 (رقم انگلیسی)
- بخش‌ها: ورودی و رویداد، تحلیل و تشخیص، فرمان و پنل و متن، اجرا و یوزربات و داده بیرونی، داده و امنیت و تنظیمات، زیرساخت و تحویل
- مبدأ استخراج: کد روی commit f49e6c6c60c6912e05fa59f272b03043297b193c، استخراج منشی‌ها و حکم دادگاه در `reports/`
- وضعیت‌ها: 85 قانون approved و 16 قانون draft از 101 قانون (بعد از حکم دادگاه چرخه اصلاح 2026-12-31، بسته‌های 0 و 13)؛ approved یعنی هنجار مصوب دادگاه یا حرف صریح مالک است، نه اینکه کد فعلی سالم است و اعمال بعضی قانون‌ها بند به تصمیم مالک یا قانون مصوب baseprog در خود مدخل صریح است. اشتباه هر مدخل سر جایش است و تا اصلاح کد و تایید بازرس، انتشار و فروش بسته است.
- رجیستری ارجاعی baseprog: `BASEPROG-REGISTRY.md`؛ قانون مصوب baseprog هنوز در دسترس نیست و متن قانون مشترک baseprog این‌جا تکثیر نمی‌شود (LAW-ANTISPAM-BASEPROG-01).
- تصمیم‌های فقط مالک: `reports/owner-decisions.md`

## ترتیب خواندن قبل از هر کار
1. گراف همین پوشه: `GRAPH.md` و `GRAPH.json` و پرس‌وجوی fa/en با `../rules-skill/tools/graph_query.py`
2. قوانین کلی بسته: `../rules-skill/laws/GENERAL-LAWS.md`
3. همین رجیستری، قانون‌های بخش درگیر
4. برگه پروژه: `PROJECT.md`

## فهرست قوانین

- LAW-ANTISPAM-INGRESS-01 — gateway فقط درِ ورودی است، قاضی نیست — approved
- LAW-ANTISPAM-INGRESS-02 — پذیرش webhook: اول انتشار بادوام، بعد 200 — approved
- LAW-ANTISPAM-INGRESS-03 — polling: offset فقط بعد از انتشار جلو می‌رود — approved
- LAW-ANTISPAM-INGRESS-04 — lease ورودی فقط group و supergroup است، چت خصوصی و کانال bypass صریح دارد — approved
- LAW-ANTISPAM-BUS-01 — یک استریم، انتشار با ack، تحویل at-least-once — approved
- LAW-ANTISPAM-DISPATCH-01 — dedup قبل از کار، Ack/Nak/Term با معنای ثابت — approved
- LAW-ANTISPAM-DISPATCH-02 — ترجمه آپدیت به رویداد تایپ‌دار، یک جدول مسیریابی — approved
- LAW-ANTISPAM-DISPATCH-03 — قفل ساختاری در dispatcher، اجرا هرگز در dispatcher — approved
- LAW-ANTISPAM-DISPATCH-04 — callback داده قرارداد است و شکلش سخت چک می‌شود — approved
- LAW-ANTISPAM-EVENTS-01 — chat action یک بار پردازش می‌شود و خطای انتشار retry دارد — approved
- LAW-ANTISPAM-EVENTS-02 — گیت ورود: mute اول، unmute فقط وقتی همه گیت‌ها تمام شدند — approved
- LAW-ANTISPAM-EVENTS-03 — درخواست عضویت: approve پیش‌فرض، gate فقط با تنظیم گروه — approved
- LAW-ANTISPAM-EVENTS-04 — رجیستری ربات و ادمین از رویداد عضویت حقیقت می‌گیرد — approved
- LAW-ANTISPAM-ORCH-01 — سوکت Docker فقط این‌جا و فقط 3 عملیات — draft
- LAW-ANTISPAM-SHARED-01 — مدل و subject یک جا، envelope برای همه یا هیچ‌کدام — draft
- LAW-ANTISPAM-SHARED-02 — bootstrap یکسان، config صریح، dead-letter قبل از Term — approved
- LAW-ANTISPAM-DETECT-01 — مصونیت VIP و معاف و ادمین در برابر بن و میوت و حذف خودکار و دستی، با گیت دو لایه — approved
- LAW-ANTISPAM-RULE-01 — قانون خالص، تخلف با سیاست و severity — approved
- LAW-ANTISPAM-RULE-02 — قفل‌ها، آستانه پیش‌فرض و استثنای داخل قانون — approved
- LAW-ANTISPAM-FINGERPRINT-01 — fingerprint دقیق و دامنه، تشخیص بین‌گروهی بدون بن — approved
- LAW-ANTISPAM-BEHAVIOR-01 — سیگنال رفتار بدون متن خام و بدون تصمیم — draft
- LAW-ANTISPAM-TABCHI-01 — تبچی: شواهد محدود، تایید جدا، اجرای فقط در گروه خواهان — approved
- LAW-ANTISPAM-LEARN-01 — یادگیری فقط پیشنهاد، با دروازه نمونه و رضایت سراسری — approved
- LAW-ANTISPAM-SYBIL-01 — ضد رید عضویت و بازگشایی زمان‌بندی‌شده — approved
- LAW-ANTISPAM-NSFW-01 — NSFW رسانه: مدل واقعی یا هیچ، سیاست گروه حاکم — draft
- LAW-ANTISPAM-NSFW-02 — بن سراسری خودکار پروفایل اسکم و پورن خاموش است، خروجی فقط پیشنهاد و صف بازبینی — approved
- LAW-ANTISPAM-REVIEW-01 — کم‌اطمینان به صف بازبینی، حل فقط با id و group_id و چک دوباره مصونیت — approved
- LAW-ANTISPAM-DRYRUN-01 — dry-run یعنی هیچ اقدام تنبیهی واقعی، فقط audit با نتیجه dry-run — approved
- LAW-ANTISPAM-DSL-01 — قانون پویا محدود، خراب جدا، زنده فقط با چرخه عمر کامل — draft
- LAW-ANTISPAM-GROUPINTEL-01 — هوش گروه تحلیلی غیرحیاتی و بدون متن — draft
- LAW-ANTISPAM-FEATURES-01 — کلید سراسری قابلیت در ورودی هر مسیر و چک نهایی اجرا enforce می‌شود — approved
- LAW-ANTISPAM-EVIDENCE-01 — مدرک و آرشیو: فقط متخلف، با نگهداری صریح — approved
- LAW-ANTISPAM-DELIVERY-01 — تحویل دوباره نباید اقدام را گم یا دوبرابر کند — approved
- LAW-ANTISPAM-CONFIG-01 — پیکربندی اعلام‌شده باید همان پیکربندی حاکم باشد — approved
- LAW-ANTISPAM-REPLAY-01 — شبیه‌سازی قفل کران پایین است، نه عدد قطعی — draft
- LAW-ANTISPAM-CMD-01 — شناسه فرمان یکی است، کلمه فرمان داده است — approved
- LAW-ANTISPAM-CMD-02 — ترتیب گیت فرمان ثابت است و رد فرمان برای ادمین شناخته‌شده پاسخ دلیل دارد — approved
- LAW-ANTISPAM-CMD-03 — capability نام‌دار است و سه دور زدن صریح دارد — approved
- LAW-ANTISPAM-SETUP-01 — setup گروه تازه آزاد، اجرای دوباره بی‌اثر، reinstall مخرب و صریح — draft
- LAW-ANTISPAM-PANEL-01 — هر کلیک پنل دوباره مجاز می‌شود و toggle مالکی از پنل گروه بسته است — approved
- LAW-ANTISPAM-PANEL-02 — پنل ویرایش همان پیام است و دکمه کهنه روی وضعیت تازه عمل نمی‌کند — approved
- LAW-ANTISPAM-PANEL-03 — پنل پی‌وی گروه را از callback باور نمی‌کند — approved
- LAW-ANTISPAM-PANEL-04 — superpanel سطح مالک است و root از superadmin جداست — approved
- LAW-ANTISPAM-GATE-01 — تنظیم گیت ورود یک جا دیده می‌شود، اجرا بیرون فرمان است — approved
- LAW-ANTISPAM-FED-01 — فدراسیون مجوز دو لایه و فن‌اوت سقف‌دار دارد — approved
- LAW-ANTISPAM-NOTES-01 — نوت و فیلتر خواندنشان عمومی و نوشتنشان ادمینی است — approved
- LAW-ANTISPAM-SCHED-01 — پست زمان‌بندی مالک گروه خودش است — approved
- LAW-ANTISPAM-POINTS-01 — امتیاز و قرعه سرگرمی جدا از مدیریت و بدون پول است — approved
- LAW-ANTISPAM-TEXT-01 — متن از کاتالوگ می‌آید و fa مرجع fallback است — draft
- LAW-ANTISPAM-ENGINE-01 — موتور اعلانی روی همان handler می‌نشیند و نبودنش محصول را نمی‌خواباند — approved
- LAW-ANTISPAM-CONFIRM-01 — کار مخرب و سراسری و فن‌اوت و purge پیش‌نمایش و تایید دوم یک‌بارمصرف می‌خواهد — approved
- LAW-ANTISPAM-ACTION-01 — صف action یک اجراکننده دارد، اجرای مستقیم بیرون صف استثنای نام‌دار است — approved
- LAW-ANTISPAM-ACTION-02 — سرنوشت هر پیام صف دقیقاً یکی است: Ack، Nak با تأخیر، Term با dead-letter — approved
- LAW-ANTISPAM-ACTION-03 — idempotency بر اساس معنای خود action است، نه یک کلید عمومی — approved
- LAW-ANTISPAM-ACTION-04 — aggregation نباید هیچ قاعده‌ای از مسیر عادی را دور بزند — approved
- LAW-ANTISPAM-ACTION-05 — ربات اجراکننده از عضویت، قابلیت واقعی، سلامت و flood انتخاب می‌شود — approved
- LAW-ANTISPAM-ACTION-06 — خطای تلگرام یک جا طبقه‌بندی می‌شود و 429 کل گروه را نگه می‌دارد — approved
- LAW-ANTISPAM-ACTION-07 — تسک زمان‌دار یا کامل انجام می‌شود یا قابل بازیابی می‌ماند — approved
- LAW-ANTISPAM-ACTION-08 — اخطار خودکار دقیقاً یک بار شمرده می‌شود — approved
- LAW-ANTISPAM-ACTION-09 — هر اقدام منشأ و لاگ و اطلاع و audit و outcome دارد، اقدام بی‌صدا ممنوع است — approved
- LAW-ANTISPAM-USERBOT-01 — هر slot یک session رمز‌شده با مالک مشخص دارد — approved
- LAW-ANTISPAM-USERBOT-02 — لاگین تعاملی به ادمین، مرحله و سؤال مشخص مقید است — approved
- LAW-ANTISPAM-USERBOT-03 — فرمان به حساب واقعی فقط با هویت صدا زننده، مجوز، سقف نرخ و audit است — approved
- LAW-ANTISPAM-USERBOT-04 — قابلیت و عضویت یوزربات از واقعیت تلگرام خوانده می‌شود، نه حدس — approved
- LAW-ANTISPAM-USERBOT-05 — شبیه‌ساز زنده فقط روی گروه و حساب مجاز با برگرداندن تضمینی اجرا می‌شود — draft
- LAW-ANTISPAM-BASEPROG-01 — قانون مصوب baseprog ارجاعی ثبت و اعمال می‌شود و متن مشترک تکثیر نمی‌شود — approved
- LAW-ANTISPAM-BASEPROG-02 — اجاره اختصاصی اکانت تلگرامی از baseprog، در مدت اجاره به دیگری داده نمی‌شود — approved
- LAW-ANTISPAM-REGISTRY-01 — Postgres حقیقت عضویت است، Redis کش و سلامت است، نامعلوم یعنی نامعلوم — approved
- LAW-ANTISPAM-EXTERNAL-01 — داده بیرونی منبع و تازگی دارد و نیاز مشترک مقصدش baseprog است — approved
- LAW-ANTISPAM-EXTERNAL-02 — فرمان utility پیش از اجرا از تنظیمات گروه رد می‌شود و خطا یعنی بسته — approved
- LAW-ANTISPAM-LOCALE-01 — locale-service تنها منتشرکننده کاتالوگ است و زمان انتشار قرارداد دارد — draft
- LAW-ANTISPAM-TELEGRAM-01 — نسخه Bot API و فیلدهای مجوز یک منبع مشترک دارند — approved
- LAW-ANTISPAM-DATA-01 — یک منبع حقیقت برای هر داده — approved
- LAW-ANTISPAM-DATA-02 — محدوده گروه در query لایه داده بسته می‌شود، اقدام فقط داخل گروه خودش — approved
- LAW-ANTISPAM-DATA-03 — snapshot کش گروه و نسخه ترکیبی و سقف سن را ثابت می‌کند — approved
- LAW-ANTISPAM-DATA-04 — migration فقط جلو می‌رود و قابل اثبات است — approved
- LAW-ANTISPAM-DATA-05 — scheduler durable با dedup وضعیت‌دار و fencing و نسل VIP — approved
- LAW-ANTISPAM-DATA-06 — ماشین وضعیت فقط با گذار مجاز و مالک درست — approved
- LAW-ANTISPAM-DATA-07 — idempotency و uncertain یعنی reconcile، نه retry کور — draft
- LAW-ANTISPAM-DATA-08 — نگهداری داده حساس سقف و دلیل دارد — approved
- LAW-ANTISPAM-SEC-01 — ورودی نامطمئن از inputguard و detector secret رد می‌شود — approved
- LAW-ANTISPAM-SEC-02 — securitypolicy باید enforcement داشته باشد، نه فقط registry — draft
- LAW-ANTISPAM-SEC-03 — لاگ و trace و متریک محتوای خام ندارند — approved
- LAW-ANTISPAM-SEC-04 — credential ذخیره‌شده و انتقال رمزنگاری‌شده تعیین تکلیف دارد — approved
- LAW-ANTISPAM-SEC-05 — کلید Redis تایپ‌دار، محدود و دارای TTL است — approved
- LAW-ANTISPAM-SEC-06 — endpoint بیرونی مقصد و پاسخ محدود دارد — approved
- LAW-ANTISPAM-SET-01 — تنظیمات نسخه، default و ارتقای امن دارد — approved
- LAW-ANTISPAM-SET-02 — catalog قفل و پروفایل یا اجرایی‌اند یا حذف می‌شوند — draft
- LAW-ANTISPAM-SET-03 — backup به گروه هدف بسته و قابل اعتماد است — approved
- LAW-ANTISPAM-SET-04 — capability نام‌دار و کمترین مجوز لازم — approved
- LAW-ANTISPAM-INFRA-01 — یک باینری، انتخاب سرویس با SERVICE، سیم‌کشی کامل در work.go — draft
- LAW-ANTISPAM-INFRA-02 — workspace چندماژولی و تست ماژول‌به‌ماژول با race — approved
- LAW-ANTISPAM-INFRA-03 — secret فقط از محیط بیرونی، هرگز در مخزن و image و manifest — approved
- LAW-ANTISPAM-INFRA-04 — پورت عمومی فقط edge؛ بقیه loopback یا داخل شبکه — approved
- LAW-ANTISPAM-INFRA-05 — سقف منابع و restart برای هر کانتینر؛ یک کانتینر فراری میزبان را نمی‌خواباند — draft
- LAW-ANTISPAM-INFRA-06 — image یکسان و حداقلی؛ داده لازم کنار باینری — approved
- LAW-ANTISPAM-INFRA-07 — observability هر سرویس: متریک، سلامت، هشدار، داشبورد — approved
- LAW-ANTISPAM-INFRA-08 — تست واحد بدون سرویس، تست یکپارچه با skip صریح، و سبزی CI به معنای اجرای یکپارچه نیست — approved
- LAW-ANTISPAM-INFRA-09 — منبع واحد متن و فرمان در config و mirror مکانیکی با نگهبان تست — approved
- LAW-ANTISPAM-INFRA-10 — تحویل به سرور فقط از مسیر امن و با پشتیبان env — approved
- LAW-ANTISPAM-INFRA-11 — فیک و شبیه‌ساز تلگرام با تمام قابلیت‌ها و چند نقش برای هر سناریو — approved

## قانون‌ها


## دسته INGRESS

### LAW-ANTISPAM-INGRESS-01 — gateway فقط درِ ورودی است، قاضی نیست

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه در `reports/court-report.md`
- کلیدواژه: ورودی گیت‌وی وب‌هوک | ingress gateway webhook polling | gateway فقط درِ ورودی است، قاضی نیست
- **دامنه**: بسته است روی `services/gateway` و هر تولیدکننده `telegram.updates.raw.*`. بسته نیست روی dispatcher و events-manager، چون تصمیم تعدیل‌گری آن‌جاست؛ و روی action-worker (بخش D) چون اجراست.
- **قانون**: gateway آپدیت تلگرام را با همان بایت‌های خام منتشر می‌کند و هیچ قانون تعدیل‌گری، خواندن متن پیام یا تصمیم مجازاتی ندارد. تنها چک‌های مجازش شکل ساختاری، secret، اندازه و مالکیت ورودی است. هویت ربات فقط در subject (`telegram.updates.raw.<label>`) حمل می‌شود، نه با دست‌کاری payload.
- **کار بخش‌ها با هم**: gateway منتشر می‌کند، dispatcher روی wildcard همان subject مصرف می‌کند و برچسب ربات را از subject درمی‌آورد (`botLabelFromSubject`)؛ هر مصرف‌کننده دیگری که آپدیت خام می‌خواهد باید همین قرارداد را بگیرد.
- **جای زندگی**: `services/gateway/gateway/gateway.go`، `poller.go`، `preflight.go`، `botmanager.go`؛ قرارداد subject در `shared/models/models.go`.
- **چرا/منبع**: کد فعلی همین است؛ preflight صریحاً می‌گوید هیچ منطق تعدیل‌گری وارد gateway نمی‌شود. ارجاع: LAW-GEN-09 (دامنه هر بخش)، LAW-GEN-04 (قرارداد مشترک یک جا).
- **استثنای صریح**: ثبت هویت ربات در Postgres هنگام شروع و touch دوره‌ای last_seen (throttle ‏15s) مجاز است؛ روی مسیر هر پیام هیچ کوئری Postgres نیست.
- **تست/مدرک**: تست مستقیم برای «نبود منطق تعدیل‌گری» نیست؛ `services/gateway/gateway/botmanager_test.go` و `ingress_test.go` و `poller_test.go` فقط تکه‌های کناری را پوشش می‌دهند. هندلر webhook و preflight هیچ فایل تستی ندارند.
- **اشتباه نیازمند اصلاح**: برچسب ربات اعتبارسنجی نمی‌شود؛ برچسب تکراری در webhook map روی هم می‌نشیند، برچسب دارای `/` یا فاصله مسیر HTTP و نام env و subject را خراب می‌کند و برچسب دارای `*`/`>` subject را به wildcard تبدیل می‌کند. حالت نامعتبر هم بی‌صدا polling می‌شود. برچسب باید هنگام شروع با الگوی امن و یکتایی رد/قبول شود.

### LAW-ANTISPAM-INGRESS-02 — پذیرش webhook: اول انتشار بادوام، بعد 200

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه در `reports/court-report.md`
- کلیدواژه: ورودی گیت‌وی وب‌هوک | ingress gateway webhook polling | پذیرش webhook: اول انتشار بادوام، بعد 200
- **دامنه**: بسته است روی مسیر webhook gateway و هر کلاینتی که به آن POST می‌کند. بسته نیست روی polling (قانون بعدی) و روی dispatcher.
- **قانون**: webhook فقط POST با `application/json` می‌گیرد، secret تلگرام را constant-time چک می‌کند، بدنه را تا سقف انتشار NATS می‌خواند، preflight ساختاری (UTF-8، یک آبجکت، `update_id`، دقیقاً 1 نوع شناخته‌شده، عمق 64، آرایه 10000) را رد می‌کند، و 200 را فقط بعد از ack جت‌استریم می‌دهد. صف پر یا خطای انتشار 503 است تا تلگرام retry کند؛ آپدیت غیرمالک 200 می‌گیرد و دور انداخته می‌شود تا retry نشود. ربات webhook بدون secret اصلاً بالا نمی‌آید مگر override صریح تست.
- **کار بخش‌ها با هم**: تلگرام با 503 دوباره می‌فرستد و dedup dispatcher روی (bot_label, update_id) تکراریِ ناشی از retry را جمع می‌کند؛ سقف بدنه از همان ثابت سقف پیام NATS مشتق می‌شود تا «پذیرفته‌شده» یعنی «قابل انتشار».
- **جای زندگی**: `services/gateway/gateway/gateway.go` (`HandleWebhook`، pool، `hardenedServer`)، `preflight.go`، `botmanager.go` (`validateWebhookSecretRequirement`)، `shared/natsclient/natsclient.go` (ثابت‌های اندازه).
- **چرا/منبع**: کد فعلی؛ کامنت‌ها دلیل 503 و سقف هماهنگ را صریح می‌گویند. ارجاع: LAW-GEN-12 (امنیت و داده).
- **استثنای صریح**: secret برای همه ربات‌های webhook یکی است (یک env) و مسیر هر ربات نام برچسب اوست؛ جداسازی per-bot برای secret وجود ندارد.
- **تست/مدرک**: `botmanager_test.go` شرط secret و timeoutهای سرور را تست می‌کند؛ خود `HandleWebhook` و `preflightUpdate` تست ندارند.
- **اشتباه نیازمند اصلاح**: preflight فقط بودن کلید `update_id` را چک می‌کند، نه عددی و مثبت بودنش را؛ `update_id` رشته‌ای یا 0 عبور می‌کند و پایین‌دست dedup روی 0 همه آپدیت‌های بعدی همان ربات را تکراری می‌بیند. همچنین touch کردن last_seen حتی برای درخواست ردشده (403/400) انجام می‌شود و liveness را جعلی نشان می‌دهد. خطای listen سرور webhook فقط log می‌شود و پروسه زنده می‌ماند بی‌آنکه چیزی گوش دهد.

### LAW-ANTISPAM-INGRESS-03 — polling: offset فقط بعد از انتشار جلو می‌رود

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه در `reports/court-report.md`
- کلیدواژه: ورودی گیت‌وی وب‌هوک | ingress gateway webhook polling | polling: offset فقط بعد از انتشار جلو می‌رود
- **دامنه**: بسته است روی ربات‌های polling gateway. بسته نیست روی webhook و روی ثبت webhook در تلگرام، چون آن بیرون از این کد است.
- **قانون**: هر ربات polling با `getUpdates` و فهرست صریح `allowed_updates` می‌خواند؛ offset فقط بعد از انتشار موفق یا دور انداختن عمدی (غیرمالک، بزرگ‌تر از سقف) جلو می‌رود و خطای انتشار همان آپدیت را برای poll بعدی نگه می‌دارد. پاسخ بچ سقف اندازه و تعداد دارد و خطا backoff نمایی تا 30s می‌گیرد. نوع آپدیت تازه فقط با opt-in صریح اپراتور در `allowed_updates` فعال می‌شود، نه با پیش‌فرض.
- **کار بخش‌ها با هم**: پیش‌فرض فعلی فقط message و edited_message و callback_query و my_chat_member و chat_member است؛ پس channel_post و chat_join_request و واکنش‌ها با اینکه dispatcher و events-manager مصرف‌کننده دارند، در polling پیش‌فرض هرگز نمی‌رسند و فعال کردنشان تصمیم رفتاری اپراتور است.
- **جای زندگی**: `services/gateway/gateway/poller.go`؛ تست در `poller_test.go`.
- **چرا/منبع**: کد و کامنت مفصل `allowedUpdates`. ارجاع: LAW-GEN-10 (مثال/قابلیت آماده قانون فعال‌سازی نیست).
- **استثنای صریح**: روی polling preflight ساختاری webhook اجرا نمی‌شود، چون منبع خود API تلگرام است؛ فقط سقف اندازه و مالکیت چک می‌شود.
- **تست/مدرک**: `poller_test.go` فقط پیش‌فرض و override و خرابی `allowed_updates` را تست می‌کند؛ حلقه poll و offset و backoff تست ندارند.
- **اشتباه نیازمند اصلاح**: offset فقط در حافظه است؛ ری‌استارت از 0 شروع می‌کند و تکراری‌ها فقط تا TTL ‏120s dedup جمع می‌شوند. آپدیت با `update_id` نامعتبر در بچ بی‌صدا رد می‌شود بی‌آنکه offset جلو برود و همان بچ می‌تواند برای همیشه head-of-line شود. توکن ربات در URL درخواست است و فقط خطای شبکه redact می‌شود.

### LAW-ANTISPAM-INGRESS-04 — lease ورودی فقط group و supergroup است، چت خصوصی و کانال bypass صریح دارد

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه چرخه اصلاح 2026-12-31 در `reports/court-report.md` (بخش چرخه اصلاح)
- کلیدواژه: ورودی lease گروه چت خصوصی کانال bypass محدوده | ingress lease group supergroup private chat channel bypass scope | lease ورودی فقط group و supergroup است
- دامنه: gateway در هر دو حالت و رجیستری lease در Redis و مصرف‌کننده‌های پایین‌دست آن. بخش بسته‌نشده: انتخاب ربات اجراکننده اکشن، که در LAW-ANTISPAM-ACTION-05 است.
- متن ساده: lease ورودی فقط برای group و supergroup است و برای آپدیت عادی گروه فقط ربات صاحب lease منتشر می‌کند؛ چت خصوصی و کانال bypass صریح دارد و پیام خصوصی به هر ربات جواب می‌گیرد و اقدام گروهی روی کانال بیرون محدوده خودش است. `my_chat_member` و `chat_member` و `chat_join_request` برای به‌روز ماندن رجیستری و ادمین‌ها bypass می‌کنند. fencing token lease پایین‌دست چک می‌شود، یا دور انداختن نسخه دیگران فقط بعد از ack انتشار صاحب lease است؛ dedup اقدام‌ساز روی هویت پیام گروه و guard عضویت روی هویت معنایی رویداد است، نه update_id خام یک ربات.
- کار بخش‌ها با هم: نوع چت در route و callback صریح چک می‌شود، فرمان `@botname` فقط برای ربات خودمان پذیرفته می‌شود و گروه callback از رکورد pending صادرشده خوانده می‌شود نه داده دکمه؛ چون bypassها از چند ربات می‌رسند، dedup و guard باید تکراری عضویت را با هویت معنایی جمع کنند.
- جای زندگی: `services/gateway/gateway/ingress.go` و مسیر استخراج گروه و نوع چت در `preflight.go` و `poller.go` و dedup و guard در dispatcher و events-manager.
- چرا/منبع: حرف صریح مالک که اقدام فقط داخل محدوده و گروه خودش باشد؛ حکم دادگاه چرخه اصلاح دسته 4 (رای 23 به 0 با 1 ممتنع) که تصمیم باز قبلی 1 را در بخش محدوده می‌بندد. ارجاع: LAW-GEN-03.
- استثنای صریح: نبود رجیستری در تک‌ربات و توسعه یعنی همه عبور می‌کنند، ولی در تولید fallback بی‌صدا نیست؛ آپدیت بدون گروه قابل‌تشخیص در مسیر گروهی اقدام گروهی نمی‌سازد.
- تست/مدرک: پیام خصوصی به دو ربات هر دو جواب بگیرد، یک پیام گروهی با Redis خراب یک اقدام بسازد و join از دو مسیر یک گیت بسازد؛ سناریوی شبیه‌ساز جدایی گروه و فرمان ربات دیگر طبق LAW-ANTISPAM-INFRA-11.
- اشتباه نیازمند اصلاح: امروز probe فقط chat id را می‌بیند و پیام خصوصی و پست کانال هم lease می‌گیرند و پیام خصوصی کاربر به ربات دوم دور انداخته می‌شود؛ dedup per-bot و guard روی update_id خام هم هویت معنایی رویداد را نمی‌بندد. اصلاح در بسته 6 حکم چرخه اصلاح است.

## دسته BUS

### LAW-ANTISPAM-BUS-01 — یک استریم، انتشار با ack، تحویل at-least-once

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه در `reports/court-report.md`
- کلیدواژه: استریم ناتس رویداد | nats jetstream bus events | یک استریم، انتشار با ack، تحویل at-least-once
- **دامنه**: بسته است روی همه تولیدکننده و مصرف‌کننده NATS این بخش و `shared/natsclient` و `shared/publisher`. بسته نیست روی منطق هر مصرف‌کننده.
- **قانون**: همه رویدادها روی یک استریم `TELEGRAM` با InterestPolicy و عمر 24h و سقف پیام 1MiB می‌نشینند و هر سرویس هنگام شروع آن را idempotent می‌سازد. انتشار یعنی marshal و preflight اندازه و انتظار ack جت‌استریم با timeout؛ موفقیت انتشار یعنی ack، نه «فرستاده شد». تحویل at-least-once است و هیچ‌کس حق ندارد exactly-once فرض کند؛ هر مصرف‌کننده باید تحویل مجدد را تحمل کند.
- **کار بخش‌ها با هم**: subjectها فقط از ثابت‌های `shared/models` می‌آیند؛ هدر trace روی هر انتشار می‌نشیند و مصرف‌کننده ادامه‌اش می‌دهد. چون `Nats-Msg-Id` ست نمی‌شود، dedup خود JetStream خاموش است و idempotency کار مصرف‌کننده است.
- **جای زندگی**: `shared/natsclient/natsclient.go`، `shared/publisher/publisher.go`، ثابت‌های subject در `shared/models/models.go`.
- **چرا/منبع**: کد فعلی. ارجاع: LAW-GEN-04، LAW-GEN-11.
- **استثنای صریح**: انتشارهای best-effort (سیگنال رفتار، مشاهده پیام، واکنش، ثبت عضو) خطا را log و رها می‌کنند و منبع را Nak نمی‌کنند؛ این استثنا باید در هر محل صریح باشد.
- **تست/مدرک**: `shared/publisher/publisher_test.go` و `shared/natsclient/natsclient_test.go` فقط preflight و رابطه ثابت‌های اندازه را تست می‌کنند؛ ack/timeout و ساخت استریم تست ندارند.
- **اشتباه نیازمند اصلاح**: استریم 1 replica است و HA نیست؛ پیام بعد از 24h یا بعد از MaxDeliver بی‌صدا می‌افتد. timeout انتشار 500ms پیش‌فرض می‌تواند پیام را واقعاً ذخیره کرده باشد ولی خطا برگرداند و retry تولیدکننده تکراری بسازد. subject فقط خالی نبودنش چک می‌شود و wildcard در برچسب ربات به subject نشت می‌کند. `NATS_STREAM` در config خوانده و نادیده گرفته می‌شود.


## دسته DISPATCH

### LAW-ANTISPAM-DISPATCH-01 — dedup قبل از کار، Ack/Nak/Term با معنای ثابت

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه در `reports/court-report.md`
- کلیدواژه: دیسپچر مسیریابی تکرار | dispatcher routing dedup | dedup قبل از کار، Ack/Nak/Term با معنای ثابت
- **دامنه**: بسته است روی consumer خام dispatcher و pool آن. بسته نیست روی dedup پایین‌دستی پیام/اکشن در بخش‌های دیگر، ولی قراردادش باید با آن‌ها جور باشد.
- **قانون**: dispatcher قبل از هر پردازشی روی (bot_label, update_id) claim اتمیک Redis با TTL ‏120s می‌گیرد؛ تکراری Ack و دور انداخته می‌شود. موفقیت route یعنی Ack، خطای گذرا یعنی Nak برای تحویل مجدد، JSON خراب یعنی Term. panic یک پیام worker را نمی‌کشد و همان پیام Nak می‌شود. ترتیب فقط با 1 worker حفظ می‌شود و بیشتر از آن تصمیم صریح اپراتور است.
- **کار بخش‌ها با هم**: gateway روی 503 تلگرام را به retry وادار می‌کند و این dedup همان retry و هم‌پوشانی polling بعد از ری‌استارت را جمع می‌کند؛ events-manager guard خودش را روی chat action دارد.
- **جای زندگی**: `services/dispatcher/dispatcher/dispatcher.go` (`Start`، `route`) و `workerpool.go`.
- **چرا/منبع**: کد فعلی. ارجاع: LAW-GEN-11.
- **استثنای صریح**: نبود Redis یعنی dedup خاموش و همه‌چیز پردازش می‌شود؛ آپدیت ناشناخته و پیام بدون فرستنده Ack و رد می‌شود.
- **تست/مدرک**: `workerpool_test.go` ترتیب N=1، هم‌زمانی، panic، خطا و خاموشی را تست می‌کند؛ خود dedup و route تست ندارند.
- **اشتباه نیازمند اصلاح (مهم‌ترین اشتباه بخش)**: claim قبل از پردازش گرفته و روی خطا آزاد نمی‌شود، برخلاف guard events-manager که آزاد می‌کند. پس هر خطای بعد از claim (انتشار، کش username، هر route) با Nak به تحویل مجدد می‌رسد، آن‌جا تکراری دیده و Ack می‌شود و آپدیت برای همیشه گم می‌شود؛ انتشارهای جزئی هم همین‌طور (مثلاً رسانه روی subject اول رفت و دومی شکست خورد). یا claim باید روی خطا آزاد شود یا dedup باید بعد از موفقیت ثبت شود. همچنین Nak بدون backoff و بدون dead-letter است و بعد از 5 تحویل پیام بی‌صدا می‌افتد.

### LAW-ANTISPAM-DISPATCH-02 — ترجمه آپدیت به رویداد تایپ‌دار، یک جدول مسیریابی

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه در `reports/court-report.md`
- کلیدواژه: دیسپچر مسیریابی تکرار | dispatcher routing dedup | ترجمه آپدیت به رویداد تایپ‌دار، یک جدول مسیریابی
- **دامنه**: بسته است روی dispatcher و تایپ‌های `shared/models` که منتشر می‌کند. بسته نیست روی مصرف‌کننده‌های آن رویدادها (تحلیل متن بخش B، دستور و پنل بخش C، اکشن بخش D).
- **قانون**: هر نوع آپدیت شناخته‌شده دقیقاً یک مسیر دارد: پیام/ویرایش به مسیر پیام، عضویت به chat action، callback به پنل/گیت/دستور، پست کانال و درخواست عضویت به subject خودشان. متن به دستور یا متن عادی می‌رود و دستور فورواردشده هرگز دستور محلی نیست. رسانه روی هر دو subject رسانه و فیلتر رسانه می‌رود و کپشنش جدا مسیر متن می‌رود. فیلد ناشناخته Bot API تحمل می‌شود و آپدیت ناشناخته Ack می‌شود.
- **کار بخش‌ها با هم**: نام دستور canonical از کاتالوگ مشترک می‌آید و فارسی و انگلیسی هر دو همیشه پذیرفته‌اند؛ زبان تنظیم‌شده گروه فقط زبان سوم اضافه می‌کند و هیچ‌کدام را حذف نمی‌کند. برچسب ربات گیرنده روی TextEvent می‌نشیند تا پاسخ خصوصی از همان ربات برود.
- **جای زندگی**: `services/dispatcher/dispatcher/routemessage.go`، `callback.go`، `chatmember.go`، `parse.go`، `media.go`، `publish.go`، `rawtypes.go`؛ تایپ‌ها در `shared/models/models.go`.
- **چرا/منبع**: کد فعلی. ارجاع: LAW-GEN-02 (یک مدخل مشترک برای کار چندبخشی)، LAW-GEN-03.
- **استثنای صریح**: مشاهده پیام و واکنش‌ها پشت پرچم خاموش‌اند و مصرف‌کننده ندارند؛ چت خصوصی فقط فهرست ثابت دستورهای خصوصی را می‌شناسد.
- **تست/مدرک**: `parse_test.go`، `forwarded_test.go`، `forwardcompat_test.go`، `classifymemberchange_test.go`، `mediafilter_test.go`، `languagecode_test.go`، `observedevent_test.go`، `reactionevent_test.go` تکه‌های خالص را تست می‌کنند؛ انتشار واقعی بیشتر مسیرها تست ندارد چون publisher قابل‌جعل نیست.
- **اشتباه نیازمند اصلاح**: رویدادهای اصلی envelope و schema_version و correlation ندارند و subjectهایشان نسخه ندارند، در حالی که رویدادهای جدیدتر envelope دارند؛ قرارداد دو نسل است. `ProfileScanEvent` نه update_id دارد نه chat_id و bio آن همیشه خالی منتشر می‌شود. شمارش پیام روزانه و کش username روی مسیر داغ‌اند و خطای اولی بلعیده و دومی کل آپدیت را Nak می‌کند (و با اشتباه قانون قبل، گم می‌شود).

### LAW-ANTISPAM-DISPATCH-03 — قفل ساختاری در dispatcher، اجرا هرگز در dispatcher

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه در `reports/court-report.md`
- کلیدواژه: دیسپچر مسیریابی تکرار | dispatcher routing dedup | قفل ساختاری در dispatcher، اجرا هرگز در dispatcher
- **دامنه**: بسته است روی قفل‌های ساختاری و لیست سیاه و سیاست مجازات داخل dispatcher. بسته نیست روی Rule Engine محتوایی (بخش B) و اجرای تلگرام (بخش D).
- **قانون**: dispatcher برای نوع‌های ساختاری (رسانه، نظرسنجی و مانند آن، ریپلای، ویرایش، هویت مخفی، ربات مهمان، پیام خدماتی) و لیست سیاه سراسری خودش تصمیم می‌گیرد و `ActionRequest` منتشر می‌کند، ولی هرگز مستقیم به تلگرام فرمان نمی‌دهد. بدون PolicySpec فقط delete است؛ با سیاست فعال همان سیاست (حذف/اخطار/سکوت/اخراج/بن گروهی، نه بن سراسری) و اعلان خودکار فقط برای مجازات سنگین‌تر از حذف. dry-run یعنی audit به‌جای انتشار، برای همه قفل‌ها.
- **کار بخش‌ها با هم**: تنظیمات و سیاست از snapshot گروه می‌آید و override هر تاپیک انجمن روی قفل گروهی سوار می‌شود؛ action-worker تنها اجراکننده است و طبقه اولویت از نوع اکشن می‌آید.
- **جای زندگی**: `services/dispatcher/dispatcher/routemessage.go`، `publish.go` (`publishPolicyOrDelete`، `publishOrDryRun`)، `blacklist.go`، `botpermscache.go`؛ ساخت اکشن از سیاست در `shared/models/models.go` و `policyspec.go`.
- **چرا/منبع**: کد فعلی؛ README هم قفل ساختاری را در dispatcher می‌داند. ارجاع: LAW-GEN-09.
- **استثنای صریح**: خطای خواندن تنظیمات یا لیست سیاه یا مجوز ربات یعنی fail-open و عبور پیام؛ ربات ثبت‌شده گروه از قفل ربات مهمان معاف است و خطای lookup آن هم fail-open است تا پیام ربات خودمان حذف نشود.
- **تست/مدرک**: `publishpolicyordelete_test.go` و `dryrun_test.go` و `contenttypelocks_test.go` و `digiantilocks_test.go` و `blacklist_test.go` و `botpermscache_test.go` (بخشی نیازمند Redis واقعی و در نبودش skip)؛ اعمال واقعی قفل روی پیام زنده تست ندارد.
- **اشتباه نیازمند اصلاح**: dry-run همه‌جا نیست؛ ban لیست سیاه و حذف زمان‌دار رسانه موقت مستقیم منتشر می‌شوند و dry-run را دور می‌زنند. خطای انتشار ban لیست سیاه بلعیده می‌شود و پیام Ack می‌شود. این قانون با ادعای «dispatcher سبک و فقط نرمال‌ساز» سندها نمی‌خواند و دادگاه باید دامنه واقعی را همین‌جا تثبیت کند، نه در سند. اصلاح چرخه اصلاح 2026-12-31: دروازه مشترک آنتی‌اسپم گروه و مصونیت همان گروه و dry-run و کلید سراسری پیش از هر خروجی dispatcher اعمال می‌شود (LAW-ANTISPAM-DETECT-01 و DRYRUN-01 و FEATURES-01).

### LAW-ANTISPAM-DISPATCH-04 — callback داده قرارداد است و شکلش سخت چک می‌شود

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه در `reports/court-report.md`
- کلیدواژه: دیسپچر مسیریابی تکرار | dispatcher routing dedup | callback داده قرارداد است و شکلش سخت چک می‌شود
- **دامنه**: بسته است روی تولیدکننده‌های دکمه (events-manager برای گیت، بخش C برای پنل) و parser dispatcher. بسته نیست روی منطق هر پنل/گیت.
- **قانون**: پیشوند callback مسیر را تعیین می‌کند و داده گیت ورود دقیقاً شکل `jg:<gate>:<user_id>[:<choice>]` یا برای درخواست عضویت `jg:join_request:<group_id>:<user_id>` دارد؛ gate ناشناخته یا تعداد بخش غلط یعنی دور انداختن کل رویداد، نه parse ناقص. هویت ربات صاحب پیام از فرستنده پیام callback برداشته و روی رویداد می‌نشیند تا ویرایش/پاسخ از همان ربات انجام شود.
- **کار بخش‌ها با هم**: events-manager دکمه را می‌سازد، dispatcher ترجمه می‌کند، events-manager یا command-handler مصرف می‌کند؛ پاسخ درست کپچا هرگز در داده callback نیست و توکن گزینه سمت سرور است.
- **جای زندگی**: `services/dispatcher/dispatcher/callback.go`؛ ساخت دکمه در `services/events-manager/eventsmanager/captcha.go` و `joinrequest.go`؛ تایپ‌ها در `shared/models/models.go`.
- **چرا/منبع**: کد فعلی. ارجاع: LAW-GEN-02.
- **استثنای صریح**: callback بدون پیام و داده ناشناخته بی‌صدا رد می‌شود؛ پیشوندهای پنل شکل داخلی‌شان این‌جا اعتبارسنجی نمی‌شود و مال بخش C است.
- **تست/مدرک**: `services/dispatcher/dispatcher/joingate_test.go` رد کردن شکل غلط را و `profanityreveal_test.go` نگاشت reveal را تست می‌کند؛ `services/events-manager/eventsmanager/joingate_test.go` round-trip ساخت و parse را با کپی parser تست می‌کند، نه با خود parser واقعی.
- **اشتباه نیازمند اصلاح**: عددهای داده گیت با `Sscanf` و بدون چک خطا خوانده می‌شوند؛ `jg:captcha:abc` کاربر هدف 0 می‌سازد و منتشر می‌شود و `123abc` بی‌صدا 123 می‌شود. توکن انتخاب هم هر رشته‌ای را قبول می‌کند. parse باید سخت و کامل باشد.


## دسته EVENTS

### LAW-ANTISPAM-EVENTS-01 — chat action یک بار پردازش می‌شود و خطای انتشار retry دارد

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه در `reports/court-report.md`
- کلیدواژه: رویداد عضویت گیت ورود | events membership join gate | chat action یک بار پردازش می‌شود و خطای انتشار retry دارد
- **دامنه**: بسته است روی consumer chat action در events-manager. بسته نیست روی callback گیت و درخواست عضویت، که امروز قرارداد Ack دیگری دارند و در قانون‌های بعدی می‌آیند.
- **قانون**: هر chat action با guard ‏(chat_id, update_id) و TTL ‏120s یک بار پردازش می‌شود؛ تکراری Ack می‌شود. خطای انتشار در هندلر جمع می‌شود، claim آزاد و پیام Nak می‌شود تا retry واقعی انجام شود. action ناشناخته Ack می‌شود.
- **کار بخش‌ها با هم**: dispatcher تولیدکننده است و update_id را حمل می‌کند؛ اکشن‌های خروجی روی طبقه‌های اولویت می‌روند و خوش‌آمد و خداحافظی low هستند تا پشت ban نمانند.
- **جای زندگی**: `services/events-manager/eventsmanager/manager.go` (`Start`، `handle`، `emit`).
- **چرا/منبع**: کد فعلی. ارجاع: LAW-GEN-11.
- **استثنای صریح**: خطای Redis در guard یعنی پردازش بدون guard ادامه پیدا می‌کند؛ update_id صفر یعنی guard خاموش. خطاهای دیتابیس داخل هندلرها بیشترشان فقط log می‌شوند و Ack را عوض نمی‌کنند.
- **تست/مدرک**: برای `handle` و guard و Nak هیچ تستی نیست؛ `manager_test.go` فقط سیاست خوش‌آمد را تست می‌کند.
- **اشتباه نیازمند اصلاح**: retry بعد از انتشار جزئی می‌تواند خوش‌آمد یا prompt تکراری بفرستد، چون اکشن‌ها کلید idempotency ندارند. ثبت‌های Postgres ناموفق (ادمین، عضویت ربات، audit) بی‌صدا گم می‌شوند و پیام Ack می‌شود. نام و پارامترهای consumer از env خوانده نمی‌شوند و `EVENTS_*` در config مرده است.

### LAW-ANTISPAM-EVENTS-02 — گیت ورود: mute اول، unmute فقط وقتی همه گیت‌ها تمام شدند

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه در `reports/court-report.md`
- کلیدواژه: رویداد عضویت گیت ورود | events membership join gate | گیت ورود: mute اول، unmute فقط وقتی همه گیت‌ها تمام شدند
- **دامنه**: بسته است روی کپچا و عضویت اجباری و اد اجباری و حالت اضطراری در events-manager و callback گیت در dispatcher. بسته نیست روی اجرای mute/unmute/kick در action-worker و زمان‌بند timeout.
- **قانون**: عضو تازه‌ای که گیت دارد mute می‌شود و گیتش در Redis معلق ثبت می‌شود؛ چند گیت هم‌زمان ممکن است و unmute فقط وقتی است که هیچ گیت معلقی نمانده باشد. فقط خود کاربر هدف می‌تواند دکمه را بزند. پاسخ کپچای چندگزینه‌ای سمت سرور است، تلاش غلط سقف دارد و timeout یعنی kick. حالت اضطراری بالاتر از همه گیت‌هاست. عضو گیت‌دار خوش‌آمد نمی‌گیرد. تایید کپچا سراسری ثبت می‌شود ولی اعتماد به آن opt-in هر گروه است.
- **کار بخش‌ها با هم**: dispatcher callback را ترجمه می‌کند، events-manager تصمیم می‌گیرد، scheduler timeout را نگه می‌دارد و action-worker اجرا می‌کند. اد اجباری دکمه ندارد و با ثبت اضافه‌کردن واقعی ارضا می‌شود و mute آن اجازه دعوت را نگه می‌دارد.
- **جای زندگی**: `services/events-manager/eventsmanager/captcha.go`، `forcedjoin.go`، `forcedadd.go`، `emergency.go`، مسیر ورود در `manager.go`.
- **چرا/منبع**: کد فعلی. ارجاع: LAW-GEN-09 (تنظیم هر گروه مال همان گروه).
- **استثنای صریح**: عضویت اجباری و اد اجباری timeout ندارند و ماندن در mute تا ارضا شدن عمدی است. خطای بررسی عضویت کانال یا شمارش اد یعنی fail-closed و گیت اعمال می‌شود؛ خطای خواندن تنظیمات یعنی اصلاً گیتی اعمال نمی‌شود.
- **تست/مدرک**: فقط round-trip داده دکمه و `resolveForcedAddCount` و سیاست خوش‌آمد تست دارند؛ خود verifyها، ترکیب گیت‌ها و timeout تست ندارند.
- **اشتباه نیازمند اصلاح**: ترتیب start گیت‌ها mute و prompt قبل از ثبت گیت معلق است؛ کلیک خیلی سریع می‌تواند قبل از ثبت برسد، unmute بگیرد و بعد گیت ثبت شود و timeout کاربر تاییدشده را kick کند. verify وجود گیت معلق را چک نمی‌کند و دکمه قدیمی یا حالت دکمه‌ای روی چالش چندگزینه‌ای می‌تواند بدون پاسخ درست قبول شود؛ اگر Redis نباشد انتخاب چندگزینه‌ای هم بدون چک قبول می‌شود. خطای scheduler فقط log می‌شود و کاربر برای همیشه mute می‌ماند. callback گیت همیشه Ack می‌شود و claim dedup آن آزاد نمی‌شود، پس خطای انتشار unmute برای همیشه گم می‌شود. اصلاح چرخه اصلاح 2026-12-31: گیت ورود روی هدف مصون ساخته نمی‌شود، verify فقط با گیت معلق همان گروه و کاربر و گیت و همان چالش قبول می‌شود و unlock فقط وقتی صادر می‌شود که همان گیت کاربر را mute کرده باشد؛ تایید سراسری فقط از گیت واقعی و با opt-in گروه مقصد است.

### LAW-ANTISPAM-EVENTS-03 — درخواست عضویت: approve پیش‌فرض، gate فقط با تنظیم گروه

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه در `reports/court-report.md`
- کلیدواژه: رویداد عضویت گیت ورود | events membership join gate | درخواست عضویت: approve پیش‌فرض، gate فقط با تنظیم گروه
- **دامنه**: بسته است روی consumer درخواست عضویت events-manager و تولید آن در dispatcher و gateway. بسته نیست روی ورود عادی گروه.
- **قانون**: `chat_join_request` برای کاربر بلاک‌شده decline، در حالت اضطراری با سیاست reject decline، با کپچای فعال گروه با پیام خصوصی از همان ربات گیرنده درخواست و timeout رد شدن، و در غیر این صورت فوری approve می‌شود. هویت ربات از envelope رویداد می‌آید و روی اکشن پین می‌شود.
- **کار بخش‌ها با هم**: gateway این نوع را bypass مالکیت می‌کند، dispatcher bot id را از توکن همان برچسب درمی‌آورد، events-manager تصمیم می‌گیرد و action-worker approve/decline را از همان ربات می‌فرستد.
- **جای زندگی**: `services/events-manager/eventsmanager/joinrequest.go`؛ تولید در `services/dispatcher/dispatcher/dispatcher.go` و `parse.go` (`resolveBotID`).
- **چرا/منبع**: کد فعلی. ارجاع: LAW-GEN-09.
- **استثنای صریح**: فقط کپچای دکمه‌ای این‌جا هست، نه عدد/ریاضی/چندگزینه‌ای. اگر bot id حل نشود، fail-open و approve بدون گیت است تا درخواست گیر نکند.
- **تست/مدرک**: هیچ تستی برای این مسیر نیست.
- **اشتباه نیازمند اصلاح**: این consumer هیچ dedup ندارد و تحویل مجدد prompt یا approve تکراری می‌فرستد و همیشه Ack می‌کند. خطای لیست سیاه یا تنظیمات یعنی approve. در حالت اضطراری سیاست‌های mute و kick نادیده گرفته می‌شوند و اگر کپچا خاموش باشد درخواست وسط حمله approve می‌شود. decline کاربر بلاک‌شده bot id صفر می‌فرستد، برخلاف بقیه مسیرها. در polling پیش‌فرض این نوع آپدیت اصلاً درخواست نمی‌شود، پس کل این قابلیت بدون opt-in اپراتور خاموش است. اصلاح چرخه اصلاح 2026-12-31: decline درخواست عضویت روی هدف مصون و در dry-run ساخته نمی‌شود و خطای تنظیمات و لیست سیاه fail-closed یا Nak برای retry است، نه approve؛ سیاست اضطراری در درخواست عضویت کامل اعمال می‌شود.

### LAW-ANTISPAM-EVENTS-04 — رجیستری ربات و ادمین از رویداد عضویت حقیقت می‌گیرد

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه در `reports/court-report.md`
- کلیدواژه: رویداد عضویت گیت ورود | events membership join gate | رجیستری ربات و ادمین از رویداد عضویت حقیقت می‌گیرد
- **دامنه**: بسته است روی هندلرهای bot_added/bot_removed/bot_promoted/bot_demoted/promoted/demoted در events-manager و تولیدشان در dispatcher. بسته نیست روی انتخاب ربات اجراکننده و پنل.
- **قانون**: ورود و خروج و تغییر حقوق ربات خودمان در رجیستری ثبت می‌شود و ترفیع انسان با حقوق واقعی تلگرامش به بیت‌های مجوز داخلی ترجمه می‌شود؛ سازنده گروه همه بیت‌ها را می‌گیرد. ربات ناشناخته‌ای که عضو اضافه کرده طبق تنظیم گروه ban و اضافه‌کننده‌اش اخطار می‌گیرد؛ ربات خودمان و whitelist از این قاعده بیرون‌اند. حساب userbot خودمان از همه گیت‌ها و خوش‌آمد معاف است و اگر ربات ادمینِ دارای حق ترفیع باشد خودکار ترفیع می‌گیرد.
- **کار بخش‌ها با هم**: dispatcher گذار وضعیت را طبقه‌بندی و حقوق را حمل می‌کند، events-manager ثبت می‌کند و بقیه سیستم از رجیستری و ادمین‌ها می‌خوانند.
- **جای زندگی**: `services/events-manager/eventsmanager/manager.go`، `userbotjoin.go`، `telegram.go`؛ طبقه‌بندی در `services/dispatcher/dispatcher/chatmember.go`.
- **چرا/منبع**: کد فعلی. ارجاع: LAW-GEN-03.
- **استثنای صریح**: برای ربات خودمان حقوق واقعی از آپدیت خوانده نمی‌شود و هر 4 توانایی ban/mute/delete/restrict پیش‌فرض true ثبت می‌شود.
- **تست/مدرک**: `promotion_test.go` ترجمه حقوق انسان را و `classifymemberchange_test.go` طبقه‌بندی را تست می‌کند؛ ثبت رجیستری و ربات ناشناخته تست ندارند.
- **اشتباه نیازمند اصلاح**: مسیر bot_added ربات خودمان را نمی‌شناسد؛ اگر در whitelist نباشد «ناشناخته» حساب می‌شود و با `KICK_UNKNOWN_BOTS` ممکن است ربات خودمان ban شود، در حالی که مسیر رباتِ اضافه‌شده توسط عضو همین چک را دارد. حقوق پیش‌فرض همه‌true می‌تواند ربات بی‌حق را نامزد اجرا کند. چک «ربات ادمین دارای حق ترفیع» هر ربات ادمینی را قبول می‌کند، نه لزوماً ربات خودمان را. خطای ثبت‌ها بلعیده و Ack می‌شود. اصلاح چرخه اصلاح 2026-12-31: ثبت ادمین در ورود با وضعیت administrator و creator انجام می‌شود، سازنده هویت و Source واقعی می‌گیرد و ربات دیگر ادمین انسانی ثبت نمی‌شود و حقوق واقعی حمل می‌شود.


## دسته ORCH

### LAW-ANTISPAM-ORCH-01 — سوکت Docker فقط این‌جا و فقط 3 عملیات

- وضعیت: draft — تاریخ: 2026-12-31 — حکم دادگاه در `reports/court-report.md`
- کلیدواژه: ارکستریتور داکر | orchestrator docker socket | سوکت Docker فقط این‌جا و فقط 3 عملیات
- **دامنه**: بسته است روی `services/orchestrator` و هر فراخواننده رله آن. بسته نیست روی بقیه سرویس‌ها، که نباید سوکت Docker بگیرند، و روی منطق userbot-login و userbot-pool (بخش D).
- **قانون**: orchestrator فقط 3 عملیات می‌شناسد: بالا آوردن userbot-login، بالا آوردن userbot-pool و متوقف کردن کانتینر یک slot. هر عملیات اول باید در allowlist باشد، payload آن فقط slot با الگوی امن و حداکثر 64 نویسه باشد و از محدودیت نرخ per-op رد شود؛ وگرنه قبل از دست زدن به Docker رد می‌شود. کانتینر تازه همان image و شبکه و env ناوگان را می‌گیرد و فقط SERVICE و slot عوض می‌شود. launch تکراری همان کانتینر موجود را برمی‌گرداند و stop همه کانتینرهای در حال اجرای همان slot و همان دو سرویس userbot را می‌بندد، نه هر کانتینری که env مشترک دارد.
- **کار بخش‌ها با هم**: درخواست از رله KV موجود می‌آید و پاسخ همان‌جا برمی‌گردد؛ این سرویس تک‌مسیره است و concurrency ندارد. هیچ هویت فراخواننده‌ای در رله نیست، پس سیاست بر اساس op است نه کاربر.
- **جای زندگی**: `services/orchestrator/orchestratorsvc/service.go` و `policy.go` و `cmd/main.go`.
- **چرا/منبع**: کد فعلی و دلیل جداسازی سوکت در کامنت پکیج. ارجاع: LAW-GEN-12، LAW-GEN-09.
- **استثنای صریح**: محدودیت نرخ داخل پروسه است و با چند نمونه orchestrator ضرب می‌شود؛ سقف منابع CPU/RAM برای کانتینر تازه ست نمی‌شود.
- **تست/مدرک**: هیچ فایل تستی در کل orchestrator نیست؛ این حساس‌ترین سرویس بخش کمترین مدرک را دارد (LAW-GEN-11).
- **اشتباه نیازمند اصلاح**: همه env پروسه، از جمله همه secretهای ناوگان، به کانتینر تازه فوروارد می‌شود. launch تکراری اگر کانتینر موجود متوقف باشد هم موفقیت برمی‌گرداند و اگر create موفق و start ناموفق باشد، retry بعدی همان کانتینر شروع‌نشده را موفقیت حساب می‌کند. فیلد اضافه در payload نادیده گرفته می‌شود. نبود هویت فراخواننده یعنی هر کس به رله دسترسی داشته باشد می‌تواند کانتینر بالا بیاورد و فقط نرخ محدودش می‌کند.


## دسته SHARED

### LAW-ANTISPAM-SHARED-01 — مدل و subject یک جا، envelope برای همه یا هیچ‌کدام

- وضعیت: draft — تاریخ: 2026-12-31 — حکم دادگاه در `reports/court-report.md`
- کلیدواژه: مشترک قرارداد مدل | shared contract models bootstrap | مدل و subject یک جا، envelope برای همه یا هیچ‌کدام
- **دامنه**: بسته است روی `shared/models` و همه تولیدکننده/مصرف‌کننده رویداد. بسته نیست روی منطق هر سرویس.
- **قانون**: تایپ رویداد و اکشن و ثابت subject فقط در `shared/models` تعریف می‌شود و رشدشان additive است؛ فیلد ناشناخته تحمل می‌شود. اعتبارسنجی شکل رویداد در `shared/eventguard` قطعی و بدون I/O است تا نقض آن یعنی Term و خطای گذرا یعنی Nak.
- **کار بخش‌ها با هم**: dispatcher و events-manager و بقیه از همین تایپ‌ها marshal/unmarshal می‌کنند و subject را از ثابت می‌گیرند، نه رشته دستی.
- **جای زندگی**: `shared/models/models.go`، `finding.go`، `policyspec.go`، `shared/eventguard/eventguard.go`.
- **چرا/منبع**: کد فعلی. ارجاع: LAW-GEN-04، LAW-GEN-02، LAW-GEN-03.
- **استثنای صریح**: امروز envelope فقط روی بخشی از رویدادهاست و eventguard به هیچ مصرف‌کننده‌ای وصل نیست؛ این استثنای موقت است، نه قانون دائمی.
- **تست/مدرک**: `shared/eventguard/eventguard_test.go` هر 6 اعتبارسنج را تست می‌کند؛ `shared/models/groupcleanup_test.go` فقط محاسبه ساعت روزانه را تست می‌کند و برای subjectها و envelope و BuildActionsFromViolations و ValidateDuration در این پکیج تست نیست.
- **اشتباه نیازمند اصلاح**: دو نسل قرارداد (envelopeدار و بی-envelope، `v1.*` و `events.*`) هم‌زمان زنده‌اند و correlation/causation هیچ‌جا پر نمی‌شود. کامنت `SubjectMediaFilter` هنوز WorkQueuePolicy می‌گوید در حالی که استریم InterestPolicy است. eventguard مدت اکشن بزرگ‌تر از سقف تلگرام و نوع اکشن ناشناخته و اولویت نامعتبر را نمی‌گیرد. `RawUpdate` تعریف شده ولی مسیر خام از آن استفاده نمی‌کند.

### LAW-ANTISPAM-SHARED-02 — bootstrap یکسان، config صریح، dead-letter قبل از Term

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه در `reports/court-report.md`
- کلیدواژه: مشترک قرارداد مدل | shared contract models bootstrap | bootstrap یکسان، config صریح، dead-letter قبل از Term
- **دامنه**: بسته است روی همه باینری‌های سرویس و `shared/bootstrap` و `shared/config` و `shared/deadletter`. بسته نیست روی منطق داخلی هر سرویس.
- **قانون**: هر سرویس از یک bootstrap بالا می‌آید: ردیابی، NATS و استریم، Redis و Postgres و Mongo، publisher و رجیستری و scheduler و dead-letter، سرور metrics/health/ready و خاموشی با سیگنال. config فقط env است و پیش‌فرض هر knob در کد معلوم است. پیامی که به آخرین تحویل رسیده قبل از Term در Postgres به‌عنوان dead-letter ثبت می‌شود تا قابل بررسی و replay کنترل‌شده باشد.
- **کار بخش‌ها با هم**: Infra مشترک به هر سرویس داده می‌شود و هر سرویس فقط تکه لازمش را برمی‌دارد؛ health زنده بودن پروسه و ready آماده بودن وابستگی‌ها را جدا می‌گوید.
- **جای زندگی**: `shared/bootstrap/bootstrap.go`، `health.go`، `shared/config/config.go`، `shared/deadletter/deadletter.go`.
- **چرا/منبع**: کد فعلی. ارجاع: LAW-GEN-04، LAW-GEN-12.
- **استثنای صریح**: خطای ردیابی و ساخت index مونگو و تماشای locale شروع را نمی‌بندد؛ بقیه وابستگی‌ها fatal هستند.
- **تست/مدرک**: برای bootstrap و config و deadletter هیچ تستی نیست.
- **اشتباه نیازمند اصلاح**: هر 4 وابستگی برای همه سرویس‌ها اجباری‌اند، حتی gateway و orchestrator؛ نبود Mongo یعنی gateway بالا نمی‌آید. مقدار env نامعتبر بی‌صدا پیش‌فرض می‌شود و مقدار منفی worker/صف می‌تواند panic بسازد. سرور metrics هیچ timeout و احرازی ندارد. dead-letter در مصرف‌کننده‌های این بخش صدا زده نمی‌شود و رکوردش فقط subject و payload و آخرین خطاست، بدون consumer و تعداد تحویل و trace. `NewWithConfig` در events-manager ناقص است (scheduler و توکن و dedup و کلاینت HTTP ندارد) و هیچ فراخواننده‌ای ندارد؛ یا باید کامل شود یا حذف.


## دسته DETECT

### LAW-ANTISPAM-DETECT-01 — مصونیت VIP و معاف و ادمین در برابر بن و میوت و حذف خودکار و دستی، با گیت دو لایه

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه چرخه اصلاح 2026-12-31 در `reports/court-report.md` (بخش چرخه اصلاح)؛ مرز اقدام دستی پیش‌فرض امن دادگاه است و پرسش مالک OD-MANUAL-01 باز می‌ماند
- کلیدواژه: مصونیت VIP معاف ادمین سازنده بن خودکار میوت حذف اقدام دستی گیت نهایی سه‌حالته نامعلوم | immunity VIP exempt admin creator automatic ban mute delete manual action final gate three-state unknown | مصونیت VIP و معاف و ادمین در برابر بن و میوت و حذف خودکار و دستی، با گیت دو لایه
- دامنه: همه تولیدکننده‌های اقدام تنبیهی و گیت نهایی لایه اجرا: message-analyzer و فیلتر و تبچی، dispatcher، events-manager و گیت ورود و درخواست عضویت، NSFW و sybil، لیست سیاه، اضطراری، تسک زمان‌دار، escalation اخطار، صف بازبینی تاییدشده، فن‌اوت فدراسیون و سراسری و تبچی، purge و حذف پیام کاربر، فرمان و پنل دستی و op تنبیهی یوزربات. بخش بسته‌نشده: حذف خدماتی نام‌دار (پیام فرمان خود ادمین، پیام و پنل خود ربات و cleanup پیام فرمان) اقدام تنبیهی علیه شخص نیست، ولی برچسب منشأ خدماتی و نویسنده و audit می‌خواهد تا راه دور زدن مصونیت نشود.
- متن ساده: VIP، معاف، ادمین واقعی همان گروه، سازنده، ادمین ناشناس (sender_chat) و یوزربات و ربات خود سامانه از هر اقدام خودکار یا اشتباه سیستم مصون‌اند: بن، کیک، میوت، اخطار خودکار و escalation آن، حذف پیام تنبیهی، purge، decline درخواست عضویت، گیت ورود، اضطراری، تبچی، لیست سیاه، NSFW، sybil، تسک زمان‌دار، صف بازبینی تاییدشده، فن‌اوت فدراسیون و سراسری و تبچی و حذف یوزربات. مصونیت در دو لایه enforce می‌شود: گیت تولیدکننده و گیت نهایی لایه اجرا؛ نبودن گیت در یک تولیدکننده بهانه اجرا نیست. خواندن مصونیت سه‌حالته است: مصون، نامصون، نامعلوم؛ نامعلوم یعنی اقدام تنبیهی ساخته یا اجرا نمی‌شود و لاگ و متریک و outcome «نامعلوم» ثبت می‌شود و snapshot پیش‌فرض بدون فهرست مصونیت هرگز مبنای مجازات نیست. مرز اقدام دستی در این چرخه پیش‌فرض امن دادگاه است: فرمان بن و کیک و میوت و اخطار و حذف پیام کاربر و purge علیه هدف مصون همان گروه اجرا نمی‌شود و با پیام روشن و audit رد می‌شود؛ راه مشروع دو قدم جدا و قابل حسابرسی است، اول برداشتن همان مصونیت یا عزل ادمین با فرمان جدا و audit، بعد اقدام تنبیهی. سازنده در همه حال مطلقاً مصون است، حتی در برابر superadmin، و رکورد سازنده با removebotadmin هم حذف نمی‌شود. فن‌اوت سراسری و فدراسیون و صف بازبینی و حذف دسته‌ای هیچ‌وقت از مصونیت گروه مقصد عبور نمی‌کنند، حتی با تایید دوم.
- کار بخش‌ها با هم: یک تابع مصونیت مشترک سه‌حالته با ورودی گروه و کاربر و نوع اقدام در همه تولیدکننده‌های خودکار و دستی و به‌عنوان آخرین خط در action-worker (صف عادی، aggregation، escalation اخطار، تسک زمان‌دار، بن سراسری per-group و op تنبیهی یوزربات) صدا زده می‌شود؛ ادمین منقضی مصون نیست، سازنده هویت و Source واقعی می‌گیرد و همیشه در فهرست مصون است، و مصونیت هر گروه فقط از فهرست همان گروه خوانده می‌شود (محدوده گروه، LAW-ANTISPAM-DATA-02). رد مصونیت و نامعلوم طبق LAW-ANTISPAM-ACTION-09 منشأ و لاگ و اطلاع و outcome دارد و هیچ فراخوانی تلگرام نمی‌سازد.
- جای زندگی: تابع مشترک در `shared/groupsettings` و گیت تولیدکننده‌ها در dispatcher و events-manager و message-analyzer و nsfw-scanner و sybil-detection و command-handler و گیت نهایی در action-worker و userbot-pool؛ جای دقیق هر بسته در حکم چرخه اصلاح بخش 3 است.
- چرا/منبع: حرف صریح مالک که VIP و معاف و ادمین از بن و میوت و حذف خودکار مصون‌اند و اقدام فقط داخل محدوده و گروه خودش باشد؛ حکم دادگاه چرخه اصلاح بخش‌های 1.1 و 1.2 و دسته‌های 1 و 2 (رای 23 به 1 و 20 به 3 با 1 ممتنع، dissent ثبت‌شده). استثنای قبلی این مدخل («اقدام دستی ادمین بیرون این قانون است») با همان حکم اصلاح شد و کد فعلی را توجیه نمی‌کند. ارجاع: LAW-GEN-09 و LAW-GEN-03.
- استثنای صریح: حذف خدماتی نام‌دار بالا؛ برداشتن مصونیت یا عزل ادمین با فرمان جدا و audit و سپس اقدام تنبیهی در قدم دوم؛ هیچ override دستی دیگری در این چرخه نیست و اگر مالک در OD-MANUAL-01 override تک‌گروهی با تایید دوم برگزیند، فقط از راه دادگاه تازه وارد می‌شود و فن‌اوت و صف بازبینی و purge همچنان بسته می‌مانند. fail-open نمایش پنل یا خواندن غیرتنبیهی موضوع این قانون نیست و باید نام جدا داشته باشد؛ تصمیم باز قبلی 7 در بخش اقدام تنبیهی با این قانون بسته است.
- تست/مدرک: ماتریس هر تولیدکننده × {VIP، معاف، ادمین، سازنده، ادمین ناشناس، ادمین منقضی، کاربر عادی} و خطای store، و درخواست خودکار مستقیم به اجراکننده علیه هر دسته مصون در هر مسیر اجرا، باید صفر فراخوانی تلگرام و یک outcome مصون یا نامعلوم بدهد؛ سناریوهای شبیه‌ساز اسپم VIP و فرمان دستی روی VIP و فن‌اوت دو گروه طبق LAW-ANTISPAM-INFRA-11. تا این تست‌ها در بسته‌های کد سبز نشده‌اند، مدرک اجرای این قانون کامل نیست.
- اشتباه نیازمند اصلاح: امروز دروازه فقط در بخشی از message-analyzer است و dispatcher و events-manager و NSFW و sybil و تبچی fan-out و فرمان دستی و اجراکننده مستقیم بیرون آن‌اند؛ `AnalyzeWithSettings` با مسیر زنده یکی نیست، snapshot پیش‌فرض بدون مصونیت مبنای مجازات می‌شود و خواندن خراب تنظیمات fail-open تنبیهی می‌سازد. اصلاح در بسته‌های 1 تا 4 حکم چرخه اصلاح است و تا تایید بازرس، انتشار و فروش بسته است.

## دسته RULE

### LAW-ANTISPAM-RULE-01 — قانون خالص، تخلف با سیاست و severity

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه در `reports/court-report.md`
- کلیدواژه: قانون قفل شدت | rule lock severity | قانون خالص، تخلف با سیاست و severity
- دامنه: Rule Engine پیام و سازنده اکشن و پنل سیاست؛ NSFW و sybil و فیلتر بیرون‌اند چون مستقیم اکشن می‌دهند.
- متن ساده: قانون فقط تخلف می‌سازد، I/O و تلگرام ندارد، نام و نسخه و PolicyKey و severity و confidence اختیاری دارد. اکشن از سیاست گروه ساخته می‌شود، نه از severity به تنهایی؛ severity 0 یعنی فقط تشخیص و هرگز اکشن.
- کار بخش‌ها با هم: analyzer حقایق Redis را یک بار در PipelineContext می‌گذارد، رجیستری به ترتیب اولویت اجرا می‌کند، خطای یک قانون بقیه را نمی‌خواباند، و تخلف‌ها به صف بازبینی یا سازنده اکشن می‌روند.
- جای زندگی: `services/message-analyzer/msganalyzer/rules/rules.go` و `registry.go` و `checks.go` و `checks_lang.go` و `checks_pattern.go`.
- چرا/منبع: کد و تست فوروارد؛ ارجاع LAW-GEN-02 و LAW-GEN-04.
- استثنای صریح: بین‌گروهی PolicyKey ندارد و عمدا بی‌اکشن است؛ فیلتر و تبچی و NSFW استثنای فعلی‌اند و باید در قانون خودشان دیده شوند.
- تست/مدرک: `rules/forwardedrule_test.go` و `hyperlinkrule_test.go` و `shorttextrule_test.go`؛ برای بیشتر قانون‌ها تست واحد در بخش B نیست.
- اشتباه نیازمند اصلاح: کامنت `checks_lang.go` می‌گوید همه قانون‌های آن فایل confidence بازبینی دارند ولی قانون‌های ساختاری و تکراری ندارند؛ متن کامنت با کد یکی نیست.

### LAW-ANTISPAM-RULE-02 — قفل‌ها، آستانه پیش‌فرض و استثنای داخل قانون

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه در `reports/court-report.md`
- کلیدواژه: قانون قفل شدت | rule lock severity | قفل‌ها، آستانه پیش‌فرض و استثنای داخل قانون
- دامنه: 24 قانون رجیستری و تنظیمات گروه و تاپیک؛ قفل‌های ساختاری dispatcher بیرون B‌اند.
- متن ساده: هر قفل یا تاگل گروه دارد یا آستانه پیش‌فرض سیستم با override گروه؛ لینک و فوروارد override تاپیک دارند؛ دامنه مجاز، منبع فوروارد مجاز و یوزرنیم مجاز داخل خود قانون استثنا هستند. فوروارد سه قفل مستقل همه/کانال/کاربر با سیاست جدا دارد.
- کار بخش‌ها با هم: تنظیمات گروه آستانه را حل می‌کند، قانون فقط می‌سنجد، پنل باید همان تاگل و سیاست را نشان بدهد (پنل بیرون B).
- جای زندگی: `services/message-analyzer/msganalyzer/analyzer.go` و `rules/checks.go` و `rules/checks_lang.go` و `rules/checks_pattern.go` و `config.go`.
- چرا/منبع: کد زنده؛ ارجاع LAW-GEN-03 و LAW-GEN-09.
- استثنای صریح: لینک، فلاد، هشتگ و متن بلند در آنتی‌اسپم روشن همیشه می‌سنجند و تاگل جدا ندارند؛ متن کوتاه بدون حداقل گروه هرگز نمی‌سنجد.
- تست/مدرک: تست فوروارد و متن کوتاه و هایپرلینک؛ تست آستانه بیشتر قفل‌ها در بخش B نیست.
- اشتباه نیازمند اصلاح: هشتگ، منشن را هم می‌شمارد ولی قانون منشن جدا هم هست؛ یک پیام می‌تواند هر دو تخلف را بگیرد و رفتار مطلوبش باید صریح شود.


## دسته FINGERPRINT

### LAW-ANTISPAM-FINGERPRINT-01 — fingerprint دقیق و دامنه، تشخیص بین‌گروهی بدون بن

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه در `reports/court-report.md`
- کلیدواژه: اثر انگشت بین گروهی | fingerprint cross group | fingerprint دقیق و دامنه، تشخیص بین‌گروهی بدون بن
- دامنه: message-analyzer و Redis و شواهد تبچی؛ مصرف‌کننده HashedEvent بیرون B است.
- متن ساده: هش از متن نرمال قدیمی با پوشاندن رقم ASCII و امضای دامنه جدا ساخته می‌شود؛ همان کاربر با همان هش یا دامنه در بیشتر از 3 گروه در 120 ثانیه فقط تخلف تشخیصی severity 0 می‌سازد، نه بن.
- کار بخش‌ها با هم: شمارش Redis، تخلف، سیگنال رفتار و شواهد تبچی از یک واقعیت تغذیه می‌شوند؛ SimHash فقط منتشر می‌شود و جست‌وجوی نزدیک ندارد؛ نرمال‌ساز جدید فقط سایه و متریک است تا تصمیم ارتقا گرفته شود.
- جای زندگی: `services/message-analyzer/msganalyzer/fingerprint.go` و `analyzer.go` و `normalizer/normalizer.go` و `rules/checks.go`.
- چرا/منبع: کد و تست نرمال‌ساز؛ ارجاع LAW-GEN-11 (ادعای نزدیک‌تکراری بدون مدرک ممنوع).
- استثنای صریح: پیام بدون متن وارد fingerprint نمی‌شود؛ گروهی که بین‌گروهی را خاموش کرده شمارش Redis هم نمی‌دهد.
- تست/مدرک: `normalizer/normalizer_test.go`؛ تست هش زنده و شمارش بین‌گروهی و SimHash در بخش B نیست.
- اشتباه نیازمند اصلاح: رقم فارسی/عربی و ی/ک عربی در هش زنده یکی نمی‌شوند؛ hex SimHash طول ثابت ندارد؛ ارتقای نرمال‌ساز سایه تصمیم مالک است.


## دسته BEHAVIOR

### LAW-ANTISPAM-BEHAVIOR-01 — سیگنال رفتار بدون متن خام و بدون تصمیم

- وضعیت: draft — تاریخ: 2026-12-31 — حکم دادگاه در `reports/court-report.md`
- کلیدواژه: رفتار امتیاز ریسک | behavior risk score | سیگنال رفتار بدون متن خام و بدون تصمیم
- دامنه: تولیدکننده‌های سیگنال در B و behavior-analyzer و Postgres؛ نمایش ریسک بیرون B است.
- متن ساده: رفتار از سیگنال ساخت‌یافته تجمیع می‌شود، متن خام پیام در این مسیر نیست، انتشار سیگنال best-effort است و از دست رفتنش اقدام اعتدال را برنمی‌گرداند. این بخش امتیاز ریسک نمی‌سازد و بر اساس رفتار اقدام نمی‌کند.
- کار بخش‌ها با هم: message-analyzer دیده‌شدن و تخلف را می‌فرستد؛ behavior-analyzer دیده‌شدن را دسته‌ای و رخداد را تکی در Postgres می‌نویسد؛ هر مصرف ریسک باید قرارداد جدا داشته باشد.
- جای زندگی: `services/message-analyzer/msganalyzer/behavior.go` و `services/behavior-analyzer/behavioranalyzer/service.go`.
- چرا/منبع: کد؛ ارجاع LAW-GEN-12 (داده) و LAW-GEN-11.
- استثنای صریح: پیام معاف/فیلترشده/تبچی سیگنال دیده‌شدن نمی‌گیرد؛ وزن سیگنال severity تخلف است و برای بین‌گروهی صفر.
- تست/مدرک: هیچ فایل تستی برای behavior-analyzer نیست؛ این خلا باید بسته شود.
- اشتباه نیازمند اصلاح: کلید یکتایی رخداد نیست و تحویل دوباره می‌تواند شمارش را دوباره بنویسد؛ قرارداد ضدتکرار باید صریح شود.


## دسته TABCHI

### LAW-ANTISPAM-TABCHI-01 — تبچی: شواهد محدود، تایید جدا، اجرای فقط در گروه خواهان

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه در `reports/court-report.md`
- کلیدواژه: تبچی بن | tabchi ban evidence | تبچی: شواهد محدود، تایید جدا، اجرای فقط در گروه خواهان
- دامنه: message-analyzer و Postgres تبچی و تنظیم گروه؛ امتیازدهی در pgstore بیرون B است.
- متن ساده: فقط تخلف تبلیغی (بین‌گروهی، لینک، فوروارد) در گروه/تاپیک محدودکننده تبلیغ شاهد است؛ گروه تبلیغاتی شاهد نمی‌سازد. تایید کاربر جدا از اجراست و اجرا فقط در گروه عضوِ خواهان قفل تبچی است، نه بن سراسری.
- کار بخش‌ها با هم: قانون‌ها تخلف می‌سازند، تبچی شاهد را ثبت می‌کند، با تایید تازه گروه‌های خواهان Ban می‌گیرند و پیام بعدی در همان گروه Ban+Delete می‌شود؛ مصونیت قانون DETECT-01 مقدم است.
- جای زندگی: `services/message-analyzer/msganalyzer/tabchi.go` و `analyzer.go`.
- چرا/منبع: کد و تست شواهد؛ ارجاع LAW-GEN-09.
- استثنای صریح: خطای خواندن وضعیت یعنی بن نکن؛ انتشار بن best-effort است و retry پیام را برنمی‌گرداند.
- تست/مدرک: `tabchi_test.go` برای دروازه شاهد؛ تست تایید و fan-out در بخش B نیست.
- اشتباه نیازمند اصلاح: dry-run ثبت شاهد و اجرای تبچی را متوقف نمی‌کند؛ کلید سراسری features هم در این مسیر چک نمی‌شود. اصلاح چرخه اصلاح 2026-12-31: فن‌اوت تبچی در هر گروه مقصد گیت مصونیت همان گروه و dry-run و منشأ و اطلاع دارد و شاهد dry-run برچسب‌دار و غیرقابل استفاده اجرایی است.


## دسته LEARN

### LAW-ANTISPAM-LEARN-01 — یادگیری فقط پیشنهاد، با دروازه نمونه و رضایت سراسری

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه در `reports/court-report.md`
- کلیدواژه: یادگیری پیشنهاد | learning suggestion | یادگیری فقط پیشنهاد، با دروازه نمونه و رضایت سراسری
- دامنه: learning-worker و Postgres و تنظیم رضایت گروه و پنل پیشنهادها؛ اعمال پیشنهاد بیرون B است.
- متن ساده: یک اقدام ادمین قانون دائمی نمی‌سازد؛ پیشنهاد به پنجره زمانی، حداقل نمونه و آستانه اطمینان نیاز دارد و هرگز خودکار اعمال نمی‌شود. الگوی سراسری فقط از گروه‌های رضایت‌داده و فقط دامنه و شمارش می‌گیرد.
- کار بخش‌ها با هم: audit و شواهد اقدام دستی و تنظیم گروه خوانده می‌شود، پیشنهاد upsert می‌شود، ادمین در پنل تصمیم می‌گیرد؛ کتابخانه سراسری مستقیم نوشته می‌شود و مصرفش قرارداد جدا می‌خواهد.
- جای زندگی: `services/learning-worker/learningworker/service.go` و `metrics.go`.
- چرا/منبع: کد و تست confidence؛ ارجاع LAW-GEN-06 و LAW-GEN-12.
- استثنای صریح: دامنه تبلیغی از برخوردهای خود ربات هم پیشنهاد می‌شود و confidence آن از دروازه 0.7 رد نمی‌شود؛ این استثنا باید آگاهانه بماند یا برداشته شود.
- تست/مدرک: `learningworker/service_test.go` فقط confidence و پیش‌فرض‌ها؛ تست کاوشگرها نیست.
- اشتباه نیازمند اصلاح: پیشنهاد کهنه منقضی نمی‌شود؛ کامنت mineAdDomains از سهم سراسری می‌گوید ولی کد آن تابع سهمی نمی‌نویسد؛ پیکربندی اعتبارسنجی ندارد.


## دسته SYBIL

### LAW-ANTISPAM-SYBIL-01 — ضد رید عضویت و بازگشایی زمان‌بندی‌شده

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه در `reports/court-report.md`
- کلیدواژه: ضد رید عضویت | anti raid sybil join burst | ضد رید عضویت و بازگشایی زمان‌بندی‌شده
- دامنه: sybil-detection و Redis و scheduler و مجری اکشن؛ کپچا و سیاست عضو جدید بیرون B‌اند.
- متن ساده: هجوم عضویت یا پایه نام مشترک در پنجره کوتاه گروه را موقت قفل می‌کند، بازگشایی با تسک بادوام زمان‌بندی می‌شود، کاربر ماشه Ban و لینک دعوت همان عضویت علامت می‌خورد.
- کار بخش‌ها با هم: شمارنده Redis، PauseGroup، ActionLockGroup و Ban روی NATS، تسک بازگشایی و علامت Postgres با هم یک پاسخ‌اند؛ شکست هر تکه نباید بقیه را بی‌صدا گم کند.
- جای زندگی: `services/sybil-detection/sybil/detector.go` و `config.go`.
- چرا/منبع: کد زنده؛ ارجاع LAW-GEN-11.
- استثنای صریح: bot_added فقط لاگ است؛ این قانون تشخیص حساب جعلی یا خوشه هویت نیست.
- تست/مدرک: هیچ فایل تستی نیست؛ نام پایه و آستانه و بازگشایی مدرک تست ندارند.
- اشتباه نیازمند اصلاح: تنظیم گروه و مصونیت و ضدتکرار ندارد و هر عضویت بالای آستانه قفل را تکرار می‌کند؛ سازنده NewWithConfig آستانه نام مشابه را صفر می‌گذارد و می‌تواند با اولین نام قفل بزند؛ همه خطاها با Ack بلعیده می‌شوند. اصلاح چرخه اصلاح 2026-12-31: sybil تنظیم گروه و opt-in و مصونیت همان گروه و ضدتکرار قفل فعال و اعلان با دلیل و زمان بازگشایی دارد و در dry-run اقدام واقعی نمی‌سازد.


## دسته NSFW

### LAW-ANTISPAM-NSFW-01 — NSFW رسانه: مدل واقعی یا هیچ، سیاست گروه حاکم

- وضعیت: draft — تاریخ: 2026-12-31 — حکم دادگاه در `reports/court-report.md`
- کلیدواژه: محتوای نامناسب مدل | nsfw model profile | NSFW رسانه: مدل واقعی یا هیچ، سیاست گروه حاکم
- دامنه: nsfw-scanner و nsfw-model و تنظیم گروه و مجری اکشن؛ دانلود تلگرام فقط در مدل است.
- متن ساده: رسانه فقط وقتی اقدام می‌گیرد که NSFW گروه روشن، نتیجه مدل مثبت و confidence از آستانه گذشته باشد؛ اکشن از سیاست content.nsfw می‌آید و پیش‌فرض بدون سیاست Delete + سکوت 24 ساعته است. هیوریستیک تنها با آستانه پیش‌فرض هرگز مثبت نمی‌شود و نباید به اسم مدل فروخته شود.
- کار بخش‌ها با هم: اسکنر file_id می‌فرستد، مدل با توکن خودش دانلود و طبقه‌بندی و کش می‌کند، اسکنر مدرک و اکشن منتشر می‌کند و خطا Nak/dead-letter می‌شود.
- جای زندگی: `services/nsfw-scanner/nsfwscanner/scanner.go` و `services/nsfw-model/nsfwmodel/classifier.go` و `server.go` و `downloader.go`.
- چرا/منبع: کد و تست سیاست اجرا؛ ارجاع LAW-GEN-11 و LAW-GEN-12.
- استثنای صریح: خطای تنظیمات گروه یعنی NSFW روشن؛ مصونیت و dry-run و صف بازبینی امروز نیست و نبودنشان باید تصمیم صریح باشد.
- تست/مدرک: `enforcementplan_test.go` و `classifier_test.go` و `redisresultcache_test.go`؛ تست مثبت واقعی هیوریستیک در آستانه پیش‌فرض و ویدیو/استیکر نیست.
- اشتباه نیازمند اصلاح: سقف هیوریستیک 0.8 زیر آستانه 0.85 است؛ ویدیو/استیکر webp/mp4 به decode عکس می‌رود و خطا می‌دهد؛ کش نتیجه آستانه و نسخه مدل را در کلید ندارد؛ endpointها احراز هویت ندارند؛ ابعاد تصویر محدود نیست؛ دانلود بریده‌شده بی‌صدا پذیرفته می‌شود. اصلاح چرخه اصلاح 2026-12-31: گیت مصونیت و dry-run و fail-closed تنظیمات برای NSFW رسانه تصویب است؛ مدل و آستانه تازه ساخته نمی‌شود و هیوریستیک به اسم مدل فروخته نمی‌شود (OD-NSFW-01).

### LAW-ANTISPAM-NSFW-02 — بن سراسری خودکار پروفایل اسکم و پورن خاموش است، خروجی فقط پیشنهاد و صف بازبینی

- وضعیت: approved در خاموشی بن سراسری خودکار — تاریخ: 2026-12-31 — حکم دادگاه چرخه اصلاح 2026-12-31 در `reports/court-report.md` (بخش چرخه اصلاح)؛ مدل آینده بند به تصمیم مالک OD-GLOBAL-01 است و تا آن تصمیم مسیر خاموش می‌ماند
- کلیدواژه: پروفایل اسکم پورن بن سراسری خودکار خاموش صف بازبینی گروه مبدأ | scam porn profile automatic global ban disabled review queue origin group | بن سراسری خودکار پروفایل اسکم و پورن خاموش است
- دامنه: nsfw-scanner پروفایل و طبقه‌بند متن و هر مسیر ساخت ActionGlobalBan از پروفایل. بخش بسته‌نشده: مدل آینده پروفایل (صف بازبینی و تایید ادمین، فقط گروه مبدأ، یا بن سراسری با تایید و راه برگشت و گیت هر گروه) که پرسش مالک OD-GLOBAL-01 است و در این چرخه اعمال نمی‌شود.
- متن ساده: بن سراسری خودکار پروفایل اسکم و پورن خاموش است و هیچ ActionGlobalBan خودکاری از پروفایل ساخته نمی‌شود. حداکثر خروجی پیشنهاد یا صف بازبینی با مدرک درست، نوع تخلف درست و گروه مبدأ است؛ اقدام، اگر روزی با تصمیم مالک تصویب شود، فقط در گروه مبدأ و با گیت مصونیت همان گروه است (LAW-ANTISPAM-DETECT-01) و منشأ و لاگ و اطلاع و audit دارد (LAW-ANTISPAM-ACTION-09).
- کار بخش‌ها با هم: رویداد پروفایل و پیش‌فیلتر نام و بیو و طبقه‌بند متن فقط پیشنهاد می‌سازند؛ صف بازبینی طبق LAW-ANTISPAM-REVIEW-01 با id و group_id حل می‌شود و هنگام تایید مصونیت فعلی هدف دوباره چک می‌شود؛ هیچ فن‌اوت سراسری از این مسیر بیرون نمی‌رود.
- جای زندگی: `services/nsfw-scanner/nsfwscanner/scanner.go` و `services/nsfw-model/nsfwmodel/classifier.go` و صف بازبینی.
- چرا/منبع: حرف صریح مالک که اقدام فقط داخل محدوده و گروه خودش باشد و VIP و معاف و ادمین مصون‌اند و هر اقدام لاگ و اطلاع و منشأ داشته باشد؛ اقدام بیرون از هر گروه بدون مصونیت و بدون اطلاع خلاف آن است. حکم دادگاه چرخه اصلاح بخش 1.3 و دسته 2؛ تصمیم باز قبلی 6 در بخش «خودکار بماند» با حرف مالک بسته شده است.
- استثنای صریح: هیچ استثنایی برای بن سراسری خودکار پروفایل نیست؛ تایید دوم و صف بازبینی هم از مصونیت گروه مقصد عبور نمی‌کنند.
- تست/مدرک: پروفایل مثبت، از جمله پروفایل «18+»، باید صفر ActionGlobalBan و حداکثر یک پیشنهاد یا ردیف صف با مدرک و نوع تخلف و گروه مبدأ بدهد؛ سناریوی شبیه‌ساز طبق LAW-ANTISPAM-INFRA-11.
- اشتباه نیازمند اصلاح: امروز نتیجه مثبت پروفایل مستقیم بن سراسری می‌سازد، نوع تخلف اسکم profanity ثبت می‌شود و زمینه گروه و مصونیت و اطلاع در مسیر نیست؛ خاموش کردن در بسته 3 حکم چرخه اصلاح است.

## دسته REVIEW

### LAW-ANTISPAM-REVIEW-01 — کم‌اطمینان به صف بازبینی، حل فقط با id و group_id و چک دوباره مصونیت

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه چرخه اصلاح 2026-12-31 در `reports/court-report.md` (بخش چرخه اصلاح)؛ جایگزین خودکار هنگام خرابی Postgres بند به تصمیم مالک OD-REVIEW-DB-01 است
- کلیدواژه: صف بازبینی اعتماد group_id مصونیت تایید Postgres | review queue confidence group scope immunity approval | صف بازبینی با id و group_id و چک دوباره مصونیت
- دامنه: قانون‌های حدسی message-analyzer و پیشنهاد پروفایل NSFW-02 و صف Postgres و پنل بازبینی و هر ردیف صف. بخش بسته‌نشده: جایگزین خودکار هنگام خرابی Postgres، که پرسش مالک OD-REVIEW-DB-01 است و در این چرخه ساخته نمی‌شود.
- متن ساده: تخلف کم‌اطمینان اکشن خودکار نمی‌گیرد و در صف ادمین می‌نشیند و تخلف بدون confidence خودکار است. ردیف صف فقط با `id + group_id` حل می‌شود، هنگام تایید مصونیت فعلی هدف در همان گروه دوباره چک می‌شود و تایید ردیف گروه دیگر رد ثبت‌شده می‌گیرد. شکست نوشتن صف تخلف را گم نمی‌کند: Nak یا dead-letter یا نگه‌داری قابل مشاهده دارد و مسیر پرخطر کم‌اطمینان به صف می‌رود، نه اقدام خودکار جایگزین.
- کار بخش‌ها با هم: قانون confidence می‌دهد، analyzer جدا می‌کند، Postgres نگه می‌دارد، پنل تایید و رد می‌کند و یادگیری از برگشت‌ها می‌خواند؛ تایید صف از گیت مصونیت LAW-ANTISPAM-DETECT-01 و منشأ و اطلاع LAW-ANTISPAM-ACTION-09 رد می‌شود و scope در query لایه داده بسته می‌شود (LAW-ANTISPAM-DATA-02).
- جای زندگی: `services/message-analyzer/msganalyzer/reviewqueue.go` و `shared/pgstore/reviewqueue.go` و پنل بازبینی command-handler.
- چرا/منبع: کد فعلی و حرف صریح مالک درباره محدوده گروه و مصونیت و لاگ و اطلاع؛ حکم دادگاه چرخه اصلاح دسته‌های 2 و 7.
- استثنای صریح: فقط قانون‌های حدسی و پیشنهادهای نام‌برده به صف می‌روند؛ هیچ تاییدی، حتی با تایید دوم، از مصونیت گروه مقصد عبور نمی‌کند.
- تست/مدرک: تایید ردیف با id درست و گروه غلط صفر ردیف و خطای صریح بدهد، تایید هدف تازه VIPشده رد شود و شکست Postgres تخلف را با Nak یا dead-letter نگه دارد.
- اشتباه نیازمند اصلاح: امروز حل ردیف scope گروه ندارد، مصونیت هنگام تایید دوباره چک نمی‌شود و نبود Postgres یعنی نه اکشن نه صف؛ اصلاح در بسته‌های 4 و 6 حکم چرخه اصلاح است.

## دسته DRYRUN

### LAW-ANTISPAM-DRYRUN-01 — dry-run یعنی هیچ اقدام تنبیهی واقعی، فقط audit با نتیجه dry-run

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه چرخه اصلاح 2026-12-31 در `reports/court-report.md` (بخش چرخه اصلاح)؛ تنگ کردن دامنه بعد از این پیش‌فرض امن پرسش مالک OD-DRYRUN-01 است
- کلیدواژه: حالت آزمایشی درای ران سرکوب اقدام تنبیهی audit | dry run suppress punitive action audit simulation | dry-run یعنی هیچ اقدام تنبیهی واقعی
- دامنه: همه مسیرهای اقدام تنبیهی در همه تولیدکننده‌ها و گیت نهایی اجرا: قفل ساختاری، لیست سیاه، رسانه موقت، گیت ورود و اضطراری و تبچی events-manager، فیلتر و تبچی و NSFW و sybil و فن‌اوت. بخش بسته‌نشده: تنگ کردن دامنه یا واقعی ماندن بعضی اقدام‌ها، که فقط با تصمیم صریح مالک در OD-DRYRUN-01 و با اسم صادقانه حالت ممکن است.
- متن ساده: در گروه dry-run هیچ اقدام تنبیهی واقعی منتشر یا اجرا نمی‌شود؛ همه مسیرها سرکوب و فقط audit با نتیجه dry-run می‌نویسند. اثرات جانبی ثبت (آرشیو، مدرک، سیگنال رفتار، هش، صف بازبینی و شاهد تبچی) یا سرکوب می‌شود یا با برچسب dry-run ثبت می‌شود و هرگز مبنای اقدام بعدی نمی‌شود. متن پنل و قانون همین دامنه را صریح می‌گوید و ادعای «بدون اثر واقعی» فقط با این دامنه مجاز است.
- کار بخش‌ها با هم: یک نقطه سرکوب مشترک در تولید و چک نهایی در اجرا؛ سرکوب‌شده طبق LAW-ANTISPAM-ACTION-09 منشأ و outcome dry-run دارد و مصونیت LAW-ANTISPAM-DETECT-01 و کلید سراسری LAW-ANTISPAM-FEATURES-01 هم‌زمان اعمال می‌شوند.
- جای زندگی: نقطه سرکوب مشترک تولیدکننده‌ها و چک نهایی action-worker؛ امروز فقط بخشی از message-analyzer در `services/message-analyzer/msganalyzer/analyzer.go`.
- چرا/منبع: شکایت مالک از اقدام بی‌خبر و حرف صریح او درباره لاگ و اطلاع هر اقدام؛ حکم دادگاه چرخه اصلاح دسته 6 (رای 21 به 2 با 1 ممتنع، dissent ثبت‌شده). این پیش‌فرض امن تصمیم باز قبلی 4 را برای اجرا می‌بندد.
- استثنای صریح: ثبت جانبی برچسب‌دار dry-run که هرگز مبنای اقدام بعدی نمی‌شود؛ هیچ اقدام تنبیهی واقعی استثنا نیست.
- تست/مدرک: هر مسیر جدول پوشش اقدام تنبیهی در گروه dry-run باید صفر اقدام واقعی و یک audit با نتیجه dry-run بدهد و ثبت برچسب‌دار آن در اقدام بعدی مصرف نشود؛ سناریوی شبیه‌ساز dry-run هر قابلیت طبق LAW-ANTISPAM-INFRA-11.
- اشتباه نیازمند اصلاح: امروز بن و حذف تبچی و حذف فیلتر و چند مسیر دیگر در dry-run اجرا می‌شوند و ثبت‌های جانبی بی‌برچسب می‌مانند؛ اصلاح در بسته 8 حکم چرخه اصلاح است.

## دسته DSL

### LAW-ANTISPAM-DSL-01 — قانون پویا محدود، خراب جدا، زنده فقط با چرخه عمر کامل

- وضعیت: draft — تاریخ: 2026-12-31 — حکم دادگاه در `reports/court-report.md`
- کلیدواژه: قانون پویا | dynamic rule dsl | قانون پویا محدود، خراب جدا، زنده فقط با چرخه عمر کامل
- دامنه: shared/ruledsl و rulesnapshot و مصرف‌کننده آینده و پنل قانون؛ Rule Engine ثابت امروز بیرون است.
- متن ساده: قانون پویا فقط AST JSON محدود با عملگر بسته و سقف هزینه است، نه کد و SQL و عبارت آزاد. قانون خراب فقط خودش کنار می‌رود. تا وضعیت، انقضا، استثنا، دامنه و نرمال‌ساز در مصرف‌کننده اعمال نشوند، قانون پویا زنده نیست و فقط بنیاد و Preview است.
- کار بخش‌ها با هم: Mongo منبع حقیقت، کامپایل و اعتبارسنجی در ruledsl، کش اسنپ‌شات Redis با آخرین سالم، Preview بدون اثر جانبی و ارزیابی خالص روی حقایق محدود.
- جای زندگی: `shared/ruledsl/types.go` و `validate.go` و `compile.go` و `evaluate.go` و `shared/rulesnapshot/rulesnapshot.go` و `preview.go`.
- چرا/منبع: کد و تست و fuzz؛ ارجاع LAW-GEN-01 و LAW-GEN-11 و LAW-GEN-12.
- استثنای صریح: similarity_gte رد می‌شود؛ متن خام در حقایق ارزیابی نیست.
- تست/مدرک: `shared/ruledsl/*_test.go` و `shared/rulesnapshot/*_test.go`؛ تست وضعیت/انقضا/استثنا چون اعمال نمی‌شوند نیست.
- اشتباه نیازمند اصلاح: اعتبارسنجی نسخه و وضعیت و دامنه و نوع finding و confidence و انقضا و خالی‌بودن all/any و سازگاری field با op را چک نمی‌کند؛ عملگر منفی روی field ناشناخته می‌تواند match شود؛ ارزیابی مقدار JSON را هر بار دوباره می‌خواند؛ checksum فقط id و نسخه است و محتوای قانون را نمی‌گیرد؛ اسنپ‌شات قانون کامپایل‌نشده را هم کش می‌کند و جلو بردن نسخه اتمیک نیست.


## دسته GROUPINTEL

### LAW-ANTISPAM-GROUPINTEL-01 — هوش گروه تحلیلی غیرحیاتی و بدون متن

- وضعیت: draft — تاریخ: 2026-12-31 — حکم دادگاه در `reports/court-report.md`
- کلیدواژه: هوش گروه | group intelligence profile | هوش گروه تحلیلی غیرحیاتی و بدون متن
- دامنه: group-intelligence و shared/groupintel و Redis؛ تصمیم اعتدال بیرون است.
- متن ساده: مشاهده گروه بدون متن خام و با هش HMAC کاربر تجمیع می‌شود؛ خرابی آن فقط شکاف تحلیلی است و نباید اعتدال را نگه دارد یا اقدام بسازد. پروفایل محلی تا وقتی مصرف‌کننده و نمایش ندارد قابلیت کاربر نیست.
- کار بخش‌ها با هم: رویداد مشاهده، پنجره UTC و سقف هر کاربر و TTL در Redis، خواندن پروفایل و پوشش مشاهده؛ ExtractFeatures متنی به این مسیر وصل نیست چون رویداد متن ندارد.
- جای زندگی: `services/group-intelligence/giservice/service.go` و `profile.go` و `config.go` و `shared/groupintel/features.go`.
- چرا/منبع: کد و تست؛ ارجاع LAW-GEN-12.
- استثنای صریح: نبود کلید HMAC در شروع fail-fast است، ولی خطای هر رویداد بعد از شروع Ack می‌شود و مشاهده گم می‌شود.
- تست/مدرک: `giservice/*_test.go` و `shared/groupintel/features_test.go`؛ تست مصرف پروفایل نیست چون مصرف‌کننده نیست.
- اشتباه نیازمند اصلاح: envهای Ack اختصاصی به consumer نمی‌رسند؛ ساعت هفته UTC است و برای گروه محلی تفسیر جدا می‌خواهد.


## دسته FEATURES

### LAW-ANTISPAM-FEATURES-01 — کلید سراسری قابلیت در ورودی هر مسیر و چک نهایی اجرا enforce می‌شود

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه چرخه اصلاح 2026-12-31 در `reports/court-report.md` (بخش چرخه اصلاح)
- کلیدواژه: کلید قابلیت سراسری خاموش اجرا fail-closed نامعلوم | feature flag kill switch enforcement fail closed unknown | کلید سراسری قابلیت در ورودی و چک نهایی اجرا
- دامنه: shared/features و پنل و فرمان و همه سرویس‌های مجری قابلیت و اقدام صف‌شده آن‌ها. بخش بسته‌نشده: هسته تعدیل‌گری که کلید قابلیت ندارد.
- متن ساده: خاموش کردن قابلیت یعنی هم ناپدید از منو و فرمان و هم بی‌اثر در اجرا، از جمله اقدام صف‌شده پیش از خاموش کردن. کلید سراسری در ورودی هر مسیر و در چک نهایی لایه اجرا enforce می‌شود. خطای خواندن kill switch برای قابلیت پیامددار وضعیت نامعلوم صریح و fail-closed است و `SetEnabled` ناموفق خطا می‌دهد، نه موفقیت.
- کار بخش‌ها با هم: کاتالوگ فرمان و تاگل و مسیر را به قابلیت وصل می‌کند، Mongo وضعیت را نگه می‌دارد، Redis flip را فوری پخش می‌کند و هر تولیدکننده و اجراکننده نهایی پیش از اقدام چک می‌کند؛ سرکوب‌شده outcome ثبت‌شده دارد (LAW-ANTISPAM-ACTION-09) و dry-run قانون جدا دارد (LAW-ANTISPAM-DRYRUN-01).
- جای زندگی: `shared/features/features.go` و `store.go` و نقطه‌های ورودی و اجرای نهایی همه مسیرهای قابلیت‌دار.
- چرا/منبع: کد کاتالوگ و store و حکم دادگاه چرخه اصلاح دسته 6؛ ارجاع LAW-GEN-03.
- استثنای صریح: بن و سکوت و اخطار و حذف و setup و panel کلید ندارند و همیشه می‌مانند، ولی تابع مصونیت و منشأ و اطلاع‌اند.
- تست/مدرک: کلید tabchi و nsfw خاموش صفر اقدام بدهد، اقدام صف‌شده بعد از خاموش کردن اجرا نشود و خطای خواندن کلید برای قابلیت پیامددار fail-closed با outcome نامعلوم باشد.
- اشتباه نیازمند اصلاح: امروز هیچ سرویس تشخیصی کلید tabchi و learning و nsfw و filters و review_queue و exemptions را در اجرا چک نمی‌کند و خطای خواندن fail-open است؛ اصلاح در بسته 8 حکم چرخه اصلاح است.

## دسته EVIDENCE

### LAW-ANTISPAM-EVIDENCE-01 — مدرک و آرشیو: فقط متخلف، با نگهداری صریح

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه در `reports/court-report.md`
- کلیدواژه: مدرک آرشیو | evidence archive retention | مدرک و آرشیو: فقط متخلف، با نگهداری صریح
- دامنه: message-analyzer و nsfw-scanner و Mongo و Postgres و دکمه افشای فحش؛ خواندن مدرک بیرون B است.
- متن ساده: پیام پاک آرشیو نمی‌شود؛ متن خام فقط برای پیام متخلف و برای افشای ادمین نگه داشته می‌شود و مدرک تخلف دسته‌ای و best-effort نوشته می‌شود. مدت نگهداری و حذف باید قانون داشته باشد، نه سکوت.
- کار بخش‌ها با هم: analyzer و اسکنر مدرک را روی subject مشترک می‌فرستند، مصرف‌کننده دسته‌ای analyzer در Mongo می‌نویسد، آرشیو متن جدا و فوری است تا دکمه افشا کار کند.
- جای زندگی: `services/message-analyzer/msganalyzer/analyzer.go` و `violationevidencebatch.go` و `profanityreveal.go` و `services/nsfw-scanner/nsfwscanner/scanner.go`.
- چرا/منبع: کد و تست انتشار مدرک؛ ارجاع LAW-GEN-12.
- استثنای صریح: ویژگی اخیر یادگیری متن خام ندارد و 48 ساعت می‌ماند؛ مدرک پروفایل نام کاربری و دلیل را در Detail می‌گذارد.
- تست/مدرک: `archiveviolations_test.go` و `violationevidencepublish_test.go` و `profanityreveal_test.go`؛ تست نگهداری و حذف نیست.
- اشتباه نیازمند اصلاح: برای آرشیو متن و مدرک تخلف در بخش B TTL یا حذف دیده نمی‌شود؛ تحویل دوباره مدرک تکراری می‌سازد.


## دسته DELIVERY

### LAW-ANTISPAM-DELIVERY-01 — تحویل دوباره نباید اقدام را گم یا دوبرابر کند

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه در `reports/court-report.md`
- کلیدواژه: تحویل دوباره | redelivery retry ack | تحویل دوباره نباید اقدام را گم یا دوبرابر کند
- دامنه: همه consumerهای B و انتشار اکشن و مدرک و شمارنده‌ها؛ مجری اکشن بیرون B است.
- متن ساده: Ack فقط بعد از اثر لازم، Nak برای خطای گذرا، Term برای پیام خراب؛ انتشار چند اکشن و شمارنده و مدرک باید در تحویل دوباره یا ضدتکرار داشته باشد یا آگاهانه تکراری‌پذیر اعلام شود.
- کار بخش‌ها با هم: dedup پیام، شمارنده Redis، انتشار اکشن و مدرک و سیگنال و Ack یک قرارداد واحدند و ترتیبشان مهم است.
- جای زندگی: `services/message-analyzer/msganalyzer/analyzer.go` و `services/behavior-analyzer/behavioranalyzer/service.go` و `services/nsfw-scanner/nsfwscanner/scanner.go` و `services/sybil-detection/sybil/detector.go` و `services/group-intelligence/giservice/service.go`.
- چرا/منبع: کد؛ ارجاع LAW-GEN-11.
- استثنای صریح: سیگنال رفتار و مدرک و هوش گروه best-effort و گم‌شدنشان پذیرفته است؛ اکشن اعتدال چنین استثنایی ندارد.
- تست/مدرک: تست دسته مدرک و استخر کارگر هست؛ تست تحویل دوباره سرتاسری نیست.
- اشتباه نیازمند اصلاح: dedup قبل از انتشار هش و اکشن ثبت می‌شود و Nak بعدی می‌تواند با dedup Ack شود و اکشن باقی‌مانده گم شود؛ انتشار جزئی اکشن‌ها و اقدام NSFW در retry تکراری می‌شود؛ sybil و group-intelligence خطای داخلی را Ack می‌کنند.


## دسته CONFIG

### LAW-ANTISPAM-CONFIG-01 — پیکربندی اعلام‌شده باید همان پیکربندی حاکم باشد

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه در `reports/court-report.md`
- کلیدواژه: پیکربندی محیط | config env knob | پیکربندی اعلام‌شده باید همان پیکربندی حاکم باشد
- دامنه: همه سرویس‌های B و env و سازنده‌های تایپ‌شده؛ مقادیر واقعی محیط بیرون برگه‌اند.
- متن ساده: هر env مستند باید به مسیر زنده برسد و مقدار نامعتبرِ خطرناک در شروع رد شود؛ سازنده تست و سازنده تولید نباید رفتار امنیتی متفاوت بسازند.
- کار بخش‌ها با هم: LoadConfig، سازنده سرویس، consumer و آستانه‌ها یک زنجیره‌اند و لاگ شروع باید مقدار حاکم را نشان بدهد.
- جای زندگی: فایل‌های `config.go` و `cmd/main.go` هر 7 سرویس و سازنده‌های داخل فایل اصلی هر سرویس.
- چرا/منبع: کد؛ ارجاع LAW-GEN-11.
- استثنای صریح: نام consumer در چند سرویس عمدا ثابت است و env آن فقط لاگ است؛ اگر می‌ماند باید در مستند همان‌طور نوشته شود.
- تست/مدرک: تست پیکربندی group-intelligence هست؛ برای بقیه تقریبا نیست.
- اشتباه نیازمند اصلاح: فهرست ناوصل‌ها در بخش 2.12؛ به‌ویژه پورت پیش‌فرض ناهماهنگ مدل و اسکنر و آستانه نام مشابه صفر در NewWithConfig sybil.

- **مدرک و دامنه بخش D (ادغام دادگاه)**: مدخل مشترک دادگاه است؛ دامنه نهایی هر 18 سرویس پروژه است و تنظیمات گروه پنل مال LAW-ANTISPAM-SET-01 و LAW-ANTISPAM-SET-04 است. مدرک بخش D:

- دامنه: هر 6 سرویس این بخش. ارجاع LAW-GEN-11.
- متن ساده: هر env و knob یا در مسیر واقعی اثر دارد یا حذف شده است؛ constructor موازی بی‌استفاده (`NewWithConfig` بدون caller) ممنوع است؛ اعتبارسنجی کانفیگ روی همان مقداری انجام می‌شود که اجرا مصرف می‌کند.
- کار بخش‌ها با هم: main کانفیگ را می‌خواند و به سازنده می‌دهد؛ سازنده از env دوباره نمی‌خواند.
- جای زندگی: `cmd/main.go` و `config.go` هر سرویس.
- چرا/منبع: در action-worker کانفیگ خوانده و log می‌شود ولی به `New` داده نمی‌شود، پس `ACTION_CONSUMER` و `ACTION_ACK_WAIT` و `ACTION_MAX_DELIVER` و `ACTION_MAX_ACK_PENDING` و `ACTION_API_TIMEOUT` و `ACTION_STATS_INTERVAL` از آن مسیر اثر ندارند و timeout کلاینت ثابت 15 ثانیه است؛ در data-fetcher هم main `New` را صدا می‌زند نه `NewWithConfig`، نمادها خام از env خوانده می‌شوند، Workers استفاده نمی‌شود و حداقل فاصله 5 ثانیه قابل دور زدن است؛ در utility-market نام consumer از کانفیگ log می‌شود ولی در Start ثابت است و `UTILITY_CONSUMER` اثر ندارد.
- استثنای صریح: knobهایی که bootstrap مشترک واقعاً مصرف می‌کند (MaxDeliver و AckWait پایه از کانفیگ NATS مشترک) از این قانون بیرون‌اند، اگر مستند شوند.
- تست/مدرک: تست اثر هر env روی رفتار؛ امروز نیست.
- اشتباه نیازمند اصلاح: سه سرویس کانفیگ مرده دارند و اپراتور با تغییر env فکر می‌کند رفتار عوض شده ولی نشده است.


## دسته REPLAY

### LAW-ANTISPAM-REPLAY-01 — شبیه‌سازی قفل کران پایین است، نه عدد قطعی

- وضعیت: draft — تاریخ: 2026-12-31 — حکم دادگاه در `reports/court-report.md`
- کلیدواژه: شبیه سازی بازپخش | replay simulation | شبیه‌سازی قفل کران پایین است، نه عدد قطعی
- دامنه: replay و آرشیو Mongo و پنل یا یادگیری آینده؛ اجرای زنده بیرون است.
- متن ساده: replay فقط روی پیام آرشیوشده و با تنظیم امروز می‌سنجد و همیشه باید کران پایین و دلیلش را کنار عدد نشان بدهد؛ قفل بدون سیگنال آرشیوی جواب نمی‌گیرد.
- کار بخش‌ها با هم: آرشیو تخلف، قانون واقعی، تنظیم امروز و نتیجه NeverExact با یادداشت؛ هیچ اثری روی پیام و تنظیم ندارد.
- جای زندگی: `services/message-analyzer/msganalyzer/replay/replay.go`.
- چرا/منبع: کد و تست؛ ارجاع LAW-GEN-11.
- استثنای صریح: لینک و هشتگ در حالت کاملا روشن شبیه‌سازی می‌شوند، نه آستانه فعلی گروه؛ فهرست فحش بیرونی در replay نیست.
- تست/مدرک: `replay/replay_test.go`؛ صداکننده در B نیست.
- اشتباه نیازمند اصلاح: کامنت پکیج 16 قفل می‌گوید ولی نقشه و تست 17 قفل دارند.


## دسته CMD

### LAW-ANTISPAM-CMD-01 — شناسه فرمان یکی است، کلمه فرمان داده است

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه در `reports/court-report.md`
- کلیدواژه: فرمان دستور | command capability trigger | شناسه فرمان یکی است، کلمه فرمان داده است
- دامنه: فرمان متنی، help، پنل، موتور اعلانی؛ وب ندارد چون محصول وب ندارد.
- متن: هر فرمان یک ID ثابت و یک Perm در رجیستری دارد؛ کلمه فارسی/انگلیسی و کلمه سفارشی گروه فقط به ID حل می‌شود و هیچ سرویسی روی متن محلی switch نمی‌کند.
- با هم: dispatcher متن را حل می‌کند، command-handler روی ID تصمیم می‌گیرد، triggers و commands.yaml کلمه می‌دهند، group override در Redis روی آن می‌نشیند.
- جای زندگی: shared/commands/commands.go و triggers.json و group_override.go؛ config/locale/commands.yaml.
- چرا/منبع: کد رجیستری و 166 ID؛ LAW-GEN-04.
- استثنا: alias داخل config/commands فقط مستند است و کلمه واقعی نیست.
- تست/مدرک: goldenmaster_test.go و reload_test.go در shared/commands؛ اجرا اثبات نشد.
- اشتباه نیازمند اصلاح: دو منبع کلمه (triggers.json و commands.yaml و alias YAML) می‌تواند drift کند؛ منبع یگانه یا تست برابری کامل لازم است.

### LAW-ANTISPAM-CMD-02 — ترتیب گیت فرمان ثابت است و رد فرمان برای ادمین شناخته‌شده پاسخ دلیل دارد

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه چرخه اصلاح 2026-12-31 در `reports/court-report.md` (بخش چرخه اصلاح)؛ سکوت برای غیرادمین تا تصمیم مالک OD-SILENT-01 پیش‌فرض امن این چرخه است
- کلیدواژه: فرمان دستور رد پاسخ دلیل ادمین شناخته‌شده سکوت غیرادمین | command rejection reason known admin silent non-admin | رد فرمان برای ادمین شناخته‌شده پاسخ دلیل دارد
- دامنه: همه فرمان‌های متنی؛ callback قانون جدا دارد (LAW-ANTISPAM-PANEL-01). بخش بسته‌نشده: پاسخ یا سکوت برای غیرادمین، که پرسش مالک OD-SILENT-01 است.
- متن ساده: ترتیب گیت فرمان ثابت است: dedup، کلید قابلیت ناوگان، غیرفعال گروهی، مسیر خاص، capability و چک مصونیت هدف طبق LAW-ANTISPAM-DETECT-01. رد فرمان برای ادمین شناخته‌شده پاسخ کوتاه دلیل دارد (مجوز، هدف پیدا نشد، مقدار نامعتبر، هدف مصون) و audit می‌شود؛ سکوت برای غیرادمین فقط تا وقتی مالک در OD-SILENT-01 خلافش را نگفته پیش‌فرض امن این چرخه است و اگر مالک سکوت را برگزیند استثنای صریح همین مدخل می‌شود.
- کار بخش‌ها با هم: features و commandpolicy پیش از handler و requiredPermission و checkCapability و چک مصونیت هدف گیت‌های آخرند؛ پاسخ رد، دلیل داخلی حساس را در گروه منتشر نمی‌کند.
- جای زندگی: `services/command-handler/cmdhandler/handler.go` و `commandpolicy.go` و `permissions.go`.
- چرا/منبع: کد فعلی و دلیل صریح تبلیغ نکردن قابلیت خاموش، با اصلاح دادگاه چرخه اصلاح دسته 7 که تصمیم باز قبلی 40 را در بخش ادمین شناخته‌شده می‌بندد.
- استثنای صریح: مسیرهای خاص گیت خودشان را دارند و فرمان‌های عمومی permNone‌اند؛ سکوت غیرادمین فقط با قید OD-SILENT-01 بالا.
- تست/مدرک: فرمان ردشده ادمین شناخته‌شده برای هر دلیل یک پاسخ کوتاه و audit بدهد و فرمان روی هدف مصون پیام روشن رد داشته باشد؛ تست ترتیب کامل گیت لازم است.
- اشتباه نیازمند اصلاح: امروز رد فرمان برای همه بی‌صداست و عیب‌یابی ادمین و فهم رد مصونیت ممکن نیست؛ اصلاح در بسته‌های 4 و 10 حکم چرخه اصلاح است.

### LAW-ANTISPAM-CMD-03 — capability نام‌دار است و سه دور زدن صریح دارد

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه در `reports/court-report.md`
- کلیدواژه: فرمان دستور | command capability trigger | capability نام‌دار است و سه دور زدن صریح دارد
- دامنه: فرمان و پنل گروه؛ superpanel دامنه جدا دارد (PANEL-04).
- متن: هر فرمان capability نام‌دار خودش را می‌خواهد؛ root ربات، سازنده گروه و ادمین ناشناس از گیت گروهی رد می‌شوند و هیچ دور زدن دیگری نیست.
- با هم: رجیستری Perm می‌دهد، checkCapability به متد groupsettings وصل می‌کند، سازنده از تلگرام پرسیده می‌شود.
- جای زندگی: shared/commands/commands.go؛ cmdhandler/permissions.go.
- چرا/منبع: حادثه قفل شدن مالک و سازنده بعد از پاک شدن دیتابیس، در کامنت کد.
- استثنا: root-onlyها (pause سراسری، حذف superadmin) از این دور زدن استفاده نمی‌کنند؛ ادمین ناشناس در callback شناخته نمی‌شود.
- تست/مدرک: adminreload_test.go برای حقوق واقعی ادمین؛ تست دور زدن‌ها اثبات نشد.
- اشتباه نیازمند اصلاح: panel با PermManageLocks باز و با PermConfig کلیک می‌شود؛ یک capability برای هر دو لازم است. اصلاح چرخه اصلاح 2026-12-31: capability فرمان از چک مصونیت هدف عبور نمی‌کند و ادمین ناشناس علیه ادمین رد می‌شود؛ demote و removebotadmin چک هدف دارد و رکورد سازنده حذف نمی‌شود.


## دسته SETUP

### LAW-ANTISPAM-SETUP-01 — setup گروه تازه آزاد، اجرای دوباره بی‌اثر، reinstall مخرب و صریح

- وضعیت: draft — تاریخ: 2026-12-31 — حکم دادگاه در `reports/court-report.md`
- کلیدواژه: راه اندازی گروه | setup install group | setup گروه تازه آزاد، اجرای دوباره بی‌اثر، reinstall مخرب و صریح
- دامنه: فرمان setup/reinstall و پروفایل‌ها؛ پنل ندارد.
- متن: گروه ساخته‌نشده را هر عضو setup می‌کند؛ setup دوباره هیچ تنظیمی را عوض نمی‌کند و فقط ادمین‌ها را همگام می‌کند؛ reinstall کل تنظیمات را با پروفایل جایگزین و فقط زبان را نگه می‌دارد.
- با هم: فرمان، groupsettings، همگام‌سازی ادمین از Bot API، audit و پاسخ کارت.
- جای زندگی: cmdhandler/settingscommand.go و setupprofiles.go؛ config/profiles/setup بیرون بخش.
- چرا/منبع: حادثه پاک شدن تنظیمات در اجرای دوباره setup، در کامنت کد.
- استثنا: reinstall روی گروه ساخته‌شده مجوز تنظیمات یا superadmin می‌خواهد.
- تست/مدرک: setuppresets_test.go و setupprofiles_test.go.
- اشتباه نیازمند اصلاح: reinstall تایید دوم و پشتیبان خودکار ندارد؛ قبل از reset باید backup گرفته یا تایید گرفته شود.


## دسته PANEL

### LAW-ANTISPAM-PANEL-01 — هر کلیک پنل دوباره مجاز می‌شود و toggle مالکی از پنل گروه بسته است

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه در `reports/court-report.md`
- کلیدواژه: پنل تنظیمات دکمه | panel settings button callback | هر کلیک پنل دوباره مجاز می‌شود و toggle مالکی از پنل گروه بسته است
- دامنه: پنل گروه و پی‌وی؛ superpanel جدا.
- متن: دیده شدن دکمه مجوز نیست؛ هر callback مجوز همان گروه را دوباره چک می‌کند و toggle مالکی حتی با callback دست‌ساز از پنل گروه اجرا نمی‌شود.
- با هم: callback، checkCapability یا CanManageSettings، renderPanelRoute مشترک، groupsettings و audit toggle.
- جای زندگی: cmdhandler/panel.go و panelpv.go.
- چرا/منبع: هر عضو گروه می‌تواند دکمه inline را بزند؛ کامنت و کد رد owner toggle.
- استثنا: superadmin در پی‌وی برای هر گروه مجاز است؛ help عمومی چنین چکی ندارد.
- تست/مدرک: panel_test.go و panelroutesaudit_test.go و panelpv_test.go.
- اشتباه نیازمند اصلاح: ناهماهنگی PermManageLocks و PermConfig و نبودن ادمین ناشناس در callback.

### LAW-ANTISPAM-PANEL-02 — پنل ویرایش همان پیام است و دکمه کهنه روی وضعیت تازه عمل نمی‌کند

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه در `reports/court-report.md`
- کلیدواژه: پنل تنظیمات دکمه | panel settings button callback | پنل ویرایش همان پیام است و دکمه کهنه روی وضعیت تازه عمل نمی‌کند
- دامنه: همه صفحه‌های پنل و superpanel و انتخاب زبان.
- متن: ناوبری و toggle همان پیام را با همان ربات ویرایش می‌کند؛ بستن حذف است؛ route ناشناخته بی‌صدا رد و route قدیمی شناخته‌شده به صفحه امروز می‌رود؛ تحویل دوباره callback اثر دوم ندارد.
- با هم: ActionEditMessage و ActionAnswerCallback با BotID، dedup در Redis، تایمر بی‌کاری کشویی بعد از اولین کلیک.
- جای زندگی: cmdhandler/panel.go و start.go.
- چرا/منبع: جلوگیری از flicker و toggle دوم؛ کامنت کد.
- استثنا: باز شدن پنل و پاسخ فرمان پیام تازه است؛ پنل بی‌کلیک تایمر ندارد.
- تست/مدرک: panel_test.go برای pin شدن BotID؛ commandcleanup_test.go.
- اشتباه نیازمند اصلاح: toggle دکمه کهنه وضعیت فعلی را برعکس می‌کند و می‌تواند خلاف قصد باشد؛ callback باید حالت مورد انتظار را حمل کند یا قبل از اجرا تازه‌سازی بخواهد.

### LAW-ANTISPAM-PANEL-03 — پنل پی‌وی گروه را از callback باور نمی‌کند

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه در `reports/court-report.md`
- کلیدواژه: پنل تنظیمات دکمه | panel settings button callback | پنل پی‌وی گروه را از callback باور نمی‌کند
- دامنه: panel در پی‌وی و panel pv و findgroup/finduser.
- متن: شناسه گروه داخل pnv فقط نشانی است؛ هر کلیک مدیریت همان گروه یا superadmin بودن را دوباره ثابت می‌کند و رندر همان renderPanelRoute گروه است.
- با هم: rewriteMarkupForPV و parsePVCallback دور همان منطق پنل؛ زبان از ترجیح کاربر یا گروه.
- جای زندگی: cmdhandler/panelpv.go.
- چرا/منبع: LAW-GEN-09 و جلوگیری از drift دو سطح.
- استثنا: settingsui pilot در پی‌وی نیست.
- تست/مدرک: panelpv_test.go.
- اشتباه نیازمند اصلاح: انتخاب‌گر پی‌وی سقف 20 و بدون صفحه‌بندی است؛ گروه‌های بعد از 20 از پی‌وی گم‌اند.

### LAW-ANTISPAM-PANEL-04 — superpanel سطح مالک است و root از superadmin جداست

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه در `reports/court-report.md`
- کلیدواژه: پنل تنظیمات دکمه | panel settings button callback | superpanel سطح مالک است و root از superadmin جداست
- دامنه: superpanel، فرمان‌های سراسری، قابلیت ناوگان، تنظیمات ویژه گروه.
- متن: superpanel فقط پی‌وی و superadmin؛ حذف و افزودن superadmin و توقف سراسری فقط root؛ قابلیت خاموش‌شده از پنل گروه ناپدید می‌شود و ادمین گروه آن را عوض نمی‌کند.
- با هم: env root، فهرست دیتابیس superadmin، features، همان رندر toggle با callback ‏sap.
- جای زندگی: cmdhandler/superpanel.go و featurepanel.go و globaladmin.go.
- چرا/منبع: LAW-GEN-09؛ دامنه ناوگان روی سطح ناوگان می‌نشیند.
- استثنا: superadmin دیتابیس فهرست مدیران ارشد را می‌بیند ولی حذف نمی‌کند.
- تست/مدرک: superpanel_test.go و globaladmin_test.go.
- اشتباه نیازمند اصلاح: حذف superadmin و broadcast سراسری و تأیید تبچی تایید دوم ندارند. اصلاح چرخه اصلاح 2026-12-31: فهرست سراسری فقط در superpanel است، بن و میوت سراسری پیش‌نمایش scope و تایید دوم و گیت مصونیت هر گروه مقصد و اطلاع هر مقصد و audit مادر دارد و پاسخ شمارش واقعی است.


## دسته GATE

### LAW-ANTISPAM-GATE-01 — تنظیم گیت ورود یک جا دیده می‌شود، اجرا بیرون فرمان است

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه در `reports/court-report.md`
- کلیدواژه: گیت ورود کپچا | join gate captcha | تنظیم گیت ورود یک جا دیده می‌شود، اجرا بیرون فرمان است
- دامنه: فرمان و پنل تنظیم گیت؛ اجرای چالش در events-manager و قانون آن بخش جدا می‌خواهد.
- متن: captcha و عضویت اجباری و اد اجباری و معافیت تأییدشده از پنل و فرمان یک تنظیم واحد را عوض می‌کنند؛ کانال عضویت اجباری قبل از ذخیره بررسی می‌شود.
- با هم: toggle پنل، فرمان set*، groupsettings و مصرف‌کننده events-manager.
- جای زندگی: cmdhandler/paneladvanced.go و paneladvforcedjoin.go و settingscommand.go و emergency.go.
- چرا/منبع: کد تنظیم و بررسی کانال؛ LAW-GEN-03.
- استثنا: خاموش کردن عضویت اجباری از پنل هست، تنظیم کانال تازه نیست.
- تست/مدرک: paneladvedit_test.go برای صفحه عضویت اجباری؛ اجرای گیت اثبات نشد.
- اشتباه نیازمند اصلاح: نوع کپچا و تلاش و مهلت و تعداد اد اجباری در پنل نیستند؛ گپ پنل و فرمان.


## دسته FED

### LAW-ANTISPAM-FED-01 — فدراسیون مجوز دو لایه و فن‌اوت سقف‌دار دارد

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه در `reports/court-report.md`
- کلیدواژه: فدراسیون بن سراسری | federation fban | فدراسیون مجوز دو لایه و فن‌اوت سقف‌دار دارد
- دامنه: فرمان‌های فدراسیون؛ پنل فدراسیون نیست.
- متن: اول capability گروه، بعد مدیر یا مالک فدراسیون؛ join و leave فقط لایه گروه و کد را می‌خواهند؛ fban در 50 گروه یا بیشتر رد می‌شود.
- با هم: pgstore فدراسیون، ActionBan برای هر گروه، audit fban.
- جای زندگی: cmdhandler/federation.go؛ config/commands/federation.
- چرا/منبع: کد requireFederationAdmin و آستانه 50.
- استثنا: unfban سقف و تایید ندارد.
- تست/مدرک: federation_test.go فقط parse کد را می‌سنجد.
- اشتباه نیازمند اصلاح: fban زیر 50 تایید دوم ندارد و بالای 50 اصلاً راه ندارد؛ جریان تایید با نمایش scope لازم است. audit افزودن و حذف مدیر فدراسیون نیست. اصلاح چرخه اصلاح 2026-12-31: fban در هر گروه مقصد گیت مصونیت همان گروه و منشأ و ActorID و دلیل و پیش‌نمایش scope و تایید دوم و اطلاع هر مقصد و audit مادر با نتیجه هر گروه دارد؛ joinfed بدون تایید مالک یا مدیر فدراسیون عضویت کامل نمی‌سازد و unfban و join و leave audit دارد.


## دسته NOTES

### LAW-ANTISPAM-NOTES-01 — نوت و فیلتر خواندنشان عمومی و نوشتنشان ادمینی است

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه در `reports/court-report.md`
- کلیدواژه: نوت فیلتر | notes filters | نوت و فیلتر خواندنشان عمومی و نوشتنشان ادمینی است
- دامنه: فرمان نوت/فیلتر و لیست پنل؛ اجرای فیلتر روی پیام بیرون بخش است.
- متن: ساخت و پاک کردن PermConfig می‌خواهد؛ get نوت و لیست‌ها برای عضو باز است؛ فیلتر رسانه‌ای با ریپلای ساخته می‌شود.
- با هم: mongo نوت، groupsettings فیلتر، لیست خواندنی پنل.
- جای زندگی: cmdhandler/notesfilters.go و panellists.go؛ config/commands/notes و filters.
- چرا/منبع: رجیستری Perm و کد handler.
- استثنا: clearfilters همه را یکجا پاک می‌کند.
- تست/مدرک: تست اختصاصی نوت/فیلتر در این بخش پیدا نشد.
- اشتباه نیازمند اصلاح: clearfilters تایید دوم و پشتیبان ندارد؛ محتوای نوت بدون escape فرستاده می‌شود و اگر HTML داشته باشد رفتارش اثبات نشد.


## دسته SCHED

### LAW-ANTISPAM-SCHED-01 — پست زمان‌بندی مالک گروه خودش است

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه در `reports/court-report.md`
- کلیدواژه: پست زمان بندی | scheduled post | پست زمان‌بندی مالک گروه خودش است
- دامنه: فرمان زمان‌بندی و لیست پنل؛ firing در action-worker.
- متن: ساخت و مکث و ادامه و لغو PermConfig می‌خواهد و شناسه پست فقط داخل گروه خودش معتبر است؛ تکرار با فاصله است، نه ساعت دیواری.
- با هم: Postgres پست، scheduler، قالب متن و دکمه لینکی و عکس.
- جای زندگی: cmdhandler/scheduledposts.go و templatesend.go؛ config/commands/scheduling.
- چرا/منبع: resolveOwnedPost و کد ساخت.
- استثنا: لغو حذف رکورد نیست، وضعیت cancelled است.
- تست/مدرک: تست اختصاصی زمان‌بندی در این بخش پیدا نشد.
- اشتباه نیازمند اصلاح: منطقه زمانی UTC ثابت ذخیره می‌شود؛ اگر ادمین ساعت محلی بخواهد گپ است. لغو تایید دوم ندارد.


## دسته POINTS

### LAW-ANTISPAM-POINTS-01 — امتیاز و قرعه سرگرمی جدا از مدیریت و بدون پول است

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه در `reports/court-report.md`
- کلیدواژه: امتیاز قرعه کشی | points lottery | امتیاز و قرعه سرگرمی جدا از مدیریت و بدون پول است
- دامنه: فرمان امتیاز/قرعه و toggle قابلیت؛ پنل ندارد.
- متن: checkin روزانه و leaderboard عمومی است؛ addpoints و ساخت و پایان قرعه ادمینی است؛ جایزه متن آزاد است و هیچ پرداخت یا امتیاز خودکار پیامی نیست.
- با هم: Postgres امتیاز و قرعه، scheduler قرعه، audit addpoints.
- جای زندگی: cmdhandler/points.go و lottery.go.
- چرا/منبع: کد و نبودن هر مسیر پرداخت در بخش.
- استثنا: addpoints منفی مجاز است و متن جدا دارد.
- تست/مدرک: تست اختصاصی امتیاز/قرعه در این بخش پیدا نشد.
- اشتباه نیازمند اصلاح: سقف addpoints و تعداد برنده نسبت به شرکت‌کننده در این لایه نیست؛ رفتار قرعه بی‌شرکت‌کننده در action-worker اثبات نشد.


## دسته TEXT

### LAW-ANTISPAM-TEXT-01 — متن از کاتالوگ می‌آید و fa مرجع fallback است

- وضعیت: draft — تاریخ: 2026-12-31 — حکم دادگاه در `reports/court-report.md`
- کلیدواژه: متن زبان رقم | text locale digits | متن از کاتالوگ می‌آید و fa مرجع fallback است
- دامنه: همه متن و دکمه؛ فرمان کلمه جدا دارد (CMD-01).
- متن: هیچ متن کاربر در منطق هاردکد نیست؛ fa و en کلید برابر دارند؛ کلید گمشده از fa و بعد خود کلید می‌آید؛ دکمه با TPlain و متن با T یا TSafeHTML ساخته می‌شود.
- با هم: shared/locale، config/locale، رجیستری emoji و premium، enumwords برای کلمه‌های تایپ‌پذیر.
- جای زندگی: shared/locale و shared/enumwords و shared/telegramfmt و config/locale.
- چرا/منبع: 1029 کلید برابر در هر زبان و کد T/TPlain/TSafeHTML.
- استثنا: برچسب toggle اگر کلید نداشته باشد از enumwords می‌آید؛ زبان تازه extra فرمان انتخاب ندارد.
- تست/مدرک: coverage_test.go و rendercheck_test.go و safehtml_test.go در shared/locale؛ اجرا اثبات نشد.
- اشتباه نیازمند اصلاح: رقم محصول آمیخته فارسی و انگلیسی است و با قاعده رقم انگلیسی مالک نمی‌خواند؛ تصمیم مالک در بخش 7. چند برچسب ثابت فارسی در کاتالوگ رقم فارسی دارد.


## دسته ENGINE

### LAW-ANTISPAM-ENGINE-01 — موتور اعلانی روی همان handler می‌نشیند و نبودنش محصول را نمی‌خواباند

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه در `reports/court-report.md`
- کلیدواژه: موتور فرمان اعلانی | declarative command engine | موتور اعلانی روی همان handler می‌نشیند و نبودنش محصول را نمی‌خواباند
- دامنه: 34 فرمان config/commands؛ بقیه switch قدیمی.
- متن: تعریف YAML شناسه و مجوز و نوع اجرا را می‌گوید ولی اجرای واقعی همان تابع cmdhandler است؛ config خراب یعنی برگشت به رجیستری قدیمی، نه توقف سرویس.
- با هم: registry و symbols و executor در shared/commandengine، گیت handler قبل از موتور، audit و تایید همان مسیر قدیمی.
- جای زندگی: shared/commandengine و config/commands و cmdhandler/commandengine.go.
- چرا/منبع: کد Init و LookupDefinition و Get.
- استثنا: simulation در همه تعریف‌های خوانده‌شده خاموش است.
- تست/مدرک: registry_test.go و validator_test.go و executor_test.go.
- اشتباه نیازمند اصلاح: audit.event بعضی تعریف‌ها فقط نام استاندارد است و در عمل نوشته نمی‌شود؛ سند و config از کد جلوترند.


## دسته CONFIRM

### LAW-ANTISPAM-CONFIRM-01 — کار مخرب و سراسری و فن‌اوت و purge پیش‌نمایش و تایید دوم یک‌بارمصرف می‌خواهد

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه چرخه اصلاح 2026-12-31 در `reports/court-report.md` (بخش چرخه اصلاح)؛ تغییر فهرست کارهای مشمول پرسش مالک OD-CONFIRM-01 است
- کلیدواژه: تایید دوم مخرب سراسری فن‌اوت purge پیش‌نمایش scope | second confirmation destructive global fanout purge scope preview | کار مخرب و سراسری و فن‌اوت و purge تایید دوم می‌خواهد
- دامنه: فرمان و دکمه مخرب و سراسری و فن‌اوت: reset و reinstall تنظیمات، پاک کردن دسته‌ای و purge، broadcast سراسری، حذف superadmin، بلاک سراسری تبچی، بن و میوت سراسری و fban و فن‌اوت فدراسیون. بخش بسته‌نشده: تغییر فهرست مشمول، که پرسش مالک OD-CONFIRM-01 است و عبارت فرمان به‌تنهایی تایید دوم حساب نمی‌شود.
- متن ساده: هر کار مشمول پیش‌نمایش scope و اثر و شمارش و نویسنده مصون می‌خواهد و تایید دوم یک‌بارمصرف با مجوز دوباره و audit هر دو مرحله دارد؛ الگوی restore نمونه مرجع است و پیش از reinstall پشتیبان خودکار گرفته می‌شود. تایید دوم از مصونیت گروه مقصد عبور نمی‌کند (LAW-ANTISPAM-DETECT-01) و شمارش پاسخ، موفق و ردشده و شکست‌خورده واقعی است نه تلاش (LAW-ANTISPAM-ACTION-09).
- کار بخش‌ها با هم: دکمه تایید با callback یک‌بارمصرف و مجوز دوباره هنگام تایید؛ purge سقف سخت و پیش‌نمایش بازه و شمارش دارد و spurge دست‌کم به کانال لاگ یا ادمین خبر می‌دهد و audit آن شمارش واقعی بعد از نتیجه است؛ فن‌اوت در هر گروه مقصد گیت مصونیت و اطلاع همان گروه و audit مادر با نتیجه هر گروه دارد.
- جای زندگی: `services/command-handler/cmdhandler/backup.go` نمونه موجود و بقیه در settingscommand و notesfilters و globaladmin و superpanel و tabchipanel و federation و purge همان سرویس.
- چرا/منبع: پیش‌فرض امن دادگاه برای تصمیم باز قبلی 14؛ حکم دادگاه چرخه اصلاح دسته‌های 2 و 7 (dissent درباره کندی تایید دوم ثبت شده است). این قانون وضع موجود همه مسیرها نیست و اصلاح مصوب همین چرخه است.
- استثنای صریح: toggle عادی و ویرایش stepper پنل تایید دوم نمی‌خواهد، چون برگشت‌پذیر و تک‌گروهی است؛ هیچ استثنایی برای purge و فن‌اوت و کار سراسری در این چرخه نیست.
- تست/مدرک: تایید کهنه و یک‌بارمصرف مصرف‌شده و مجوز ازدست‌رفته باید رد ثبت‌شده بدهد؛ purge با اشتباه تایپی بدون تایید هیچ حذفی نسازد و fban در گروه VIP رد و در گروه عادی اجرا و هر دو گزارش شود.
- اشتباه نیازمند اصلاح: امروز بیشتر مسیرهای مشمول بی‌تایید دوم‌اند و شمارش بعضی پاسخ‌ها تلاش است نه نتیجه؛ اصلاح در بسته‌های 4 و 10 حکم چرخه اصلاح است.

## دسته ACTION

### LAW-ANTISPAM-ACTION-01 — صف action یک اجراکننده دارد، اجرای مستقیم بیرون صف استثنای نام‌دار است

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه چرخه اصلاح 2026-12-31 در `reports/court-report.md` (بخش چرخه اصلاح)
- کلیدواژه: اکشن اجرا صف منشأ اطلاع audit outcome مصونیت | action worker queue origin audit outcome immunity | صف action یک اجراکننده دارد، اجرای مستقیم بیرون صف استثنای نام‌دار است
- دامنه: action-worker و هر سرویسی که روی تلگرام می‌نویسد. بقیه بخش‌ها تصمیم می‌گیرند، اجرا نمی‌کنند؛ برای همین این قانون در D است نه در بخش تصمیم (ارجاع LAW-GEN-09).
- متن ساده: هر تغییر وضعیت تلگرام که از تصمیم مدیر/قانون می‌آید باید به‌صورت ActionRequest روی صف سه‌اولویت‌دار برود و فقط action-worker آن را با Bot API اجرا کند. نوشتن مستقیم Bot API بیرون صف فقط برای موارد نام‌برده در استثنا مجاز است و باید همان طبقه‌بندی خطا و audit را داشته باشد. گیت نهایی مصونیت LAW-ANTISPAM-DETECT-01 پیش از claim و اجرا در صف عادی و aggregation و escalation اخطار و تسک زمان‌دار و بن سراسری per-group و op تنبیهی یوزربات enforce می‌شود و درخواست بی‌منشأ در مرز صف رد ثبت‌شده می‌گیرد (LAW-ANTISPAM-ACTION-09)؛ حذف خدماتی برچسب نام‌دار جدا دارد و purge و حذف پیام کاربر مشمول گیت است.
- کار بخش‌ها با هم: تولیدکننده‌ها (command-handler، events-manager، utility-market، scheduler داخلی) فقط منتشر می‌کنند؛ action-worker انتخاب ربات، idempotency، retry و outcome را یکجا دارد؛ outcome روی `v1.action.executed/failed` برمی‌گردد تا تولیدکننده حدس نزند.
- جای زندگی: `services/action-worker/actionworker/worker.go` (`handle`، `execute`)؛ `shared/models` برای `ActionSubject`.
- چرا/منبع: کد فعلی صف را این‌طور دارد، ولی سه مسیر مستقیم هم دارد (بخش 2.1)؛ قانون مرز را صریح می‌کند تا مسیر چهارم بی‌سروصدا ساخته نشود (LAW-GEN-03).
- استثنای صریح: خواندن GET با `shared/telegramapi`؛ عملیات MTProto یوزربات (LAW-ANTISPAM-USERBOT-03)؛ join/revoke لینک دعوت فقط اگر مالک صریحاً در فهرست استثنا بگذارد؛ `cmd/simulate` فقط ابزار تست زنده (LAW-ANTISPAM-USERBOT-05).
- تست/مدرک: تست جست‌وجویی در CI که صدا زدن مستقیم متد نوشتنی Bot API بیرون action-worker را پیدا کند؛ امروز چنین تستی نیست.
- اشتباه نیازمند اصلاح: `shared/telegramapi/get.go` خودش را خواندنی معرفی می‌کند ولی `createChatInviteLink`/`revokeChatInviteLink` در کاربردهایش هست و events-manager مستقیم صدا می‌زند؛ یا قانون اصلاح شود یا آن دو متد به صف بیایند. اجراکننده مستقیم و aggregation و تسک زمان‌دار امروز گیت نهایی مصونیت و منشأ اجباری ندارند؛ اصلاح در بسته‌های 1 و 2 حکم چرخه اصلاح است.

### LAW-ANTISPAM-ACTION-02 — سرنوشت هر پیام صف دقیقاً یکی است: Ack، Nak با تأخیر، Term با dead-letter

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه چرخه اصلاح 2026-12-31 در `reports/court-report.md` (بخش چرخه اصلاح)
- کلیدواژه: اکشن اجرا صف منشأ اطلاع audit outcome مصونیت | action worker queue origin audit outcome immunity | سرنوشت هر پیام صف دقیقاً یکی است: Ack، Nak با تأخیر، Term با dead-letter
- دامنه: action-worker. بقیه فقط منتشر می‌کنند و از outcome می‌فهمند.
- متن ساده: پیام خراب و خطای قطعی (permanent) Term می‌شود و قبلش dead-letter و رویداد failed ثبت می‌شود؛ خطای گذرا Nak با تأخیر می‌شود تا MaxDeliver؛ موفقیت و already-applied Ack می‌شود. هیچ مسیری نباید پیام را بی‌سرنوشت رها کند یا موفقیت جعلی ثبت کند. هر سرنوشت رکورد دارد: موفق، already-applied، permanent، retry تمام‌شده، duplicate، pause-drop، مصون، نامعلوم و dry-run؛ خطای نوشتن audit برای اقدام تنبیهی مانع Ack و پاسخ موفقیت است و Nak و retry یا dead-letter می‌گیرد و هیچ `_ = WriteAuditLog` در مسیر تنبیهی نمی‌ماند (LAW-ANTISPAM-ACTION-09).
- کار بخش‌ها با هم: `errorclass.go` تنها طبقه‌بند است؛ handle بر اساس کلاس تصمیم می‌گیرد؛ finish audit و outcome را پیش از Ack می‌نویسد.
- جای زندگی: `worker.go:handle/finish`، `errorclass.go`، `actionoutcome.go`.
- چرا/منبع: رفتار فعلی همین است و تست‌های `actionoutcome_test.go` و `worker_test.go` بخشی را می‌پوشانند.
- استثنای صریح: pause سراسری اتوماسیون action خودکار را عمداً Ack و حذف می‌کند (دور انداختن آگاهانه، نه گم‌شدن)؛ pause گروه Nak با تأخیر ثابت 10 ثانیه است. pause-drop و duplicate و مصون و نامعلوم هم سرنوشت ثبت‌شده و اطلاع دارند و دور انداختن بی‌رد ممنوع است.
- تست/مدرک: تست handle برای هر کلاس خطا و برای پیام خراب؛ امروز تست مستقیم handle برای بیشتر کلاس‌ها نیست.
- اشتباه نیازمند اصلاح: 3 مورد موفقیت جعلی یا retry بیهوده: (1) مدت نامعتبر ban/mute در `execute` فقط log می‌شود و nil برمی‌گردد، یعنی Ack و audit موفق بدون اجرای واقعی، با اینکه کامنت خودش می‌گوید permanent failure است؛ (2) action ناشناخته و نام پرچم مجوز نامعتبر خطای عمومی retryable می‌سازند و همه کاندیدها و MaxDeliver را می‌سوزانند، با اینکه قطعی‌اند؛ (3) اگر هیچ کاندیدی محلی نباشد (مثلاً فقط یوزربات عضو است) پیام تا dead-letter Nak می‌شود به‌جای failed قطعی با دلیل «ربات اجرایی نیست».

### LAW-ANTISPAM-ACTION-03 — idempotency بر اساس معنای خود action است، نه یک کلید عمومی

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه چرخه اصلاح 2026-12-31 در `reports/court-report.md` (بخش چرخه اصلاح)
- کلیدواژه: اکشن اجرا صف منشأ اطلاع audit outcome مصونیت | action worker queue origin audit outcome immunity | idempotency بر اساس معنای خود action است، نه یک کلید عمومی
- دامنه: action-worker و هر تولیدکننده‌ای که کلید می‌دهد. ارجاع LAW-GEN-02.
- متن ساده: کلید dedup باید هر چیزی را که دو اجرای متفاوت را از هم جدا می‌کند در خودش داشته باشد: نوع action، هدف، و هر پارامتری که نتیجه را عوض می‌کند (مدت، دلیلِ متفاوتِ مؤثر، actor). claim پیش از اجرا گرفته می‌شود، روی retry آزاد می‌شود، و روی موفقیت تا پایان TTL می‌ماند. خطای Redis یعنی اجرای بدون dedup (fail-open) و این انتخاب آگاهانه است، نه اتفاقی. کلید idempotency معنادار و namespaceدار است: منشأ و گروه و کاربر و پیام و نوع و پارامتر مؤثر مثل مدت و actor؛ duplicate سرنوشت ثبت‌شده دارد و بن دوباره بعد از unban در TTL اجرا می‌شود. claim dedup روی هر خطا با توکن مالک آزاد می‌شود یا بعد از موفقیت ثبت می‌شود و DEL بی‌قید ممنوع است.
- کار بخش‌ها با هم: تولیدکننده می‌تواند کلید صریح بدهد؛ وگرنه action-worker از روی درخواست می‌سازد. ارسال‌های ربات fingerprint محتوایی جدا دارند و پنل تعاملی معاف است.
- جای زندگی: `services/action-worker/actionworker/worker.go` (idempotencyKeyFor و claimBotMessage) و `services/action-worker/actionworker/telegrammessageref.go`.
- چرا/منبع: کلید فعلی `group:message:action` و `group:user:action` و `global:user:action` است؛ مدت و actor و دلیل در آن نیست.
- استثنای صریح: warn از claim عمومی معاف است ولی شمارش آن باید اتمیک باشد (LAW-ANTISPAM-ACTION-08)؛ پنل تعاملی dedup ندارد چون ویرایش بعدی به همان پیام وابسته است.
- تست/مدرک: `botmessage_lifecycle_test.go` و `lifecycle_inventory_test.go`؛ تست کلید برای ban دوباره بعد از unban در TTL نیست.
- اشتباه نیازمند اصلاح: بن دوباره همان کاربر در 5 دقیقه بعد از unban، یا دو action هم‌نوع روی یک پیام با هدف متفاوت، با کلید فعلی سرکوب می‌شود؛ و اگر پروسه بعد از claim و پیش از اجرا بمیرد، action تا پایان TTL گم است. fingerprint ارسال هم DeleteAfterSeconds و Ephemeral را ندارد، پس دو ارسال یکسان با عمر متفاوت یکی حساب می‌شوند.

### LAW-ANTISPAM-ACTION-04 — aggregation نباید هیچ قاعده‌ای از مسیر عادی را دور بزند

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه چرخه اصلاح 2026-12-31 در `reports/court-report.md` (بخش چرخه اصلاح)
- کلیدواژه: اکشن اجرا صف منشأ اطلاع audit outcome مصونیت | action worker queue origin audit outcome immunity | aggregation نباید هیچ قاعده‌ای از مسیر عادی را دور بزند
- دامنه: action-worker. تولیدکننده‌ها فقط `SkipAggregation` را می‌شناسند.
- متن ساده: ادغام چند درخواست در پنجره 300ms فقط برای کم‌کردن فراخوانی تلگرام است؛ نتیجه ادغام‌شده باید دقیقاً همان pause گروه، pause سراسری، claim idempotency، anti-betrayal، audit، log channel، behavior signal، outcome و dead-letter مسیر تکی را داشته باشد. ادغام هرگز نباید action علیه کاربر دیگری را حذف کند. aggregation فقط coalesce می‌کند و هر خروجی از همان مسیر عادی رد می‌شود، یا دقیقاً همان زنجیره pause گروه و سراسری، مصونیت، dry-run، کلید سراسری، claim، anti-betrayal، audit، کانال لاگ، اطلاع، outcome و dead-letter را دارد؛ کلید شامل کاربر است، kick رتبه تنبیهی دارد، برنده با مدت و منشأ انتخاب می‌شود، دلیل‌ها جدا در audit می‌ماند و retry فقط اعضای ناموفق را برمی‌گرداند. `SkipAggregation:true` برای همه تولیدکننده‌ها راه‌حل دائمی نیست و فقط پل موقت با تاریخ حذف در گزارش بسته است.
- کار بخش‌ها با هم: leader drain می‌کند، follower با hash عضویت منتظر می‌ماند؛ در retry همه اعضا با SkipAggregation برمی‌گردند و dedup مسیر عادی تکراری‌ها را می‌گیرد.
- جای زندگی: `aggregation.go`، `worker.go:handle/executeAggregated`.
- چرا/منبع: مسیر فعلی aggregated بعد از چک pauseها جدا می‌شود و `executeAggregated` claim و outcome و log channel و anti-betrayal و receipt ندارد؛ کلید پیام‌محور user ندارد.
- استثنای صریح: ارسال‌های مستقل (پیام/عکس/فایل/پینگ/پنل) از aggregation رد نمی‌شوند.
- تست/مدرک: تست aggregation با pause فعال و با دو کاربر روی یک پیام؛ امروز تست مستقیم aggregation نیست.
- اشتباه نیازمند اصلاح: در حالت فعلی گروه pause‌شده یا اتوماسیون خاموش‌شده باز هم از راه aggregated اجرا می‌شود؛ action علیه دو کاربر متفاوت روی یک پیام به یکی فروکاسته می‌شود؛ kick در رتبه‌بندی تنبیهی نیست و ban+kick هر دو اجرا می‌شوند؛ دلیل همه درخواست‌ها به هم می‌چسبد و روی action برنده می‌نشیند (خطر نشت دلیل داخلی و نسبت اشتباه)؛ ترتیب اجرای غیرتنبیهی‌ها از map قطعی نیست؛ اگر context leader هنگام انتظار لغو شود، درخواست بافرشده هم فردی اجرا می‌شود و امکان اجرای دوگانه هست.

### LAW-ANTISPAM-ACTION-05 — ربات اجراکننده از عضویت، قابلیت واقعی، سلامت و flood انتخاب می‌شود

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه چرخه اصلاح 2026-12-31 در `reports/court-report.md` (بخش چرخه اصلاح)
- کلیدواژه: اکشن اجرا صف منشأ اطلاع audit outcome مصونیت | action worker queue origin audit outcome immunity | ربات اجراکننده از عضویت، قابلیت واقعی، سلامت و flood انتخاب می‌شود
- دامنه: action-worker + `shared/botregistry`. بقیه بخش‌ها ربات انتخاب نمی‌کنند (ارجاع LAW-GEN-04).
- متن ساده: کاندید یعنی عضو ثبت‌شده گروه، دارای قابلیت لازم همان action، heartbeat تازه و بیرون از flood؛ ترتیب با امتیاز سلامت است. قابلیت ثبت‌شده باید از حقوق واقعی تلگرام خوانده شده باشد، نه حدس. pin کردن BotID استثناست و باید دلیل داشته باشد. اعتبارسنجی شکل درخواست در ورودی اجرا و قابلیت واقعی هر اقدام لازم است؛ سلامت نامعلوم رتبه آخر دارد و نامعلوم یعنی نامعلوم، نه بهترین؛ BotID pin فقط برای اقدام نام‌دار و با چک عضویت است و نبود رجیستری در تولید fallback بی‌صدا نیست. اکانت اجاره‌ای baseprog با انقضا یا لغو اجاره از کاندیدها بیرون می‌رود (LAW-ANTISPAM-BASEPROG-02).
- کار بخش‌ها با هم: Postgres عضویت/قابلیت، Redis کش کاندید و health و flood؛ action-worker کاندیدها را به ترتیب امتحان می‌کند و flood و خطا را برمی‌گرداند.
- جای زندگی: `shared/botregistry/store.go`، `worker.go:candidateBotsFor/capabilityFor`.
- چرا/منبع: مدل فعلی همین است ولی سه سوراخ دارد (پایین).
- استثنای صریح: BotID pin شده برای پیام DM لاگین یوزربات و مواردی که مالک نام ببرد؛ نبود رجیستری یعنی هر ربات کانفیگ‌شده کاندید است (حالت توسعه).
- تست/مدرک: `shared/botregistry/store_health_test.go` و `shared/botregistry/store_visibility_test.go` و `shared/botregistry/visibility_test.go`؛ تست انتخاب کاندید در worker نیست.
- اشتباه نیازمند اصلاح: (1) promote/demote/pin/set-title/set-permission/approve-join قابلیت CapNone می‌گیرند، پس ربات بدون آن حقوق کاندید می‌شود و خطای permission و retry می‌سازد؛ (2) ربات بدون health record امتیاز 0 و بهترین رتبه را می‌گیرد و خطای خواندن health هم «سالم» حساب می‌شود؛ (3) BotID pin شده عضویت و قابلیت و flood را کامل دور می‌زند؛ (4) یوزربات هنگام join هر 4 قابلیت را از ادمین‌بودن حدس می‌زند (LAW-ANTISPAM-USERBOT-04).

### LAW-ANTISPAM-ACTION-06 — خطای تلگرام یک جا طبقه‌بندی می‌شود و 429 کل گروه را نگه می‌دارد

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه چرخه اصلاح 2026-12-31 در `reports/court-report.md` (بخش چرخه اصلاح)
- کلیدواژه: اکشن اجرا صف منشأ اطلاع audit outcome مصونیت | action worker queue origin audit outcome immunity | خطای تلگرام یک جا طبقه‌بندی می‌شود و 429 کل گروه را نگه می‌دارد
- دامنه: action-worker و کلاینت Bot API آن. ارجاع LAW-GEN-02.
- متن ساده: هر خطای Bot API دقیقاً یکی از 5 کلاس است: retryable، rate-limited، permission، permanent، already-applied. در 429 گروه به اندازه retry_after+5 ثانیه pause، flood همان توکن ثبت و پیام با همان تأخیر Nak می‌شود. طبقه‌بندی بر اساس error_code و متن description است و متن ناشناخته 400 permanent حساب می‌شود. موفقیت جعلی ممنوع است: مدت نامعتبر و اقدام ناشناخته و پرچم نامعتبر permanent ثبت‌شده است و outcome آن در رکورد اقدام می‌نشیند (LAW-ANTISPAM-ACTION-09)؛ uncertain فقط با reconcile دوباره claim می‌شود، نه retry کور.
- کار بخش‌ها با هم: `telegramclient.go` envelope را می‌خواند، `errorclass.go` طبقه‌بندی می‌کند، handle تصمیم می‌گیرد، رجیستری flood را نگه می‌دارد تا انتخاب بعدی آن ربات را کنار بگذارد.
- جای زندگی: `errorclass.go`، `telegramclient.go`، `worker.go:handle`.
- چرا/منبع: رفتار فعلی؛ pause گروهی به‌جای pause همان ربات انتخاب آگاهانه کد است تا ربات دوم همان چت را دوباره flood نکند.
- استثنای صریح: خطای غیرتلگرامی (شبکه، unmarshal) retryable است؛ 403 permission است و کاندید بعدی امتحان می‌شود.
- تست/مدرک: تست جدول طبقه‌بندی برای هر کلاس و برای 429؛ امروز تست مستقیم errorclass دیده نشد.
- اشتباه نیازمند اصلاح: برای ارسال غیرidempotent، timeout بعد از پذیرش تلگرام می‌تواند با کاندید بعدی پیام تکراری بسازد؛ پاسخ بریده‌شده (سقف 64KiB) یا نامعتبر retryable می‌شود و ممکن است اجرای موفق را تکرار کند؛ هیچ rate limiter پیش‌گیرانه per-bot/per-chat نیست، پس 429 تنها ترمز است و pause آن کل گروه را می‌خواباند، نه فقط ربات خاطی را.

### LAW-ANTISPAM-ACTION-07 — تسک زمان‌دار یا کامل انجام می‌شود یا قابل بازیابی می‌ماند

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه چرخه اصلاح 2026-12-31 در `reports/court-report.md` (بخش چرخه اصلاح)
- کلیدواژه: اکشن اجرا صف منشأ اطلاع audit outcome مصونیت | action worker queue origin audit outcome immunity | تسک زمان‌دار یا کامل انجام می‌شود یا قابل بازیابی می‌ماند
- دامنه: scheduler داخلی action-worker. بقیه فقط تسک می‌سازند.
- متن ساده: پرچم وضعیت (pending/active) فقط بعد از موفقیت action پاک می‌شود، یا پاک‌کردنش با claim قابل بازیابی است؛ خطای خواندن وضعیت یعنی retry، نه موفقیت. هر تسک نسل/نسخه دارد تا تمدید یا تغییر بعدی با تسک قدیمی پاک نشود. موفقیت بدون اجرای واقعی ممنوع است. هر handler زمان‌دار یا اثر را کامل انجام می‌دهد یا خطا برمی‌گرداند؛ پرچم pending نسل و زمان ساخت دارد و بعد از موفقیت یا با claim اتمیک پاک می‌شود و خطای خواندن پرچم retry است نه موفقیت؛ تسک تنبیهی از گیت نهایی مصونیت رد می‌شود و انقضای VIP نسل و زمان رکورد را چک می‌کند (LAW-ANTISPAM-DATA-05)؛ night mode و revert نسل واقعی و dedup و audit و اطلاع دارد و revert فقط فیلدهای خودش را برمی‌گرداند.
- کار بخش‌ها با هم: scheduler بادوام تسک را تحویل می‌دهد، handler با همان انتخاب کاندید و کلاینت اجرا می‌کند، نتیجه در Postgres/Redis ثبت می‌شود.
- جای زندگی: `services/action-worker/actionworker/worker.go` و handlerها در `services/action-worker/actionworker/scheduledtasks.go` (captcha و join-request و emergency و panel timeout) و `services/action-worker/actionworker/scheduledposts.go` و `services/action-worker/actionworker/nightmode.go` و `services/action-worker/actionworker/groupcleanup.go` و `services/action-worker/actionworker/lottery.go` و `services/action-worker/actionworker/vipexpire.go`.
- چرا/منبع: چند handler فعلی پرچم را پیش از action پاک می‌کنند و شکست را گم می‌کنند.
- استثنای صریح: already-deleted در حذف پیام و panel timeout موفقیت است؛ مرز نامعلوم پاک‌سازی گروه یعنی فقط baseline و حذف هیچ‌چیز (قاعده ایمنی فعلی، نگه داشته شود)؛ revert تنظیمات snapshot کامل را برمی‌گرداند و تغییر بعدی را overwrite می‌کند، این trade-off آگاهانه کد است.
- تست/مدرک: `nightmode_test.go`، `groupcleanup_test.go`، `paneltimeout_test.go`، `adminreconcile_test.go`، `chatstatussweep_test.go`؛ برای captcha/join/emergency/scheduled/lottery تست handler نیست.
- اشتباه نیازمند اصلاح: captcha و join-request و emergency پرچم را پیش از موفقیت پاک می‌کنند و خطای خواندن را موفقیت حساب می‌کنند؛ پست زمان‌دار بدون کاندید محلی «موفق با message ID صفر» ثبت می‌شود و در خطا هم retry دستی 2 دقیقه‌ای می‌سازد هم خطا برمی‌گرداند تا scheduler هم retry کند (اجرای دوگانه) و dedup occurrence ندارد؛ پاک‌سازی گروه سقف بازه 20000 دارد ولی delete یوزربات سقف 2000، پس بازه بزرگ‌تر برای همیشه گیر می‌کند و مرز جلو نمی‌رود و audit تعداد درخواستی را «حذف‌شده» می‌نویسد نه واقعی را؛ قرعه‌کشی با count منفی می‌تواند panic بدهد و شکست اعلام برنده نادیده گرفته می‌شود؛ VIP expire نسل ندارد و تمدید را می‌تواند پاک کند؛ night mode در شکست transition همان نوبت را گم می‌کند و تسک تکراری هم‌revision زنجیره تکراری می‌سازد.

### LAW-ANTISPAM-ACTION-08 — اخطار خودکار دقیقاً یک بار شمرده می‌شود

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه چرخه اصلاح 2026-12-31 در `reports/court-report.md` (بخش چرخه اصلاح)
- کلیدواژه: اکشن اجرا صف منشأ اطلاع audit outcome مصونیت | action worker queue origin audit outcome immunity | اخطار خودکار دقیقاً یک بار شمرده می‌شود
- دامنه: action-worker (`automatedwarn.go`) و جدول warns. بخش تصمیم فقط درخواست warn می‌دهد.
- متن ساده: هر درخواست warn خودکار حداکثر یک ردیف warn می‌سازد، حتی با retry و تعویض کاندید؛ escalation بر اساس همان شمارش یکتا است؛ دلیل داخلی در گروه منتشر نمی‌شود و اعلان ephemeral است. نبود Postgres یعنی warn انجام نشده و باید دیده شود، نه موفقیت بی‌صدا. escalation اخطار قابلیت لازم را می‌خواهد یا ActionRequest جدا می‌شود، شمارش اتمیک با کلید یکتا و message id دارد و نبود Postgres خطای قابل مشاهده است؛ اخطار خودکار و escalation آن روی هدف مصون ساخته نمی‌شود (LAW-ANTISPAM-DETECT-01) و شمارش warn دستی ادمین بند به تصمیم مالک OD-WARN-01 است و در این چرخه اعمال نمی‌شود.
- کار بخش‌ها با هم: AddWarn در Postgres، بعد escalation (mute/ban/kick/delete-only/warn) با همان کلاینت، بعد اعلان؛ warn دستی فقط متن ادمین است و شمارش ندارد.
- جای زندگی: `automatedwarn.go`، `worker.go:execute` شاخه warn.
- چرا/منبع: warn از idempotency عمومی معاف است و AddWarn پیش از escalation انجام می‌شود؛ پس retry شمارش را چند برابر می‌کند.
- استثنای صریح: warn دستی ادمین شمارش ندارد (رفتار فعلی، اگر مالک تأیید کند).
- تست/مدرک: `warnleak_test.go` فقط نشت دلیل را می‌پوشاند؛ تست شمارش یکتا در retry نیست.
- اشتباه نیازمند اصلاح: خطای escalation یعنی AddWarn دوباره در تلاش بعدی؛ نبود Postgres یعنی موفقیت بی‌صدا بدون ثبت و اعلان؛ تنظیمات خراب escalation بی‌صدا به mute پیش‌فرض می‌رسد.



### LAW-ANTISPAM-ACTION-09 — هر اقدام منشأ و لاگ و اطلاع و audit و outcome دارد، اقدام بی‌صدا ممنوع است

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه چرخه اصلاح 2026-12-31 در `reports/court-report.md` (بخش چرخه اصلاح)
- کلیدواژه: اقدام بی‌صدا اطلاع‌رسانی منشأ لاگ audit outcome رکورد اقدام | silent action notification origin log audit outcome action record | هر اقدام منشأ و لاگ و اطلاع و audit و outcome دارد
- دامنه: هر اقدام تنبیهی و خدماتی و هر تغییر پنل و فرمان نوشتنی در همه تولیدکننده‌ها و لایه اجرا و فن‌اوت و صف بازبینی و تسک زمان‌دار و op یوزربات. بخش بسته‌نشده: شکل دقیق خبر هر اقدام (خبر کوتاه گروهی یا ephemeral به کاربر، به‌علاوه کانال لاگ و خلاصه) که در بسته اجرایی مشخص می‌شود؛ نبودن خبر در هیچ شکل مجاز نیست.
- متن ساده: هر اقدام منشأ تایپ‌دار و اجباری دارد: producer، نوع رویداد یا فرمان یا قانون یا گیت یا تسک، update یا callback id یا شناسه تصمیم، correlation، نام قفل یا گیت یا قانون، ActorID، گروه، کاربر هدف و نویسنده پیام برای delete و purge؛ حدس «RuleName خالی یعنی فرمان ادمین» ممنوع است و درخواست بی‌منشأ در مرز صف رد ثبت‌شده می‌گیرد. یک رکورد اقدام durable واحد با action_id و intent پیش از اجرا و outcome بعد از اجرا در همان رکورد ساخته می‌شود و هر سرنوشت رکورد دارد: موفق، already-applied، permanent، retry تمام‌شده، duplicate، pause-drop، مصون، نامعلوم و dry-run. خطای نوشتن audit برای اقدام تنبیهی مانع Ack و پاسخ موفقیت است و Nak و retry یا dead-letter می‌گیرد. اطلاع پیش‌فرض در لایه اجراست: هر اقدام تنبیهی موفق یا ردشده یا مصون دست‌کم یک خبر قابل مشاهده دارد (پیام گروه یا ephemeral به کاربر، به‌علاوه کانال لاگ اگر تنظیم شده باشد) و delete و purge و decline هم در کانال لاگ یا خلاصه قابل مشاهده می‌آیند؛ ConfirmText تولیدکننده مکمل است، نه جایگزین. اطلاع از outbox همان رکورد با retry می‌رود و شکست اطلاع در audit دیده می‌شود.
- کار بخش‌ها با هم: تولیدکننده منشأ را می‌سازد، صف آن را اعتبارسنجی می‌کند، اجراکننده intent و outcome و اطلاع را در همان رکورد می‌نشاند و جدول `action_executions` یا به همین رکورد تبدیل و وصل می‌شود یا حذف می‌شود و زیرساخت مرده نمی‌ماند. تغییر پنل و فرمان نوشتنی audit با عامل و مقدار قبلی و جدید و خبر کانال لاگ دارد؛ ثبت و برداشتن VIP و معاف audit دارد، برداشتنِ نبوده صادقانه گفته می‌شود و شکست زمان‌بندی انقضا به ادمین خبر می‌دهد یا اعطا ثبت نمی‌شود. لاگ و trace و متریک redaction داخلی و سقف cardinality می‌گیرد و دلیل داخلی در گروه منتشر نمی‌شود.
- جای زندگی: قرارداد ActionRequest در `shared/models` و رکورد durable در `shared/pgstore` و لایه اجرا و outbox در action-worker و audit فرمان و پنل در command-handler؛ جای دقیق در بسته‌های 1 و 5 حکم چرخه اصلاح است.
- چرا/منبع: حرف صریح مالک که هر اقدام لاگ و اطلاع‌رسانی و منشأ داشته باشد؛ حکم دادگاه چرخه اصلاح دسته 3 (رای 24 به 0). خبر فقط برای بن و میوت و کیک و بی‌خبری delete و purge و decline در همان حکم رد شد.
- استثنای صریح: حذف خدماتی نام‌دار از خبر تنبیهی جداست ولی برچسب منشأ خدماتی و نویسنده و audit می‌خواهد؛ هیچ اقدام تنبیهی بی‌خبر و بی‌منشأ و بی-audit استثنا نیست.
- تست/مدرک: هر ردیف جدول پوشش اقدام تنبیهی باید audit با منشأ و actor و target و outcome و خبر داشته باشد، شکست audit موفقیت جعلی نسازد و بن بدون کانال لاگ و بدون ConfirmText باز خبر قابل مشاهده داشته باشد؛ checkpoint شبیه‌ساز هر اقدام audit و notified دست‌کم 1 نشان دهد (LAW-ANTISPAM-INFRA-11).
- اشتباه نیازمند اصلاح: امروز منشأ از RuleName حدس زده می‌شود، حذف فیلتر target و خبر ندارد، بن بدون کانال لاگ بی‌خبر می‌ماند و خطای audit در مسیر تنبیهی نادیده گرفته می‌شود؛ اصلاح در بسته‌های 1 و 5 حکم چرخه اصلاح است.
## دسته USERBOT

### LAW-ANTISPAM-USERBOT-01 — هر slot یک session رمز‌شده با مالک مشخص دارد

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه در `reports/court-report.md`
- کلیدواژه: یوزربات سشن لاگین اکانت baseprog | userbot session login baseprog account | هر slot یک session رمز‌شده با مالک مشخص دارد
- دامنه: userbot-pool و userbot-login. بقیه session را نمی‌بینند (LAW-GEN-12).
- متن ساده: session MTProto هر slot فقط رمز‌شده با AES-256-GCM در Postgres می‌ماند، کلید از env می‌آید، ciphertext به همان slot مقید است (AAD)، و برای هر slot راه revoke/rotation و حذف وجود دارد. هیچ session یا کلیدی در log و گزارش نمی‌آید. سیم‌کشی محلی فعلی session موقت است و مقصدش اجاره اختصاصی اکانت از baseprog است (LAW-ANTISPAM-BASEPROG-02 و ردیف نیاز در `laws/BASEPROG-REGISTRY.md`)؛ متن قانون مشترک baseprog این‌جا تکثیر نمی‌شود و قرارداد سمت baseprog اختراع نمی‌شود. لاگین محلی تازه و session موازی برای اکانت اجاره‌ای ممنوع است و با انقضا یا لغو اجاره اجرا و فرمان دادن به آن اکانت در antispam متوقف می‌شود.
- کار بخش‌ها با هم: login و pool هر دو از `dbsession.go` می‌خوانند/می‌نویسند؛ RecordOwner شناسه حساب را به ردیف می‌بندد؛ orchestrator نمونه هر slot را بالا می‌آورد.
- جای زندگی: `services/userbot-pool/userbotpool/dbsession.go`، `config.go`.
- چرا/منبع: رمزنگاری و ذخیره فعلی هست؛ AAD و revoke و rotation در این لایه نیست.
- استثنای صریح: ندارد.
- تست/مدرک: تست round-trip رمز و جابه‌جایی ردیف بین slotها؛ امروز هیچ تستی در userbot-pool نیست.
- اشتباه نیازمند اصلاح: GCM بدون AAD یعنی جابه‌جایی ردیف بین دو slot از نظر رمزنگاری قابل تشخیص نیست؛ `RecordOwner` read-modify-write است و می‌تواند session تازه‌تر را با ردیف قدیمی overwrite کند و اگر ردیف نباشد خطای nil برمی‌گرداند؛ تعلق session به slot بررسی نمی‌شود.

### LAW-ANTISPAM-USERBOT-02 — لاگین تعاملی به ادمین، مرحله و سؤال مشخص مقید است

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه در `reports/court-report.md`
- کلیدواژه: یوزربات سشن لاگین اکانت baseprog | userbot session login baseprog account | لاگین تعاملی به ادمین، مرحله و سؤال مشخص مقید است
- دامنه: userbot-login + رله لاگین در userbot-pool. ارجاع LAW-GEN-12.
- متن ساده: شماره و کد و رمز دومرحله‌ای فقط از super admin مشخص، برای همان slot و همان مرحله و همان سؤال پذیرفته می‌شود؛ مهلت هر مرحله 10 دقیقه، کد و رمز هر کدام 5 تلاش، ارسال مجدد کد 3 بار. credential بیش از نیاز نگه داشته نمی‌شود و در log نمی‌آید. برای اکانت اجاره‌ای baseprog لاگین محلی تازه ساخته نمی‌شود؛ تحویل اکانت کامل و امن‌سازی نشست در قانون مصوب baseprog مشخص می‌شود و تا آن قانون، مسیر لاگین محلی فعلی فقط برای اکانت‌های فعلی و موقت است و مهاجرت آن‌ها بند به OD-BASEPROG-02 است.
- کار بخش‌ها با هم: سؤال با DM ربات Bot API می‌رود، جواب از فرمان `/userbotlogin` به KV `userbot-login-relay` (TTL 30 دقیقه) می‌رسد، login سرویس بعد از موفقیت از orchestrator راه‌اندازی pool را می‌خواهد و بی‌کار می‌ماند.
- جای زندگی: `services/userbot-login/loginsvc/service.go`، `userbotpool/natsauth.go`، `authflow.go`، `shared/userbotlogin/userbotlogin.go`.
- چرا/منبع: flow فعلی؛ ولی binding ادمین/مرحله/nonce ندارد و اولین جواب معتبر برای slot برنده است.
- استثنای صریح: ثبت‌نام حساب تازه و پذیرش ToS رد می‌شود؛ حساب باید از قبل باشد.
- تست/مدرک: تست جواب مرحله اشتباه و ادمین اشتباه و جواب دیررس؛ امروز هیچ تستی نیست.
- اشتباه نیازمند اصلاح: credential در چت تلگرام و KV به‌صورت plaintext عبور می‌کند؛ دو پروسه هم‌slot می‌توانند جواب هم را مصرف کنند؛ جوابی که پیش از شروع Watch برسد گم می‌شود؛ FLOOD_WAIT در مراحل لاگین از سقف تلاش کم نمی‌شود و حلقه را می‌تواند بسیار طولانی کند.

### LAW-ANTISPAM-USERBOT-03 — فرمان به حساب واقعی فقط با هویت صدا زننده، مجوز، سقف نرخ و audit است

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه در `reports/court-report.md`
- کلیدواژه: یوزربات سشن لاگین اکانت baseprog | userbot session login baseprog account | فرمان به حساب واقعی فقط با هویت صدا زننده، مجوز، سقف نرخ و audit است
- دامنه: `shared/userbotagent` + حلقه agent در userbot-pool. هر صدا زننده (action-worker، simulate، agentctl، orchestrator) تابع همین قانون است.
- متن ساده: هر op باید بداند چه کسی صدا زده، برای کدام slot و کدام مقصد مجاز است، سقف نرخ خودش را دارد، و نتیجه‌اش با caller و مقصد audit می‌شود. صف فرمان واقعی است: درخواست دوم درخواست پردازش‌نشده اول را overwrite نمی‌کند. op ناشناخته و فیلد ناشناخته رد می‌شود. کانال یوزربات caller و دلیل و منشأ و allowlist مقصد و audit ساخت‌یافته هر op تنبیهی با تعداد واقعی دارد و mailbox صف واقعی است تا درخواست دوم اولی را overwrite نکند؛ purge_user و هر op تنبیهی گیت مصونیت همان گروه را رد می‌کند (LAW-ANTISPAM-DETECT-01) و اطلاع و outcome آن طبق LAW-ANTISPAM-ACTION-09 است.
- کار بخش‌ها با هم: request/reply روی KV `userbot-agent-relay` با شناسه همبستگی؛ policy هر op را validate و rate-limit می‌کند؛ dispatch ترتیبی روی کلاینت MTProto اجرا می‌کند.
- جای زندگی: `shared/userbotagent/userbotagent.go`، `userbotpool/agent.go`، `agentpolicy.go`، `client.go`.
- چرا/منبع: policy و سقف نرخ فعلی هست (join/leave هر 30s، send/click هر 2s، read هر 1s، delete/purge هر 10s و حداکثر 2000)؛ هویت و authorization و allowlist مقصد نیست و امنیت به ACL بیرونی NATS وابسته است که در این بخش اثبات نشده.
- استثنای صریح: `ping` بدون مقصد؛ سقف‌ها در حافظه پروسه‌اند و با restart صفر می‌شوند، اگر مالک بپذیرد.
- تست/مدرک: تست policy هر op و overwrite mailbox؛ امروز هیچ تستی نیست.
- اشتباه نیازمند اصلاح: mailbox تک‌کلیدی صف نیست و درخواست دوم اولی را می‌پوشاند؛ مقصد send/delete/purge/click به گروه‌های مجاز محدود نیست؛ متن send به‌صورت HTML تفسیر می‌شود؛ `read_recent` متن و فرستنده و callback data را از KV برمی‌گرداند و chat ID مثبت را هم قبول می‌کند؛ validatorها فیلد ناشناخته و reply ID منفی و لینک invite نامعتبر را رد نمی‌کنند؛ audit فقط نام op و نتیجه کلی است؛ یک op طولانی بدون timeout همه صف slot را نگه می‌دارد؛ اگر watcher اولیه یا re-establish شکست بخورد حلقه می‌میرد ولی سرویس بی‌کار و به‌ظاهر سالم می‌ماند.

### LAW-ANTISPAM-USERBOT-04 — قابلیت و عضویت یوزربات از واقعیت تلگرام خوانده می‌شود، نه حدس

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه در `reports/court-report.md`
- کلیدواژه: یوزربات سشن لاگین اکانت baseprog | userbot session login baseprog account | قابلیت و عضویت یوزربات از واقعیت تلگرام خوانده می‌شود، نه حدس
- دامنه: userbot-pool هنگام join و ثبت در رجیستری. ارجاع LAW-ANTISPAM-ACTION-05.
- متن ساده: ادمین بودن یعنی فقط ادمین بودن؛ هر قابلیت (ban/mute/delete/restrict) از AdminRights واقعی همان گروه خوانده و همان ثبت می‌شود. roster اعضا با سقف، timeout و قاعده نگهداری/حذف مشخص sync می‌شود. join اجباری هر گروهی باید config و تصمیم مالک باشد، نه ثابت در سورس. ترفیع یوزربات فقط با opt-in همان گروه و اطلاع و audit است و قابلیت از حقوق واقعی آپدیت می‌آید؛ اکانت اجاره‌ای منقضی یا لغوشده از کاندیدهای botregistry بیرون می‌رود (LAW-ANTISPAM-BASEPROG-02).
- کار بخش‌ها با هم: join یا resolve، خواندن حقوق، ثبت گروه و عضویت در Postgres و رجیستری، sync roster در پس‌زمینه.
- جای زندگی: `userbotpool/service.go`، `client.go` (`IsAdmin`، `ListMembers`).
- چرا/منبع: کد فعلی اگر isAdmin باشد هر 4 قابلیت را true ثبت می‌کند، بدون خواندن AdminRights.
- استثنای صریح: گروه هدف env و گروه پشتیبانی، اگر مالک join همیشگی را تأیید کند.
- تست/مدرک: تست ثبت قابلیت با حقوق جزئی؛ امروز هیچ تستی نیست.
- اشتباه نیازمند اصلاح: overclaim قابلیت یعنی action-worker یوزربات را کاندید می‌کند و خطا و retry می‌سازد؛ roster تا 5000 نفر با context بدون timeout sync می‌شود، اعضای حذف‌شده پاک نمی‌شوند و نگهداری داده مشخص نیست؛ لینک دعوت گروه پشتیبانی در `service.go` hardcode است (مقدارش اینجا نمی‌آید)؛ ResolveChannel فقط cache و 100 dialog اول را می‌گردد و cache هیچ‌وقت invalidate نمی‌شود؛ استخراج hash لینک دعوت خصوصی در مسیر already-participant خراب است.

### LAW-ANTISPAM-USERBOT-05 — شبیه‌ساز زنده فقط روی گروه و حساب مجاز با برگرداندن تضمینی اجرا می‌شود

- وضعیت: draft — تاریخ: 2026-12-31 — حکم دادگاه در `reports/court-report.md`
- کلیدواژه: یوزربات سشن لاگین اکانت baseprog | userbot session login baseprog account | شبیه‌ساز زنده فقط روی گروه و حساب مجاز با برگرداندن تضمینی اجرا می‌شود
- دامنه: `services/userbot-pool/cmd/simulate` و `cmd/agentctl`.
- متن ساده: ابزار زنده مخرب فقط با allowlist گروه/حساب و تأیید صریح اجرا می‌شود؛ هر تغییری (حقوق، mode، تنظیمات، پیام) حتی در panic و cancel برگردانده می‌شود؛ پیام کاربر واقعی هرگز پاک نمی‌شود. جای این ابزار در image تولیدی تصمیم مالک است. simulate و agentctl allowlist گروه و حساب و تایید صریح و restore تضمینی دارد؛ جای آن در image تولیدی بند به تصمیم مالک OD-EXTERNAL-01 است. شبیه‌ساز تلگرام فیک قانون جدا دارد (LAW-ANTISPAM-INFRA-11) و با این ابزار زنده یکی نیست.
- کار بخش‌ها با هم: از همان کانال agent و Bot API مستقیم استفاده می‌کند؛ پس تابع LAW-ANTISPAM-USERBOT-03 هم هست.
- جای زندگی: `cmd/simulate/main.go` و `telegram.go`، `cmd/agentctl/main.go`.
- چرا/منبع: harness فعلی demote و تغییر mode و تنظیمات و flood و forced-join روی گروه واقعی اجرا می‌کند، بدون dry-run و allowlist و تأیید.
- استثنای صریح: ندارد.
- تست/مدرک: اجرای آزمایشی روی گروه تست با قطع وسط کار و بررسی restore؛ امروز مدرکی نیست.
- اشتباه نیازمند اصلاح: restoreها defer جامع ندارند و early return وضعیت میانی می‌گذارد؛ برگرداندن حقوق فقط status/title را verify می‌کند؛ cleanup هر پیام جدید بازه را پاک می‌کند حتی پیام کاربر دیگری؛ forced-join در عمل از گروه اصلی leave می‌کند نه کانال forced-join؛ agentctl هر slot و op و payload دلخواهی می‌فرستد.


## دسته BASEPROG

### LAW-ANTISPAM-BASEPROG-01 — قانون مصوب baseprog ارجاعی ثبت و اعمال می‌شود و متن مشترک تکثیر نمی‌شود

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه چرخه اصلاح 2026-12-31 در `reports/court-report.md` (بخش چرخه اصلاح)؛ وضعیت امروز رجیستری: قانون مصوب baseprog هنوز در دسترس نیست و هیچ ردیف قانونی ساخته نشده است
- کلیدواژه: قانون مصوب baseprog رجیستری ارجاعی نسخه اعمال نیاز مشترک | approved baseprog law registry reference version apply shared need | قانون مصوب baseprog ارجاعی ثبت و اعمال می‌شود
- دامنه: هر قانون مصوب baseprog که به antispam می‌رسد و هر نیاز مشترک تازه و سیم‌کشی محلی فعلی داده بیرونی و اکانت. بخش بسته‌نشده: متن و قرارداد سمت baseprog، که در دادگاه و قانون مصوب baseprog مشخص می‌شود و این‌جا اختراع و تکثیر نمی‌شود.
- متن ساده: هر قانون مصوب baseprog که به antispam می‌رسد در `laws/BASEPROG-REGISTRY.md` یک ردیف با شناسه و نسخه و عنوان و تاریخ رسیدن و وضعیت و جای اعمال و دلیل بند بودن و مدرک می‌گیرد؛ نسخه‌ها جدا نگه داشته می‌شوند و ردیف قبلی پاک یا بازنویسی نمی‌شود و وضعیت آن «جایگزین شد با نسخه تازه» می‌شود. تا وضعیت «اعمال شد» با مدرک نشده کار مرتبط تمام‌شده حساب نمی‌شود. نیاز مشترک تازه اول در baseprog ساخته می‌شود و سیم‌کشی محلی موازی ممنوع است و سرویس baseprog بدون مصرف‌کننده در antispam بی‌دلیل وصل نمی‌شود.
- کار بخش‌ها با هم: baseprog قانون مصوب و نسخه‌اش را می‌رساند، antispam آن را ارجاعی در رجیستری ثبت می‌کند و در جای اعمال خودش اجرا و با تست و شبیه‌ساز اثبات می‌کند و وضعیت ردیف را با مدرک به‌روز می‌کند؛ قانون تازه baseprog در همه پروژه‌های استفاده‌کننده همین مسیر را دارد و متن مشترک فقط یک جا زندگی می‌کند.
- جای زندگی: `laws/BASEPROG-REGISTRY.md` و ارجاع در LAW-ANTISPAM-EXTERNAL-01 و دسته USERBOT و LAW-ANTISPAM-BASEPROG-02؛ گراف با پرس‌وجوی fa و en.
- چرا/منبع: دستور صریح مالک که قانون مصوب baseprog به همه پروژه‌های استفاده‌کننده می‌رسد، هر نسخه جدا بدون پاک کردن نسخه قبلی نگه داشته می‌شود و نیاز مشترک یک بار در baseprog اضافه می‌شود؛ حکم دادگاه چرخه اصلاح دسته 11 (رای 23 به 0 با 1 ممتنع) و بسته‌های 0 و 13.
- استثنای صریح: نیاز واقعاً خاص antispam که مشترک نیست محلی می‌ماند، ولی مشترک بودنش باید در مدخل قانونش صریح باشد؛ هیچ استثنایی برای تکثیر متن قانون مشترک و ساختن ردیف قانونی حدسی پیش از رسیدن قانون مصوب نیست.
- تست/مدرک: ردیف رجیستری بی‌وضعیت یا بی‌نسخه تست نگهبان را قرمز می‌کند و پرس‌وجوی گراف «قانون مصوب baseprog» و «approved baseprog law registry» به همین قانون می‌رسد؛ اعمال هر ردیف با مدرک تست و شبیه‌ساز همان ردیف ثابت می‌شود.
- اشتباه نیازمند اصلاح: امروز رجیستری ارجاعی و دسته BASEPROG نبود و سیم‌کشی محلی داده و اکانت موقت بودنش معلوم نبود؛ ثبت قانون و رجیستری در بسته‌های 0 و 13 همین چرخه است و انتقال کد بند به قانون مصوب baseprog می‌ماند.

### LAW-ANTISPAM-BASEPROG-02 — اجاره اختصاصی اکانت تلگرامی از baseprog، در مدت اجاره به دیگری داده نمی‌شود

- وضعیت: approved به‌عنوان تصمیم مالک — تاریخ: 2026-12-31 — حکم دادگاه چرخه اصلاح 2026-12-31 در `reports/court-report.md` (بخش چرخه اصلاح)؛ وضعیت اعمال: ثبت شد و اعمال بند به بخش اکانت و قانون مصوب baseprog است
- کلیدواژه: اجاره اختصاصی اکانت تلگرامی baseprog انقضا لغو نشست | exclusive telegram account lease baseprog expiry revoke session | اجاره اختصاصی اکانت تلگرامی از baseprog
- دامنه: اکانت تلگرامی و یوزربات antispam و botregistry و هر اجرای آن اکانت در antispam. بخش بسته‌نشده: قرارداد سمت baseprog و شکل تحویل اکانت کامل و مهاجرت اکانت‌های فعلی، که در قانون مصوب baseprog و تصمیم‌های OD-BASEPROG-01 و OD-BASEPROG-02 مشخص می‌شود و این‌جا اختراع نمی‌شود.
- متن ساده: antispam اکانت تلگرامی را کامل از baseprog با اجاره اختصاصی می‌گیرد؛ در تمام مدت اجاره هیچ پروژه یا مشتری دیگری همان اکانت را نمی‌گیرد و واگذاری هم‌زمان در کد baseprog رد می‌شود، نه فقط در سند. antispam اکانت را فقط با اجاره معتبر خودش اجرا می‌کند و با انقضا یا لغو، اجرا و فرمان دادن به آن در antispam متوقف و اکانت از کاندیدهای botregistry بیرون می‌رود. اکانت فقط بعد از امن‌سازی نشست در baseprog به دیگری داده می‌شود؛ لاگین محلی تازه و session موازی برای اکانت اجاره‌ای ممنوع است و توکن اجاره قبلی بعد از واگذاری رد می‌شود.
- کار بخش‌ها با هم: baseprog اجاره اختصاصی و امن‌سازی نشست و رد واگذاری هم‌زمان را enforce می‌کند، antispam اعتبار اجاره خودش را پیش از اجرا و فرمان چک می‌کند و با انقضا یا لغو اکانت را از کاندیدها بیرون می‌برد و توقف را با منشأ و لاگ و اطلاع ثبت می‌کند (LAW-ANTISPAM-ACTION-09)؛ fake اجاره در شبیه‌ساز فقط قرارداد پیشنهادی با برچسب صریح است و بعد از تصویب قانون baseprog با کلاینت قرارداد واقعی جایگزین و همان سناریوها دوباره اجرا می‌شوند.
- جای زندگی: ردیف نیاز اجاره در `laws/BASEPROG-REGISTRY.md` و ارجاع در دسته USERBOT و LAW-ANTISPAM-ACTION-05؛ کلاینت قرارداد واقعی بعد از قانون مصوب baseprog ساخته می‌شود و امروز ساخته نمی‌شود.
- چرا/منبع: دستور صریح مالک که antispam اکانت تلگرامی را کامل از baseprog با اجاره اختصاصی می‌گیرد و در مدت اجاره به دیگری داده نمی‌شود؛ حکم دادگاه چرخه اصلاح دسته 11 و بسته 13. نیازهای قراردادی برگه متخصص baseprog ورودی دادگاه baseprog است، نه قرارداد این قانون.
- استثنای صریح: اکانت‌های فعلی antispam تا تصمیم مهاجرت OD-BASEPROG-02 جابه‌جا نمی‌شوند؛ هیچ استثنایی برای واگذاری هم‌زمان و لاگین موازی اکانت اجاره‌ای نیست.
- تست/مدرک: سناریوی اجاره با fake پیشنهادی و برچسب صریح امروز و با قرارداد واقعی بعد از تصویب هر دو لازم است؛ انقضا و لغو باید اجرا را در antispam متوقف و اکانت را از کاندیدها بیرون کند و پرس‌وجوی گراف «اجاره اختصاصی اکانت» و «exclusive account lease» به همین قانون برسد.
- اشتباه نیازمند اصلاح: امروز اکانت و session محلی است و اجاره اختصاصی و رد واگذاری هم‌زمان و توقف با انقضا در کد نیست؛ ثبت قانون در بسته 13 همین چرخه است و اعمال بند به بخش اکانت و قانون مصوب baseprog می‌ماند.


## دسته REGISTRY

### LAW-ANTISPAM-REGISTRY-01 — Postgres حقیقت عضویت است، Redis کش و سلامت است، نامعلوم یعنی نامعلوم

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه در `reports/court-report.md`
- کلیدواژه: رجیستری ربات عضویت | bot registry membership | Postgres حقیقت عضویت است، Redis کش و سلامت است، نامعلوم یعنی نامعلوم
- دامنه: `shared/botregistry`. ارجاع LAW-GEN-04.
- متن ساده: عضویت و قابلیت از Postgres می‌آید؛ Redis فقط کش کاندید، health، flood، lease و visibility است و از دست رفتنش نباید حقیقت بسازد. ربات بی‌health «نامعلوم» است نه بهترین؛ snapshot کهنه visibility یعنی `unknown`، نه حدس. هر واقعیت ذخیره‌شده باید مصرف‌کننده داشته باشد یا صریحاً foundation اعلام شود.
- کار بخش‌ها با هم: تغییر عضویت کش را write-through تازه می‌کند؛ health نمونه‌ها جمع می‌شود؛ flood جدا از health نگه داشته می‌شود تا overwrite نشود؛ lease با fencing token منتشر می‌شود.
- جای زندگی: `shared/botregistry/types.go` و `store.go`.
- چرا/منبع: مدل فعلی همین است؛ ولی health نامعلوم امتیاز 0 می‌گیرد و زنجیره visibility مصرف‌کننده ندارد.
- استثنای صریح: رویدادهای رجیستری best-effort‌اند و شکست انتشار caller را متوقف نمی‌کند.
- تست/مدرک: `shared/botregistry/store_health_test.go` و `shared/botregistry/store_visibility_test.go` و `shared/botregistry/visibility_test.go`؛ تست health نامعلوم و visibility زنده نیست.
- اشتباه نیازمند اصلاح: `RecordVisibilityFacts` و `GetVisibilityCoverage` صدا زننده تولیدی ندارند و `canReadAllGroupMessages` در action-worker ذخیره نمی‌شود، پس visibility عملاً همیشه unknown است؛ چند فیلد ObservationCoverage عمداً صفرند؛ بررسی fencing token در مصرف‌کننده‌های بیرون این بخش اثبات نشده.


## دسته EXTERNAL

### LAW-ANTISPAM-EXTERNAL-01 — داده بیرونی منبع و تازگی دارد و نیاز مشترک مقصدش baseprog است

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه چرخه اصلاح 2026-12-31 در `reports/court-report.md` (بخش چرخه اصلاح)؛ انتقال به baseprog بند به قانون مصوب baseprog است (LAW-ANTISPAM-BASEPROG-01)
- کلیدواژه: داده بیرونی قیمت طلا نرخ هوا currency weather baseprog | external data price gold rate weather currency baseprog | داده بیرونی منبع و تازگی دارد و نیاز مشترک مقصدش baseprog است
- دامنه: data-fetcher و utility-market و هر داده بیرونی نمایش‌داده‌شده به کاربر. بخش بسته‌نشده: قرارداد سمت baseprog و زمان انتقال، که در قانون مصوب baseprog مشخص می‌شود و این‌جا اختراع نمی‌شود.
- متن ساده: هر نماد و داده‌ای که به کاربر نشان داده می‌شود producer زنده، منبع نام‌دار، TTL و تازگی و رفتار مشخص هنگام نبودن یا کهنگی دارد؛ داده کهنه یا بی‌منبع یا نشان داده نمی‌شود یا با زمانش نشان داده می‌شود و دستور فعال بدون producer ممنوع است. سیم‌کشی محلی فعلی قیمت و طلا و نرخ و هوا موقت است و مقصدش baseprog است: قیمت و طلا و نرخ به `currency` و آب‌وهوا به `weather`، طبق ردیف‌های نیاز در `laws/BASEPROG-REGISTRY.md` و با وضعیت «هنوز نه — بند به قانون مصوب baseprog نسخه 1». نیاز مشترک تازه در antispam سیم‌کشی محلی تازه نمی‌گیرد و اول در baseprog ساخته می‌شود؛ متن قانون مشترک baseprog این‌جا تکثیر نمی‌شود. فرمان `gold` که producer ندارد تا آمدن منبع مصوب baseprog صریح خاموش یا «ناموجود» صادقانه است و منبع طلا اختراع نمی‌شود.
- کار بخش‌ها با هم: تا انتقال، data-fetcher و utility-market با همین قانون منبع و تازگی کار می‌کنند؛ بعد از رسیدن قانون مصوب baseprog، ردیف رجیستری و جای اعمال و مدرک در `laws/BASEPROG-REGISTRY.md` ثبت و کلاینت قرارداد واقعی جای سیم‌کشی محلی می‌نشیند. سرویس‌های baseprog که امروز مصرف‌کننده‌ای در antispam ندارند بی‌دلیل وصل نمی‌شوند.
- جای زندگی: `services/data-fetcher/datafetcher/fetcher.go` و `services/utility-market/utilitymarket/service.go` و رجیستری ارجاعی `laws/BASEPROG-REGISTRY.md`.
- چرا/منبع: دستور صریح مالک که قانون مصوب baseprog به همه پروژه‌های استفاده‌کننده می‌رسد و نیاز مشترک یک بار در baseprog اضافه می‌شود؛ حکم دادگاه چرخه اصلاح دسته 11 و بسته 13. طلا در fetcher صریحاً رد می‌شود و producer دیگری نیست ولی دستور gold فعال است.
- استثنای صریح: نرخ و هوا تا انتقال فقط با timeout و سقف نرخ و رفتار نبودن صریح می‌توانند زنده گرفته شوند؛ هیچ استثنایی برای دستور فعال بی‌producer و سیم‌کشی محلی تازه نیاز مشترک نیست.
- تست/مدرک: فرمان gold یا جواب تازه از منبع مصوب می‌دهد یا صریح خاموش است و تست نبود producer قرمز می‌شود؛ ردیف رجیستری بی‌وضعیت تست را قرمز می‌کند و پرس‌وجوی گراف fa و en به LAW-ANTISPAM-BASEPROG-01 و 02 می‌رسد.
- اشتباه نیازمند اصلاح: قیمت رشته‌ای بدون اعتبارسنجی و تازگی نمایش داده می‌شود، نرخ و هوا کش و سقف داخلی ندارند و شهر کاربر به ارائه‌دهنده بیرونی فرستاده می‌شود؛ خاموشی صادقانه gold در بسته 13 و انتقال بقیه بند به قانون مصوب baseprog است.

### LAW-ANTISPAM-EXTERNAL-02 — فرمان utility پیش از اجرا از تنظیمات گروه رد می‌شود و خطا یعنی بسته

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه در `reports/court-report.md`
- کلیدواژه: داده بیرونی قیمت هوا | external data price weather | فرمان utility پیش از اجرا از تنظیمات گروه رد می‌شود و خطا یعنی بسته
- دامنه: utility-market. تنظیمات گروه مال بخش دیگری است؛ این‌جا فقط مصرفش قانون دارد.
- متن ساده: فرمان غیرفعال گروه و قفل فرمان عمومی پیش از هر fetch بیرونی چک می‌شود؛ اگر تنظیمات خوانده نشود، فرمان اجرا نمی‌شود (fail-closed) یا رفتار جایگزین صریح و ثبت‌شده دارد. جواب فقط از راه صف action می‌رود.
- کار بخش‌ها با هم: groupsettings زبان و غیرفعال‌ها و قفل و زمان پاک‌سازی را می‌دهد؛ utility جواب کم‌اولویت و حذف زمان‌دار فرمان را منتشر می‌کند.
- جای زندگی: `utilitymarket/service.go:handle`.
- چرا/منبع: کد فعلی در خطای settings یا nil بودن آن، چک غیرفعال و قفل را دور می‌زند و با زبان پیش‌فرض ادامه می‌دهد (fail-open)؛ خطای IsAdmin برعکس به false می‌رسد و در حالت قفل fail-closed است.
- استثنای صریح: ندارد، مگر مالک fail-open را صریح بپذیرد.
- تست/مدرک: تست handle کامل و settings خراب؛ امروز نیست.
- اشتباه نیازمند اصلاح: fail-open تنظیمات یعنی فرمان خاموش‌شده یا قفل‌شده با یک خطای خواندن اجرا می‌شود. اصلاح چرخه اصلاح 2026-12-31: فرمان utility نیاز مشترک تازه سیم‌کشی محلی تازه نمی‌گیرد و مقصد داده آن baseprog است (LAW-ANTISPAM-EXTERNAL-01 و BASEPROG-01).


## دسته LOCALE

### LAW-ANTISPAM-LOCALE-01 — locale-service تنها منتشرکننده کاتالوگ است و زمان انتشار قرارداد دارد

- وضعیت: draft — تاریخ: 2026-12-31 — حکم دادگاه در `reports/court-report.md`
- کلیدواژه: کاتالوگ زبان انتشار | locale catalog publish | locale-service تنها منتشرکننده کاتالوگ است و زمان انتشار قرارداد دارد
- دامنه: locale-service. مصرف‌کننده‌ها فقط Watch می‌کنند (LAW-GEN-04).
- متن ساده: سه مجموعه (متن، ایموجی، trigger فرمان) فقط از این سرویس و فقط هنگام تغییر hash منتشر می‌شوند؛ فاصله poll همان قراردادی است که به بقیه گفته می‌شود. کاتالوگ خالی یا خراب هرگز جای کاتالوگ سالم را نمی‌گیرد.
- کار بخش‌ها با هم: خواندن `config/locale/`، ساخت سه مجموعه، مقایسه hash، انتشار روی KV؛ بقیه با Watch می‌گیرند و mount دیسک ندارند.
- جای زندگی: `services/locale-service/localesvc/service.go`.
- چرا/منبع: کد poll پیش‌فرض 15 دقیقه دارد و watch فایل ندارد، ولی کامنت خودش و README از انتشار حدود یک ثانیه حرف می‌زنند (بخش 4).
- استثنای صریح: شروع سرویس هر سه را یک بار منتشر می‌کند؛ خطای publish یعنی تلاش tick بعدی.
- تست/مدرک: تست تغییر hash و کاتالوگ خراب؛ امروز هیچ تستی نیست.
- اشتباه نیازمند اصلاح: اگر build از دایرکتوری خراب کاتالوگ خالی برگرداند، در این لایه guard دیده نمی‌شود (رفتار تابع BuildFromDir در `shared/locale` بیرون این بخش و اثبات‌نشده است)؛ کامنت از 4 مجموعه حرف می‌زند ولی 3 تا هست.


## دسته TELEGRAM

### LAW-ANTISPAM-TELEGRAM-01 — نسخه Bot API و فیلدهای مجوز یک منبع مشترک دارند

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه در `reports/court-report.md`
- کلیدواژه: نسخه بات ای پی آی | telegram bot api version | نسخه Bot API و فیلدهای مجوز یک منبع مشترک دارند
- دامنه: `shared/telegramspec`، کلاینت action-worker، `shared/telegramapi` و هر مسیری که مجوز چت را عوض می‌کند.
- متن ساده: نسخه Bot API pin شده است و فهرست فیلدهای ChatPermissions فقط از telegramspec می‌آید؛ هر مسیر تغییر مجوز (restrict، setChatPermissions، set-one-flag، پنل) همان فهرست کامل را می‌فرستد. توکن فقط به پایه Bot API تنظیم‌شده می‌رود و در هیچ خطا و log نمی‌آید، حتی بخشی از آن.
- کار بخش‌ها با هم: telegramspec فهرست 16 فیلدی و hash دارد؛ کلاینت payload را می‌سازد؛ snapshot مجوز گروه مبنای restore است.
- جای زندگی: `shared/telegramspec/`، `telegramclient.go`، `worker.go:setPermissionFlag`، `shared/telegramapi/get.go`.
- چرا/منبع: spec نسخه 10.2 و 16 فیلد را pin کرده و تست hash دارد؛ ولی setPermissionFlag و پنل 15 فیلد دارند و `can_edit_tag` نیست.
- استثنای صریح: parse خراب JSON embedded با panic تمام می‌شود چون فایل build-time است (انتخاب آگاهانه کامنت).
- تست/مدرک: `shared/telegramspec/spec_test.go` و `services/action-worker/actionworker/chatpermissionflag_test.go` و `services/action-worker/actionworker/telegramclient_visibility_test.go`؛ تست setPermissionFlag فهرست 15تایی خودش را mirror می‌کند، پس اختلاف را نمی‌گیرد.
- اشتباه نیازمند اصلاح: نبود snapshot یعنی set-one-flag از صفر شروع می‌کند و بقیه فیلدها را false می‌کند و unmute/reopen همه را true می‌کند؛ worker خودش fail-closed نیست؛ پایه Bot API از env می‌آید و توکن به همان host می‌رود (خطر SSRF/ارسال توکن به host دیگر اگر env دست‌کاری شود)؛ خطای ساخت request در چند مسیر redact نمی‌شود و URL توکن دارد؛ در log خطای توکن نامعتبر 8 نویسه اول توکن چاپ می‌شود؛ حدود 35 متد کلاینت (forum topic، reaction، بیشتر ارسال رسانه، poll/dice و مانند آن) فقط تست دارند و صدا زننده تولیدی ندارند و rich message با اینکه کامنتش می‌گوید در عمل بی‌محتوا تحویل شده هنوز از action قابل اجراست (LAW-GEN-03).


## دسته DATA

### LAW-ANTISPAM-DATA-01 — یک منبع حقیقت برای هر داده

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه در `reports/court-report.md`
- کلیدواژه: داده منبع حقیقت دیتابیس | data source of truth database | یک منبع حقیقت برای هر داده
- دامنه: Postgres، Mongo، Redis و همه سرویس‌هایی که داده می‌خوانند یا می‌نویسند. پنل و ربات فقط مصرف‌کننده‌اند و منبع جدا نمی‌سازند.
- قانون ساده: هر داده دقیقاً یک منبع حقیقت دارد. Postgres برای داده ساخت‌یافته و workflow، Mongo برای تنظیمات و ادمین گروه و سندهای منعطف، Redis فقط cache یا حالت runtime با TTL و رفتار مشخص هنگام از دست رفتن. هیچ داده پیکربندی یا تصمیم‌ساز نباید فقط در Redis زندگی کند.
- نحوه کار بخش‌ها با هم: نوشتن اول در منبع حقیقت انجام می‌شود، بعد cache ابطال یا refresh می‌شود. خواندن از cache باید با miss به منبع حقیقت برگردد. از دست رفتن Redis نباید تنظیمات یا مجوز را پاک کند.
- جای زندگی: `shared/pgstore`، `shared/mongostore`، `shared/redisstore`، `shared/groupsettings` و migration شماره 004 در `db/migrations`.
- چرا و منبع: کد فعلی همین تقسیم را در بیشتر جاها دارد و `LAW-GEN-02` و `LAW-GEN-04` منبع مشترک و نبود نسخه دوم را می‌خواهند.
- استثنای صریح: حالت runtime کوتاه‌عمر مثل captcha pending، join gate، dedup و health می‌تواند فقط در Redis باشد، به شرط TTL و رفتار fail-safe نوشته‌شده. کلمه فرمان سفارشی، cursor sweep، visibility و fencing در این استثنا نیستند مگر دادگاه صریحاً اضافه کند.
- تست و مدرک: تست از دست رفتن Redis برای تنظیمات و مجوز؛ تست round-trip snapshot؛ فهرست کلیدهای بدون TTL در بازرسی هر چرخه.
- اشتباه نیازمند اصلاح: `shared/redisstore/commandtriggers.go` منبع حقیقت Redis است؛ `sweepcursor.go`، visibility و fencing در `botregistry.go` بدون TTL هستند.

### LAW-ANTISPAM-DATA-02 — محدوده گروه در query لایه داده بسته می‌شود، اقدام فقط داخل گروه خودش

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه چرخه اصلاح 2026-12-31 در `reports/court-report.md` (بخش چرخه اصلاح)
- کلیدواژه: محدوده گروه جدایی داده group_id federation_id سرایت | group scope data isolation group_id federation_id cross-group | محدوده گروه در query لایه داده بسته می‌شود
- دامنه: همه storeها و همه مسیرهای خواندن و نوشتن داده گروه و فدراسیون و سراسری و فهرست fan-out و backup و پروفایل و reinstall. بخش‌های دیگر مصرف‌کننده‌اند ولی نمی‌توانند این قانون را با چک caller جایگزین کنند.
- متن ساده: هر عملیات روی داده یک گروه `group_id` را در همان query یا سند می‌بندد (`id + group_id`) و برای فدراسیون `federation_id` را؛ شناسه ترتیبی به‌تنهایی مجوز نیست و عملیات سراسری سطح سراسری صریح دارد. اقدام فقط داخل محدوده و گروه خودش اثر می‌کند و به گروه دیگر سرایت نمی‌کند؛ فهرست fan-out از عضویت فعلی ربات می‌آید و در هر گروه مقصد گیت مصونیت همان گروه اعمال می‌شود. backup به گروه مبدأ در checksum یا امضا بسته است، parse آن سقف و رد فیلد ناشناخته و اعتبارسنجی دارد و restore بین‌گروهی فقط با انتخاب صریح و diff و audit است؛ پروفایل و reinstall فیلد هویتی گروه (VIP، معاف، فیلتر، عنوان و کانال لاگ) را حفظ می‌کند مگر حذفش صریح تایید شود.
- نحوه کار بخش‌ها با هم: caller هویت و capability را می‌دهد، store دامنه را در query می‌بندد و ردیف برگشتی همان دامنه را دارد؛ picker یا فهرست گروه‌ها جای چک نهایی را نمی‌گیرد و unverify و banlist گروه فقط همان گروه را نشان و لغو می‌کند و فهرست سراسری فقط در superpanel است.
- جای زندگی: `shared/pgstore` و `shared/mongostore` و `shared/groupsettings` و کلیدهای گروهی `shared/redisstore` و `shared/groupsettings/backup.go`.
- چرا و منبع: حرف صریح مالک که اقدام فقط داخل محدوده و گروه خودش باشد؛ حکم دادگاه چرخه اصلاح دسته 4. RLS در migrationها نیست و چند تابع store فعلاً group scope ندارند.
- استثنای صریح: داده واقعاً سراسری مثل blacklist و verified دامنه گروه ندارد، ولی در نام و API صریحاً سراسری است و اعمالش در هر گروه مقصد گیت مصونیت همان گروه را می‌خواهد؛ معافیت سراسری رکورد جدا با منشأ است و برداشتن آن معافیت محلی گروه را پاک نمی‌کند.
- تست و مدرک: تست cross-group برای صف بازبینی و lottery و scheduled post و cleanup و action execution و backup گروه دیگر، با شناسه درست و گروه غلط و انتظار صفر ردیف و خطای صریح.
- اشتباه نیازمند اصلاح: resolve صف بازبینی و تغییر وضعیت lottery و scheduled post در لایه store دامنه گروه ندارند و backup به گروه مبدأ بسته نیست؛ اصلاح در بسته 6 حکم چرخه اصلاح است.

### LAW-ANTISPAM-DATA-03 — snapshot کش گروه و نسخه ترکیبی و سقف سن را ثابت می‌کند

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه چرخه اصلاح 2026-12-31 در `reports/court-report.md` (بخش چرخه اصلاح)
- کلیدواژه: snapshot کش نسخه ترکیبی تنظیمات ادمین سقف سن مصونیت | snapshot cache combined version settings admins max age immunity | snapshot کش گروه و نسخه ترکیبی و سقف سن
- دامنه: snapshot تنظیمات و ادمین و فهرست مصونیت، candidates ربات و هر cache ادغام‌شده چندمنبعی که مبنای اقدام است.
- قانون ساده: snapshot فقط وقتی معتبر است که `group_id` آن با گروه درخواستی یکی باشد، نسخه ترکیبی تنظیمات و ادمین آن از نسخه شناخته‌شده عقب‌تر نباشد و سن مطلق آن از سقف نگذشته باشد. خطای خواندن یک بخش، مثل admins، مقدار خالی cache نمی‌شود و خواندن مصونیت در آن حالت «نامعلوم» است (LAW-ANTISPAM-DETECT-01). refresh کهنه روی تازه نمی‌نشیند و شکست refresh کلید کهنه را حذف می‌کند؛ کش blacklist با انقضای رکورد سقف می‌خورد و write آن نسل دارد.
- نحوه کار بخش‌ها با هم: Mongo منبع حقیقت است، Redis snapshot را نگه می‌دارد و نوشتن موفق یا cache را با نسخه جدیدتر و compare-and-set refresh می‌کند یا آن را حذف می‌کند؛ upsert ادمین اتمیک است و sweep تطبیق، ادمین دستی و delegated منقضی‌نشده را حذف نمی‌کند و حذفش audit و اطلاع دارد.
- جای زندگی: `shared/groupsettings` و `shared/mongostore/groupsettings.go` و `groupadmins.go` و کلیدهای snapshot در `shared/redisstore`.
- چرا و منبع: snapshot جابه‌جا یا کهنه همان راه عبور از مصونیت VIP و ادمین است که مالک از آن شکایت کرده؛ حکم دادگاه چرخه اصلاح دسته 1.
- استثنای صریح: cache نمایشی کم‌اهمیت مثل آمار پنل می‌تواند TTL کوتاه بدون نسخه داشته باشد، اگر در قانون خودش صریح باشد و هرگز مبنای مجازات نشود.
- تست و مدرک: race دو refresh و snapshot گروه اشتباه و خطای جدا برای تنظیمات و ادمین‌ها و شکست refresh باید رد یا نامعلوم بدهد و snapshot خالی در Redis ننشیند.
- اشتباه نیازمند اصلاح: `Get` گروه و نسخه snapshot را چک نمی‌کند، خطای admins مقدار خالی را cache می‌کند و `refreshCache` مقایسه نسخه و سقف سن ندارد؛ اصلاح در بسته 1 حکم چرخه اصلاح است.

### LAW-ANTISPAM-DATA-04 — migration فقط جلو می‌رود و قابل اثبات است

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه در `reports/court-report.md`
- کلیدواژه: داده منبع حقیقت دیتابیس | data source of truth database | migration فقط جلو می‌رود و قابل اثبات است
- دامنه: `db/migrations`، runner و هر تغییر schema در Postgres. تغییر سند Mongo و کلید Redis هم باید نسخه و مسیر ارتقا داشته باشد.
- قانون ساده: migration اعمال‌شده ویرایش نمی‌شود. هر migration نام، ترتیب، checksum و اثر برگشت یا دلیل برگشت‌ناپذیری دارد. backfill نباید مقدار ثابت یکسان روی چند ردیف بنویسد مگر یکتایی بعد از آن ثابت شود.
- نحوه کار بخش‌ها با هم: runner با advisory lock و transaction هر فایل را یک بار اعمال می‌کند و checksum را ثبت می‌کند. کد و schema در یک چرخه با هم می‌آیند، طبق `LAW-GEN-01` و `LAW-GEN-06`.
- جای زندگی: `db/runner/runner.go` و `db/migrations/001_initial_schema.sql` تا `db/migrations/032_userbot_name_type.sql`.
- چرا و منبع: الان checksum نیست و ویرایش migration اعمال‌شده بی‌صدا نادیده گرفته می‌شود.
- استثنای صریح: اصلاح داده تولیدی اضطراری فقط با migration جدید و گزارش دادگاه، نه ویرایش فایل قدیمی.
- تست و مدرک: تست checksum ناهماهنگ، تست اجرای هم‌زمان دو runner و تست backfill چندردیفی روی داده تستی.
- اشتباه نیازمند اصلاح: migration شماره 028 backfill ثابت دارد و کامنتش داده واقعی تولید دارد؛ runner checksum و timeout اختصاصی ندارد.

### LAW-ANTISPAM-DATA-05 — scheduler durable با dedup وضعیت‌دار و fencing و نسل VIP

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه چرخه اصلاح 2026-12-31 در `reports/court-report.md` (بخش چرخه اصلاح)
- کلیدواژه: زمان‌بند تسک dedup وضعیت‌دار fencing نسل VIP انقضا | scheduler durable dedup fencing VIP generation expiry | scheduler durable با dedup وضعیت‌دار و fencing و نسل VIP
- دامنه: `shared/scheduler` و جدول `scheduled_tasks` و hot index Redis و همه handlerهای زمان‌دار و رکورد VIP و mute و warn زمان‌دار.
- قانون ساده: Postgres منبع حقیقت است و Redis فقط hint است. dedup وضعیت‌دار است: یکتایی فقط روی pending و processing، collision صریح برگردانده می‌شود و زنجیره خودتکرارشونده retention و sweepها بعد از اجرای اول نمی‌میرد. پایان تسک فقط با `id + status=processing + fencing_token` است و تعداد ردیف برگشتی ثابت می‌شود؛ تسک ستون scope و origin دارد و skip تسک stale outcome و audit دارد و زنجیره را ادامه می‌دهد. رکورد VIP `ExpiresAt` و `Generation` و منشأ دارد و تسک انقضا نسل و زمان را حمل می‌کند و handler فقط وقتی حذف می‌کند که نسل و انقضای رکورد همان باشد؛ انقضا audit و اطلاع دارد.
- نحوه کار بخش‌ها با هم: scheduler از Postgres claim می‌کند، handler idempotent یا اثر را کامل انجام می‌دهد یا خطا برمی‌گرداند، نتیجه با fencing ثبت می‌شود و خطای MarkDone لاگ و متریک و retry ثبت دارد؛ نبود handler attempt مصرف نمی‌کند و هشدار فوری می‌دهد و انتظار pool سقف و تمدید lease دارد.
- جای زندگی: `shared/scheduler` و `shared/pgstore/scheduler.go` و `mutes.go` و `shared/groupsettings/vips.go` و handlerهای زمان‌دار action-worker.
- چرا و منبع: تمدید VIP با تایمر قدیمی پاک شدن و مردن زنجیره retention هر دو از dedup و fencing ناقص می‌آید؛ حکم دادگاه چرخه اصلاح دسته 8 (رای 24 به 0).
- استثنای صریح: تسک یک‌باره‌ای که هرگز نباید دوباره ساخته شود می‌تواند dedup دائمی داشته باشد، اگر در تعریف همان تسک صریح باشد.
- تست و مدرک: دو چرخه کامل retention و هر sweep خودتکرارشونده در یک پروسه، worker کهنه با token قدیم، تمدید VIP و اعطای دائمی بعد از موقت و شکست Schedule و handler بدون settings.
- اشتباه نیازمند اصلاح: شرط یکتایی dedup وضعیت را ندارد، پایان تسک owner و fencing را چک نمی‌کند و VIP expire نسل ندارد؛ اصلاح در بسته 9 حکم چرخه اصلاح است.

### LAW-ANTISPAM-DATA-06 — ماشین وضعیت فقط با گذار مجاز و مالک درست

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه در `reports/court-report.md`
- کلیدواژه: داده منبع حقیقت دیتابیس | data source of truth database | ماشین وضعیت فقط با گذار مجاز و مالک درست
- دامنه: action execution، message cleanup، lottery، scheduled post، review queue، tabchi، rule version و هر status ذخیره‌شده.
- قانون ساده: هر گذار وضعیت، وضعیت قبلی مجاز و مالک یا lease همان کار را در همان update چک می‌کند. وضعیت نامعتبر یا ناشناخته fail-closed است و در schema هم تا جای ممکن check constraint دارد.
- نحوه کار بخش‌ها با هم: claim مالک می‌سازد، complete و fail و cancel فقط از همان مالک و همان وضعیت پذیرفته می‌شوند و نتیجه ردیف برگشتی برای caller قابل اثبات است.
- جای زندگی: `shared/pgstore`، `shared/mongostore` و migrationهای وضعیت‌دار.
- چرا و منبع: چند mark فعلی بدون وضعیت و owner overwrite می‌کنند و worker کهنه می‌تواند نتیجه تازه را خراب کند.
- استثنای صریح: تصمیم دستی ادمین می‌تواند گذار ویژه داشته باشد، ولی باید مسیر جدا، audit و چک capability داشته باشد؛ مثل cleared در tabchi.
- تست و مدرک: تست گذار نامجاز، تست دو worker، تست وضعیت ناشناخته و تست تصمیم دستی در رقابت با خودکار.
- اشتباه نیازمند اصلاح: markهای action و cleanup، ثبت برنده lottery، موفقیت scheduled post و upsert tabchi گارد کامل ندارند.

### LAW-ANTISPAM-DATA-07 — idempotency و uncertain یعنی reconcile، نه retry کور

- وضعیت: draft — تاریخ: 2026-12-31 — حکم دادگاه در `reports/court-report.md`
- کلیدواژه: داده منبع حقیقت دیتابیس | data source of truth database | idempotency و uncertain یعنی reconcile، نه retry کور
- دامنه: اکشن‌های تلگرام، dedup پیام و update، aggregate و هر side effect بیرونی.
- قانون ساده: یک کلید idempotency یک نتیجه دارد. وضعیت uncertain قبل از retry دوباره باید با واقعیت بیرونی reconcile شود. release claim فقط وقتی است که ثابت شود side effect انجام نشده است.
- نحوه کار بخش‌ها با هم: Redis claim کوتاه‌عمر برای سرعت است و رکورد durable نتیجه در Postgres نگه داشته می‌شود. دو سازوکار موازی بدون قانون مهاجرت نباید هم‌زمان زنده بمانند.
- جای زندگی: `action:idempotency:` و `agg:*` در `shared/redisstore` و `action_executions` در `shared/pgstore`.
- چرا و منبع: کامنت کد می‌گوید action execution هنوز جای Redis را نگرفته و uncertain دوباره قابل claim است.
- استثنای صریح: اکشن واقعاً idempotent، مثل حذف پیام already gone، می‌تواند retry شود اگر در تعریف همان اکشن ثابت شده باشد.
- تست و مدرک: تست redelivery، تست crash بین claim و side effect، تست uncertain و تست leader aggregate مرده.
- اشتباه نیازمند اصلاح: دو منبع idempotency موازی، claim دوباره uncertain و lock aggregate بدون توکن مالک.

### LAW-ANTISPAM-DATA-08 — نگهداری داده حساس سقف و دلیل دارد

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه در `reports/court-report.md`
- کلیدواژه: داده منبع حقیقت دیتابیس | data source of truth database | نگهداری داده حساس سقف و دلیل دارد
- دامنه: message archive، violation evidence، dead letters، audit log، moderation evidence، tabchi evidence، behavior و recent features.
- قانون ساده: هر داده خام یا حساس مدت نگهداری، دلیل نگهداری، سطح دسترسی و روش حذف دارد. «برای همیشه» فقط با تصمیم صریح مالک و دادگاه ممکن است.
- نحوه کار بخش‌ها با هم: شواهد مشتق‌شده بر متن خام مقدم است. retention scheduler یا TTL همان قانون را اجرا می‌کند و حذفش قابل گزارش است.
- جای زندگی: `shared/mongostore`، `shared/pgstore`، `shared/scheduler` و `recent:` در `shared/redisstore`.
- چرا و منبع: archive و evidence و DLQ و audit در کد خوانده‌شده retention ندارند و متن خام پیام flagشده نگه داشته می‌شود.
- استثنای صریح: audit امنیتی مهم می‌تواند طولانی‌تر بماند، ولی مدت و دسترسی‌اش باید جدا نوشته شود.
- تست و مدرک: تست حذف بعد از مدت، تست گزارش retention و تست اینکه متن خام وارد جدول aggregate نمی‌شود.
- اشتباه نیازمند اصلاح: نبود TTL و retention برای چند مجموعه و جدول پرحجم و حساس.


## دسته SEC

### LAW-ANTISPAM-SEC-01 — ورودی نامطمئن از inputguard و detector secret رد می‌شود

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه در `reports/court-report.md`
- کلیدواژه: امنیت ورودی لاگ اعتبار | security input log credential | ورودی نامطمئن از inputguard و detector secret رد می‌شود
- دامنه: متن پیام، نام، username، عنوان، آرگومان فرمان، URL، callback data، دلیل و trigger word در همه بخش‌ها.
- قانون ساده: هر ورودی نامطمئن نوع فیلد مشخص، سقف byte و rune، چک UTF-8 و کنترل و bidi و چک secret-like دارد. رد شدن از validate به‌تنهایی کافی نیست اگر detector secret جدا است.
- نحوه کار بخش‌ها با هم: ورودی اول validate می‌شود، بعد برای detection canonical می‌شود، بعد redaction برای ذخیره و لاگ و بعد output encoding برای مقصد. این چهار کار یکی نیستند.
- جای زندگی: `shared/inputguard` و محل‌های فراخوانی در بخش‌های A تا D.
- چرا و منبع: `ValidateText` خودش flag secret را نمی‌زند و برش byte می‌تواند UTF-8 را خراب کند.
- استثنای صریح: ZWNJ فارسی مجاز است. متن قالب ادمین trusted است ولی متغیرهایش escape می‌شوند و URL دکمه‌اش جدا اعتبارسنجی می‌شود.
- تست و مدرک: تست متن فارسی با ZWNJ، تست برش وسط rune، تست secret-like در هر نوع فیلد و تست سقف byte و rune با هم.
- اشتباه نیازمند اصلاح: flag secret جدا از validate، برش ناامن rune و canonical فقط NFC برخلاف کامنت fold.

### LAW-ANTISPAM-SEC-02 — securitypolicy باید enforcement داشته باشد، نه فقط registry

- وضعیت: draft — تاریخ: 2026-12-31 — حکم دادگاه در `reports/court-report.md`
- کلیدواژه: امنیت ورودی لاگ اعتبار | security input log credential | securitypolicy باید enforcement داشته باشد، نه فقط registry
- دامنه: همه sourceها و sinkها: log، trace، audit، DLQ، تلگرام، Redis، Mongo و ارائه‌دهنده بیرونی.
- قانون ساده: هر فیلد و sink classification و کنترل اجباری دارد و نبود کنترل یعنی توقف، نه ادامه با حدس. manifest و جدول inputguard و کلیدهای Redis و نام فیلدهای Mongo باید ماشینی با هم چک شوند.
- نحوه کار بخش‌ها با هم: سرویس جدید source و sink خودش را اعلام می‌کند، از کنترل مشترک استفاده می‌کند و conformance test آن را ثابت می‌کند، طبق `LAW-GEN-02` و `LAW-GEN-04`.
- جای زندگی: `shared/securitypolicy/manifest.json`، `shared/securitypolicy`، `shared/inputguard`، `shared/redisstore/keys.go` و سند تنظیمات در `shared/mongostore`.
- چرا و منبع: manifest فعلی registry است و `mandatory_middleware` اجبار اجرایی ندارد.
- استثنای صریح: sink تازه بدون policy استثنا نیست؛ کار متوقف می‌شود تا تصمیم مالک و دادگاه بیاید. حریم خصوصی OpenRouter همین وضعیت را دارد.
- تست و مدرک: تست parity manifest با inputguard، تست کلید Redis بدون جزء خام و تست نام فیلد BSON بدون مقدار کاربر.
- اشتباه نیازمند اصلاح: trigger فیلتر نام فیلد BSON است و چند کلید Redis مؤلفه خام sanitizeنشده دارند.

### LAW-ANTISPAM-SEC-03 — لاگ و trace و متریک محتوای خام ندارند

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه در `reports/court-report.md`
- کلیدواژه: امنیت ورودی لاگ اعتبار | security input log credential | لاگ و trace و متریک محتوای خام ندارند
- دامنه: logger، safeobs، redact، tracer، promclient، audit و DLQ.
- قانون ساده: متن خام کاربر، secret و PII وارد لاگ و trace و برچسب متریک نمی‌شود. preview کوتاه redaction نیست. خطا قبل از ثبت با secretهای شناخته‌شده redact می‌شود و مقدار ناشناخته هم با سیاست sink چک می‌شود.
- نحوه کار بخش‌ها با هم: caller از safeobs و redact مشترک استفاده می‌کند، logger خودش هم آخرین خط دفاع را دارد و trace فقط شناسه و شمارنده کم‌حجم می‌گیرد.
- جای زندگی: `shared/logger`، `shared/safeobs`، `shared/redact`، `shared/tracer`، `shared/promclient`.
- چرا و منبع: logger و tracer redaction داخلی ندارند و `SafePreview` و `SafeCode` با استفاده نادرست نشت می‌دهند.
- استثنای صریح: enum شناخته‌شده و غیرحساس می‌تواند با `SafeCode` بیاید؛ دلیلش باید در محل فراخوانی روشن باشد.
- تست و مدرک: تست لاگ متن خام، تست trace attribute، تست خطای دارای secret شناخته‌شده و ناشناخته و تست برچسب متریک.
- اشتباه نیازمند اصلاح: `WithContext` correlation نمی‌سازد، `SetAttr` و `SetError` خام هستند و redact فقط secret دقیق شناخته‌شده را می‌گیرد.

### LAW-ANTISPAM-SEC-04 — credential ذخیره‌شده و انتقال رمزنگاری‌شده تعیین تکلیف دارد

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه در `reports/court-report.md`
- کلیدواژه: امنیت ورودی لاگ اعتبار | security input log credential | credential ذخیره‌شده و انتقال رمزنگاری‌شده تعیین تکلیف دارد
- دامنه: لینک دعوت، session کاربرربات، اتصال Postgres و Redis و هر secret عملیاتی.
- قانون ساده: credential قابل استفاده یا hash غیرقابل استفاده ذخیره می‌شود یا رمزنگاری‌شده با کلید بیرون از دیتابیس و چرخش مشخص. DSN با escape درست ساخته می‌شود و انتقال بدون TLS فقط با استثنای شبکه‌ای صریح و اثبات‌شده مجاز است.
- نحوه کار بخش‌ها با هم: سرویس فقط حداقل دسترسی لازم را دارد، secret در لاگ و گزارش و migration نمی‌آید، طبق `LAW-GEN-12`.
- جای زندگی: `invite_links` و `userbot_sessions` در Postgres، `shared/pgstore` و `shared/redisstore/store.go`.
- چرا و منبع: لینک دعوت plaintext است، DSN password را escape نمی‌کند، پیش‌فرض SSL Postgres خاموش است و Redis گزینه TLS ندارد.
- استثنای صریح: شبکه کاملاً داخلی و جدا می‌تواند استثنا باشد، ولی باید در قانون استقرار با مدرک بیاید، نه پیش‌فرض خاموش.
- تست و مدرک: تست DSN با کاراکتر خاص در داده تستی، تست نبود secret در لاگ و تست چرخش session بدون از دست رفتن حساب.
- اشتباه نیازمند اصلاح: plaintext بودن لینک دعوت و اثبات‌نشده بودن رمزنگاری session در بخش E.

### LAW-ANTISPAM-SEC-05 — کلید Redis تایپ‌دار، محدود و دارای TTL است

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه در `reports/court-report.md`
- کلیدواژه: امنیت ورودی لاگ اعتبار | security input log credential | کلید Redis تایپ‌دار، محدود و دارای TTL است
- دامنه: همه کلیدهای `shared/redisstore` و هر hash field یا member ساخته‌شده از ورودی.
- قانون ساده: هر مؤلفه رشته‌ای کلید از builder تایپ‌دار رد می‌شود، طولش محدود است، جداکننده ندارد و با digest مقدار دیگر برخورد نمی‌کند. هر کلید TTL دارد مگر قانونش صریحاً بگوید ندارد و چرا.
- نحوه کار بخش‌ها با هم: caller شناسه تایپ‌دار می‌دهد، store کلید را می‌سازد و TTL را با دقت میلی‌ثانیه یا ثانیه روشن اعمال می‌کند. TTL زیر 1 ثانیه نباید به 0 بریده شود.
- جای زندگی: `shared/redisstore/keys.go` و همه فایل‌های کلیدساز همان بسته.
- چرا و منبع: sanitizer فعلی برخورد digest و مقدار تمیز هم‌شکل را ممکن می‌کند و خیلی از مؤلفه‌ها اصلاً sanitize نمی‌شوند.
- استثنای صریح: hash کامل و ثابت‌طول ساخته‌شده در خود سیستم می‌تواند مستقیم بیاید، اگر قالبش در کد ثابت شود.
- تست و مدرک: تست برخورد digest، تست مؤلفه دارای جداکننده، تست TTL زیر 1 ثانیه و فهرست کلیدهای بدون TTL.
- اشتباه نیازمند اصلاح: کلیدهای بدون TTL و مؤلفه‌های خام در idempotency، aggregate، command trigger و چند cache.

### LAW-ANTISPAM-SEC-06 — endpoint بیرونی مقصد و پاسخ محدود دارد

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه در `reports/court-report.md`
- کلیدواژه: امنیت ورودی لاگ اعتبار | security input log credential | endpoint بیرونی مقصد و پاسخ محدود دارد
- دامنه: Prometheus، OTLP و هر ارائه‌دهنده بیرونی که داده یا متریک می‌گیرد.
- قانون ساده: مقصد از config اپراتور می‌آید نه ورودی کاربر، authentication و TLS آن روشن است، timeout و سقف اندازه پاسخ دارد و داده ارسالی classification دارد.
- نحوه کار بخش‌ها با هم: پنل در خطای Prometheus خراب نمی‌شود، ولی خطا و مقصد نامعتبر قابل مشاهده است و به SSRF تبدیل نمی‌شود.
- جای زندگی: `shared/promclient` و `shared/tracer`.
- چرا و منبع: هر دو بسته مقصد را از caller می‌گیرند و اعتبارسنجی نمی‌کنند و promclient سقف body ندارد.
- استثنای صریح: endpoint فقط داخلی می‌تواند authentication جدا نداشته باشد، اگر مرز شبکه‌اش اثبات شود.
- تست و مدرک: تست مقصد نامعتبر، پاسخ بزرگ، timeout و نبود داده خام در trace و query.
- اشتباه نیازمند اصلاح: اثبات‌نشده بودن منبع مقصدها و نبود سقف پاسخ در promclient.


## دسته SET

### LAW-ANTISPAM-SET-01 — تنظیمات نسخه، default و ارتقای امن دارد

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه در `reports/court-report.md`
- کلیدواژه: تنظیمات نسخه بکاپ | settings version backup capability | تنظیمات نسخه، default و ارتقای امن دارد
- دامنه: `Settings`، سند Mongo، snapshot، پروفایل setup و پنل تنظیمات.
- قانون ساده: هر فیلد تنظیمات default روشن، رفتار گروه قدیمی و مسیر ارتقا دارد. فیلد pointer برای «تنظیم‌نشده» فقط وقتی است که رفتار قدیمی باید حفظ شود. سند ناقص نباید بی‌صدا صفر شود.
- نحوه کار بخش‌ها با هم: افزودن فیلد در مدل، سند Mongo، mapping، snapshot، پروفایل، پنل و تست round-trip در یک چرخه انجام می‌شود، طبق `LAW-GEN-03`.
- جای زندگی: `shared/groupsettings`، `shared/mongostore` و `config/profiles/setup`.
- چرا و منبع: mapping دستی و پروفایل تکثیرشده همین حالا drift دارند و سند ناقص default سیستم نمی‌گیرد.
- استثنای صریح: قابلیت پیامددار جدید می‌تواند پیش‌فرض خاموش باشد؛ قابلیت حفاظتی قدیمی نباید با ارتقا بی‌صدا خاموش شود.
- تست و مدرک: تست round-trip همه فیلدها، تست سند قدیمی، تست نسخه آینده و تست پروفایل با فیلد جدید.
- اشتباه نیازمند اصلاح: backfill نسخه آینده، backfill بدون timeout و صفر شدن فیلدهای سند ناقص.

### LAW-ANTISPAM-SET-02 — catalog قفل و پروفایل یا اجرایی‌اند یا حذف می‌شوند

- وضعیت: draft — تاریخ: 2026-12-31 — حکم دادگاه در `reports/court-report.md`
- کلیدواژه: تنظیمات نسخه بکاپ | settings version backup capability | catalog قفل و پروفایل یا اجرایی‌اند یا حذف می‌شوند
- دامنه: `config/locks`، `config/profiles`، `config/schemas`، پنل، dispatcher و rule engine.
- قانون ساده: یک catalog قفل وجود دارد و همان را پنل و dispatcher و rule engine می‌خوانند یا از آن ساخته می‌شوند. پروفایل setup از مدل تنظیمات ساخته می‌شود، نه snapshot دستی تکثیرشده.
- نحوه کار بخش‌ها با هم: افزودن قفل در catalog، policy، پنل، detector و تست parity در یک چرخه می‌آید. schema همان چیزی را مدل می‌کند که runtime واقعاً می‌پذیرد.
- جای زندگی: `config/locks`، `config/profiles/setup`، `config/schemas` و `shared/groupsettings`.
- چرا و منبع: catalog فعلی data-only است، 55 قفل دارد و پروفایل‌ها فیلدهای جدید را ندارند.
- استثنای صریح: سند تاریخی می‌تواند بماند، ولی باید صریحاً غیراجرایی و خارج از مسیر ساخت باشد.
- تست و مدرک: تست parity قفل‌ها، تست کامل بودن پروفایل نسبت به `Settings` و تست رد کلید ناشناخته.
- اشتباه نیازمند اصلاح: stub بودن policy schema، loose بودن schema پروفایل و drift قفل و پروفایل.

### LAW-ANTISPAM-SET-03 — backup به گروه هدف بسته و قابل اعتماد است

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه در `reports/court-report.md`
- کلیدواژه: تنظیمات نسخه بکاپ | settings version backup capability | backup به گروه هدف بسته و قابل اعتماد است
- دامنه: backup و restore تنظیمات و پنل آن.
- قانون ساده: backup اندازه محدود، نسخه، گروه مبدأ و گروه هدف مشخص و امضا یا دست‌کم checksum همراه با چک گروه دارد. restore قبل از اعمال diff کامل و قابل فهم نشان می‌دهد و admins را بی‌صدا جابه‌جا نمی‌کند.
- نحوه کار بخش‌ها با هم: parse و validate اول انجام می‌شود، بعد preview، بعد اعمال با capability restore و audit.
- جای زندگی: `shared/groupsettings` در بخش backup و caller پنل در بخش C.
- چرا و منبع: checksum فعلی امضا نیست، اندازه ورودی محدود نیست و چک گروه در خود parse نیست.
- استثنای صریح: جابه‌جایی آگاهانه تنظیمات بین دو گروه می‌تواند مجاز باشد، ولی باید انتخاب صریح ادمین و audit داشته باشد.
- تست و مدرک: تست backup گروه دیگر، فایل بزرگ، فیلد ناشناخته، checksum دست‌کاری‌شده و diff قطعی.
- اشتباه نیازمند اصلاح: نبود سقف اندازه، نبود binding گروه و نامعین بودن ترتیب diff.

### LAW-ANTISPAM-SET-04 — capability نام‌دار و کمترین مجوز لازم

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه در `reports/court-report.md`
- کلیدواژه: تنظیمات نسخه بکاپ | settings version backup capability | capability نام‌دار و کمترین مجوز لازم
- دامنه: ادمین گروه، فدراسیون، super admin، root و پنل.
- قانون ساده: هر عملیات capability نام‌دار خودش را چک می‌کند. نگاشت حقوق تلگرام به مجوز داخلی نباید یک حق عمومی را بی‌صدا به چند مجوز حساس تبدیل کند، مگر قانونش صریح باشد.
- نحوه کار بخش‌ها با هم: snapshot ادمین و انقضا در چک نهایی دوباره دیده می‌شود و picker گروه جای چک را نمی‌گیرد.
- جای زندگی: `shared/groupsettings`، `group_admins` در Mongo و `federation_admins` در Postgres.
- چرا و منبع: `CanChangeInfo` چند مجوز حساس می‌دهد و snapshot ادمین می‌تواند کهنه یا خالی cache شود.
- استثنای صریح: creator گروه همه مجوزهای همان گروه را دارد؛ root سراسری باید جدا و auditشده باشد.
- تست و مدرک: تست هر capability، تست ادمین منقضی، تست snapshot کهنه و تست نگاشت حقوق تلگرام.
- اشتباه نیازمند اصلاح: پهنای مجوز `CanChangeInfo` و تثبیت admins خالی در cache هنگام خطای Mongo.


## دسته INFRA

### LAW-ANTISPAM-INFRA-01 — یک باینری، انتخاب سرویس با SERVICE، سیم‌کشی کامل در work.go

- وضعیت: draft — تاریخ: 2026-12-31 — حکم دادگاه در `reports/court-report.md`
- کلیدواژه: زیرساخت بیلد تحویل تست | infrastructure build deploy test ci | یک باینری، انتخاب سرویس با SERVICE، سیم‌کشی کامل در work.go
- دامنه: ریشه، هر 18 سرویس، docker و k8s؛ پنل و متن کاربر بسته نیست.
- متن ساده: همه سرویس‌ها در یک باینری یکپارچه از `work.go` اجرا می‌شوند و متغیر `SERVICE` تعیین می‌کند کدام یک بالا بیاید؛ خالی یعنی همه در یک پروسه و فقط برای dev. هر سرویس تازه باید همان چرخه در map سیم‌کشی `work.go`، در `go.work` و در فهرست تحویل (compose و در صورت تصمیم مالک k8s) بنشیند.
- نحوه کار بخش‌ها با هم: `work.go` قبل از شروع هر سرویس migration، tracing و اتصال NATS/Redis/Postgres/Mongo را fail-fast انجام می‌دهد و سرور `/metrics` و `/healthz` و `/readyz` را روی 9090 بالا می‌آورد؛ هر کانتینر compose و هر Deployment همان image را با `SERVICE` متفاوت اجرا می‌کند.
- جای زندگی: `work.go`، `go.work`، `docker-compose.yml`، `k8s/base/deployments.yaml`، `Dockerfile`.
- چرا/منبع: کد واقعی `work.go` و سابقه سرویسی که ساخته شده بود ولی در map نبود و هرگز اجرا نشد (کامنت `work_service_map_test.go`). ارجاع: LAW-GEN-03 و LAW-GEN-11.
- استثنا: باینری‌های کمکی `agentctl` و `simulate` در `services/userbot-pool/cmd/` جزو map نیستند و با `docker exec` اجرا می‌شوند.
- تست/مدرک: `work_service_map_test.go` در ریشه (کلیدهای map در برابر دایرکتوری‌های `services/*/cmd`)؛ اجرای آن در این محیط ممکن نشد چون Go نصب نیست.
- اشتباه نیازمند اصلاح: `learning-worker` در `SERVICES` Makefile نیست و در k8s Deployment ندارد (E-01 و D-09)؛ نگهبان فعلی فقط map را چک می‌کند، نه Makefile و compose و k8s را.

### LAW-ANTISPAM-INFRA-02 — workspace چندماژولی و تست ماژول‌به‌ماژول با race

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه در `reports/court-report.md`
- کلیدواژه: زیرساخت بیلد تحویل تست | infrastructure build deploy test ci | workspace چندماژولی و تست ماژول‌به‌ماژول با race
- دامنه: ریشه، `shared/`، `db/`، هر 18 سرویس، `tests/`، CI.
- متن ساده: هر سرویس و `shared` و `db` و `tests` ماژول Go مستقل با `go.mod` خودش است و `go.work` آن‌ها را به هم وصل می‌کند. تست و vet و build باید ماژول‌به‌ماژول اجرا شود؛ `go test ./...` از ریشه به‌تنهایی مدرک تست نیست.
- نحوه کار بخش‌ها با هم: `make test` روی ریشه و shared و db و `services/*` و tests حلقه می‌زند و هر ماژول را با `-race -timeout 120s` تست می‌کند؛ CI همان `make test` و `make build` و `make vet` را اجرا می‌کند.
- جای زندگی: `go.work`، `go.mod` ریشه و هر ماژول، `Makefile`، `.github/workflows/ci.yml`.
- چرا/منبع: کامنت صریح هدف `test` در Makefile و ساختار واقعی 22 ماژول. ارجاع: LAW-GEN-11.
- استثنا: ندارد.
- تست/مدرک: خروجی `make test` در CI؛ در این برگه اجرا نشد (Go در محیط نیست).
- اشتباه نیازمند اصلاح: `go.mod` ریشه 7 سرویس importشده در `work.go` را require نمی‌کند و بیلد بیرون از workspace کامل نیست (E-06)؛ `make build` و `vet` و `lint` به‌خاطر نبودن `learning-worker` در فهرست Makefile ناقص‌اند (E-01).

### LAW-ANTISPAM-INFRA-03 — secret فقط از محیط بیرونی، هرگز در مخزن و image و manifest

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه در `reports/court-report.md`
- کلیدواژه: زیرساخت بیلد تحویل تست | infrastructure build deploy test ci | secret فقط از محیط بیرونی، هرگز در مخزن و image و manifest
- دامنه: `.env.example`، compose، k8s، اسکریپت تحویل، CI؛ متن و پنل بسته نیست مگر از راه همین env.
- متن ساده: مقدار واقعی هیچ token و رمز و کلیدی در مخزن، manifest، image و گزارش نمی‌آید. در compose از فایل `.env` روی همان ماشین و در k8s از Secret بیرونی `tg-moderation-runtime` با `secretKeyRef` خوانده می‌شود. `.env.example` فقط نام کلید و جای‌نگهدار دارد.
- نحوه کار بخش‌ها با هم: `.gitignore` فایل‌های `.env*` به‌جز نمونه و کلیدها و sessionها را بیرون نگه می‌دارد؛ `scripts/check-k8s-secrets.sh` در CI نبودن placeholder و شیء Secret و بودن ارجاع کلیدها را چک می‌کند؛ `scripts/deploy-sync.sh` هنگام فرستادن کد به سرور env را در هر دو طرف exclude و بعد از sync سالم بودنش را چک می‌کند.
- جای زندگی: `.gitignore`، `.env.example` (43 کلید)، `docker-compose.yml`، `k8s/base/deployments.yaml`، `scripts/check-k8s-secrets.sh`، `scripts/deploy-sync.sh`.
- چرا/منبع: کد و اسکریپت واقعی و حادثه ثبت‌شده در کامنت `deploy-sync.sh` (overwrite شدن env سرور). ارجاع: LAW-GEN-12.
- استثنا: ندارد؛ مقدار پیش‌فرض ضعیف داخل compose برای رمز دیتابیس و grafana استثنا محسوب نمی‌شود و اشتباه است.
- تست/مدرک: `make check-k8s-secrets` و تست خودش `scripts/test-check-k8s-secrets.sh` در CI.
- اشتباه نیازمند اصلاح: پیش‌فرض ضعیف رمز در `docker-compose.yml`، رمز نوشته‌شده در `docker-compose.local-test.yml`، رسیدن همه `.env` به همه کانتینرهای برنامه از راه `env_file` مشترک، و نبودن `.dockerignore` (E-03 و E-04 و E-05).

### LAW-ANTISPAM-INFRA-04 — پورت عمومی فقط edge؛ بقیه loopback یا داخل شبکه

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه در `reports/court-report.md`
- کلیدواژه: زیرساخت بیلد تحویل تست | infrastructure build deploy test ci | پورت عمومی فقط edge؛ بقیه loopback یا داخل شبکه
- دامنه: compose، Caddy، k8s Ingress؛ منطق سرویس‌ها بسته نیست.
- متن ساده: تنها ورودی عمومی اینترنت Caddy روی 80 و 443 است و فقط مسیرهای webhook و health را به gateway می‌فرستد. پورت دیتابیس‌ها، NATS، Redis، Prometheus، Grafana و Jaeger روی میزبان فقط loopback است و سرویس‌های داخلی مثل nsfw-model اصلا پورت منتشر نمی‌کنند.
- نحوه کار بخش‌ها با هم: `infra/Caddyfile` مسیرها را محدود می‌کند و بقیه را 404 می‌دهد؛ فایل پایه compose پورت‌ها را روی `127.0.0.1` می‌بندد و `docker-compose.production.yml` همان را با `!override` تضمین می‌کند؛ سرور متریک و pprof روی 9090 داخل شبکه می‌ماند و عمومی نمی‌شود.
- جای زندگی: `infra/Caddyfile`، `docker-compose.yml`، `docker-compose.production.yml`، `work.go` (سرور 9090).
- چرا/منبع: فایل‌های واقعی compose و Caddyfile. ارجاع: LAW-GEN-12.
- استثنا: سایت CDN پروژه baseProg در همان Caddyfile؛ تصمیم مالک لازم است که بماند یا جدا شود (O-04).
- تست/مدرک: بررسی دستی فایل‌ها در این برگه؛ تست خودکار برای پورت‌ها و مسیرهای Caddy نیست.
- اشتباه نیازمند اصلاح: دستور ترکیب فایل production با فایل پایه مستند نشده است؛ pprof بدون احراز هویت روی همان پورت متریک روشن است و امنیتش فقط به منتشر نشدن پورت وابسته است.

### LAW-ANTISPAM-INFRA-05 — سقف منابع و restart برای هر کانتینر؛ یک کانتینر فراری میزبان را نمی‌خواباند

- وضعیت: draft — تاریخ: 2026-12-31 — حکم دادگاه در `reports/court-report.md`
- کلیدواژه: زیرساخت بیلد تحویل تست | infrastructure build deploy test ci | سقف منابع و restart برای هر کانتینر؛ یک کانتینر فراری میزبان را نمی‌خواباند
- دامنه: compose و k8s؛ کد سرویس بسته نیست.
- متن ساده: هر کانتینر برنامه سقف CPU و حافظه و `restart: unless-stopped` دارد و وابستگی به زیرساخت با شرط healthy است. در k8s هر Deployment request و limit و برای سرویس‌های حساس PDB و HPA دارد.
- نحوه کار بخش‌ها با هم: anchor مشترک compose سقف پیش‌فرض 0.5 CPU و 200M می‌دهد و سرویس‌های سنگین‌تر سقف جدا دارند؛ k8s برای gateway و events-manager و action-worker PDB و برای gateway و action-worker HPA مبتنی بر CPU دارد و message-analyzer با KEDA و lag جت‌استریم scale می‌شود.
- جای زندگی: `docker-compose.yml`، `k8s/base/deployments.yaml`.
- چرا/منبع: کامنت حادثه واقعی در compose (تمام شدن RAM و swap میزبان) و manifest واقعی. ارجاع: LAW-GEN-11.
- استثنا: ندارد.
- تست/مدرک: خواندن فایل‌ها؛ تست بار قابل تکرار در مخزن نیست.
- اشتباه نیازمند اصلاح: در k8s سه Deployment سقف منابع ندارند، بیشتر Deploymentها probe و securityContext ندارند و ConfigMap حجم profanity تعریف نشده است (E-08).

### LAW-ANTISPAM-INFRA-06 — image یکسان و حداقلی؛ داده لازم کنار باینری

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه در `reports/court-report.md`
- کلیدواژه: زیرساخت بیلد تحویل تست | infrastructure build deploy test ci | image یکسان و حداقلی؛ داده لازم کنار باینری
- دامنه: Dockerfileها، compose، k8s.
- متن ساده: image تولید از `Dockerfile` اصلی ساخته می‌شود: runtime حداقلی scratch با باینری یکپارچه و باینری‌های کمکی و `db/migrations` و `config/` کنار آن، چون هر سرویس هنگام بالا آمدن migration اجرا می‌کند و command-handler config فرمان و قفل را از دیسک می‌خواند.
- نحوه کار بخش‌ها با هم: compose برای همه کانتینرهای برنامه همین image را build می‌کند؛ k8s همان image را با `SERVICE` متفاوت اجرا می‌کند؛ `locale-service` در compose استثنائا `config/` را زنده mount می‌کند تا تغییر متن بدون rebuild پخش شود.
- جای زندگی: `Dockerfile`، `Dockerfile.svc`، `docker-compose.yml`.
- چرا/منبع: کامنت‌های Dockerfile درباره migration و config و حادثه OOM هنگام build. ارجاع: LAW-GEN-04.
- استثنا: `Dockerfile.svc` برای باینری تکی سرویس؛ تا وقتی migration و config ندارد مسیر تولید محسوب نمی‌شود.
- تست/مدرک: بیلد image در CI نیست؛ مدرک فعلی فقط خواندن فایل است.
- اشتباه نیازمند اصلاح: اختلاف نسخه Go بین دو Dockerfile (1.26 در برابر 1.25)، نبودن `.dockerignore`، نبودن کاربر non-root و healthcheck در image، و تگ `latest` برای `telegram-bot-api` در compose (E-03 و E-07).

### LAW-ANTISPAM-INFRA-07 — observability هر سرویس: متریک، سلامت، هشدار، داشبورد

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه در `reports/court-report.md`
- کلیدواژه: زیرساخت بیلد تحویل تست | infrastructure build deploy test ci | observability هر سرویس: متریک، سلامت، هشدار، داشبورد
- دامنه: `work.go`، prometheus، grafana، jaeger، alerts؛ متن کاربر بسته نیست.
- متن ساده: هر پروسه سرویس روی 9090 متریک Prometheus و `/healthz` و `/readyz` می‌دهد، tracing با OpenTelemetry به Jaeger می‌رود و لاگ ساخت‌یافته است. Prometheus سرویس‌ها را scrape می‌کند و هشدارها و داشبورد grafana روی همان متریک‌ها سوارند.
- نحوه کار بخش‌ها با هم: `work.go` سرور متریک را بالا می‌آورد؛ `infra/prometheus/prometheus.yml` هدف‌ها را فهرست می‌کند؛ `infra/prometheus/alerts.yaml` روی متریک gateway و NATS و action-worker و scheduler و analyzer هشدار می‌دهد؛ `infra/grafana/dashboard.json` همان‌ها را نشان می‌دهد.
- جای زندگی: `work.go`، `infra/prometheus/`، `infra/grafana/dashboard.json`، `docker-compose.yml`.
- چرا/منبع: فایل‌های واقعی infra. ارجاع: LAW-GEN-11.
- استثنا: ندارد.
- تست/مدرک: خواندن فایل‌ها؛ هیچ تستی درستی ارجاع هشدار و داشبورد به job و متریک واقعی را چک نمی‌کند.
- اشتباه نیازمند اصلاح: فقط 9 سرویس از 18 سرویس scrape می‌شوند؛ دو هشدار به job ناموجود اشاره می‌کنند؛ datasource grafana در infra تعریف نشده است (E-09).

### LAW-ANTISPAM-INFRA-08 — تست واحد بدون سرویس، تست یکپارچه با skip صریح، و سبزی CI به معنای اجرای یکپارچه نیست

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه در `reports/court-report.md`
- کلیدواژه: زیرساخت بیلد تحویل تست | infrastructure build deploy test ci | تست واحد بدون سرویس، تست یکپارچه با skip صریح، و سبزی CI به معنای اجرای یکپارچه نیست
- دامنه: `tests/`، تست‌های درون‌پکیجی، Makefile، CI.
- متن ساده: تست واحد باید بدون NATS و Redis و Postgres و Mongo و تلگرام اجرا شود. تست یکپارچه اگر زیرساخت نیست با `t.Skip` صریح کنار می‌رود و هرگز بی‌صدا سبز نمی‌شود؛ گزارش تست باید بگوید چند تست واقعا اجرا و چند تا skip شده‌اند.
- نحوه کار بخش‌ها با هم: `make test` همه ماژول‌ها را با race اجرا می‌کند و تست‌های یکپارچه داخل همان اجرا در نبود زیرساخت skip می‌شوند؛ `make test-integration` مسیر اجرای واقعی آن‌ها با زیرساخت بالاست؛ CI فقط مسیر اول را دارد.
- جای زندگی: `tests/unit/`، `tests/integration/`، `Makefile`، `.github/workflows/ci.yml`.
- چرا/منبع: الگوی واقعی `t.Skipf` در هر 30 فایل یکپارچه و نبودن سرویس در CI. ارجاع: LAW-GEN-11.
- استثنا: ندارد.
- تست/مدرک: شمارش این برگه: 299 فایل تست و 1490 تابع؛ 45 فایل دارای `t.Skip` که 30 تای آن یکپارچه‌اند.
- اشتباه نیازمند اصلاح: CI سبز می‌شود بدون اجرای 63 تابع یکپارچه و این در گزارش CI دیده نمی‌شود؛ 6 سرویس و 8 پکیج shared تست درون‌پکیجی ندارند؛ پوشش فقط روی `tests/unit` سنجیده می‌شود (E-02 و E-10). اصلاح چرخه اصلاح 2026-12-31: فیک و شبیه‌ساز تلگرام با تمام قابلیت‌ها و چند نقش قانون جدا دارد (LAW-ANTISPAM-INFRA-11) و مسدود را اجرا جا زدن ممنوع است.

### LAW-ANTISPAM-INFRA-09 — منبع واحد متن و فرمان در config و mirror مکانیکی با نگهبان تست

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه در `reports/court-report.md`
- کلیدواژه: زیرساخت بیلد تحویل تست | infrastructure build deploy test ci | منبع واحد متن و فرمان در config و mirror مکانیکی با نگهبان تست
- دامنه: `config/locale`، `shared/locale`، `shared/commands`، `shared/enumwords`، اسکریپت sync، تست ریشه.
- متن ساده: متن‌ها و کلمه‌های فرمان و enumها و emoji فقط در `config/locale/*.yaml` دستی ویرایش می‌شوند. نسخه‌های JSON داخل `shared/` فقط mirror مکانیکی برای `//go:embed` هستند و دستی ویرایش نمی‌شوند؛ بعد از هر ویرایش `scripts/sync-embedded-locale.sh` اجرا می‌شود.
- نحوه کار بخش‌ها با هم: `locale-service` تنها خواننده دیسک است و کاتالوگ را از راه NATS KV به بقیه سرویس‌ها می‌رساند؛ بقیه از baseline embedded شروع می‌کنند و با watch به‌روز می‌شوند.
- جای زندگی: `config/locale/`، `scripts/sync-embedded-locale.sh`، `settings_sync_test.go`، `localeargs_test.go`.
- چرا/منبع: اسکریپت و تست نگهبان واقعی و سابقه drift ثبت‌شده در کامنت تست. ارجاع: LAW-GEN-03 و LAW-GEN-04.
- استثنا: override زنده هر گروه و زبان تازه در `config/locale/extra/` طبق README.
- تست/مدرک: 5 تست هم‌گامی در `settings_sync_test.go` و تست تطابق آرگومان متن در `localeargs_test.go`.
- اشتباه نیازمند اصلاح: سندهای `docs/commands/` و `docs/text-audit-2026-08-27.md` هنوز به مسیر بازنشسته `settings/*.json` اشاره می‌کنند (D-12).

### LAW-ANTISPAM-INFRA-10 — تحویل به سرور فقط از مسیر امن و با پشتیبان env

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه در `reports/court-report.md`
- کلیدواژه: زیرساخت بیلد تحویل تست | infrastructure build deploy test ci | تحویل به سرور فقط از مسیر امن و با پشتیبان env
- دامنه: `scripts/deploy-sync.sh`، compose روی سرور، env سرور.
- متن ساده: فرستادن کد به سرور تولید فقط با `scripts/deploy-sync.sh` است؛ کپی دستی و tar دستی ممنوع است. اسکریپت env و secret را در مبدأ و مقصد کنار می‌گذارد، قبل از sync از env سرور پشتیبان زمان‌دار می‌گیرد و بعد از آن سالم بودن کلیدهای الزامی را چک می‌کند و در صورت خرابی با خطا می‌ایستد.
- نحوه کار بخش‌ها با هم: بعد از sync، build و بالا آوردن کانتینرها روی سرور با compose انجام می‌شود و سلامت با `/readyz` چک می‌شود؛ این برگه هیچ‌کدام را اجرا نکرده است.
- جای زندگی: `scripts/deploy-sync.sh`، `docker-compose.yml`، `docker-compose.production.yml`.
- چرا/منبع: کامنت حادثه واقعی در خود اسکریپت. ارجاع: LAW-GEN-12 و LAW-GEN-14.
- استثنا: ندارد؛ هر مسیر تازه تحویل اول وارد قانون می‌شود (LAW-GEN-01).
- تست/مدرک: خواندن اسکریپت؛ تست خودکار برای deploy-sync نیست و اجرایش تصمیم مالک می‌خواهد.
- اشتباه نیازمند اصلاح: پیش‌فرض‌های اسکریپت به چیدمان ماشین مالک گره خورده‌اند و در مخزن مستند نشده‌اند؛ فایل‌های log commit‌شده و نبودن `.dockerignore` یعنی sync و build هر دو مواد زائد حمل می‌کنند (E-03 و E-11).

### LAW-ANTISPAM-INFRA-11 — فیک و شبیه‌ساز تلگرام با تمام قابلیت‌ها و چند نقش برای هر سناریو

- وضعیت: approved — تاریخ: 2026-12-31 — حکم دادگاه چرخه اصلاح 2026-12-31 در `reports/court-report.md` (بخش چرخه اصلاح)
- کلیدواژه: فیک شبیه‌ساز تلگرام قابلیت چند نقش سناریو checkpoint مسدود | fake telegram simulator capability multi role scenario checkpoint blocked | فیک و شبیه‌ساز تلگرام با تمام قابلیت‌ها و چند نقش
- دامنه: `tests/simulator/` و فیک پروتکل فقط در `tests/` و هر خانواده قابلیت و هر تولیدکننده تنبیهی جدول پوشش. بخش بسته‌نشده: خانواده‌ای که با فیک پروتکل و سرویس واقعی محلی اجرا نمی‌شود مسدود با دلیل صریح می‌ماند و اجرا جا زده نمی‌شود.
- متن ساده: هر خانواده قابلیت یا در شبیه‌ساز با حالت عادی و لبه‌ای و سوءاستفاده و چند نقش برای هر سناریو (مشتری و ادمین گروه، کاربر مصون، اسپمر، تازه‌وارد، superadmin، مدیر فدراسیون و نقش‌های بازبینی متخصص قابلیت و تستر و متخصص تلگرام و هکر تدافعی) و checkpoint مصونیت و محدوده و منشأ و audit و اطلاع و outcome اجرا می‌شود، یا مسدود با دلیل صریح می‌ماند. بازبینی سناریو مستقل از سازنده سناریو است و dissent آن ثبت می‌شود؛ آینه اجراکننده و fake قرارداد پیشنهادی مدرک کد واقعی یا قرارداد مصوب نیست و باید صریح برچسب بخورد.
- کار بخش‌ها با هم: شبیه‌ساز ماندگار در `tests/simulator/` بعد از هر بسته اجرایی دوباره اجرا می‌شود، جدول پوشش تولیدکننده‌ها و اجراکننده‌های مستقیم دوباره ساخته می‌شود و سناریوی ناموفق امروز (حذف بی‌خبر، بن بدون کانال لاگ، audit بدون actor و اقدام مستقیم به اجراکننده علیه VIP) معیار قبولی اصلاح است.
- جای زندگی: `tests/simulator/` و گزارش بازرس هر بسته؛ بدون کد محصول و بدون داده واقعی و شناسه‌های ساختگی.
- چرا/منبع: دستور صریح مالک که فیک و شبیه‌ساز تلگرام با تمام قابلیت‌ها و چند نقش برای هر سناریو بالا بیاید؛ حکم دادگاه چرخه اصلاح دسته 10 (رای 22 به 1 با 1 ممتنع) و بسته 12.
- استثنای صریح: خانواده مسدود با دلیل صریح استثنای پوشش است، ولی ادعای پوشش کامل و شمردن مسدود به‌عنوان اجرا و چهار گذر هماهنگ‌کننده به‌عنوان بازبینی مستقل ممنوع است.
- تست/مدرک: اجرای شبیه‌ساز با شمارش اجرا و مسدود و checkpoint هر سناریو و بازبینی مستقل و dissent آن در گزارش بازرس می‌آید؛ وضعیت امروز 32 خانواده و 13 اجرا و 19 مسدود است و بازبینی مستقل سناریو انجام نشده است.
- اشتباه نیازمند اصلاح: امروز 19 خانواده مسدود است، آینه اجراکننده کد خود action-worker را اثبات نمی‌کند و بازبینی مستقل انجام نشده است؛ گسترش و تعیین تکلیف یک‌به‌یک در بسته 12 حکم چرخه اصلاح است.
