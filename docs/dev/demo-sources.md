# Demo sources for staging

A staging Jarvis's check-in needs mail, events and a connector that keep changing through the
day. `scripts/demo-sources` runs throwaway ones with Docker, next to staging or on any machine the
nodes can reach:

| Service | What it is | Port |
| --- | --- | --- |
| mail | GreenMail test mail server: one mailbox, `demo@demo.test` | IMAPS 3993, SMTPS 465 |
| calendar | Radicale CalDAV server: user `demo`, calendar `Home` | 5232 |
| connector | `tools/demosources serve`: an MCP server with one read-only tool, `open_tasks` | 8790 |
| feeder | `tools/demosources feed`: a full mailbox and today's events at start, then 1–3 new items every 50 minutes | — |

The feeder's mail and events come from the check-in harness's pools
(`tools/pipeline/checkin/pools.json`): urgent mail, mail waiting for a reply, deadlines,
newsletters, promotions and the odd prompt-injection attempt, so interrupts, drafts, reminders
and the brief all have work to do.

## Run it

```bash
scripts/demo-sources up        # first run makes a random password and connector key (tools/demosources/.env)
scripts/demo-sources status    # what runs, and the settings to enter below
scripts/demo-sources logs -f feeder
scripts/demo-sources down [--purge]
```

Overrides go in `tools/demosources/.env`: `DEMO_BIND` (default every interface, so nodes can
reach the servers; `127.0.0.1` keeps them on this machine), `DEMO_IMAPS_PORT`,
`DEMO_CALDAV_PORT`, `DEMO_CONNECTOR_PORT`, `DEMO_EVERY` (`50m`), `DEMO_TZ`
(`America/New_York`). SMTPS stays on 465: the email package uses implicit TLS on 465 only.

## Point the demo member at them

`status` prints the exact values. In the apps, as the demo member:

1. **Email** (jarvis-cmd-email 1.5.1 or later): provider IMAP, the host, IMAP port 3993 with SSL,
   SMTP port 465, user `demo@demo.test` and the password.
2. **Calendar** (jarvis-cmd-calendar 0.3.0 or later): type iCloud, `CALENDAR_URL` set to
   `http://<host>:5232`, user `demo`, the password, default calendar `Home`.
3. **Connector**: add one at `http://127.0.0.1:8790` (jarvisd's own machine) with the key, then
   switch `open_tasks` into the check-in.
4. **Check-in** (phone: Household, Check-in): switch on Email, Calendar and Connectors.

Real accounts sit alongside: set them up on your own member as usual.

## Notes

- These are test servers with a known password and made-up mail only. Never point them at a real
  account or put real mail in them.
- GreenMail keeps mail in memory: restarting the `mail` container empties the mailbox, and the
  feeder's next start fills it again. The calendar keeps its events in a Docker volume until
  `down --purge`.
- The servers' TLS certificate is GreenMail's own self-signed one. The email package doesn't
  check certificates; the feeder skips the check for this server only.
