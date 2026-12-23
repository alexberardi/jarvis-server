# Pair the phone with a desktop agent by QR, so the agent can edit every node's secrets

- **Date:** 2026-12-22 (user: part of the easy-setup feature, so a person can connect Gmail,
  Google Calendar or iCloud Calendar at the computer as well as on the phone). **Status: design,
  for the user's approval.** The build is filed separately after the user approves it.

**Why.** The computer's own page sets its own packages' secrets
([2026-12-22](2026-12-22-desktop-agent-local-secrets-and-k2-keychain.md)), but a household's
other nodes (the kitchen Pi, a second computer) keep their secrets behind their K2 keys, which
only phones hold. So setting up a calendar for the kitchen still needs the phone. This design
lets an admin's phone hand those keys to the admin's own computer once, sealed so only that
computer's agent can open them. From then on the agent's Secrets section can edit any of those
nodes' secrets through the same request/snapshot and `settings:secrets` push path the phone uses
([agent/DESIGN.md §16](../agent/DESIGN.md), [cc/05](../cc/05-nodes.md) §3.2). The browser and
jarvisd still never hold a key or a plaintext secret.

## The pairing, step by step

1. **The agent makes a key pair.** The first time its local settings page (`jarvis-agent setup`:
   loopback, per-launch URL token, same-origin writes) opens "Pair with your phone", the agent
   makes an X25519 key pair for **this node id** and keeps the private key in the OS keychain
   (`internal/agent/keychain`, the same service as K2: item `jarvis-agent-pair`, account
   `pair-<hash of the config dir>`, holding the node id it belongs to). Where there is no keychain
   it stays in a 0600 file with a warning, as K2 does.
2. **The page shows a QR**, with a countdown, and makes a new one after it expires (10 minutes)
   or after one use. Its only secret is `auth`, which lives as long as the QR:

   ```json
   {"v": 1, "mode": "agent-pair", "cc_url": "https://…", "household_id": "…",
    "node_id": "<the agent's node id>", "pk": "<X25519 public key, base64url>",
    "pair": "<128-bit random pairing id, base64url>",
    "auth": "<256-bit random, base64url>", "exp": 1766400000}
   ```

   `mode` keeps it apart from the app's existing K2 export QR (`{v, mode: "plain", node_id, kid,
   k2, cc_url}`, cc/05 §3.1), which the app's "Import key" must refuse to treat as this, and the
   reverse. The agent tells jarvisd about the attempt (`node_id`, `pair`, `exp`, node auth) so
   jarvisd can match the phone's upload to it; it does **not** send the public key or `auth`,
   which reach the phone only through the camera. `auth` is what proves a delivery came from
   whoever scanned this QR: the public key is on screen and HPKE base mode (the only mode Go's
   `crypto/hpke` offers) says nothing about who sealed, so without `auth` jarvisd plus anyone
   who saw `pk` could seal keys of their own (Threat model).
3. **The phone scans it** (any household admin's phone, "Pair a computer" in the household
   screen). It refuses an expired QR, another server (`cc_url`) or another household. It asks
   jarvisd who `node_id` is and shows: "Give *Alex's MacBook* (owner Alex) the keys to edit
   these nodes' settings: Kitchen, Office, …", listing the household's nodes it holds a K2 for
   (not the agent itself: the agent has its own K2). The admin confirms.
4. **The phone seals the keys to the agent** and uploads them. Plaintext:

   ```json
   {"v": 1, "pair": "…", "auth": "<from the QR>", "agent_node_id": "…", "household_id": "…",
    "issued_at": 1766399500, "delivery_key": "<256-bit random, base64url>",
    "keys": [{"node_id": "…", "kid": "…", "k2": "<base64url>"}]}
   ```

   `delivery_key` is new, made by the phone for this pairing: it authenticates every later
   delivery (Nodes added later), since `pair` is not secret (jarvisd holds it) and `auth` dies
   with the QR.

   Sealed with **HPKE** (RFC 9180) base mode, DHKEM(X25519, HKDF-SHA256), HKDF-SHA256,
   AES-256-GCM, to the `pk` from the QR; `info` = `jarvis-agent-pair v1`, AAD =
   `{agent_node_id}:{pair}`. Go has it in the standard library (`crypto/hpke`); the app's library
   is the build's choice, pinned by a golden vector both sides test, as `testdata/k2_golden.json`
   pins K2 sealing. K2 itself stays AES-256-GCM as today; HPKE is only for this one hop, because
   K2 is a shared key and there is no shared key yet between phone and agent.
   `POST /api/v0/nodes/{agent}/pairing` (admin's JWT) carries `{pair, enc, ciphertext,
   nodes: [{node_id, kid}]}`: the node ids and kids are in clear on purpose (they are not
   secret), so jarvisd can check them and keep the pairing's metadata.
5. **jarvisd relays ciphertext only.** It checks: the caller is an admin of the household; the
   agent's **owner** is an admin of the same household (below); `pair` matches a live attempt
   from that agent; every listed node is in the household. It stores the blob (no key, no way to
   open it) and nudges `jarvis/nodes/{agent}/pairing` with a request id. The agent fetches it
   over its authenticated channel (`GET …/pairing/{rid}`, node auth, single use, only for that
   agent), opens it and checks it against **its own record of the QR it is showing**: `pair` is
   that QR's, the QR has not expired (the agent's own `exp` for it; `exp` is not in the
   plaintext) and has not been used, and `auth` equals that QR's (constant-time compare); and
   `agent_node_id` is its own. It refuses a delivery that fails any of these, without storing
   anything, and the QR stays live for the real phone. Then it marks the QR used, stores the keys
   and `delivery_key` and acks (`POST …/pairing/{rid}/ack`). The page shows "Paired by *Alex's
   phone*: Kitchen, Office" (the node list it received), so the person at the computer sees
   which pairing it accepted. jarvisd deletes
   the blob on ack or after 10 minutes, whichever comes first, and keeps a **pairing record**:
   agent, household, the admin who paired, when, and the `{node_id, kid}` list. The phone's call
   waits for the ack (as the K2 relay does) and shows "Paired".
6. **The keys at rest.** The agent keeps the received keys in one keychain item
   (`jarvis-agent-keyring`, account `keyring-<hash>`), JSON tagged with its node id and household,
   with the used `pair`, `delivery_key` and the delivery ids it has accepted; same lifecycle as
   its own K2 (below). The phone keeps the agent's public key, `pair` and `delivery_key` in its
   own record of paired computers (in its secure storage, next to its K2 keys), for the later
   deliveries below.

## Editing another node's secrets from the computer

The Secrets section (item #12) gets a node picker: "This computer" plus each paired node. For
another node the agent **acts as a phone**: `POST /nodes/{id}/settings/requests`, polls the
result, opens the snapshot with that node's K2 (AAD `{node}:settings:snapshot`), and pushes
`settings:secrets` sealed with K2 (AAD `{node}:settings:secrets`) through `POST
/nodes/{id}/config/push`. The node sees exactly what a phone sends; nodes, their wire format
and K2 sealing don't change.

Only the caller's credential is new. Those routes take a user's JWT today; they also accept a
**paired agent's node credential** when jarvisd holds a pairing record covering that node and
both the pairing admin and the agent's owner are still admins of the node's household. jarvisd
checks that on every call, so revocation and role changes take effect at once, and logs
"<owner> via <agent> pushed secrets to <node>" at INFO. The requesting user is the agent's owner.
As on the computer's own page, the section edits non-personal secrets only (`scope: user` stays
with the phone, which knows who is asking).

## Who may pair

A household **admin**, on the phone, pairing a computer **whose owner is also an admin** of that
household (usually the same person). jarvisd enforces both, at pairing and on every relayed call,
not only the app. The second rule is the important one: whoever sits at a paired computer can
change every node's secrets, which is admin power, so a member's computer can't be given it,
even by an admin. An agent with no owner (admin-key nodes, pre-00180 nodes) can't be paired. One
pairing per agent, for the agent's own household.

## Revoking a paired computer

- **From the phone:** household screen, "Paired computers", Unpair.
- **From the web admin:** the household's Nodes page shows "Paired with N nodes" on a computer,
  with Unpair. This shows and deletes only metadata; it never touches a key (see below).
- **From the computer:** the page's "Forget the other nodes' keys".

Unpairing deletes jarvisd's pairing record and any undelivered blob, so the agent's next relayed
call is refused at once. jarvisd nudges `jarvis/nodes/{agent}/pairing/revoke`; the agent asks
jarvisd for its pairing (node auth) and, finding none, deletes the keyring item and the pairing
key pair. It also asks on every MQTT connect, so an offline agent wipes when it comes back. A
forged nudge does nothing: the agent wipes only on jarvisd's answer over its own channel.

A lost or stolen computer: unpairing stops it from reaching any node's settings through jarvisd,
which is the only way to them. The thief still has K2 bytes, which matter only together with
another way in (a member's account, or a compromised jarvisd). The unpair dialog says so and
links each node's **Reset encryption key** ([2026-12-06](2026-12-06-k2-reset.md)) for whoever
wants that too.

## Nodes added later, and keys that change

The phone that paired keeps the agent's public key. Whenever it makes or imports a K2 for a node
of that household (a new Pi, a new computer, a reset key), and on every app start, it compares
each paired agent's `{node_id, kid}` list (from jarvisd) with the keys it holds and sends what is
missing or stale as a new sealed delivery, through the same relay (step 4–5, with no QR
needed). A later delivery's plaintext is `{v, pair, agent_node_id, household_id, issued_at,
delivery, delivery_key, keys}`, where `delivery` is a new 128-bit random id, and its AAD is
`{agent_node_id}:{pair}:{delivery}`. jarvisd relays it when `pair` matches the agent's pairing
record. The agent accepts it only if: `pair` is the one its keyring was made by (a used `pair` is
accepted here and nowhere else; a first delivery for it is refused), `delivery_key` equals the
one in its keyring (constant-time compare), `agent_node_id` is its own, and `delivery` is not one
it has accepted before (it keeps the list in the keyring item). Otherwise it refuses and stores
nothing. A delivery only adds or replaces keys for nodes it lists; it never changes
`delivery_key`, which only a new pairing replaces. An admin's phone without that record
(another admin, a reinstalled phone) can't send keys silently: it is offered to re-pair from the
computer's page, which replaces the keyring. Until a node's key arrives, the agent's picker shows
it as "Open the Jarvis app on your phone to share this node's key".

**K2 reset** ([2026-12-06](2026-12-06-k2-reset.md)). After a node's reset is acked, jarvisd
drops that node from every pairing record and nudges those agents; they delete that node's
key (the key is dead: the node no longer has it). The next phone to open the node sets a new K2
as today; that phone, if it paired the agent, then sends the new key. Otherwise the picker shows
the node as waiting for the phone.

**The agent's own new node id or sign-out.** The pairing belongs to a node id. A new sign-in
(another node id), sign-out, the agent's K2 reset and `uninstall --purge` delete the keyring
item and the pairing key pair, with the agent's own K2 item, at the same points
([2026-12-22](2026-12-22-desktop-agent-local-secrets-and-k2-keychain.md)); the next person
never inherits the keys. jarvisd deletes the pairing record when it removes the node
(`removeNode`, which sign-out and re-enrolment already call). The phone drops its record when the
computer leaves the household's node list. Pairing again is one more scan.

**People.** When the pairing admin or the agent's owner leaves the household or stops being an
admin, jarvisd deletes the pairing (as Unpair). A node moved to another household or deleted is
dropped from every pairing record, and the agents delete its key.

## Threat model (next to [§16](../agent/DESIGN.md)'s)

- **A malicious or compromised jarvisd** sees the pairing metadata and ciphertext, never a key:
  the blob is sealed to a public key it never sees. It can't swap the key either: `pk` goes from
  the computer's screen to the phone's camera, a channel jarvisd isn't on. It can't forge a
  delivery on its own: a first delivery needs `auth` and a later one `delivery_key`, and it sees
  neither. It can lie about the computer's name on the confirm screen; that doesn't move the
  keys anywhere but the screen that was scanned. It can deny service (drop the blob, refuse
  calls), as today. This is stronger than the K2 relay itself, where jarvisd holds K2 in memory
  for one call.
- **A forged delivery** is the new risk: today a phone never accepts a K2 from jarvisd, but an
  agent that accepted keys of an attacker's would open snapshots jarvisd forges with them and seal
  the passwords the user types (the Gmail and iCloud passwords this feature is for) to keys the
  attacker holds. HPKE base mode doesn't say who sealed, and `pk` is on screen, so the agent
  trusts a delivery only by `auth` (first) or `delivery_key` (later), never by `pk` or `pair`.
- **A shoulder-surfed or photographed QR** is *not* harmless while it is live (at most 10
  minutes, until its first use): it holds `auth`. On its own it does nothing (only jarvisd
  relays, and an honest jarvisd takes a delivery only from an admin of the household). Together
  with a compromised jarvisd, it can race the real phone: the attacker's delivery arrives first,
  the agent accepts it, and the real phone gets "This QR was already used". The phone then says
  "Someone else used this QR. On the computer, choose Forget the other nodes' keys and pair
  again", and the computer's page has already shown which phone and nodes it paired with. After
  its 10 minutes or its first use the QR is worthless. Keys sealed to `pk` open only with the
  private key in that computer's keychain.
- **A phishing QR** (someone shows an admin a QR from their own computer): the confirm screen
  names the computer and its owner, and jarvisd refuses unless that owner is already an admin of
  the household, so it can only give admin power to an admin.
- **Replay:** the first delivery is bound to `pair` (single use, 10 minutes, the one the page is
  showing) and the agent's node id, so a replayed or redirected blob is refused, and another
  agent can't open it at all. A later delivery carries a `delivery` id the agent refuses to see
  twice, so jarvisd can't replay one to restore a key the phone has since replaced.
- **A stolen laptop or keychain:** the keychain holds the keys at rest, as for the agent's own K2;
  anyone who can read it (the logged-in user, malware running as them) has them. Unpair cuts the
  relay at once; resetting the nodes' keys (2026-12-06) makes the copies useless. Same exposure
  as a stolen admin phone today.
- **A removed or demoted member:** jarvisd checks both admins on every call and deletes the
  pairing when either stops being one; the agent wipes on its next check.
- **The browser:** the local page shows a QR built from a public key, `pair` and `auth`. No K2,
  private key or `delivery_key` goes to it, as before. `auth` is in the page for the QR's 10
  minutes, behind the loopback and per-launch-token fence of the 2026-12-22 decision; a browser
  extension that can read the page could use it only as the photographed QR above (it also needs
  a compromised jarvisd).

## How this keeps 2026-10-14 and 2026-11-01

K2 still goes nowhere near the web admin ([2026-10-14](2026-10-14-desktop-agent-node-settings-k2.md),
[2026-11-01](2026-11-01-node-settings-without-k2.md)): keys travel phone → agent sealed to the
agent's key, jarvisd and command-center relay ciphertext only, and they never see a plaintext
secret (snapshots and pushes are K2-sealed end to end, as from a phone). The web admin gains only
the pairing's metadata (which computer, which nodes, who paired, when) and Unpair, which deletes
an authorization, not a key. The computer's local page is not the web admin: it is loopback with
a per-launch token, as the 2026-12-22 decision already allows.

## The build (filed after approval)

Each part is a loop item, in this order; every app change is shown working on **Android and
iOS**:

1. jarvisd: pairing attempts, the relay (`/pairing`, nudge, single-use fetch, ack), the pairing
   record, paired-agent auth on the settings-request and config-push routes, deletion on unpair,
   K2 reset, node removal and member/role changes.
2. Agent: the pairing key pair and keyring in the keychain, the QR on the local page, opening
   deliveries, the Secrets section's node picker acting as a phone, wiping on the same events as
   K2.
3. Mobile app: scan and confirm, HPKE sealing (golden vector shared with the agent), Paired
   computers with Unpair, sending new and changed keys.
4. Web admin: "Paired with N nodes" and Unpair on the household's Nodes page.
