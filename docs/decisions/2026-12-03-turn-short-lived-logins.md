# Clients get their own short-lived TURN login before they offer

- **Date:** 2026-12-03 (user)

The household's TURN setting gains a shared secret (`cameras.turn_secret`, write-only), the TURN
REST scheme that coturn (`use-auth-secret`), Cloudflare and Twilio support. With it set, jarvisd
mints a login per peer, `<expiry>:<who>` with the HMAC-SHA1 of that as its password, valid for 24
hours. The app and the browser fetch theirs from `GET /api/v0/households/{household_id}/cameras/ice-servers`
(household members; `Cache-Control: no-store`) before building their peer, and jarvisd mints its
own for its side. The saved username and password stay for TURN servers without a shared secret;
then that route hands them out as they are.

Why: W8 gave the TURN server to jarvisd's peer only, on the reasoning that a relay on one side is
enough. It isn't, away from home: the phone, given no ICE servers, offers only its private
addresses, jarvisd's TURN allocation grants permission to those, and the TURN server drops the
phone's packets, which come from its public address (RFC 8656 permissions). That was tested only on
loopback, where every address is the same. The client needs the TURN server (at least its STUN
side) before it offers, as non-trickle WHEP has no later moment short of an ICE restart; the
answer's `Link` headers come too late. The user chose per-peer logins over handing every
member's device the long-term password, and over an ICE restart driven by the `Link` headers.
