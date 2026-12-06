# Camera vendor code lives in packages, not in jarvisd

- **Date:** 2026-12-06, user ("I trust your judgment, you know the end goal here").

Supersedes camera-link D1 and D2 ([../cc/camera-link.md](../cc/camera-link.md)): vendor code is
no longer a Go adapter inside jarvisd. Every camera brand is a Pantry package. jarvisd only
implements what is the same for every camera (streams, talk-back over the ONVIF backchannel,
snapshots from the stream, reactions to camera events), so a third-party developer can support a
camera without a PR to jarvis-server: the user doesn't own every camera and can't review and test
one adapter per brand.

The SDK gets an `IJarvisCamera` interface (alongside `IJarvisDeviceProtocol`): capabilities,
streams, an optional snapshot, an optional timed chime mute, and `watch_events()` for doorbell
presses and detections. The Go agent runs the event watcher and forwards the events as `camera.*`
Signals; jarvisd reacts to the kinds, never to a vendor.

D1's reason for jarvisd ("a package would make the door depend on a node being up") is answered
by door-screener D2: the doorbell keeps its own chime and Jarvis only mutes it during a
screening, so with the camera's node down the bell rings as it always did. The setup guide
recommends installing camera packages on an always-on node (the agent on the server's machine).

The stream-URL password (the package hands jarvisd an `rtsp://user:pass@…` URL over the node's
plain-HTTP connection) is not a camera problem: node keys and sign-ins cross the LAN the same way.
Packages are told to use a view-only camera user; HTTPS between nodes and jarvisd on the LAN is a
separate project.
