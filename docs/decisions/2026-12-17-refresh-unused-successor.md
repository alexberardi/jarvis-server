# A replayed refresh token whose successor was never used recovers the session

- **Date:** 2026-12-17 (user)

The phone app signed members out every few weeks for months. Each time, the server had rotated a
refresh token and the new one was never presented: the phone lost it (the reply arrived while the
app was being suspended, or the app fell back to an older stored copy) and later sent the old
token, which `POST /auth/refresh` refused as `reused_after_grace`. Prod's log has the pattern on
2026-10-27, 11-17 and 12-13, and staging's on 12-17.

Decision: after the grace window, a replayed rotated token whose single live successor has never
been used gets a new token, and the unused successor is revoked (`refresh_recovered` in the log).
Once the successor has been used, a replay is refused as before. Inside the grace window nothing
changes (the cached successor, or a 401 on a grace miss, because two concurrent requests could
each keep a different token). With `auth.token.revoke_family_on_reuse` on, nothing changes either.

Trade-off accepted: someone holding a stolen, already rotated token can use it only until the
device next refreshes, which is no worse than stealing the live token. The phone also stops
refreshing on every resume and stops adopting an older stored token over a newer one (mobile PR).
