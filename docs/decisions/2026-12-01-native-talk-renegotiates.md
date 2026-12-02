# The app adds its talk channel only while Talk is held

- **Date:** 2026-12-01 (user)

The mobile app opens a camera's live view listen-only and adds its talk-back audio channel only
while the member holds Talk, renegotiating the WebRTC session on press and on release
(`PUT /api/v0/cameras/webrtc/{session}`, an SDP offer in and the answer out). The first answer
carries `Jarvis-Camera-Speaker: 1` when the camera has a speaker, so the app knows to show Talk
without offering to send.

Why: the first build (jarvis-node-mobile #181) put a sendrecv audio channel in the first offer, as
[camera-webrtc D2](../cc/camera-webrtc.md) said, and sent nothing until Talk was held by leaving
the sender without a track. A browser honours that, but react-native-webrtc's native stack opens
the phone's microphone and sends it for as long as an audio channel can send, track or not: the
camera's speaker heard the room while the member was only watching (found on the harness
emulator before any camera with a speaker was in use). With renegotiation the microphone is
closed unless Talk is held. The cost is a short pause (one request on the LAN) before the first
words of each press. The user chose this over muting the sender with the microphone left open
(the OS microphone indicator while watching, a permission prompt on opening a camera) and over a
second talk-only session.

This supersedes D2's "the talk-back audio track is in the first offer ... so no renegotiation" for
the app. The browser player keeps its sendrecv first offer: a browser captures nothing without
getUserMedia.
