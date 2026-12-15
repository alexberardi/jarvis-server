# Jarvis's own browser: a pinned Chromium, a profile per member, admins may watch

- **Date:** 2026-12-14, the user's answers to G5 of [ALWAYS-ON.md](../autonomy/ALWAYS-ON.md), one
  question at a time. They build on Q5 of
  [2026-12-12-always-on-check-in.md](2026-12-12-always-on-check-in.md) ("build it, opt-in").

1. **Where Chromium comes from:** jarvisd downloads a pinned chrome-headless-shell (Chrome for
   Testing) when a household turns the browser on, and keeps it like an inference engine, so
   every install runs the same version. No container: a normal install still needs no Docker.
   *Correction (building slice 1):* Chrome for Testing now publishes linux-arm64 too, so a
   Raspberry Pi gets the same pinned build; `browser.chromium_path` names another Chromium when
   wanted (as `cameras.ffmpeg_path` does for ffmpeg).
2. **One profile per member.** A member's errands run in that member's own profile, so a sign-in
   is never used for another member's errand. Each profile is its own Chromium process, started
   when an errand needs it and stopped after about 10 idle minutes.
3. **Who can watch and take over:** the member whose errand it is, and household admins. The
   member sees a banner naming the admin while one is watching, and every admin view is written
   to the errand's activity log.
4. **CAPTCHAs and robot checks:** the errand pauses and pushes the member ("Jarvis needs a hand
   on example.com"); the member solves it in the live view and hands back, and the errand goes
   on. With no answer within an hour the errand stops and says why. No solving services.
5. **Downloads** are attached to the errand's result in the member's inbox (visible to whoever
   can see the errand, per 3), at most 25 MB each, and deleted with the inbox item or after 30
   days.
6. **Turning it on:** a household admin switches it on in Household → Features; then members'
   errands use it whenever their own computer's browser isn't available (the member's own
   browser stays first). Each member can switch it off for themselves. Turning it on starts the
   download; below 8 GB of RAM the switch warns first.

7. **Chromium's sandbox (Q7, asked while building slice 1):** where the kernel restricts the
   user namespaces the sandbox needs (Ubuntu 23.10 and later), `jarvisd doctor --fix`, which the
   installers run as root, adds an AppArmor profile like Google Chrome's that allows them for
   exactly the chrome-headless-shell under jarvisd's data directory. Where the sandbox still
   can't run (containers), the browser doesn't start and says why; a superuser can allow it
   without the sandbox install-wide (`browser.allow_no_sandbox`, with a warning). Never
   `--no-sandbox` by default.

8. **Which downloads reach the inbox (Q8, asked while building slice 3):** common documents:
   PDF, CSV and plain text, Word/Excel/PowerPoint, OpenDocument, images and zip. Anything else
   (installers, scripts) is left out, and the result says so. A download is always served as a
   file to save, never opened in the page.

Unchanged from ALWAYS-ON.md G5: the model never sees a password (sign-in hand-off through the
live view); no password manager in v1; the browser is driven by the same element layer as the
extension, and its steps follow the existing browser rules (confirm by risk, Custom Rules,
auto-review).
