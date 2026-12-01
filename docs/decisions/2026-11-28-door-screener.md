# Front-door screener and street speed watch

- **Date:** 2026-11-28 and 2026-11-30 (user)

Jarvis screens the front door with a bought doorbell camera (a Reolink Video Doorbell PoE with
Chime V2 is the first unit) that is a transport in the existing live call loop, the same loop as the SIP
receptionist. It mutes the camera's own chime as a person approaches and restores it when they
leave, with a cap and the camera's timed mute as fail-safes. It greets members and admin-enrolled
guests, and classifies unknown visitors into categories whose actions an admin can edit. It asks
sellers to leave, and an emergency never rings the chime. The door conversation has a closed set
of door tokens and never reaches `control_device` or any other household tool. Unknown faces go
to "Faces you may know" and expire after a household setting. It ships off by default, behind
beta, and is rolled out Watch → Talk → Screen. The full answers (D1–D32) and the hardware research
are in [door-screener.md](../cc/door-screener.md).

The same camera also estimates the speed of passing cars, to build a traffic-calming case for the
town: the limit plus a margin triggers an opt-in alert and a clip, every other car is kept as numbers only, there is no
plate reading, and calibration is done by marking a snapshot. Answers D1–D12 are in
[street-speed.md](../cc/street-speed.md).

This brings camera streaming back into jarvisd, which the port deferred (D29 in
[07-smart-home.md](../cc/07-smart-home.md)).
