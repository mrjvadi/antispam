# Persian Text Engine

Normalize once.

ي/ى -> ی
ك -> ک

Arabic/Persian digits -> ASCII internally.

Zero-width characters باید طبق policy شناسایی و normalize شوند.

Test:
```text
میخوام
می‌خوام
ميخوام
مي‌خوام
سکوت ۳ ساعت @user
سکوت ٣ ساعت @user
سکوت 3 ساعت @user
۳‌ساعت
```

Parser نباید روی Unicode غیرعادی panic کند.
