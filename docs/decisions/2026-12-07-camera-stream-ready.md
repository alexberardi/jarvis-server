# A camera's stream can be kept ready, per camera

- **Date:** 2026-12-07, decided by the user after the first doorbell greeting took ~7 s.

Most of the delay from the camera's event to a greeting was opening the stream (~2.7 s: the node
gives the URL, then RTSP connects) and the decoder waiting for a keyframe (~2.7 s). A camera can
keep its stream connected (not decoded) so a porch session starts on it at once, from the latest
keyframe. It is a per-camera setting, **off by default**: the stream crosses the network all
day (a few Mbit/s, a concern for Wi-Fi cameras) and takes one of the camera's stream slots.
Nothing is decoded or kept while no event is open; video only passes through memory. This
supersedes "ask first: continuous watching without events" in
[porch-feed](../cc/porch-feed.md) only for the connection, not for watching.
