# Setup in one place approved (SETUP-PARITY)

- **Date:** 2026-12-28 (user; recorded by item #268)

The user approved [SETUP-PARITY.md](../SETUP-PARITY.md) (loop item #247): every add-on is set up on one page,
the same on the web and the phone, and the web no longer sends anyone to the phone for a secret or a sign-in.
The approval took in these answers:

- **Q1: (b).** The web and the phone seal an add-on's secrets to the computer's own key, pinned by jarvisd on
  first sight and shown as a four-word fingerprint. Secrets never sit in jarvisd's storage, logs or backups, and
  K2 still never reaches the server. This replaces "secrets only on the phone" (STATUS.md's "Not ported, on
  purpose" no longer lists an add-on's sign-in).
- **Q2: yes.** An add-on's non-secret choices are readable by jarvisd, so both surfaces show them and pickers of
  the real options.
- **Q3: Accounts stays an active page** (#256), with the same sign-in as the add-on's page.
- **Shared sign-ins: credentials once** (#255). Google and Microsoft stay shared sign-ins; where a person must
  sign in twice, the page says why.
- **First run stays on the web** (#252). The phone does no first run.
- **Spotify: (b), then option 2** (#263). Approved as (b), "signs in on its add-on's page only, no Accounts
  entry", then tightened by the user to option 2: Spotify's tokens are sealed to each computer, its client ID is
  the add-on's own `SPOTIFY_CLIENT_ID`, and the household client ID and home account are gone. Supersedes the
  Spotify section of [the shared sign-in decision](2026-12-24-shared-sign-in.md).

Why: the user's complaint was setup split across the web and the phone; one sealed path removes the phone
dependency without giving jarvisd the secrets. The build items and their state are at the end of SETUP-PARITY.md;
the page's own details are in [the add-on Secrets page decision](2026-12-28-addon-secrets-page.md).
