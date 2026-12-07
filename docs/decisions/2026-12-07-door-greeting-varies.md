# The door greeting varies, like the wake response

- **Date:** 2026-12-07, decided by the user.

The doorbell's greeting for a recognised member or guest is generated each time, the way the wake
response is (a short model reply with the person's name, the time of day and whether they live
there), not a fixed "Hello [name]". "Hello, [name]." is the fallback when the model doesn't
answer in time. First build: the doorbell greeting and the `doorbell.face` signal; the indoor
announcement from [the earlier decision](2026-12-07-door-face-signal.md) (point 3) follows.
