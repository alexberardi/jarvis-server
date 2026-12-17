# install 00 — installers, service registration, upgrades (Phase 6)

> **Design doc, written before implementation (2026-10-07).** Most of it is now built: §8.1–§8.4 say
> what was actually built and win wherever they differ from §0–§7. The installers are
> `scripts/install.sh` and `scripts/install.ps1` (their headers list the flags); `jarvisd --help`
> lists the subcommands. Short "(built: …)" notes below mark design statements that are now done or
> were dropped.

Sources (read-only), in the legacy umbrella checkout (`<umbrella>/`):

- `<umbrella>/jarvis-installer` (the browser wizard that generates compose bundles)
- `<umbrella>/jarvis-admin/install.sh` and `install.ps1` (the admin binary's installers)
- `<umbrella>/jarvis` (the `./jarvis` dev/ops CLI, a 3564-line bash script)
- `<umbrella>/jarvis-node-setup/install.sh` (the Pi node's release-tarball installer)

Legacy paths are relative to `<umbrella>/`. Paths starting with `cmd/`, `internal/`, `docs/` or
`.github/` are in this repo.

Decisions being implemented: PLAN §3.4 (one file per OS; "install scripts: `install.sh` for
systemd/launchd, `install.ps1` for a Windows service or scheduled task"), PLAN Phase 6, D9 (admin absorbed,
the first-run wizard lives in the embedded SPA), LD3 (no automatic model download), LD5 (prod cutover goes
through the fresh-install path), STATUS install-UX finding 1 (`jarvisd doctor`; "the installers run it and
offer to apply the fix"), admin AQ2 (setup token), AQ3 (wizard), AQ5 (updates), AQ6 (Twilio).

**Fate vocabulary** as in `docs/admin/00-inventory.md`: **KEEP**, **CHANGE**, **CUT**, **NEW**.

User principles that shape every choice below: *download one file*; native Windows; self-hosted and
private (no cloud dependency by default); never restrict members on their own install.

---

## 0. Summary

Everything the legacy tooling does falls into four buckets, and three of them disappear:

| Legacy job | Where today | Under jarvisd |
|---|---|---|
| Generate a compose stack, pull images, start containers in tiers, register services, stamp `.env` files | jarvis-installer, `./jarvis init/start`, admin Fastify | **CUT.** One process, self-registering listeners, one SQLite file. |
| Generate ~13 secrets and fan them out to per-service `.env` files | `./jarvis` `_generate_tokens`, `secret-generator.ts` | **CUT from the installer.** jarvisd already makes the only one it needs (the RS256 key); the rest are closed-when-unset or move to settings (§3). |
| Install a binary, register an autostart, print a URL | admin `install.sh`/`install.ps1` | **CHANGE.** Kept as the thin outer shell, with checksum verification, a real service on every OS, an upgrade and rollback path, and an uninstall. |
| Health, doctor, port checks | `./jarvis status/health/doctor` | **CHANGE.** `jarvisd doctor` (exists) plus the admin Check step. |

**Recommendation in one paragraph.** The install scripts stay tiny (~150 lines each): detect OS/arch,
download the archive and `SHA256SUMS` from the GitHub release, verify, place the binary, and hand off to
**`jarvisd service install`** (built, §8.1), a subcommand that writes the systemd unit, the launchd plist or the
Windows SCM registration in Go, tested on all four CI runners. The scripts then run `jarvisd doctor`,
offer `jarvisd doctor --fix` for the firewall, and print the admin URL with the setup token (AQ2).
jarvisd itself generates every secret on first start; the installer writes **no secrets**. Service data
lives in a `jarvisd`-named directory that cannot collide with anything the legacy stack owns (§2.0).
Upgrades are the same script re-run (or `jarvisd upgrade`), with a DB snapshot, a kept previous binary
and a health-gated rollback. Questions are in §7 and [`QUESTIONS.md`](QUESTIONS.md).

---

## 1. What the legacy tooling does, and the fate of each piece

### 1.1 jarvis-installer (static React wizard on GitHub Pages)

Not a script: a browser SPA at `installer.jarvisautomation.io` that generates compose files client-side
(`jarvis-installer/README.md:3-16`, `public/CNAME`). Its `CLAUDE.md:40` mentions an `install.sh` that does
not exist in the repo (stale).

| Piece | Citation | Fate |
|---|---|---|
| Landing page: download buttons for the jarvis-admin binary per OS, and the `curl … jarvis-admin/main/install.sh \| sh` one-liner | `src/components/landing/LandingPage.tsx:3-8,74,92` | **CHANGE.** The page links `jarvis-server` release assets and the jarvisd one-liners (§2). No darwin-x64 button today; jarvisd ships darwin/arm64 only (`release.yml:64`), so Intel Macs stay unsupported. |
| Wizard: Modules → Configuration → Output | `src/App.tsx:20-24` | **CUT.** No modules to pick; every module is in the binary. |
| Secret generation (13 keys, `crypto.getRandomValues` → hex, 16 B for passwords, 32 B otherwise) | `src/lib/secret-generator.ts:5-56` | **CUT.** Postgres/Redis/MinIO/Grafana/MQTT passwords have no jarvisd equivalent; the rest are covered in §3. |
| Port table and in-browser conflict check (only among chosen ports, never the host) | `public/service-registry.json:9-648`, `src/lib/port-utils.ts:14-32` | **CUT.** jarvisd binds every listener before serving and fails cleanly on a clash (`internal/platform/module/runner.go:65-67,105-108`); doctor and the installer's preflight report it (§5.2). |
| GPU type, Whisper/TTS backend, release track, digest pinning | `ConfigurationStep.tsx:245-330`, `env-generator.ts:97-117` | **CUT.** GPU detection is automatic in the model manager (`docs/llm/06-model-manager-api.md`); the release track becomes the installer's `--channel` (§4.1). |
| Relay URL, default `https://relay.jarvisautomation.io` | `ConfigurationStep.tsx`, `env-generator.ts:99` (admin) | **CHANGE.** Becomes a setting with an explicit opt-in (IQ8). |
| Output: `jarvis.zip` with compose + plaintext `.env` + `init-db.sh` | `src/lib/zip-bundle.ts:13-26`, `env-generator.ts:19-23` | **CUT.** |
| Compose-export: one YAML, per-service app keys (48 B, bcrypt-seeded into auth by inline Python), storage under `/var/lib/jarvis` | `compose-export-generator.ts:13-22,68-74,861-895`; `WizardContext.tsx:20` | **CUT.** Note `/var/lib/jarvis` as a path a legacy NAS install may own (§2.0). |
| CI boot-smoke before Pages deploy; dispatch to install-e2e | `.github/workflows/deploy.yml:46-120`, `trigger-install-e2e.yml:21-33` | **CHANGE.** The equivalent is the jarvisd release workflow's per-OS verify job (`release.yml:95-126`) plus an install-script job (I4). |

Oddities worth not repeating: `TTS_KOKORO_DEVICE: "${TTS_BACKEND:-cpu}"` in a file that has no `.env`, so
it is always `cpu` (`compose-export-generator.ts:711`); zip mode never provisions app keys; the default
output assumes the NVIDIA Container Toolkit (`WizardContext.tsx:21-22`).

### 1.2 jarvis-admin `install.sh` (POSIX sh, 332 lines)

Order: parse args → prereqs → platform → latest version → install binary → version file → PATH →
autostart → success (`install.sh:318-330`).

| Piece | Citation | Fate |
|---|---|---|
| `curl … \| sh` one-liner | `:5` | **KEEP** the shape: `curl -fsSL <url>/install.sh \| sh`. The script self-elevates with `sudo` for the system service (§2.1) rather than being piped to `sudo sh`. |
| Docker check (warn only) | `:66-75` | **CUT.** No Docker. |
| OS/arch: darwin/linux; x86_64→x64, aarch64→arm64; TrueNAS detection | `:24-52` | **CHANGE.** Map to the release names `linux-amd64`, `linux-arm64`, `darwin-arm64` (`release.yml:64-65`). Refuse darwin/x86_64 with a clear message. TrueNAS: see §2.1 notes. |
| Latest version from the GitHub API by grep/sed | `:56-57` | **CHANGE.** Use the redirect of `releases/latest/download/…` (no API, no rate limit), or `--version vX.Y.Z`. |
| Download straight to `~/.jarvis/bin/jarvis-admin`, `chmod +x`, **no checksum**, overwrite in place while running | `:79-88` | **CHANGE.** Download to a temp file on the target disk, verify against `SHA256SUMS`, extract, then swap atomically with the previous binary kept (§4). |
| `public.tar.gz` UI assets | `:92-98` | **CUT.** The SPA is embedded (D9). |
| `~/.jarvis/admin.json` `installedVersion`, merged by sed (duplicates the key on every run; `\+` is GNU-only) | `:102-117` | **CUT.** `jarvisd version` is the truth. |
| PATH: appends to `~/.zshrc` or `~/.bashrc` only | `:120-140` | **CUT.** The binary goes to a directory already on PATH (`/usr/local/bin`). |
| Linux: systemd **user** unit, `loginctl enable-linger`, `After=docker.service` (no effect from a user unit) | `:175-206` | **CHANGE.** System unit by default, `--user` mode kept as an option (§2.1). Written by `jarvisd service install`, not by a heredoc. |
| macOS: **LaunchAgent** `~/Library/LaunchAgents/com.jarvis.admin.plist`, legacy `launchctl unload/load` | `:208-266` | **CHANGE.** LaunchDaemon with `UserName` (§2.2), `launchctl bootstrap/bootout`. |
| TrueNAS / fallback: `nohup`; fallback writes into `~/.jarvis/logs` without creating it (fails under `set -e`) | `:144-173,268-274` | **CUT.** No unsupervised mode in the installer; `jarvisd serve` in a terminal is the manual path. |
| End message: `http://localhost:7711` | `:278-288` | **CHANGE.** Print `http://<lan-ip>:7710/setup#token=…` (AQ2) and the doctor result. |
| Not present: checksum, firewall, port-conflict check, uninstall, Gatekeeper, elevation | (agent survey) | **NEW** for all of them (§2, §4, §6). (Built: §8.3, §8.4.) |

### 1.3 jarvis-admin `install.ps1` (137 lines)

| Piece | Citation | Fate |
|---|---|---|
| `irm … \| iex` one-liner | `:2` | **KEEP** the shape. |
| Hard-coded `windows-x64`, no detection | `:9,123` | **CHANGE.** `windows-amd64` (`release.yml:64`); refuse ARM64 with a message (x64 emulation is possible but untested with the purego DLLs). |
| Binary to `%USERPROFILE%\.jarvis\bin`; `public.tar.gz` via Windows `tar` | `:38-59` | **CHANGE.** `%ProgramFiles%\jarvisd\jarvisd.exe`; no UI archive. |
| No checksum, no `Unblock-File`, no Authenticode | `:26-64` | **NEW.** `Get-FileHash` against `SHA256SUMS`; `Unblock-File` to drop Mark-of-the-Web; Authenticode later (IQ9). |
| User PATH prepend | `:85-92` | **CHANGE.** Machine PATH entry for `%ProgramFiles%\jarvisd` (the installer is elevated anyway). |
| No autostart; `Start-Process -Environment` (PowerShell 7.3+ only; fails under 5.1, which `irm \| iex` usually runs); stdout and stderr redirected to the same file (rejected) | `:95-114,106-108` | **CHANGE.** A Windows service via SCM (§2.3). Script must run on Windows PowerShell 5.1. |
| `Write-Err` calls `exit 1`, which closes the user's shell under `iex` | `:13` | **CHANGE.** `throw` inside a script block; never `exit` from `iex`. |
| Overwriting a running exe fails (locked) | (no stop step) | **CHANGE.** Stop the service first (§4.2). |

### 1.4 The `./jarvis` CLI (bash, dev/ops)

The CLI assumes sibling repo checkouts (`jarvis:26,656`) and keeps state in `~/.jarvis/{pids,logs}`
(`:27-28`), master secrets in `~/.jarvis/tokens.env` and DB names in `~/.jarvis/databases.env` (`:29-31`).

| Subcommand / piece | Citation | Fate |
|---|---|---|
| `SERVICES` registry with tiers 0–5 and health paths | `:40-59` | **CUT.** One process; the runner orders module start internally. |
| macOS "local mode" for llm-proxy/tts/ocr: a backgrounded `run.sh` with a PID file (no launchd, despite comments at `:285,2343`) | `:121-134,2167-2171,313-327` | **CUT.** jarvisd runs natively everywhere; Metal comes from the llama-server/whisper-server engines it supervises. |
| `init` step 1: `_generate_tokens`: 8 × `openssl rand -hex 32` (AUTH_SECRET_KEY, JARVIS_AUTH_ADMIN_TOKEN, JARVIS_CONFIG_ADMIN_TOKEN, ADMIN_API_KEY, MODEL_SERVICE_TOKEN, LLM_PROXY_INTERNAL_TOKEN, JARVIS_ADAPTER_CALLBACK_TOKEN, RELAY_JWT_SECRET), RSA-2048 `AUTH_PRIVATE_KEY` via `openssl genpkey … \| base64 -w 0` (GNU-only), uuid4 `DEFAULT_HOUSEHOLD_ID`; `tokens.env` chmod 600 | `:543-603` | **CUT** (§3.1 maps each one). The RS256 key is generated by jarvisd on first start (`internal/modules/auth/keys.go:35-70`). |
| `init` steps 2–8: DB names, `.env` stamping per repo, container recreate, local venvs, docker network, infra with **hard-coded weak passwords** (`POSTGRES_PASSWORD=postgres`, `MINIO_ROOT_PASSWORD=minioadmin`, …), `create-db.sh`, alembic | `:447-1009`, weak defaults `:871-891` | **CUT.** goose migrations run at start (`runner.go:69`), SQLite needs no password. |
| `start --all`: tiered `docker compose up`, 60 s health waits, then `_auto_register` writing `JARVIS_APP_KEY` into each `.env`, then force-recreate | `:2479-2626,2284-2477` | **CUT.** jarvisd self-registers its listeners (`cmd/jarvisd/main.go:79-85,111-118`). |
| `stop`, `restart`, `rebuild` | `:2709,3515,3520` | **CHANGE.** `jarvisd service stop/start/restart` wrapping systemctl/launchctl/SCM. |
| `status`, `health` (curl each `/health`) | `:2750,2782` | **CHANGE.** `jarvisd service status` (supervisor state + `GET :7700/health`) and `jarvisd doctor`. |
| `logs <svc>` (`docker compose logs -f`, or `tail -f` local logs) | `:2808-2843` | **CHANGE.** `jarvisd logs [-f] [--module X]` reading the logs module's store (also the admin Logs page, AQ9); the supervisor log (journald / launchd file / Windows file) for crashes before the store opens. (Not built: no `jarvisd logs`; use the admin Logs page and the supervisor log, which `install.sh` names at the end.) |
| `llm-setup` wizard: hardware probe, `huggingface_hub` download, settings PUT, restart | `:1204-1957` | **CUT.** Model manager + admin Models step (LD3, AQ3). |
| `doctor`: tool versions, postgres/redis/minio pings, `.env` presence, admin-token and JWT-secret consistency across `.env` files, `ss -tlnp` port conflicts, health | `:2861-3040` | **CHANGE.** `jarvisd doctor` (exists, `internal/doctor`) keeps the two checks that still mean something: listeners and port conflicts, plus the host firewall it already reads. A "legacy stack still running" check is NEW (§5.2; built, §8.3). |
| `add-service` (register in config + create an app client + write `.env`) | `:3329-3418` | **CHANGE.** Admin Connections page (AQ7); optionally `jarvisd app-client create` for scripts (not built). |
| `test`, `pantry` | `:3210`, `:3552` | **CUT** from the server CLI (dev tooling). |
| Absent: upgrade, uninstall, reset, firewall | (survey) | **NEW** (§4, §6). |

The CLI itself stays for the legacy stack until the prod cutover (PLAN Phase 6 "Update the `./jarvis`
CLI"): **CHANGE** it to print a pointer to jarvisd for `init`/`quickstart` once jarvisd releases exist,
then retire it with the Python repos (Phase 7).

### 1.5 jarvis-node-setup `install.sh` (the pattern to copy)

This is the best installer in the tree, and most of its upgrade discipline carries over to one binary.

| Pattern | Citation | Use in jarvisd |
|---|---|---|
| `--version TAG`, else latest; skip when the installed `VERSION` matches unless `--force` | `:157-186` | **KEEP.** Compare with `jarvisd version`. |
| Asset name `<name>-${VERSION}-${ARCH}.tar.gz` | `:575-576` | **KEEP.** jarvisd's are `jarvisd-${VERSION}-${os}-${arch}.tar.gz` / `.zip` (`release.yml:65`). |
| Download to a file on the target disk (not `/tmp` tmpfs, not `curl \| tar`, after a silent HTTP/2 truncation), HEAD size check, `gzip -t` | `:586-647` | **KEEP.** |
| minisign-signed `checksums.txt` with an embedded public key (key id `725ba202b54fa2c9`, shared with jarvis-admin's self-updater); warn when missing, fail when invalid, hash mismatch always fatal | `:480-566`, CI `.github/workflows/release.yml:108-133` | **CHANGE.** jarvisd's release has `SHA256SUMS` today (`release.yml:78`). Add `SHA256SUMS.minisig` signed with the **same key** (custody already exists). The shell/PowerShell installers verify the hash (TLS-anchored); `jarvisd upgrade` verifies the signature with the key embedded in the *running* binary (§4.1). |
| Move current install to `.bak`, extract, critical-file gate, roll back on failure; EXIT trap restores `.bak` | `:55-65,579-584,738-808` | **KEEP**, collapsed to `jarvisd` + `jarvisd.prev` and an atomic rename. |
| Health-gated upgrade: `ActiveState=active` with `NRestarts` unchanged for 15 s within 120 s, else roll back the binary and the unit | `:1905-1983` | **KEEP**, plus `GET :7700/health` and `jarvisd doctor --json` listeners OK. |
| Self-update from inside the service via `systemd-run --unit=…-update --collect --no-block`, with a `/proc/self/cgroup` guard; installer URL pinned to the tag | `scripts/jarvis-self-update`, `:2166-2171` | **KEEP** for the later in-admin self-update (AQ5 b). |
| System unit rendered from a template; `StartLimit*` in `[Unit]`; `Restart=always`; dedicated `User=`; `SyslogIdentifier` | `:1806-1893` | **KEEP** (written by `jarvisd service install`). |
| Config files created only if missing; user data carried forward from `.bak` | `:665-715,1168-1189` | **KEEP** in spirit: jarvisd's data never lives next to the binary, so nothing needs carrying. |
| Hard-coded `User=pi`; no uninstall; no firewall; no x86_64 | `:67-75,1550-1551,121-126` | Don't repeat. |

---

## 2. Per OS

### 2.0 Shared layout and naming

**Everything is named `jarvisd`, never `jarvis`.** The legacy stack owns `~/.jarvis/` (compose,
`tokens.env`, `admin.json`, `.models/` holding 150 GB on prod, `docs/llm/05-models-and-downloads.md:63`),
`/var/lib/jarvis` (compose-export default, `jarvis-installer/src/context/WizardContext.tsx:20`), the
service names `jarvis-admin`/`com.jarvis.admin`, and on prod a login user called `jarvis`. jarvisd's
default `JARVIS_HOME` was `~/.jarvis` when this was written (now `~/.jarvisd`, I1), which shared a directory
with all of that. Sharing is not a file clash today (jarvisd writes `jarvis.db`, `blobs/`, `engines/`,
`models/`, `lib/`), but a legacy `rm -rf ~/.jarvis` "reset" would take jarvisd's DB with it, and an
uninstall `--purge` of jarvisd would take the legacy stack's models. The dev box already runs from
`~/.jarvisd` for exactly this reason (STATUS session log, "jarvisd runs as the dev server on this box
(`~/.jarvisd`, `run.sh`…)").

| | Linux (system) | Linux (`--user`) | macOS | Windows |
|---|---|---|---|---|
| Binary | `/usr/local/bin/jarvisd` | `~/.local/bin/jarvisd` | `/usr/local/bin/jarvisd` | `%ProgramFiles%\jarvisd\jarvisd.exe` |
| Previous binary | `/usr/local/lib/jarvisd/jarvisd.prev` | `~/.local/lib/jarvisd/jarvisd.prev` | `/usr/local/lib/jarvisd/jarvisd.prev` | `%ProgramFiles%\jarvisd\jarvisd.prev.exe` |
| Data (`JARVIS_HOME`) | `/var/lib/jarvisd` | `~/.jarvisd` | `~/.jarvisd` of the service user | `%ProgramData%\jarvisd` |
| Env file | `/etc/jarvisd/jarvisd.env` (0640 root:jarvisd) | `~/.jarvisd/jarvisd.env` (0600) | `~/.jarvisd/jarvisd.env` (0600) | `%ProgramData%\jarvisd\jarvisd.env` (ACL: SYSTEM, Administrators, service SID) |
| Supervisor | `jarvisd.service` system unit | `jarvisd.service` user unit + linger | `/Library/LaunchDaemons/net.jarvisautomation.jarvisd.plist` | SCM service `jarvisd` |
| Logs before the store opens | journald | journald (user) | `~/.jarvisd/logs/jarvisd.log` (`StandardErrorPath`) | `%ProgramData%\jarvisd\logs\jarvisd.log` (rotated by jarvisd) |

IQ1 asks whether this is the right account and directory model; the table is the recommendation.

**The env file is read by jarvisd itself (NEW, I1; built, §8.1).** Before I1 jarvisd read only the process environment
(`cmd/jarvisd/main.go:47-77`, `config.go:70-72`), so the dev box needs `run.sh` to `source` an env file. A
service unit could use `EnvironmentFile=`, but then `jarvisd doctor` run from a shell would not see the
same ports, and launchd/SCM have no equivalent. Rule: resolve the home (`--home` flag, else
`JARVIS_HOME`, else the per-OS service default when a service is installed, else `~/.jarvisd`), then load
`<home>/jarvisd.env` (Linux system mode: `/etc/jarvisd/jarvisd.env`) for any variable **not already set
in the process environment**. The service definitions then carry only `--home`. A fresh install writes an
env file containing comments only: it needs no variables at all (§3).

**Changing the code default** from `~/.jarvis` to `~/.jarvisd` (I1, built) keeps a bare `jarvisd serve` off the
legacy directory too. Docs that say `~/.jarvis` (decision log, `docs/llm/06` paths) mean "the data dir".

**File permissions (gap found; fixed in I1, §8.1).** The decision log says the DB is "0600 under `~/.jarvis`", but nothing
enforces it: `db.Open` creates only the directory 0700 and only if missing (`internal/platform/db/db.go:31`),
and on this box `~/.jarvisd/jarvis.db`, `-wal` and `-shm` are `-rw-r--r--`. The DB holds the RS256
private key (`internal/modules/auth/keys.go:58-60`), password hashes and, after AQ6, Twilio secrets. I1
sets `umask 077` at process start on Unix, chmods an existing home to 0700 and the DB files to 0600, and
`doctor` warns when either is wider. `engines/` and `lib/` are created 0755 (`internal/voice/sherpa/extract.go:43`,
`internal/modules/llm/engine/download.go:77`); that is fine inside a 0700 home.

### 2.1 Linux (systemd)

**System unit (default).** `jarvisd service install` (run as root by `install.sh`) does:

1. Create the system user `jarvisd` (`useradd --system --home-dir /var/lib/jarvisd --shell /usr/sbin/nologin`),
   adding it to `video` and `render` when those groups exist (AMD/Intel GPUs and Vulkan need
   `/dev/dri/renderD*`; NVIDIA's `/dev/nvidia*` are normally 0666). The name avoids prod's existing
   `jarvis` login user.
2. Create `/var/lib/jarvisd` 0700 and `/etc/jarvisd/jarvisd.env`.
3. Write `/etc/systemd/system/jarvisd.service`:

   ```ini
   [Unit]
   Description=Jarvis server (jarvisd)
   After=network-online.target
   Wants=network-online.target
   StartLimitIntervalSec=600
   StartLimitBurst=10

   [Service]
   Type=notify                      # jarvisd sends READY=1 once every listener is bound (I1)
   User=jarvisd
   Group=jarvisd
   ExecStart=/usr/local/bin/jarvisd serve --home /var/lib/jarvisd
   Restart=always
   RestartPreventExitStatus=98      # the admin Stop button's exit (AD8b, §8.1): stay stopped
   SuccessExitStatus=98             # ... and end inactive, not failed
   RestartSec=5
   TimeoutStopSec=30                # engines drain (STATUS 2026-10-06: drain on restart)
   KillMode=mixed                   # SIGTERM to jarvisd; it stops its own engine children
   LimitNOFILE=65536
   UMask=0077
   NoNewPrivileges=yes
   ProtectSystem=strict
   ReadWritePaths=/var/lib/jarvisd
   ProtectHome=yes
   PrivateTmp=yes
   SyslogIdentifier=jarvisd

   [Install]
   WantedBy=multi-user.target
   ```

   `ProtectSystem=strict` is safe because everything jarvisd writes is under its home (extracted libs,
   engines, models, blobs, DB). `PrivateDevices` must **not** be set (GPU device nodes). `Type=notify`
   uses jarvisd's own `sd_notify` over `NOTIFY_SOCKET` (no dependency; built in I1, see §8.1).
4. `systemctl daemon-reload && systemctl enable --now jarvisd`.

**`--user` mode.** For a box where the user has no sudo or wants models in their home: a user unit in
`~/.config/systemd/user/jarvisd.service` (same body minus `User=`, `ProtectSystem`, hardening that user
managers can't apply), `loginctl enable-linger $USER` (needs polkit or sudo on some distros; the script
says so when it fails, unlike the admin installer which swallowed the error at `install.sh:200-204`). The
firewall fix still needs sudo once.

**Upgrades** replace `/usr/local/bin/jarvisd` while the service is stopped (§4). **Uninstall**:
`jarvisd service uninstall` disables and removes the unit, removes the binary and `jarvisd.prev` (built: the
scripts' `--uninstall` removes the binaries, §8.3), removes
the firewall rules it added (§6.1, identified by the `jarvisd` comment), and keeps `/var/lib/jarvisd` and
`/etc/jarvisd` unless `--purge` (§4.4).

**TrueNAS SCALE / other appliance distros** (the admin installer special-cased TrueNAS, `install.sh:44-51,144-173`):
`/usr/local` is read-only there and apps are expected as containers. Out of scope for the first cut; the
container image `ghcr.io/alexberardi/jarvisd` ([container.md](container.md), linux/amd64 and arm64) is the
answer for NAS users.

**Distros without systemd** (Alpine/OpenRC, WSL1): the script refuses with "run `jarvisd serve` under your
own supervisor", printing the one-line command.

### 2.2 macOS (launchd)

**Agent vs daemon.**

| | LaunchAgent (`~/Library/LaunchAgents`) | LaunchDaemon (`/Library/LaunchDaemons`) with `UserName` |
|---|---|---|
| Runs without anyone logged in | No (a Mac mini server after a power cut sits dead until someone logs in) | Yes |
| Needs admin at install | No | Yes (one `sudo`) |
| **Local Network privacy** (macOS 15+; mDNS advertisement and outbound LAN connections such as Home Assistant or a remote GPU satellite) | Subject to it: a prompt that a background agent may never surface, so mDNS silently fails | Exempt: Apple TN3179 lists launchd daemons among the processes local network privacy doesn't apply to (**verify in I0**) |
| Metal | Works (a dev Mac runs it today from a terminal) | Expected to work for compute; **verify in I0** on a Mac (done: [I0-results.md](I0-results.md), A10e) |
| Application firewall | Prompts per binary; a background agent can't answer | Same; the installer adds the binary with `socketfilterfw --add` (§6.1) |

**Recommendation: a LaunchDaemon running as the installing user** (`UserName` = `$SUDO_USER`), data in
that user's `~/.jarvisd`. A dedicated role user (`dscl` + a hidden `_jarvisd`) buys little on a personal
Mac and makes models and logs harder to find.

```xml
<key>Label</key><string>net.jarvisautomation.jarvisd</string>
<key>UserName</key><string>USER</string>
<key>ProgramArguments</key><array>
  <string>/usr/local/bin/jarvisd</string><string>serve</string>
  <string>--home</string><string>/Users/USER/.jarvisd</string></array>
<key>RunAtLoad</key><true/>
<key>KeepAlive</key><dict><key>SuccessfulExit</key><false/></dict>  <!-- restart unless it exits 0 (AD8b) -->
<key>ProcessType</key><string>Interactive</string>   <!-- no background throttling of a GPU server -->
<key>Umask</key><integer>63</integer>                <!-- 077 -->
<key>SoftResourceLimits</key><dict><key>NumberOfFiles</key><integer>65536</integer></dict>
<key>StandardErrorPath</key><string>/Users/USER/.jarvisd/logs/jarvisd.log</string>
```

Loaded with `launchctl bootstrap system <plist>` and `launchctl enable system/net.jarvisautomation.jarvisd`
(not the deprecated `load`/`unload` used at `jarvis-admin/install.sh:263-264`). The label uses a domain the
project controls rather than `com.jarvis.*` (the legacy admin's `com.jarvis.admin` stays distinct).

**Gatekeeper.** Release binaries are signed with the project's Developer ID (hardened runtime,
identifier `net.jarvisautomation.jarvisd`) and notarized (ID9; release.yml `sign-macos`, §8.4). A
**browser** download of the `.tar.gz` is quarantined, and Gatekeeper lets the notarized binary run
(a bare Mach-O can't be stapled, so the first assessment looks the ticket up online; offline, a
quarantined copy is refused until the Mac has been online once). `curl` (the one-liner) and
`jarvisd upgrade` don't set `com.apple.quarantine`, so those paths never meet Gatekeeper. Engines
jarvisd downloads itself (llama-server, whisper-server) are fetched over HTTP by Go and are not
quarantined; they are separate executables with their own signatures. Dry-run builds without the
Apple secrets keep the Go linker's ad-hoc signature (`xattr -d com.apple.quarantine jarvisd` then).

**Application firewall.** It admits or blocks *programs*, not ports (`internal/doctor/firewall.go:205-243`).
A Developer ID signature has a stable designated requirement (identifier + team), so the allow entry
survives upgrades; ad-hoc builds (dry runs, source builds) change it every build, which is why the
upgrade path still checks and re-runs `socketfilterfw --add` when needed (§4.2, §8.2).

**Sleep.** A Mac acting as a server should not sleep. The installer prints (does not run)
`sudo pmset -a sleep 0` when `pmset -g` shows sleep enabled on AC; doctor can warn (I2).

### 2.3 Windows

**Service vs scheduled task vs Startup folder.**

| | SCM service | Scheduled task "at startup" (SYSTEM) or "at logon" (user) | Startup folder |
|---|---|---|---|
| Runs before logon | Yes | At startup: yes; at logon: no | No |
| Restart on crash | SCM recovery actions | Task "restart on failure" settings (coarser) | No |
| Stop/start for upgrades | `sc stop` / `Stop-Service`, clean | `schtasks /end` kills the process (no graceful stop) | Kill |
| Needs Go code | **Yes**: the process must answer the SCM (`golang.org/x/sys/windows/svc`; `x/sys` is already in `go.mod`) | No | No |
| GPU | Session 0. CUDA compute works in services; Vulkan in session 0 is less certain. **Verify in I0** | At logon: user session, certain | User session |

**Recommendation: an SCM service**, with the small Go support it needs (I1):

- `jarvisd serve` checks `svc.IsWindowsService()`; when true it runs under `svc.Run`, maps
  Stop/Shutdown to the same context cancel as SIGTERM (`cmd/jarvisd/main.go:280`), and reports
  `StartPending → Running` once listeners are bound.
- `jarvisd service install` registers it with `mgr.CreateService`: start type automatic (delayed start,
  so the network is up), recovery actions restart after 5 s / 30 s / 60 s, description, and
  `ServiceSidType = unrestricted` so the env-file ACL and firewall rule can name the service SID.
- **Account: `NT SERVICE\jarvisd` (a virtual account)**, not LocalSystem. It has no password, no
  interactive rights and its own profile, and can be granted exactly `%ProgramData%\jarvisd`. Important
  detail: under any service account `os.UserHomeDir()` is the system profile
  (`C:\Windows\System32\config\systemprofile` for LocalSystem), so the service **must** pass
  `--home %ProgramData%\jarvisd`; the code default would otherwise put a 100 GB model store in
  `System32`.
- Logs: stderr goes nowhere under SCM, so jarvisd writes `<home>\logs\jarvisd.log` with size rotation
  when running as a service (plus the logs module's store as usual). Event Log only for start failures.

If I0 shows CUDA or Vulkan does not work in session 0, the fallback is a scheduled task at logon for the
installing user (no Go change; loses run-before-logon). That is the second option in IQ2.

**Firewall.** `install.ps1` is elevated, so it applies the rule directly through `jarvisd doctor --fix`:
`netsh advfirewall firewall add rule name="jarvisd" dir=in action=allow program="<exe>" enable=yes
profile=private remoteip=localsubnet` (`internal/doctor/backends.go`; `remoteip=localsubnet` since the
Windows installers, 2026-10-14: the local network only, as decided for the `.deb`, Q4). A program rule covers every port and survives
port overrides. Engines bind loopback only, so they need no rule (verify in I0 by `netstat` on Windows).
If the active network profile is **Public**, the rule does not apply: doctor must say so and print
`Set-NetConnectionProfile -NetworkCategory Private` (NEW check, I2).

**Defender and SmartScreen.**

- `irm | iex` downloads with `Invoke-WebRequest`, which does not add Mark-of-the-Web; a browser download
  of the zip does, and SmartScreen warns on an unsigned exe. `install.ps1` runs `Unblock-File` on what it
  downloads.
- Defender real-time scanning of the extracted sherpa DLLs (`<home>\lib\sherpa-<hash>\`,
  `internal/voice/sherpa/extract.go:43-56`) and of downloaded `llama-server.exe`/CUDA DLLs is the
  likeliest false-positive source (PLAN §3.4 already plans Authenticode). The installer does **not** add
  Defender exclusions (that weakens the user's machine); doctor reports a blocked engine with the
  Defender history pointer instead.
- Authenticode signing of `jarvisd.exe` is IQ9. The extracted DLLs are upstream-built; signing them
  ourselves is possible (they are embedded) but changes their hash.

**Paths.** `%ProgramFiles%\jarvisd\jarvisd.exe` (machine PATH entry added), data `%ProgramData%\jarvisd`
(ACL: SYSTEM, Administrators full; `NT SERVICE\jarvisd` modify; Users none). Long paths: Hugging Face
file names under `models\<owner>--<repo>\` can approach `MAX_PATH`; Go handles `\\?\` internally for its
own calls, but child engines receive paths as arguments, so keep `%ProgramData%\jarvisd` short and test a
long repo name in I0.

**Script constraints.** `install.ps1` must run on Windows PowerShell 5.1 (`irm | iex` default): no
`Start-Process -Environment`, no `&&`, `[Net.ServicePointManager]::SecurityProtocol` set to TLS 1.2 before
downloading, `throw` instead of `exit`, and self-elevation with
`Start-Process powershell -Verb RunAs -ArgumentList '-File', $tmpScript` when not elevated.

---

## 3. Secrets and bootstrap

### 3.1 Every secret and bootstrap value today

From every `os.Getenv` in `cmd/jarvisd/main.go` and `phone.go`, plus the legacy generators.

| Variable | Read at | Unset means | Legacy generator | Under jarvisd |
|---|---|---|---|---|
| RS256 signing key (was `AUTH_PRIVATE_KEY`) | DB `auth_signing_keys` (`internal/modules/auth/keys.go:35-70`) | generated on first start | `./jarvis:551-553` | **Done.** jarvisd generates it. Import copies the legacy key (decision log 2026-10-06). |
| `AUTH_SECRET_KEY` (HS256) | `main.go:73` | HS256 neither minted nor verified | `./jarvis:578-599`, `secret-generator.ts` | **Import only.** Never set on a fresh install. After import it should move into the DB as a verify-only key like the RS256 one (I7), so the env file holds no secret. |
| `JARVIS_AUTH_ADMIN_TOKEN` | `main.go:71` | `/admin/*` rejects everything (`internal/modules/auth/auth.go:80`) | hex32 | **Unset by default** (IQ4). |
| `JARVIS_CONFIG_ADMIN_TOKEN` | `main.go:47` | registry writes answer 500 "Admin token not configured" (`internal/modules/config/config.go:519-521`) | hex32 | **Unset by default** (IQ4). |
| `ADMIN_API_KEY` (cc, notifications) | `main.go:56,62` | admin routes reject (`internal/platform/authn/principal.go:75-78`) | hex32 | **Unset by default** (IQ4). The admin SPA no longer needs it (admin AQ1 gateway). |
| `JARVIS_APP_ID` / `JARVIS_APP_KEY` | `main.go:134,145` | outbound OCR/LLM job callbacks unsigned (`internal/modules/ocr/jobs.go:403-406`, `internal/modules/llm/jobs.go:281-284`) | registration (`./jarvis:2414-2420`) | **Done** (branch `fix/jarvisd-own-app-client`): with the env unset, the first OCR/LLM callback mints an `auth` app-client row `jarvisd` (`auth.SelfAppCreds`); the DB holds only its hash, the key lives in `<home>/app-key` (0600). A key that stops validating (revoked on the Connections page, restored DB) is reissued by rotation. The env pair still wins when set. |
| `TWILIO_ACCOUNT_SID/AUTH_TOKEN/FROM_NUMBER` | `phone.go:16` | no phone provider | admin service-env card | **Secret settings with env fallback** (admin AQ6). |
| `JARVIS_PHONE_PUBLIC_URL`, `…_WSS_URL` | `phone.go:18-19` | no public media URL | — | Setting with env fallback (same change as AQ6). |
| `RELAY_URL`, `RELAY_HOUSEHOLD_JWT` | `main.go:57-59` | **push delivery silently disabled** (`internal/modules/notifications/notifications.go:99-101`) | `env-generator.ts:99` defaulted to the public relay | Setting `notifications.relay_url`, opt-in in the wizard (IQ8). |
| `JARVIS_OSX_API_URL/KEY` | `main.go:138` | no Apple Vision OCR | — | Setting with env fallback (no installer involvement). |
| `JARVIS_MQTT_ADDR`, `…_WS_ADDR`, `JARVIS_MQTT_ALLOW_ANONYMOUS`, `JARVIS_MQTT_WS_ALLOWED_ORIGINS` | `main.go` (`mqtt*` helpers) | `:1884`/`:9883`, anonymous off (on: read-only, publishes only under `jarvis/dev/`, WARN at start, doctor warns), no extra WebSocket origins | — | Bootstrap env. |
| `JARVIS_MDNS` | `main.go:48` | advertise | — | Bootstrap env. |
| `JARVIS_ENVIRONMENT` | `config.go` (`ParseEnvironment`) | `prod` (also for any unknown value) | — | Bootstrap env: `staging` or `dev` turn on testing features (WARN at start); today the check-in's "Forget what it has seen" on Run now. Never set on a household's real install. `scripts/sandbox` sets `dev`. |
| `JARVIS_HOME`, `JARVIS_HOST`, `JARVIS_PORT_*` | `config.go:65-97` | defaults | — | Bootstrap env; `--home` flag added (I1). |
| `JARVIS_BLOB_STORE`, `JARVIS_LOG_LEVEL`, `JARVIS_ADMIN_UI_DIR` | `main.go:253,267,77` | defaults | — | Bootstrap/dev env. |
| Setup token (AQ2) | NEW (built) | — | — | jarvisd writes `<home>/setup-token` (0600) on first start while no superuser exists; the installer prints it through `jarvisd setup-link` (§8.3). |
| Postgres/Redis/MinIO/Grafana/MQTT passwords, `MODEL_SERVICE_TOKEN`, `LLM_PROXY_INTERNAL_TOKEN`, `JARVIS_ADAPTER_CALLBACK_TOKEN`, `RELAY_JWT_SECRET`, `DEFAULT_HOUSEHOLD_ID` | — | — | `./jarvis:578-599`, `secret-generator.ts:11-42` | **CUT.** No such components (in-process calls; per-node MQTT creds, D4; "My Home" household created at setup, `internal/modules/auth/tokens.go:338`). |

### 3.2 Rule: the installer generates nothing

Everything that must exist is generated by jarvisd on first start, inside the DB or its home, at 0600:

- the RS256 key (done),
- the setup token (AQ2; built, `jarvisd setup-link` prints it),
- ~~jarvisd's own app client (I3)~~ done 2026-10-08 (`auth.SelfAppCreds`, key in `<home>/app-key`),
- the install ID used by the update check's `User-Agent` (if AQ5 wants one; optional).

Why: the same binary started by hand, by a service, in CI or in a container behaves identically; the
install scripts stay ~150 lines and contain no crypto (the legacy `base64 -w 0` macOS bug,
`./jarvis:551-553`, is the kind of thing that goes away); and a reinstall over an existing home never
rotates a key by accident.

### 3.3 Where secrets live

| Secret | Store | Permissions |
|---|---|---|
| Signing key, password hashes, app-client hashes, setup token hash, Twilio (AQ6), HF token (`llm.hf_token`) | `<home>/jarvis.db` | 0600, home 0700 (I1 enforces) |
| Setup token plaintext (until the superuser exists, then deleted) | `<home>/setup-token` | 0600 |
| Optional env overrides (admin tokens if IQ4 (a), legacy `AUTH_SECRET_KEY` before I7) | `jarvisd.env` | Linux system 0640 root:jarvisd; others 0600 / ACL |

Backups (§4.3) contain the signing key; they are written 0600 beside the DB.

---

## 4. Upgrades, rollback, migrations, uninstall

### 4.1 Getting and verifying a release

*Built 2026-10-07: §8.2 is what `jarvisd upgrade` and the admin button actually do; it supersedes the
sequence below where they differ (the swap happens before the restart, a privileged systemd pre-start
helper does it for the system unit, and the health gate runs inside the new jarvisd).*

- **Default channel: latest non-prerelease** via `https://github.com/alexberardi/jarvis-server/releases/latest/download/<asset>`
  (a redirect; no API call, no rate limit). `--version vX.Y.Z` pins; `--channel pre` picks the newest
  prerelease through the API (prereleases are marked by `release.yml:145`). *(Built without `--channel`:
  a script fetched from a release's own URL installs that release, prerelease or not; §8.3.)*
  *A10b R1:* the documented command is `curl -fsSLo install.sh …/releases/latest/download/install.sh && sh install.sh`
  (download, then run: piped, a 404 ran an empty script and exited 0). While only release candidates
  exist, `releases/latest` 404s; an rc is installed from its own URL (`releases/download/<tag>/install.sh`,
  flag-free since R2). Engine-build releases (`engines-whisper-*`) are published as prereleases so they
  are never `latest` (GitHub falls back to the newest full release even with `--latest=false`).
- **Verify `SHA256SUMS`** (`release.yml:78`): `sha256sum -c --ignore-missing` / `shasum -a 256` on macOS /
  `Get-FileHash` on Windows. Missing or mismatched is fatal. Both files come over TLS from the same
  origin, so this guards against truncation and mirror corruption, not a compromised release.
- **Signature (admin AQ5 b; built, §8.2).** Add `SHA256SUMS.minisig` to the release, signed with the existing project
  key (`jarvis-node-setup/install.sh:480-491`). Verify it **in Go** inside `jarvisd upgrade`: the
  *running* binary carries the public key and checks the new one before swapping, which is a real chain
  of trust; a freshly downloaded binary checking itself is not. The shell installers verify the
  signature only if `minisign` happens to be installed (warn otherwise), as node-setup does
  (`:522-529`).
- Download to `<target dir>/.jarvisd.download` on the same filesystem (node-setup's lesson, `:586-599`),
  check size, extract, run `./jarvisd version` from the extracted copy (proves it runs on this CPU/OS)
  before touching anything.

### 4.2 The upgrade sequence (script re-run, or `jarvisd upgrade`)

1. Preflight: new version > installed (else exit 0 unless `--force`); free disk ≥ 2 × DB size + 200 MB.
2. **Snapshot the DB**: `jarvisd backup --to <home>/backups/jarvis-<oldver>-<ts>.db` using SQLite
   `VACUUM INTO` *(built inside `jarvisd upgrade` instead, `<home>/backups/<db>-<fromver>-<UTC>.db`;
   there is no `jarvisd backup` command, §8.2)* (online and consistent, works with jarvisd running). Keep the last 3. Models, engines
   and blobs are not copied (immutable or re-downloadable; blobs are append-mostly).
3. Stop the service (`systemctl stop` / `launchctl bootout` / `Stop-Service`; wait for exit so Windows
   releases the exe lock and engines are drained).
4. Move the current binary to `jarvisd.prev`; rename the new one into place (atomic on the same FS).
5. macOS: re-add the binary to the application firewall (§2.2). Windows: the program-path rule still
   matches (same path).
6. Start; wait up to 120 s for `GET http://127.0.0.1:7700/health` **and** the supervisor reporting stable
   (systemd `NRestarts` unchanged for 15 s, node-setup `:1935-1959`); then `jarvisd doctor --json`
   listeners OK.
7. On failure: stop, restore `jarvisd.prev`, **restore the snapshot only if the new binary applied
   migrations** (compare `jarvisd migrate status` before/after), start, report "rolled back to X; the
   failing version's log is at …".

`jarvisd upgrade` run from the admin (AQ5 b, later) must not be a child of the service it stops: on Linux
`systemd-run --unit=jarvisd-upgrade --collect` (node-setup `scripts/jarvis-self-update`); on macOS a
one-shot `launchctl submit`; on Windows a one-shot scheduled task. That is why AQ5 defers it.

### 4.3 Data migrations and downgrades

- goose runs every module's migrations at start (`internal/platform/module/runner.go:69`), with
  out-of-order allowed (`internal/platform/db/migrate.go:30`, decision log 2026-10-07). So an upgrade
  needs no separate migrate step, and `jarvisd migrate status` shows the state.
- **Downgrade guard (NEW, I5; built, §8.2: `serve` refuses, `serve --allow-downgrade` overrides).** An older binary started on a DB that a newer one migrated has unknown
  versions in `goose_<module>`. What goose's provider does then is unverified; jarvisd should refuse to
  start with "this database was upgraded by vX; restore `<home>/backups/…` or install vX" rather than run
  against a schema it doesn't know. Hence the snapshot in step 2.
- Migrations must stay forward-only and additive within a release series so that a `jarvisd.prev`
  rollback *without* restoring the snapshot works for minor versions; a destructive migration is called
  out in release notes and forces the restore path. (Policy for module authors; noted in I5.)

### 4.4 Uninstall

`install.sh --uninstall` / `install.ps1 -Uninstall` → `jarvisd service uninstall [--purge]`:

- Stop and remove the unit/plist/service, the firewall rules jarvisd added (ufw rules carrying the
  `jarvisd` comment, the firewalld rich rules, the `jarvisd` netsh rule, the socketfilterfw entry), the
  binary, `jarvisd.prev`, the PATH entry on Windows, the `jarvisd` system user on Linux (only with
  `--purge`, since it owns the data).
- **Keep data by default** and print its path and size (models can be 100+ GB).
- `--purge` deletes the home and env file after a typed confirmation of the path (or `--yes` for
  scripts). It never touches `~/.jarvis` (legacy) — the §2.0 naming makes that structural, not a check.

---

## 5. Legacy Docker stack: migration and coexistence

### 5.1 Migration (prod cutover and anyone else on the Docker stack)

LD5 says prod's **models and LLM settings** start clean (the model manager re-downloads; the old
`~/.jarvis/.models/` is left alone). It does not settle **user data**: accounts, households, nodes and
their keys, memories, routines, phonebook, inbox. PLAN §5 calls `import-legacy` "wanted, not required",
and the per-table plan exists (`docs/schema/cc.md:94-120`, `docs/schema/*.md`).

What not importing costs: every family member re-creates an account and re-joins a household; every
node is factory-reset and re-provisioned (finding 5: reset wipes Wi-Fi, a re-join is needed); every
phone re-pairs; memories are lost. What importing costs: a Postgres client in jarvisd (pure Go `pgx`,
no cgo) and the transforms in `docs/schema`.

Recommended scope (IQ6): **import identity and user data, not models or engine settings.**

*Built 2026-10-09 (ID6r, PR #21) and used for the prod cutover; [legacy-import.md](legacy-import.md) §7
is the reference and differs from the sketch below: the command is `jarvisd import-legacy (--compose DIR
| --from postgres://…) [--apply]` (a dry run unless `--apply`), it refuses unless every table it writes
is empty (a jarvisd that started once is fine) and while jarvisd answers on the home, legacy JWT keys
are **not** imported (apps sign in once again; passwords and node keys still verify), and blobs are not
copied (recipe photos come over with `jarvisd import-recipes`).*

- `jarvisd import-legacy --from postgres://… [--dry-run]` runs **before the first `serve`** on an empty
  home (it refuses a DB with a superuser), reads each legacy DB at alembic head and writes the module
  tables. Auth includes node rows and keys and both legacy JWT keys (sessions survive, decision log
  2026-10-06), so nodes and phones keep working: they find the same host on the same ports.
- Settings: only user-facing ones (persona, household settings, TTS voice); the LLM keys are skipped per
  LD5 (`llm.interface` → nothing; the wizard's Models step sets labels).
- Blobs: copied from MinIO/SeaweedFS via S3 GET (PLAN §5).
- The admin wizard then sees a superuser and skips Account (admin §3.3 `/api/setup/state`), and Models
  runs exactly as on a fresh install, which is the pain LD5 wants to see.
- The installer does not run it. (Built: it does not print the command either; the runbook does.)

### 5.2 Coexistence on one box

jarvisd uses the same ports as the legacy stack by design (`config.go:29-42`): 7700–7707, 7712, 7030,
7031, 7710, and MQTT 1884/9883, which legacy mosquitto also publishes
(`jarvis-admin/server/src/services/generators/compose-generator.ts:359,384-405`). Prod listens on both
7710 and 7711 today (legacy admin: Fastify backend on 7711, `server/src/config.ts:112`; 7710 from
`server/src/index.ts:86`). jarvisd does not use 7711. Because the runner binds every listener before
serving, any one clash stops jarvisd from starting at all (`runner.go:105-108`), which is good: it never
half-runs next to legacy.

Installer preflight (I6; built into `install.sh`/`install.ps1` and doctor, §8.3):

1. **Detect legacy**: running containers named `jarvis-*` (`docker ps --format '{{.Names}}'` when docker
   exists), `~/.jarvis/compose` or `~/.jarvis/tokens.env`, and any jarvisd port held by a process that is
   not jarvisd (`ss -ltnp` / `lsof -iTCP -sTCP:LISTEN` / `Get-NetTCPConnection`).
2. If found, stop and explain, offering:
   - `--stop-legacy`: stop the legacy containers (built as `docker update --restart=no` + `docker stop`; **stop, never `down -v`**;
     data stays for `import-legacy` and for rolling back to legacy), and disable its restart policy so a
     reboot doesn't bring it back;
   - or exit, printing the import command and how to stop legacy by hand.
3. Side-by-side on alternate ports is a developer case only (`JARVIS_PORT_*`, `JARVIS_MQTT_*`, as the
   contract runs on a dev Mac did); the installer does not offer it, since nodes and phones only ever find one
   config service per host.

`jarvisd doctor` gains the same "another program holds port N" check (built: the `ports` check, §8.3;
before it only reported "nothing answers", which is wrong when *legacy* answers).

Rollback to legacy after a cutover: stop jarvisd (`jarvisd service stop`), `docker compose start`. The
legacy data was never modified by the import.

---

## 6. Doctor, firewall, GPU prefetch, mDNS

### 6.1 `jarvisd doctor` in the install flow

What exists: listener dial checks and per-subnet host-firewall checks for ufw (reading files, no root),
firewalld, the macOS application firewall and Windows Defender Firewall, each with a `Fix` string
(`internal/doctor/doctor.go:64-153`, `firewall.go`), `--json` output (`cmd/jarvisd/doctor.go:44-52`), exit 1
on any failure.

Install flow:

1. After the service starts, the installer runs `jarvisd doctor --json` (as the invoking user; ufw files
   are world-readable, `firewall.go:42`).
2. If a firewall check fails or warns, **ask** "Allow nodes and phones on <your LAN, e.g. 192.168.1.0/24> to reach jarvisd?
   [Y/n]" and run `sudo jarvisd doctor --fix` (Windows: already elevated). Non-interactive (`curl | sh`
   without a TTY, CI): apply only with `--yes`; otherwise print the fix. IQ5.
3. `--fix` is NEW (I2; built, §8.3): doctor applies its own `FixFor` instead of printing it. The fix becomes a list of
   argv commands in the `Check` (`fix_cmds` in JSON) so neither the scripts nor the admin parse
   human text. It refuses to run without privileges and only ever admits **private LAN subnets**
   (`LocalLANs`, `doctor.go:163-188`), never `0.0.0.0/0`.
4. Rules are tagged (`comment jarvisd` in ufw, rule name `jarvisd` in netsh) so uninstall can remove them.

New doctor checks for install (I2; built except "unsupervised", §8.3): port held by another program (§5.2), Windows network profile is
Public (§2.3), DB/home permissions (§2.0), macOS sleep on AC (§2.2), legacy stack running (§5.2), "running
unsupervised" (info only).

Doctor's port list comes from the config (`cmd/jarvisd/doctor.go:17-36`), which is why the CLI must see
the service's env file (§2.0).

The admin Check step (admin §3.3) shows the same JSON through `/api/doctor`; jarvisd runs unprivileged
and cannot apply the fix from the browser, so the page shows the command with a copy button.

### 6.2 GPU engines and models: no prefetch

LD3 settles models: none downloaded automatically. Engines (llama-server, whisper-server, a few hundred
MB per flavour incl. the CUDA runtime) are fetched by the model manager with the first install that needs
them (`release.yml:7-8`, `docs/llm/06-model-manager-api.md` "engines"). The installer does **not**
prefetch either:

- the flavour depends on detection that jarvisd already does better than a shell script
  (`internal/modules/llm/engine/gpu.go`);
- the wizard's "Install recommended" is one click a minute later, with progress;
- a box used only as a control plane (LLM on a satellite or a remote endpoint, LD2) never needs them.

Offline/air-gapped install (copy engines and models from another box) is out of scope; the model manager's
"register an existing file" path (`docs/llm/05-models-and-downloads.md:156`) covers models.

The installer **does** print what it detected cheaply (`jarvisd` itself can expose `jarvisd hardware`
reusing the llm module's detection; not built, and `install.sh` prints no GPU line) so the user knows before opening the browser whether the GPU was seen
(e.g. "NVIDIA RTX 3090 ×2 (CUDA)", "Apple M2 Max (Metal)", "no GPU: CPU only, expect slow replies").
Optional; I3.

### 6.3 mDNS

jarvisd advertises `_jarvis-config._tcp` (`internal/platform/mdns`, `cmd/jarvisd/main.go:48`) using
`libp2p/zeroconf/v2` (maintained fork of `grandcat/zeroconf`), which binds UDP 5353 alongside the OS responder.

- **Linux:** coexists with avahi-daemon (both use `SO_REUSEPORT` on 5353). Firewall needs 5353/udp, which
  doctor already includes (`cmd/jarvisd/doctor.go:33-35`).
- **macOS:** coexists with mDNSResponder; the LaunchDaemon choice avoids the Local Network privacy prompt
  (§2.2). To verify in I0.
- **Windows:** the DNS Client service also answers mDNS on 5353; zeroconf's reuse should coexist, and the
  program firewall rule covers UDP. To verify in I0 by browsing from the Android app.
- `JARVIS_MDNS=0` stays the opt-out. The installer prints the hostname the phone will see.

---

## 7. Questions for the user

Asked one at a time from [`QUESTIONS.md`](QUESTIONS.md), which holds the full context. Most consequential
first.

1. **IQ1 [scope] Service account and data directory per OS.**
   *Why:* decides sudo at install, GPU access, where 100+ GB of models live, and whether jarvisd and the
   legacy stack can ever delete each other's data.
   *Options:* (a) dedicated system account: Linux `jarvisd` user + `/var/lib/jarvisd`; macOS LaunchDaemon
   as the installing user + `~/.jarvisd`; Windows `NT SERVICE\jarvisd` + `%ProgramData%\jarvisd`;
   (b) always the installing user and `~/.jarvisd` (Linux system unit with `User=$SUDO_USER`); (c) user-level
   supervisors everywhere (systemd `--user` + linger, LaunchAgent, logon task), no admin rights.
   Plus: rename everything `jarvisd` and change the code default from `~/.jarvis` to `~/.jarvisd`.
   **Recommendation: (a), with (c)'s Linux `--user` mode as a flag, and the rename.**
2. **IQ2 [scope] Windows: SCM service (needs `svc` support in Go) or a scheduled task?**
   *Why:* run-before-logon, crash restart and clean stop for upgrades vs GPU certainty in the user session.
   *Options:* (a) SCM service under a virtual account; (b) logon scheduled task; (c) (a) with automatic
   fallback to (b) when I0 finds no GPU in session 0.
   **Recommendation: (a), decided after the I0 session-0 GPU check; (b) only if CUDA fails there.**
3. **IQ3 [behaviour] Thin installers: jarvisd generates every secret and owns service registration?**
   *Why:* where install logic lives decides how it is tested (Go on 4 CI runners vs shell/PowerShell).
   *Options:* (a) scripts download/verify/place, then `jarvisd service install`; jarvisd generates every
   secret on first start; jarvisd reads its own env file; (b) scripts write units/plists/SCM entries and
   generate tokens, as `./jarvis init` did.
   **Recommendation: (a).**
4. **IQ4 [behaviour] Legacy admin tokens (`JARVIS_AUTH_ADMIN_TOKEN`, `JARVIS_CONFIG_ADMIN_TOKEN`,
   `ADMIN_API_KEY`) on a fresh install.**
   *Why:* unset closes those routes; only scripts (install-e2e, recipes registration, mcp) use them now
   that the admin goes through the gateway.
   *Options:* (a) unset (closed); `jarvisd admin-token create <scope>` writes one to the env file when a
   script needs it; (b) generated at first start into the DB and shown in the admin; (c) generated by
   the installer.
   **Recommendation: (a).**
5. **IQ5 [behaviour] Firewall: should the installer apply the fix?**
   *Why:* finding 1, the top fresh-install failure, but it edits system firewall config.
   *Options:* (a) ask, default yes; apply with `--yes` when non-interactive; LAN subnets only; tagged for
   uninstall; (b) always apply; (c) print only.
   **Recommendation: (a).**
6. **IQ6 [scope] Cutover data: `import-legacy` for identity and user data, or a clean start for
   everything?**
   *Why:* LD5 covers models; without user import every account, node and phone is redone and memories
   are lost.
   *Options:* (a) import users/households/nodes/keys/memories/routines/phonebook/inbox before first
   start; models and LLM settings clean (LD5); (b) start clean, re-provision all nodes; (c) (a) for prod
   only, not offered to others.
   **Recommendation: (a), offered to everyone on the legacy stack.**
7. **IQ7 [behaviour] A legacy stack on the same box.**
   *Why:* same ports; jarvisd refuses to start on any clash.
   *Options:* (a) detect, refuse, offer `--stop-legacy` (compose stop, data kept); (b) alternate ports
   side by side; (c) remove legacy.
   **Recommendation: (a).**
8. **IQ8 [behaviour] Push relay: on by default?**
   *Why:* `RELAY_URL` unset means pushes are silently dropped; set means each push leaves the house
   through the project's relay.
   *Options:* (a) opt-in in the wizard's Done step, explaining what leaves the box; (b) on by default
   (legacy installer); (c) env-only.
   **Recommendation: (a), as the setting `notifications.relay_url`.**
9. **IQ9 [scope] Code signing: Apple notarization and Windows Authenticode now?**
   *Why:* browser downloads are blocked or warned about without it; it costs money and key custody.
   *Options:* (a) one-liner installers only in Phase 6, signing when friends-and-family start
   downloading from a browser; (b) sign and notarize from the first release; (c) never.
   **Recommendation: (a).** minisign for the checksums now, since the key already exists.
10. **IQ10 [behaviour] Upgrade safety.**
    *Why:* migrations are forward-only; a bad release must not strand prod.
    *Options:* (a) installer re-run = upgrade with a `VACUUM INTO` snapshot, `jarvisd.prev`, a
    health-gated automatic rollback and a downgrade guard; (b) plain replace, manual recovery.
    **Recommendation: (a).**

---

## 8. Port plan (agent-sized, in order)

Each step leaves `main` green and is reviewable alone. I0 is a spike whose results can change IQ1/IQ2
answers, so it goes first. After I1 the script steps (I3, I4) and the jarvisd steps (I2, I5, I6) run in
parallel worktrees. I7 is independent and large.

| Step | Scope | Done when |
|---|---|---|
| **I0** (done, [I0-results.md](I0-results.md)) | Spike, no product code. On a Mac: jarvisd from a LaunchDaemon with `UserName` serves a Metal chat and advertises mDNS that the Android app sees (no Local Network prompt). On Windows (runner or a real box): jarvisd as a service under `NT SERVICE\jarvisd` runs llama-server on CUDA and Vulkan in session 0; engines bind loopback only; a long HF path works; mDNS seen from the app next to the DNS Client service. Record results in STATUS. | Each row has a yes/no with evidence; IQ1/IQ2 confirmed or reopened. |
| **I1** (done, §8.1) | Bootstrap: `--home` flag; per-OS service-default home; `<home>/jarvisd.env` (and `/etc/jarvisd/jarvisd.env`) loaded for unset variables; code default `~/.jarvisd`; Unix `umask 077`, home 0700, DB files 0600 at start (the §2.0 permissions gap); `sd_notify` READY; Windows `svc.IsWindowsService` run path with stop → context cancel and file logging; `jarvisd service install|uninstall|start|stop|restart|status` for systemd (system + `--user`), launchd (daemon), SCM (`mgr`, virtual account, recovery actions, ACLs). | Unit tests for env precedence and unit/plist rendering; CI installs and starts the service on ubuntu (system unit), macos-14 (LaunchDaemon) and windows-latest (SCM), then `GET :7700/health`, then uninstalls. |
| **I2** (done, §8.3) | Doctor for installs: `fix_cmds` in `Check`, `--fix` (privilege check, LAN-only, tagged rules), new checks (port held by another program, Windows Public profile, home/DB permissions, macOS sleep, legacy running, unsupervised). Move `doctorPorts` out of `cmd/` (shared with admin A3). | Table tests per firewall backend for generated commands; `--fix` applied on this box's ufw and removed by `service uninstall`. |
| **I3** (done, §8.3) | `install.sh` (Linux + macOS, POSIX sh): flags `--version`, `--channel`, `--user`, `--yes`, `--stop-legacy`, `--uninstall [--purge]`, `--rollback`; arch map; download to disk + size + `SHA256SUMS` (+ minisign if present); `jarvisd service install`; doctor + offer `--fix`; print `http://<lan-ip>:7710/setup#token=…`, the detected GPU line, the doctor result, and how to see logs. jarvisd side: first-start setup token file (with admin AQ2) and jarvisd's own app client (§3.1). | CI job runs the script against the workflow's own built archive (a `--from-dir` test hook) on ubuntu and macos-14; idempotent re-run is a no-op; `--uninstall` leaves no unit/binary. |
| **I4** (done, §8.3) | `install.ps1` (Windows PowerShell 5.1): self-elevation, TLS 1.2, `Get-FileHash`, `Unblock-File`, `%ProgramFiles%` placement + machine PATH, `jarvisd service install`, `jarvisd doctor --fix`, same printout, `-Uninstall`, `-Purge`. | CI on windows-latest under `powershell.exe` (5.1), not `pwsh`; re-run idempotent. |
| **I5** (jarvisd side done, §8.2; script re-run path left for I3/I4) | Upgrades: `jarvisd backup` (`VACUUM INTO`, keep 3), downgrade guard at start, upgrade sequence in both scripts (stop, swap, start, health-gate, rollback incl. snapshot restore when migrations ran), `jarvisd upgrade` with in-Go minisign verify (key embedded); release workflow signs `SHA256SUMS` with the existing key (secret in repo settings). | CI: install vN-1 archive, upgrade to the built one, check data survives; a deliberately broken "release" rolls back; an old binary refuses a newer DB. |
| **I6** (done with I2/I3, §8.3) | Legacy detection and coexistence in both scripts and doctor; `--stop-legacy` (compose stop + restart policy off). | Tested on this box with the legacy containers stopped/started; never runs `down`. |
| **I7** (done 2026-10-09, PR #21; [legacy-import.md](legacy-import.md) §7: no blob copy, no legacy JWT keys) | `jarvisd import-legacy` per `docs/schema/*.md` (pgx, dry-run, refuses a non-empty DB, blobs via S3 GET, legacy JWT keys into `auth_signing_keys` as verify-only incl. HS256 so the env var goes away). Likely split per module (auth+config, cc, notifications, blobs). | Dry run and real run against a prod snapshot restored on this box; a node and a phone from the snapshot work against the imported jarvisd without re-provisioning. |
| **I8** (partly: `install.sh`/`install.ps1` are release assets since rc1; only `v0.1.0-rcN` prereleases so far, so `releases/latest` 404s) | Release and docs: publish `install.sh`/`install.ps1` as release assets and at a stable URL; landing page in jarvis-installer switches to them (EXTERNAL-CHANGES row); release notes template with the one-liners; minimal container image (PLAN §3.4) for NAS users; `./jarvis init` prints a jarvisd pointer. | A fresh VM per OS installs from the published one-liner. |
| **I9** | Fresh-install rehearsal with admin A10 (LD5): the Linux dev box (CUDA), a dev Mac (Metal), a Windows box; then the prod cutover runbook (import, stop legacy, install, wizard Models step, re-check nodes). Log friction in STATUS. | Friction list recorded; blockers fixed or filed. **This box done 2026-10-07** ([A10-rehearsal.md](A10-rehearsal.md)). **Prod cutover runbook drafted 2026-10-07** ([cutover-runbook.md](cutover-runbook.md)), switched to the legacy import (ID6r) 2026-10-09, **run on prod 2026-10-09 with `v0.1.0-rc12`** (STATUS session log). Further rehearsals: [A10b](A10b-rc1-rehearsal.md), [A10c](A10c-upgrade-rehearsal.md), [A10d](A10d-rc3-rehearsal.md), [A10e (macOS)](A10e-macos-rehearsal.md); Windows not rehearsed. |

### 8.1 I1 as built (2026-10-07)

Code: `cmd/jarvisd/{bootstrap,service}.go`, `internal/platform/service` (managers, templates,
detection, sd_notify, Windows run path), `internal/platform/config/home.go`,
`internal/platform/engines/job_windows.go`, `internal/modules/llm/models/layout.go`.

**Home and env file.** `--home DIR` (or `--home=DIR`) is accepted anywhere on the command line.
Order: `--home`, `JARVIS_HOME`, the `--home` of an installed service (read back from the unit's
`ExecStart`, the plist's `ProgramArguments`, or the SCM `BinaryPathName`), then `~/.jarvisd`. The
result is exported as `JARVIS_HOME`. Then `<home>/jarvisd.env` and, on Linux/macOS,
`/etc/jarvisd/jarvisd.env` fill in variables **not already in the environment** (environment >
home file > `/etc` file; `KEY=VALUE`, `#` comments, optional `export ` and matching quotes, a
BOM is tolerated; `JARVIS_HOME` inside a file is ignored). `serve` refuses to start on an
unreadable or malformed env file; `doctor`/`migrate`/`service status` only warn, since a user
running them can't read the system service's 0640 file (they then use the default ports).
`serve` and `migrate` set `umask 077` (unix) and chmod the home 0700; `db.Open` keeps the DB
files 0600.

**Readiness.** `module.Runner.OnReady` fires once every listener is bound and every module's
`Start` returned; `serve` sends `READY=1` (datagram to `$NOTIFY_SOCKET`, abstract `@` sockets
supported, no cgo) and, under the SCM, reports Running. `STOPPING=1` when shutdown begins.

**Windows run path.** `main` checks `svc.IsWindowsService()`; stderr (Go's `os.Stderr` and the
process's standard error handle, so crash traces land too) goes to `<home>\logs\jarvisd.log`,
rotated at start when over 10 MB (3 kept). Stop/Shutdown → StopPending and the same context cancel
as SIGTERM. A non-clean exit is reported as a service-specific exit code, so the recovery actions
(with "non-crash failures" on) restart it. Every engine child goes into one job object per jarvisd
with `KILL_ON_JOB_CLOSE`, so a crashed or killed jarvisd can't orphan a llama-server.

**Long model paths.** I0 run 2 never proved `\\?\` paths work with the upstream engines, so
model paths are kept short instead: repo dir ≤ 48 characters, subdirectories collapsed into one
≤ 24, base name ≤ 88 (extension and `-NNNNN-of-NNNNN.gguf` shard suffix kept, same stem for every
shard), over-long parts become prefix + 8 hex of SHA-256. A model path stays under 200 characters
below `C:\ProgramData\jarvisd` (test with I0's 314-character case). Short names are unchanged and
models placed before the caps keep resolving (legacy-layout check on the stored path).

**`jarvisd service install|uninstall|start|stop|restart|status`.**

| | Linux system | Linux `--user` | macOS | Windows |
|---|---|---|---|---|
| Needs | root | not root | root (`sudo`) | elevated prompt |
| Account | `jarvisd` (`useradd --system --user-group`, `nologin`), added to `video`/`render` when they exist | invoking user | `UserName` = `--run-as`, else `$SUDO_USER` (root refused) | `NT SERVICE\jarvisd` |
| Home default | `/var/lib/jarvisd` (chowned recursively to `jarvisd`) | `~/.jarvisd` | `~<user>/.jarvisd` (+ `logs/`), chowned | `%ProgramData%\jarvisd` (+ `logs\`) |
| Env file written if missing (comments only) | `/etc/jarvisd/jarvisd.env` 0640 root:jarvisd, dir 0750 | `<home>/jarvisd.env` 0600 | `<home>/jarvisd.env` 0600 | `<home>\jarvisd.env` (home ACL) |
| Definition | `/etc/systemd/system/jarvisd.service` | `$XDG_CONFIG_HOME/systemd/user/jarvisd.service` | `/Library/LaunchDaemons/net.jarvisautomation.jarvisd.plist` | SCM service `jarvisd` |
| Start | `daemon-reload`, `enable`, `restart` | same with `--user`, then `loginctl enable-linger` (failure explained, not fatal) | `bootout` if loaded, `bootstrap system`, `enable`, `kickstart` (I0 finding 4) | create or `UpdateConfig`, recovery 5 s/30 s/60 s (reset 1 day, non-crash failures on), `icacls /inheritance:r` SYSTEM+Administrators F, `NT SERVICE\jarvisd` M, start and wait for Running |

The binary is this executable (or `--bin`), symlinks resolved. Guards: a Linux system unit refuses a
binary under `/home`, `/root`, `/run/user`, `/tmp`, `/var/tmp` (hidden by `ProtectHome`/`PrivateTmp`);
Windows refuses one inside `%USERPROFILE%` (the virtual account can't read it). `--no-start`
registers only. Reinstall is idempotent: same account, env file kept, unit/plist/config rewritten,
service restarted. `install` then waits up to 2 minutes for the service to be running **and** `GET
/health` on the config listener (host/port from the service's env file) to answer, and fails
otherwise. `status [--json] [--wait D]` prints the supervisor's view (state, PID, restarts or last
exit, home) plus that health check and exits non-zero unless both are good. `stop` on macOS is
`bootout` (with `KeepAlive` a kill would just restart it). `uninstall` stops and removes the
definition only: data, env file and the `jarvisd` account are kept and their paths printed
(`--purge`, binary removal and firewall-rule removal are I2/I3). Lingering (`--user`): install reads
`loginctl show-user -p Linger` first and, when it was off and `enable-linger` worked, writes
`$XDG_CONFIG_HOME/jarvisd/linger-enabled` (the config dir, not the data home); uninstall runs
`disable-linger` only when that mark exists, then removes it. Lingering that was already on is left on
(A10c U8).

Unit/plist differences from §2.1/§2.2: the unit adds `TimeoutStartSec=300`, `ProtectKernelTunables`,
`ProtectKernelModules`, `ProtectControlGroups`, `RestrictSUIDSGID`, `LockPersonality` (no
`MemoryDenyWriteExecute`: the onnxruntime/llama.cpp backends JIT) and paths are quoted when needed;
the plist adds `HOME` (the engines' Metal shader cache), `WorkingDirectory`, `ExitTimeOut` 30 and
sends stdout to the same log. Golden files: `internal/platform/service/testdata/`.

**Supervisor detection and restart (for AD5/AD8).** `service.Detect()` → `systemd` (INVOCATION_ID
**and** this process in a `jarvisd.service` cgroup, so a shell inheriting INVOCATION_ID from a
terminal unit doesn't count), `launchd` (parent pid 1 and a real `XPC_SERVICE_NAME`),
`windows-service`, or `none`. `serve` builds a `service.Restarter` with its own cancel;
`Request()` returns `ErrUnsupervised` when nothing would restart jarvisd (the route answers 409),
else cancels serve, which returns `ErrRestart`, and `main` exits 75 (`RestartExitCode`): systemd
`Restart=always`, launchd `KeepAlive` and the SCM recovery actions each start it again. The admin's
`POST /api/system/restart` (AD8) uses it.

**Stop (AD8b, 2026-10-08).** `RequestStop()` cancels serve too, which then returns a `*StopError`
whose exit code the supervisor leaves alone (`StopExitCodeFor`); the first request wins, so a
restart already under way stays a restart. Every supervisor restarts jarvisd when it exits, so each
needs its own way out:

| Supervisor | Stop exits with | Why it stays stopped | Started again by |
|---|---|---|---|
| systemd (system and `--user`) | 98 (`StopExitCode`) | `Restart=always` restarts even exit 0; the unit's `RestartPreventExitStatus=98` stops that and `SuccessExitStatus=98` leaves the unit `inactive`, not `failed` (no `reset-failed` needed) | `sudo jarvisd service start` / `jarvisd service start --user` (`systemctl start`), or a reboot |
| launchd | 0 | `KeepAlive` is `{SuccessfulExit: false}`: a crash, a `kill -9` or exit 75 still restarts it, a clean exit doesn't; `RunAtLoad` still starts it at boot. The job stays loaded but not running | `sudo jarvisd service start` (bootstraps if unloaded, then `kickstart`), or a reboot |
| Windows SCM | 0 | Recovery actions (with non-crash failures on) fire when the process dies without reporting `SERVICE_STOPPED`, or reports it with a non-zero exit code; jarvisd reports `SERVICE_STOPPED` with 0, a clean stop | `jarvisd service start` in an elevated PowerShell, or a reboot (automatic start) |
| none | 0 | nothing restarts it | `jarvisd serve` |

98 sits outside sysexits (64–78, where 75 lives), is not 1 (any error) or 2 (a Go panic), and is below
the shell's 126+ and systemd's own 200–243. launchd and the SCM can't use a dedicated code: both treat
any non-zero exit as a failure to restart after, so stopping there means a clean exit 0. One side effect
on macOS: a plain `kill` (SIGTERM) now also leaves jarvisd stopped (it exits 0), where `KeepAlive` true
started it again; `kill -9` and crashes still restart it.

A unit or LaunchDaemon written before AD8b has `Restart=always` alone or `KeepAlive` true, so a stop
would only restart jarvisd. `service.StopBlocker` reads the installed definition (as `service status`
does; the service account can read it): without `RestartPreventExitStatus=98` / the `KeepAlive` dict,
the admin reports `capabilities.stop: false` with the reason and `sudo jarvisd service install` (or
`--user`) as the fix, and `POST /api/system/stop` answers 409 instead of exiting. `service status`
reports such a definition as stale ("restarts jarvisd after an admin stop"), so `jarvisd upgrade`
rewrites it (`refreshDefinition`). Since 2026-10-13 the one-click admin update refreshes it too,
through the privileged helper (§8.2 "An upgrade started from the admin page"); an install upgraded
that way by an older helper keeps Stop unavailable until `service install` runs. Windows needs
nothing: every version registered the service the same way. Drop-ins (`systemctl edit jarvisd`) are not
read: an override that resets `RestartPreventExitStatus=` would make the stop a restart.

**Verified.** CI job `service` (ci.yml) installs from `/usr/local/bin` / `%ProgramFiles%\jarvisd`
on ubuntu-latest (system unit: runs as `jarvisd`, `Type=notify`, home 0700, DB 0600, env file
root:jarvisd 0640), macos-14 (LaunchDaemon as the runner user, log written) and windows-latest
(`NT SERVICE\jarvisd`, delayed auto start, `--home` in the command line, DB under ProgramData, log
written), then checks `/health`, kills the process and sees the supervisor bring it back, restarts,
stops (Windows: the process exits), uninstalls and checks the data is kept. `--user` mode was run
on the dev box with a throwaway home and alternate ports from its env file (install → healthy,
kill → restarted, stop → graceful MQTT/HTTP shutdown, status exit codes, `migrate status` finding
the installed home), then uninstalled and linger turned back off.

### 8.2 Self-update as built (AD5, ID10, ID11; 2026-10-07)

Code: `internal/update` (minisign, release lookup, stage, swap, rollback, marker state machine; the
privileged helper's core in `privileged.go`), `cmd/jarvisd/upgrade.go` (CLI, serve's start step and health
gate), `cmd/jarvisd/helper.go` (the helper's entry point), `internal/modules/admin/apply.go` (admin routes,
inventory §6.2), `internal/platform/db/versions.go` (downgrade guard), the helpers' definitions
(`internal/platform/service/render.go`, `launchd.go`, `helper_*.go`), `scripts/upgrade-e2e.sh`,
`scripts/upgrade-helper-e2e.sh`.

**Trust root.** The release workflow signs `SHA256SUMS` with the project minisign key (the node/admin key,
id `C9A24FB502A25B72`; secrets `MINISIGN_SECRET_KEY` + `MINISIGN_PASSWORD`) with the trusted comment
`jarvisd <tag> SHA256SUMS`, producing `SHA256SUMS.minisig`. jarvisd verifies it in Go with the public key
compiled into the **running** binary (legacy `Ed` and prehashed `ED` signatures, plus the global signature
over the trusted comment), requires the comment to name the release being installed, then checks the
archive's SHA-256 from that list. Unsigned releases are refused; there is no override. A publishing
release run fails without the secret; a dry run warns and ships unsigned. Test builds may trust one extra
key via `-ldflags -X …/internal/update.extraTrustedKey=` (never an env var). `JARVIS_UPDATE_API` replaces the
GitHub API base (the e2e uses it); it can't weaken anything since the signature is still checked.

**One flow, two front ends** (`jarvisd upgrade [--version vX [--allow-older]] [--check] [--rollback]
[--bin PATH] [--user]` and `POST /api/update/apply`):

1. Resolve: newest release this build may move to (prereleases only from a prerelease), or `--version`
   (older/same needs `--allow-older`; the admin only goes forward). Refuse if an upgrade marker exists.
2. Stage under `<home>/updates/staged`: fetch `SHA256SUMS` + `.minisig` first (nothing big is downloaded
   for an unsigned release), verify, download the archive (size-checked, progress reported), checksum,
   extract `jarvisd(.exe)`, run `<new> version` and require the tag.
3. Snapshot every `<home>/*.db` with `VACUUM INTO` → `<home>/backups/<db>-<fromver>-<UTC>.db` (0600, keep 3
   per DB) and record every `goose_*` table's applied versions and the time the snapshots began
   (`snapshot_at`). Write the marker `<home>/updates/upgrade.json` (`staged`).
4. Swap, when this process can write the executable's directory: re-verify the staged files, extract the
   binary next to the executable, copy the executable to `jarvisd.prev` (`jarvisd.prev.exe`), rename the
   new one over it (Windows: the running exe is renamed to `jarvisd.exe.old` first, deleted on the next
   start). Marker → `swapped`. The executable is `os.Executable()` with symlinks resolved (what the unit /
   plist / SCM entry runs); the CLI takes `--bin`.
5. Restart: the admin uses serve's `Restarter` (exit 75); the CLI restarts the installed service through
   the service manager and waits for the outcome.

**Who can write the binary.** No service account can: the binary lives in `/usr/local/bin` or
`%ProgramFiles%\jarvisd`, owned by root / Administrators. A **privileged helper** installed with the
service does the one step that needs to write there (ID11; details below):

| | Helper | Runs as | Woken by | Then |
|---|---|---|---|---|
| Linux system unit | `ExecStartPre=-+<bin> upgrade --prestart --home <home> --owner jarvisd` (+ `Environment=JARVIS_UPGRADE_HELPER=1`) | root, outside the sandbox (`+`), never blocking the start (`-`) | every (re)start: jarvisd exits 75 | the start continues |
| macOS | LaunchDaemon `net.jarvisautomation.jarvisd-updater`: `<bin> upgrade --helper --home <home> --owner <user>` | root (no `UserName`) | `QueueDirectories` = `<home>/updates/requests`: jarvisd drops a file there; also `RunAtLoad` | `launchctl kickstart -k system/net.jarvisautomation.jarvisd` |
| Windows | service `jarvisd-updater`: `jarvisd.exe upgrade --helper --home <home>` | LocalSystem, manual start | jarvisd starts it through the SCM (its DACL grants `NT SERVICE\jarvisd` query + start, nothing else) | SCM stop, then start of `jarvisd` |

So the admin button stages as the service account, wakes the helper (or, under systemd, restarts), and
the helper re-verifies, swaps and restarts jarvisd; the new version's health gate decides as before.
`/api/system/info` `capabilities.self_update` and `GET /api/update` `can_apply` are true when a helper is
installed (`service.DetectHelper`: the unit's env var; the updater plist; the updater service openable
for start). `jarvisd service install` creates the helper (existing installs get it on the next install),
`uninstall` removes it, `service status` reports it (`updater:`; `upgrade_helper` in `--json`).
`jarvisd upgrade` as root/Administrator still swaps in process; as the macOS login user (which owns the
home) with a helper installed it stages, wakes the helper and waits for the outcome, so `sudo` is no
longer needed there. `--user` units and unsupervised runs own their binary and swap in process.
Unsupervised: the admin answers 409 (`jarvisd upgrade`); the CLI refuses while an unsupervised jarvisd
answers `/health` ("stop it first"), otherwise swaps and tells you to start it.

**Start step and health gate** (serve, before the DB opens). `PreStart` does any pending swap/rollback (a
no-op when the helper already did); a process that just swapped itself exits 75 to run the new binary.
`BeginStart`: when the marker is `swapped` and this binary is the target version, count the attempt; with
`MaxFailedStarts` (2) failed starts already counted, request a rollback instead (then: in process if
writable, else exit 75 for the systemd helper, else wake the macOS/Windows helper and wait up to 3 minutes for
it). A staged or rollback-requested marker that serve can't act on wakes the on-demand helper the same way.
Then the gate: once every
listener is bound (`OnReady`) jarvisd polls its own config listener's `/health` (admin's if config is
disabled); success within `JARVIS_UPGRADE_GATE_TIMEOUT` (default 2 m) records `succeeded` in
`<home>/updates/last-upgrade.json` and clears the marker. Timeout → serve stops, the DB is closed, and
rollback runs (in process if writable, else exit 75 for the helper). Rollback copies `jarvisd.prev` back
and restores a DB snapshot **only if** that DB's goose versions differ from the recorded ones, then records
`rolled_back` with the reason. A restore discards everything written since the snapshot (the old
version's writes after staging and the new version's during its gate attempts), so the result also
records `data_since` (the marker's `snapshot_at`, or `staged_at` for markers staged before #109); the CLI
says "database restored: data written since <time> was rolled back" and the admin Updates page shows it. A swapped marker seen by another version is closed as `failed`. If the new
binary never reports anything (can't start far enough to count), the waiting CLI rolls back itself after
`2 × (gate + 15 s) + 1 m`. `jarvisd upgrade --rollback` rolls back a pending upgrade, or (no marker) just
restores `jarvisd.prev` and leaves the DB (the guard then tells you about snapshots if needed), recording
`rolled_back` in `last-upgrade.json`; under a service manager it then restarts it and waits for `/health`
(the gate timeout) before saying "jarvisd vX is up and healthy" (A10c U1, U2). Every rollback first
copies the binary it replaces to `jarvisd.rolledback` (`.rolledback.exe`; best effort, one copy, the next
swap deletes it, `install.sh --uninstall` too), so `jarvisd.prev` stays the older version and the newer
one isn't lost (A10c U4). It is for inspection or copying back by hand: a re-upgrade still downloads,
since a swap only installs what it re-verifies against the signed `SHA256SUMS` and the root helper must
not trust a bare binary. A successful upgrade or rollback of the installed service ends with
`setup-link`'s line (the admin URL, or the setup link before setup): install.sh `exec`s `jarvisd
upgrade`, so that is the script's last word too (A10c U6). Before that line it runs the doctor of the
binary now installed (`<exe> doctor --json`, so the new version's ports, not the CLI's: on a script
upgrade the CLI is the old version) and prints any failed check with its fix and "`sudo jarvisd doctor
--fix` applies the firewall fix" (A10d V1: rc3 added 7030 and the firewall didn't admit it). The admin's
Update button has no such step; its dashboard shows the doctor checks.

**What a root rollback trusts.** Only paths derived from the executable and `--home`: the marker is in the
data dir, which the service account writes. Every rollback, in process or by a helper, puts the binary back
through one function (`restorePrevBinary`): it restores `<exe>.prev` (never the marker's `prev`) and keeps
the replaced binary as `jarvisd.rolledback`. The in-process `Rollback` (serve with a writable binary, or
`sudo jarvisd upgrade --rollback`) also restores only snapshot entries naming a regular `*.db` directly in
the home from a regular file directly in `backups/` (neither a symlink), and creates its temporaries in the
data dir (`*.tmp`, `*.restore`) fresh with `O_EXCL` instead of writing through whatever is at that name
(fixed 2026-10-08 with A10c U4; before, the marker's `prev` was copied over the root-run binary). The
helpers below go further: they never touch a database, and read the home only through an `os.Root`.

**Downgrade guard.** Before migrating, every module's (and the queue's/scheduler's) applied goose versions
must all be migrations this binary has: "unknown" rather than "higher", since out-of-order migrations are
allowed. Otherwise serve refuses with the module, the unknown versions, and how to recover (reinstall the
newer version, or restore a snapshot from `<home>/backups`); `serve --allow-downgrade` runs anyway.
Settings tables (`goose_*_settings`) are not checked.

**Verified.** Unit tests: minisign against a real project-key signature (node-setup v0.3.1 checksums) and
an independent implementation's legacy + prehashed vectors (aead.dev/minisign, throwaway key); fake GitHub
over httptest for stage and refusals (unsigned, wrong key, other tag in the comment, default comment, bad
checksum, wrong version); swap, re-verification of tampered staged files, the pre-start downgrade refusal,
crash-loop and gate rollbacks with and without DB restore, the Windows rename-aside path, snapshot pruning,
`VerifyDir`; runner and db downgrade guard; admin routes with a fake restarter. `scripts/upgrade-e2e.sh
user` passed twice on the dev box (systemd --user, throwaway home and ports): CLI upgrade, a crashing release
rolled back after 2 failed starts, the admin button, the restart button, manual rollback. CI job `upgrade`
runs the same script in `system` mode (the root `ExecStartPre` helper path). The release `verify` job
checks the signature with each OS's own binary (`jarvisd upgrade --verify-dir`).

**Integration with the install scripts (2026-10-07, §8.3).**
- *Flat release directory.* `JARVISD_RELEASE_BASE=<URL|file URL|path>` points `jarvisd upgrade` (and
  `--check`) at a directory holding `SHA256SUMS`, `SHA256SUMS.minisig` and the archives, with no API
  (`update.Source.Base`, `internal/update/flat.go`): the releases are the tags in the archive names
  `SHA256SUMS` lists (`jarvisd-<tag>-<os>-<arch>.tar.gz|.zip`), newest or `--version`; archive sizes
  from a HEAD / `stat` when cheap (else only checksummed). The signature check is unchanged and
  mandatory: a directory without `.minisig` is "no SHA256SUMS.minisig …; jarvisd only installs signed
  releases". Local paths are read only for a `Base` source, never from GitHub asset URLs. The admin
  button keeps using the API. This is what a script re-run hands over to.
- *Which service.* No `--user` needed: `service.Open` on Linux falls back to the `--user` unit when no
  system unit exists, and the home comes from the installed unit's `--home`. `--user` remains for the
  rare box with both.
- *Free-disk preflight* (`update.CheckDisk`, in `Stage` before anything is downloaded, so the admin
  button gets it too): the home needs max(3 × archive, archive + current binary) + every `*.db` and
  its `-wal`; the executable's directory needs 2 × the current binary (new + `jarvisd.prev`). An
  unknown archive size counts as the current binary; a filesystem whose free space can't be read is
  not checked. Error: "not enough free disk space in <dir>: the upgrade needs about N MB there (…),
  M MB is free; free some space and try again".
- *macOS firewall after a swap.* socketfilterfw keys its allow entry on the code signature. Release
  builds are Developer ID-signed (§8.4), whose designated requirement (identifier
  `net.jarvisautomation.jarvisd` + team) is the same in every version, so the entry carries over and
  this guard finds nothing to do; an ad-hoc build (dry run, source build) gets a new signature every
  build. `jarvisd upgrade` (and `--rollback`) checks the doctor's firewall checks before
  the swap; if the old binary was admitted and the new one isn't, it runs their `fix_cmds` as root
  (`sudo jarvisd upgrade`, which launchd installs need anyway), else prints the command. A fix the
  operator declined at install stays declined.

**The privileged helper (ID11, 2026-10-07).** One code path, `update.PrivilegedStep`, for all three
helpers. It acts on the marker only:

- `staged` → the verified swap below → marker `swapped` → (on demand) restart jarvisd. Any refusal closes the
  upgrade as `failed` with the reason in `last-upgrade.json`; the binary is untouched.
- `rollback_requested` → copy the binary's own `jarvisd.prev` back, keeping the replaced one as
  `jarvisd.rolledback` (nothing else) → marker `binary_restored` → restart jarvisd. The restarted,
  unprivileged jarvisd sees `binary_restored`, restores the database snapshot when migrations ran (with the
  same snapshot-entry checks as any `Rollback`), records `rolled_back` and carries on serving. (Before ID11
  the root pre-start did the database part too; it now never touches a database.) A helper swap, like
  `Swap`, deletes a stale `jarvisd.rolledback`.
- *Rolling back to v0.1.0-rc5 or older.* Those releases don't know `binary_restored` (they would leave it
  forever, and their `sudo jarvisd upgrade --rollback` refuses an unknown state). `Stage` now sets
  `from_finishes_restore` in the marker when the staging jarvisd is the binary a rollback would restore
  (not for `jarvisd upgrade --bin <other>`); a marker without it, i.e. one staged by rc5 or older, makes
  the helper restore the binary but leave `rollback_requested`, which the restored release logs as needing
  administrator rights and its own `sudo jarvisd upgrade --rollback` finishes (database, result). The flag
  only chooses between those two states, so a forged one gains the service account nothing. Note the
  pre-start line now passes `--owner`, which rc5 and older reject: under a restored old release the
  `ExecStartPre` fails harmlessly (`-`), so the operator command is the way to finish there too.

*Why these designs.* macOS: a second, root LaunchDaemon rather than running the main daemon as root and
dropping privileges (which would put the whole server one bug away from root) or a setuid wrapper.
`QueueDirectories` is level-triggered (launchd keeps starting the job while the directory is non-empty),
so a wake-up can't be lost the way an edge-triggered `WatchPaths` event can, and an unprivileged process
can create the trigger without any IPC the helper would have to authenticate; the request files carry no
data, the helper deletes them first and reads only the marker. Windows: a demand-start LocalSystem
service rather than a scheduled task, because the SCM's per-service DACL can grant exactly "start" to
the `NT SERVICE\jarvisd` SID (a task's permissions can't be scoped that narrowly without also allowing
it to be read and changed), and the SCM gives the helper a supervised lifetime, a log and `sc query`.
Order on both: swap first (rename over the running binary on unix; Windows renames the running exe
aside), then restart, so jarvisd is never started half-swapped; a jarvisd waiting for the helper during
its own start sees the marker move on and exits 75 itself (Windows can't deliver a stop to a service
that is still starting).

*The untrusted-input boundary.* Everything in the home was written by the service account; the helper
runs as root/LocalSystem:

- Its inputs are only its own command line (from the unit / plist / SCM entry, root-owned) and the files
  in the home. It does not read `<home>/jarvisd.env` or `/etc/jarvisd/jarvisd.env` (`--prestart`/`--helper`
  are handled before bootstrap), and execs nothing but `/bin/launchctl` and `socketfilterfw` by absolute
  path; launchd gives it the system `PATH`, a root-owned log (`/Library/Logs/jarvisd-updater.log`) and `/`
  as working directory; the Windows helper logs to `jarvisd-updater.log` next to the binary, never into
  the home (a junction there could aim a SYSTEM write anywhere).
- The home is opened once as an `os.Root`; every read, write, rename and delete goes through it, so no
  symlink, junction or `..` inside the home can reach outside it. The home itself must be a plain
  directory (`Lstat`: not a symlink, junction or reparse point; same file as the opened root) and, on
  unix, owned by `--owner` (root-owned homes are refused even without it).
- Files it reads must be regular, have exactly one link (macOS lets anyone hard-link a file they can't
  write; `nlink` via `fstat` / `GetFileInformationByHandle`) and stay under a size limit (marker 1 MiB,
  `SHA256SUMS` 1 MiB, signature 64 KiB, archive 4 GiB). A marker that doesn't parse is reported without
  echoing its content.
- The marker only selects a release. `exe` must equal the helper's own executable; the archive name is
  derived from `to_version` and the platform (any other `asset`, a traversal, a non-version `to` is
  refused); `archive`/`sums`/`sig`/`prev`/`snapshots` paths in the marker are ignored.
- `SHA256SUMS` and its signature are verified with the keys compiled into the **running** helper (never
  the staged binary), the trusted comment must name `to_version`, and `to_version` must be strictly newer
  than the helper's own version (a non-release `dev` helper refuses everything).
- The archive is copied out of the home into a fresh `O_EXCL` temp file in the binary's directory
  (root-owned) and hashed there; that private copy is what gets unpacked, so the service account can't
  swap the file between the check and the extraction.
- What it writes in the home (marker, result) is created `O_EXCL` after removing any existing temp name,
  `fchown`ed to the home's owner through the descriptor, then renamed into place: a planted symlink or
  hard link is replaced, never written through.
- What the service account can still do, by design: ask for an upgrade to any **newer signed** release
  (what the admin button does), make the helper refuse (fail its own upgrade), or request a rollback,
  which restores `jarvisd.prev`, the release the administrator had installed before. It can't install
  an unsigned, foreign-signed, older or tampered binary, or make the helper read or write outside the home.

**Verified (ID11).** Unit tests (`internal/update/privileged_test.go`, run on all three OSes in CI's
platform tests): privileged swap; refusals of a tampered archive, tampered `SHA256SUMS`, wrong key,
same/older version, a `dev` helper, forged markers (other exe, asset traversal, other platform, non-version
`to`), a hard-linked staged file, an oversized/garbled marker; a symlinked home, a home owned by another
uid, a relative home; symlinks out of the home for the archive, the staged directory and the marker; a
planted symlink/hard link at the temp names (never written through); rollback ignoring a forged `prev`
and leaving the database to the unprivileged finish; request drain not following symlinks. Windows-only:
a junction home and a junction staged directory are refused; the updater's SDDL parses and gives the
service SID exactly query config + query status + start. Rendering goldens for the updater plist and the
unit's `--owner`; the launchd manager installs, reinstalls, reports and removes the helper. Admin: with a
helper the button is offered (`can_apply`, `self_update`), stages, wakes it and doesn't restart by
itself; a refusal fails the job with the helper's reason. Serve's start step waits for the helper and
finishes a helper-begun rollback (and a helper rollback to a pre-ID11 marker is left for the operator's
`--rollback`, keeping `jarvisd.rolledback`: `privileged_compat_test.go`). CI job `upgrade` now runs on macos-14 and windows-latest too
(`scripts/upgrade-helper-e2e.sh`, releases signed by `scripts/testsign` with a throwaway key): install from
`/usr/local/bin` / `%ProgramFiles%\jarvisd`, `service status` names the helper; admin button → swapped by
the helper, `jarvisd.prev` kept, result owned by the service account (macOS); hostile staged upgrades
planted by the service account (older signed release, newer signed list over another archive, archive
symlinked to the root-owned binary on macOS) are refused and the binary stays; a crashing release is
swapped in, crash-loops, and the helper restores the binary while the restarted old version records
`rolled_back`; a further upgrade succeeds; uninstall removes the helper. Ubuntu keeps running
`scripts/upgrade-e2e.sh system` (now through the hardened pre-start). Green on PR #4, and again after the re-port on PR #7 (run 37850324978, every job incl. the 3-OS `upgrade` and `install` matrices). Finding: on GitHub's
macOS images Homebrew makes `/usr/local/bin` writable by the runner user, so a LaunchDaemon there swaps
in process without the helper (as on any Mac where the login user owns it); the e2e installs into a
root-only `/opt/jarvisd-e2e/bin` and asserts the service account can't write it.

**The desktop agent (2026-10-14, 01-no-cli-plan item 1.7).** `jarvis-agent` updates itself with
this package's trust root and checks (`FetchSigned`, `ExtractProgram`/`ExtractTree`, the same
`SHA256SUMS` and signature), to the version of the jarvisd it is signed in to; no privileged
helper, since the agent's copy is the user's own. See [agent/DESIGN.md §13 "Self-update"](../agent/DESIGN.md).

**Not done / follow-ups.** `jarvisd backup` as its own command; a binary that passes `version` but dies
before serve counts its start relies on the waiting CLI (or, from the admin, the operator) to roll back; a
helper rollback to v0.1.0-rc5 or older needs the operator's `sudo jarvisd upgrade --rollback` (above).

**Re-port (2026-10-08).** The first ID11 build (`d2841e1`, `9a4b71c` on `ci/update-helper`, CI green) was
never merged: its merge targeted an empty branch. Meanwhile main gained the root-rollback hardening (paths
only from the exe/`--home`, `O_EXCL` temporaries, snapshot-entry checks), `jarvisd.rolledback`, the doctor
and admin URL after an upgrade, and rc1–rc5 were released. Re-ported on `ci/update-helper-2`, keeping both:
one `restorePrevBinary` for every rollback (main's `<exe>.prev`-only rule plus `.rolledback`), the helper's
`os.Root`/single-link/copy-then-hash/strictly-newer core unchanged, `RestorePrevious` keeps main's
signature (records `rolled_back`), the CLI's helper path ends with the doctor and the admin URL like the
in-process one, and the compatibility rule for rc5-and-older markers above (new: the first build assumed
no pre-ID11 release existed).

**An upgrade ends with the new version's service definition (2026-10-08, A10e).** Upgrading a real Mac
from rc4 to rc6 by re-running rc6's `install.sh` under sudo left it without the updater LaunchDaemon
(`service status`: `updater: none: run sudo jarvisd service install again`): the script handed off to
the *installed* (rc4) binary's `jarvisd upgrade`, which swaps and restarts but never re-registers the
service, and only `service install` writes the helper (and the Linux unit's `ExecStartPre`, which gained
`--owner` in rc6). Fix, the same on all three OSes, with the decision in the *new* binary (the old one
can't know what the new one writes):
- `service status` compares the installed definition with what this build's `service install` renders
  for the same binary path, home and account (systemd: the unit file byte for byte; launchd: both plists,
  a missing updater plist is stale; Windows: the jarvisd service's command line and account, and the
  `jarvisd-updater` service's command line and LocalSystem account) and reports `definition_stale` /
  `stale_reason` in `--json`, plus a `definition: outdated: …` line.
- `service install` without `--home` keeps the installed service's home (it used to fall back to the
  default), and on macOS without `--run-as` the account in the installed plist (before `$SUDO_USER`), so
  a re-run is a pure refresh: data, home, account, env file and firewall rules stay.
- `install.sh` / `install.ps1` no longer `exec` the upgrade: they run it, check `$BIN version` is the
  new one, then run the new binary's `service status --json` and, when stale, its `service install`
  (`Updating the jarvisd service definition …`). The "already installed and running" re-run does the same
  check, so re-running the current script on a box upgraded the old way repairs it.
- `jarvisd upgrade` itself (from this version on, as the *old* binary of the next upgrade) does the same
  after a successful upgrade (`refreshDefinition`): with root (or `--user`) it runs the new binary's
  `service install`; without (the admin's or a helper-driven upgrade) it prints the stale reason. The
  definition refresh restarts jarvisd a second time; it only happens when something differs.
- An upgrade started from the admin page (2026-10-13, [01-no-cli-plan](01-no-cli-plan.md) item 1.3):
  the unprivileged service can't write its definition, so the **privileged helper** refreshes it.
  Right after a verified swap (never after a rollback) it runs the binary it just installed:
  `<exe> upgrade --refresh-definition --home <home>` (internal; handled before bootstrap, so no env
  file is read; refuses without root/Administrator). That binary compares each definition with what
  it renders for the binary path, home and account the installed one already names (it refuses a
  definition that runs another binary or home), rewrites only what differs (temp file + rename) and
  prints what it changed as JSON for the helper's log. Per OS:
  - *Linux* (decided Q7: the earlier "not worth the risk" is overridden for this case only): the root
    `ExecStartPre` writes the unit but doesn't reload systemd inside jarvisd's own start job (a reload
    there re-reads the command lines of the job in progress). It queues `systemd-run --no-block
    --unit=jarvisd-daemon-reload --property=After=jarvisd.service systemctl daemon-reload`, which runs
    once the start is over; the new unit applies from the next start. If the queueing fails the unit is
    still written and the log says to run `sudo systemctl daemon-reload`.
  - *macOS*: a rewritten jarvisd plist makes the helper restart jarvisd with `bootout` + `bootstrap`
    instead of `kickstart -k` (which keeps the loaded plist), so it applies at once. The updater's own
    plist is written but applies when launchd next loads it (at boot, or the next `service install`):
    the updater can't boot itself out and back in.
  - *Windows*: `UpdateConfig` on the jarvisd service (applied by the helper's restart) and, through
    `installHelper`, on `jarvisd-updater` (applied at its next start). Nothing in the home is touched
    (no `icacls`, no env file).
  A refresh that fails is logged and the upgrade stands; `service status` still says outdated. After a
  rollback the definition stays the newer version's (the restored binary's `service status` may say
  outdated; the next upgrade refreshes it). Not covered: a jarvisd that swaps itself in process
  (unsupervised, `--user`, or a Mac whose `/usr/local/bin` the login user owns) has no root to write
  a system definition.
- CI `install` job (all three OSes): builds `v0.0.0-old-ci` from the `v0.1.0-rc4` tag (no updater, unit
  without `--owner`), installs it, checks this build's `service status --json` says stale, re-runs the
  script with `…/next` and asserts the healthy upgrade, the "Updating the jarvisd service definition"
  line, the helper (the `--owner` ExecStartPre; the loaded `jarvisd-updater` LaunchDaemon with the
  runner account; the `jarvisd-updater` Windows service) and `definition_stale: false`.

**Shutdown log noise (2026-10-08).** A restart logged `level=ERROR msg="settings: read failed; using
default" key=… err="…context canceled"` for several keys: reads cut short by the stop. The settings getter
now logs a read whose context ended (or a `context.Canceled`) at debug, and the logging handler, once
serve's context is done (`logging.SetShuttingDown`), downgrades any ERROR record whose error attribute
(or its text, when a driver flattened it) is `context.Canceled` / `context.DeadlineExceeded` to DEBUG,
which covers the queue, scheduler, engines and request handlers without touching each call site. A real
error during shutdown stays ERROR.

### 8.3 I2, I3, I4 as built (2026-10-07)

Code: `internal/doctor/{doctor,checks,backends,firewall,command_*,owner_*}.go`,
`cmd/jarvisd/{doctor,uninstall,setup}.go`, `internal/platform/service/purge.go`,
`scripts/install.sh`, `scripts/install.ps1`; CI job `install` (ci.yml); release step "Add the
install scripts" (release.yml).

**Doctor (I2).** A `Check` now carries `fix_cmds` (argv lists, no `sudo`); `fix` is rendered
from them (`sudo` + shell quoting on unix, verbatim + "(from an Administrator prompt)" on
Windows). Only the firewall checks set them, and only for a `PrivateLAN` (private IPv4, no
wider than /8). `jarvisd doctor --fix` refuses without root / an elevated token, runs each
distinct command once (stops at the first failure), then checks again; with `--json` the
progress goes to stderr. Per backend, everything is tagged so uninstall finds it:

| Firewall | Fix | Removed by `service uninstall` |
|---|---|---|
| ufw | `ufw allow from <lan> to any port <list> proto tcp\|udp comment jarvisd` (idempotent) | each `user.rules` tuple with the hex `jarvisd` comment → `ufw delete allow from … port … proto …` |
| firewalld | `--new-service=jarvisd` (if missing), `--service=jarvisd --add-port=…` per port, one rich rule `source address=<lan> service name="jarvisd" accept`, `--reload`; the check now also reads rich rules and the service's ports | rich rules naming the service, `--delete-service=jarvisd`, `--reload` |
| macOS | `socketfilterfw --add` + `--unblockapp` on the binary (block-all is left to the user, noted) | `socketfilterfw --remove` if listed |
| Windows | `delete rule name=all dir=in program="<exe>"` when any rule names the exe (a "Cancel" block rule beats any allow), then `add rule name=jarvisd … profile=private remoteip=localsubnet`; netsh gets its command line verbatim (`SysProcAttr.CmdLine`) | `delete rule name=jarvisd` if it exists |

New checks: **ports** (fail): a TCP port answers but its HTTP `/health` lacks `Server: jarvisd`
(every jarvisd listener now sends it, `httpx.ServerName`); the broker's ports count as
foreign only when no HTTP listener is jarvisd's; fix names `ss`/`lsof`/`Get-NetTCPConnection`.
**data directory** (warn): home not 0700, `jarvis.db*`/`setup-token` not 0600, or files owned
by another account than the home (a `sudo jarvisd serve`); unreadable as a plain user is
"OK, run sudo to check" (`Options.Home`; the admin's in-process doctor passes none).
**legacy stack** (warn): running legacy containers that publish a jarvisd port, or any
while the ports check failed (host-network stacks publish nothing), or that hold GPU memory;
infra-only containers and a leftover `~/.jarvis/compose` are OK. Fix: `docker update
--restart=no` + `docker stop`, and `systemctl --user disable --now jarvis-admin.service`.
*Legacy* (`doctor.LegacyContainer`, revised 2026-10-07 after the prod survey, cutover-runbook
§1): named `jarvis-*`, or by Compose labels in project `jarvis` (the admin installer pins
`name: jarvis` in `~/.jarvis/compose`; on prod that project also runs `llama-server`,
`llama-server-bg`, `llm-proxy-worker` — ~40 GB of VRAM — and `go2rtc`), in a `jarvis-*`
project (a source checkout's per-service projects such as `jarvis-llm-proxy-api`'s
`llm-proxy-*`; the dockerized node's `jarvis-node`), or in any project whose
`working_dir` is `…/.jarvis/compose` (installs from before the pin, project `compose`).
Anything else (plex, a user's own projects) is never touched; the scripts apply the same rule.
**gpu memory** (Linux + nvidia-smi, info): `--query-compute-apps` per process, sorted by
`/proc/<pid>/cgroup` (which names the container's ID) into the legacy containers' share
(reported, and warned about, under "legacy stack"), jarvisd's own engines (a `jarvisd`
ancestor in `/proc/<pid>/stat`; not reported) and other programs (named, "in a Docker
container" when the cgroup says so — the admin's in-process doctor has no docker access).
The llm module's fit verdicts already count the remainder as "other programs".
**network profile** (Windows, warn on Public) and **sleep** (macOS, `pmset -g` sleep > 0).
**env file** (warn): the env file a plain user can't read (the system unit's 0640 file) is
now a check pointing at `sudo jarvisd doctor` instead of a stderr warning. Not done:
"unsupervised" (info), and `doctorPorts` stays in `cmd/` (the admin uses `doctor.Exposure`).

**Uninstall / purge.** `jarvisd service uninstall [--purge [--yes]] [--keep-firewall]`:
removes the definition, then the tagged firewall rules (as root/Administrator; otherwise it
prints the removal commands), also when the service was already gone. `--purge` first shows
what goes (home with its size, `/etc/jarvisd`, the `jarvisd` account on Linux system mode)
and needs the home path typed back (or `--yes`; no terminal and no `--yes` refuses before
anything changes). `CheckPurgeHome` refuses a relative path, a root, a user's home, any
`.jarvis`, and a directory neither named for jarvisd nor holding `jarvis.db`. Binaries are
the scripts' to remove (a running `jarvisd.exe` can't delete itself).

**`jarvisd setup-link`** prints the link + token from `<home>/setup-token` (the scripts run
it with sudo for a system home), else the admin URL. `--url` prints the URL alone (machine
output for the GUI installers, 01-no-cli-plan item 1.2); `--qr` adds a QR code of it in Unicode
half blocks (`internal/platform/qrterm`: black on white with ANSI colours on a terminal, plain
blocks otherwise; light-on-dark under `NO_COLOR` or a Windows console without VT). The scripts
pass `--qr` when `jarvisd help` mentions it, so an older pinned release still prints its link.
**`jarvisd install-from-app`** (2026-10-13, [01-no-cli-plan](01-no-cli-plan.md) item 1.10) is the
one privileged call every GUI installer makes: the macOS app (`do shell script "<bundle>/jarvisd
install-from-app --run-as <user>" with administrator privileges`), the Windows installer (`[Run]
"{app}\jarvisd.exe" install-from-app --url-file <tmp> [--no-firewall]`, Finish opens the URL from the
file) and the `.deb` (`scripts/packaging/deb/server/postinst`: `/usr/lib/jarvisd/jarvisd install-from-app
--qr --open --allow-no-service`). It needs root / an elevated token. Run from anywhere but the service's
binary path (`/usr/local/bin/jarvisd`, `%ProgramFiles%\jarvisd\jarvisd.exe`, or `--bin`), it puts
itself there unless that path already holds this version or a newer one (a self-updated install, or
a `.deb` whose package copy went stale: kept); replacing an older one snapshots the databases and
keeps it as `jarvisd.prev`, as an upgrade does. Then it hands over to the binary at that path, so
the definition is written by the version that runs. That one refuses a fresh install whose ports
another program holds (the doctor's message, for the installer to show), runs `service install`
(skipped on a re-run when this version already runs healthy from a current definition, as the same
account, so a re-run restarts nothing), applies `doctor --fix` unless `--no-firewall` (a failure is
a warning), waits up to a minute for the setup token, and prints only the URL to open on stdout
(the setup link, or the admin URL once an admin exists); progress goes to stderr, `--qr` adds the
setup message and a QR code there, `--allow-no-service` stops after placing the binary when no
service manager runs (a container). `service status --json` now also reports the service's
`account`. CI job `install-from-app` (3 OS, `scripts/install-from-app-e2e.sh`): fresh install
(setup link, ufw rule on Ubuntu, LaunchDaemon as the runner user, the updater service on Windows),
a no-op re-run with the same link, a newer installer (replaced, `.prev`, snapshot, restarted on
it), an older one (newer kept), uninstall. The `.deb`'s uninstall hooks came with item 2.4 (below).

**The Debian/Ubuntu packages** (2026-10-14, [01-no-cli-plan](01-no-cli-plan.md) item 2.4; names
decided by the user, [decision](../decisions/2026-10-14-deb-packages.md)):
`jarvis-automation-server_<tag without v>_<arch>.deb` (jarvisd) and
`jarvis-automation-agent_<tag without v>_<arch>.deb`, amd64 and arm64, built by
`scripts/build-debs.sh` with nfpm pinned at v2.48.0 (`go run`, nothing to install) from
`scripts/packaging/deb/{server,agent}.yaml`. The package version is the tag with its first `-` as
`~` (`v0.1.0-rc1` → `0.1.0~rc1`, so a prerelease sorts before its release); the file names keep the
tag's spelling. Both are lintian-clean at `--fail-on error,warning` (overrides: the hardening and
spelling tags a static Go binary can't satisfy, and prerm's fallback `systemctl`).

- **Server, bootstrap layout:** dpkg owns `/usr/lib/jarvisd/jarvisd`, the menu entry "Jarvis
  Automation Server" and its icon, never the binary that runs. `postinst configure` runs
  `install-from-app --qr --open --allow-no-service`, so the binary in `/usr/local/bin` is the
  updater's (a newer self-updated one is kept through reinstalls, upgrades and downgrades of the
  package), the unit is registered, the firewall opened for the LAN only when ufw or firewalld is
  active (Q4, tagged `jarvisd`), and the setup link and QR code printed. `--open` (Linux) opens
  the setup link, never the admin URL, in the browser of the active local graphical logind
  session: `runuser` to that user, then `systemd-run --user` on their session bus (KillMode=process,
  so the browser outlives xdg-open and lives in the user's manager, not in packagekitd's cgroup);
  without a user manager, `setsid xdg-open` as the user. No such session (headless, SSH): nothing.
  The menu entry runs `/usr/lib/jarvisd/open-setup`: `pkexec jarvisd setup-link --url` (polkit asks
  for an admin password, since the link holds the root-only token), then `xdg-open` as the user;
  it is the fallback when the install couldn't open the browser.
- **`prerm remove`** runs `jarvisd service uninstall` (the unit and the tagged firewall rules go,
  the data, `/etc/jarvisd` and the `jarvisd` account stay; if it fails, the unit is taken down by
  hand so the package can always be removed), then deletes `/usr/local/bin/jarvisd{,.prev,
  .rolledback,.new}` and `/usr/local/lib/jarvisd` and says how to purge. An upgrade or reinstall
  does nothing in prerm. **`postrm purge`** deletes `/var/lib/jarvisd`, `/etc/jarvisd`, the `jarvisd`
  user and group, and any ufw or firewalld rule still tagged `jarvisd` (in case the removal couldn't
  run jarvisd). Decided Q6: remove keeps data, purge deletes it. The firewall rules go on remove,
  as `install.sh --uninstall` does: no hole stays open with nothing listening, and a reinstall adds
  them back.
- **Agent (Q5):** the package installs nothing per user: `/usr/lib/jarvis-agent/jarvis-agent`,
  the menu entry `net.jarvisautomation.agent.desktop` (also the `x-scheme-handler/jarvis-agent`
  handler; byte-equal to `install.MenuEntry` for that path, a unit test keeps them so) and the
  hicolor icon; dpkg's triggers refresh the menu and MIME caches. A person's first launch from the
  menu runs `start`, which sets them up (`SetsUpOnFirstLaunch`: the per-user copy in
  `~/.local/lib/jarvis-agent`, their own menu entry, which shadows the system one, login item, URL
  handler) and opens the setup page. Removing the package removes the system pieces; per-user
  copies stay, and `postrm` says how each person removes theirs ("Remove Jarvis Automation Agent"
  on its setup page, or `~/.local/lib/jarvis-agent/jarvis-agent uninstall --purge`). The menu entry
  `install` writes now names the icon (`Icon=net.jarvisautomation.agent`) and has `Keywords`.
- **CI job `deb`** (`scripts/deb-check.sh`, as root on ubuntu-latest with ufw on): install (setup
  link printed, service active, `/health`, binary in `/usr/local/bin` and not dpkg's, tagged ufw
  rules), the menu entry's link under a clean environment, a reinstall that restarts nothing, an
  upgrade (`.prev` kept), a stand-in self-updated binary kept through a reinstall and a downgrade,
  remove (unit, binaries and rules gone; data and account kept), reinstall onto kept data (same
  link), purge (data, account, a stray tagged rule, all gone); the agent's menu entry and MIME
  cache, a test user's first launch with a scratch HOME and a private D-Bus (`dbus-run-session`;
  a fake `xdg-open` records the setup page, which answers 200), remove (the user's copy stays), and
  that user's `uninstall --purge`. The same script passes in an `ubuntu:24.04` container booting
  systemd (`--privileged`, its own network namespace). Not covered by CI: App Center/GNOME
  Software, the polkit dialog and a real browser opening (user sign-off, plan §5 phase 4).
- **In the release** (PR #163): `release.yml`'s `package` job builds both packages for amd64 and
  arm64 from the same linux binaries as the archives, before `SHA256SUMS` is written, so the one
  minisign signature covers them (`upgrade --verify-dir` checks them in `verify`). `verify`
  lintians them and, on the amd64 and arm64 runners, installs the server package with apt, checks
  the service and `/health` at the release's version, and purges it. The release notes point
  Debian/Ubuntu users at them.

**The Windows installers** (2026-10-14, [01-no-cli-plan](01-no-cli-plan.md) item 2.3;
[decision](../decisions/2026-10-14-windows-installers.md)): `Jarvis Automation Server Setup <tag
without v>.exe` (jarvisd, per machine, UAC) and `Jarvis Automation Agent Setup <tag without v>.exe`
(the desktop agent, per user, no UAC), unsigned, built with Inno Setup (pinned at 6.7.1, installed
with choco on the windows runner) by `scripts/build-windows-installers.sh` from
`scripts/packaging/windows/{server,agent}.iss` (shared `common.iss` and `common-code.iss`). Both stay thin: each runs its
program's own command from the payload in `{tmp}` in `PrepareToInstall`, before Setup installs any
file, so a failure stops Setup with the command's message and leaves nothing behind.

- **Server:** `jarvisd install-from-app --bin "%ProgramFiles%\jarvisd\jarvisd.exe" --url-file
  <tmp>` (plus `--no-firewall` when the box is unticked). That places the binary where the updater
  swaps it, keeping a newer one (a self-updated install survives an older installer), registers
  the service and its updater, refuses ports another program holds, and writes the setup link.
  The wizard has one Tasks page: ☑ "Let phones, voice nodes and other computers on my local
  network reach Jarvis Automation" (`doctor --fix`: the rule is now `profile=private
  remoteip=localsubnet`, so the local network only), ☐ a desktop link. The Finish page opens the
  link in the user's browser (`runasoriginaluser`); the Start menu gets "Jarvis Automation
  Server", an Internet shortcut to `http://localhost:<admin port>/` (localhost, not the LAN address
  the link uses, which can change). Data stays in `%ProgramData%\jarvisd`, so an upgrade keeps it.
  Uninstall (Apps & features) runs `jarvisd service uninstall` (the service, the updater and the
  firewall rule go) after asking "Also delete Jarvis Automation's data?", default **No** (Q6);
  Yes adds `--purge --yes`. A silent uninstall keeps the data unless given `/PURGE`. The program
  folder goes with everything the updater kept in it.
- **Agent:** `jarvis-agent install --bin "%LocalAppData%\Programs\Jarvis Automation
  Agent\jarvis-agent.exe" --no-start [--desktop-shortcut=false]`. `install --bin` is new: run from
  another copy, it puts that copy at the path unless the same or a newer release is there
  (`install.Place`: an agent that updated itself is kept; an older one, a dev build or one that
  doesn't run is replaced, kept as `jarvis-agent.prev.exe` after the running agent is asked to
  quit), then hands over to the binary at the path with the same arguments. That one does the
  usual per-user install: HKCU Run, Start menu and desktop shortcuts, the `jarvis-agent://`
  handler, the browsers' native-messaging host. The Finish page runs `start` (the agent, or its
  setup page on a computer not added yet); a silent install runs `start --login` instead (running
  if set up, else waiting for setup in its notification-area icon). Uninstall runs `jarvis-agent
  uninstall` after asking "Also remove your Jarvis Automation Agent settings and sign-in?",
  default No (`--purge` on Yes, or `/PURGE` when silent).
- **No console window.** `jarvis-agent.exe` stays a console program, so its CLI, `enroll`'s
  password prompt and the browsers' native-messaging pipes work as before. The installer adds
  `jarvis-agentw.exe` (`cmd/jarvis-agentw`, built with `-H=windowsgui`; the build script checks the
  PE subsystem of both): a launcher that starts the `jarvis-agent.exe` beside it with the same
  arguments in a console without a window, then exits. `install` points the Run key, the
  shortcuts and the URL handler at it when it is beside the agent, and at the agent otherwise.
  The detached start `start` and `restart` use is now `CREATE_NO_WINDOW` without
  `DETACHED_PROCESS`, so the agent's own console children (the Python sidecar, uv) share its
  hidden console instead of each opening a window.
- **The uninstall entry's version.** Setup records the version of the program that runs (its
  `version`, at the end of Setup), which differs from the installer's when a newer one was kept.
  After a self-update, the agent rewrites `DisplayVersion` in `HKCU\…\Uninstall\net.jarvisautomation.agent_is1`
  and jarvisd's updater (LocalSystem) in `HKLM\…\Uninstall\net.jarvisautomation.jarvisd_is1`, after a
  swap or a rollback alike. Neither creates the entry when no installer made it.
- **CI job `inno`** (windows-latest, `scripts/inno-check.sh`): installers at v0.0.1 and v0.0.2 and a
  v0.0.3 stand-in for self-updated programs, installed silently (`/VERYSILENT`) for real. Server:
  service and updater registered, `/health`, the binary in Program Files, the firewall rule
  (private, LocalSubnet), the Start menu link, the setup link, `DisplayVersion`; an upgrade
  (`.prev`, same link, version); the stand-in kept by a re-run of the older installer (and its
  version recorded); uninstall (services, rule, folder, link gone; `jarvis.db` kept); a reinstall
  onto the kept data (same link); `/PURGE` (data gone). Agent: the Run key, handler and both
  shortcuts going through the launcher, the agent started, the launcher passing its arguments on,
  `DisplayVersion`; upgrade, stand-in kept, uninstall (settings kept), `/PURGE`. The agent-upgrade
  and upgrade-helper e2e jobs check that a self-update and the updater rewrite `DisplayVersion`.
  **Not covered by CI:** SmartScreen, the UAC prompt, the wizard's pages, a browser opening, the
  tray icon, and whether a console window flashes (user sign-off on a Windows PC).
- **In the release** (PR #165, held for review: release signing): `release.yml`'s
  `windows-installers` job (windows-latest, Inno Setup pinned) builds them from the run's own
  windows binaries plus the launcher, named `Jarvis-Automation-Server-Setup-<v>.exe` and
  `Jarvis-Automation-Agent-Setup-<v>.exe` (GitHub turns spaces in asset names into dots), before
  `SHA256SUMS` is written, so the one minisign signature covers them. `verify` on Windows checks
  them with `upgrade --verify-dir`, then installs each silently (the server's `/health` at the
  release's version, the agent's Run key through the launcher) and uninstalls each with `/PURGE`.
- **SmartScreen.** The installers aren't code-signed (decided, DESIGN §13 Q3). The text for the
  download page, the release notes and the docs:

  > **Windows may warn you.** When you open the installer, Windows may say *Windows protected your
  > PC*. Jarvis Automation is safe and open source; Windows shows this for any installer that
  > isn't signed with a paid code-signing certificate, which we don't buy. Click **More info**,
  > then **Run anyway**. To check the file first, compare its SHA-256 with `SHA256SUMS` on the
  > release page (signed with the project's minisign key).

**`jarvisd help`** prints the usage and exits 0; the scripts grep it for an `upgrade` command.

**`install.sh` (I3)** — POSIX sh, ~200 lines at the time (~420 now), shellcheck clean. Flags: `--version`, `--user`,
`--yes`, `--stop-legacy`, `--force`, `--uninstall [--purge]`, `--base-url` (or
`JARVISD_RELEASE_BASE`: a flat directory holding `SHA256SUMS` and the archives). Flow:
OS/arch map (Intel Mac and non-systemd Linux refused) → `SHA256SUMS` from
`releases/latest/download/` (no API) or the tag; the archive name in it gives the version →
if installed: same version + healthy = no-op (prints the setup link); different version and
the installed binary lists `upgrade` = `exec [sudo] env JARVISD_RELEASE_BASE=<base or empty>
jarvisd upgrade --version vX` (run, no longer `exec`, since 2026-10-08: §8.2 "An upgrade ends with…") **before anything else is downloaded** (the installed binary checks
the signature with its own key, free disk, snapshot, health gate, rollback; §8.2) → signature
(fresh install, or a jarvisd too old to upgrade itself): the key is exactly
`internal/update/key.go` `ProjectPublicKey` (no override; `TestScriptsTrustTheProjectKey` keeps
both scripts equal to it). **With `minisign` installed the signature is required**: a missing
`SHA256SUMS.minisig` or an invalid one is fatal. Without minisign: checksum only, with a warning
(`JARVISD_REQUIRE_SIGNATURE=1` refuses that). Decision: a downloaded binary can't vouch for
itself, so the first install is TLS-anchored unless the operator has minisign; every later
upgrade is verified by the running jarvisd → archive download to `$TMPDIR` or `/var/tmp`,
SHA-256 must match → the extracted binary must print the version → an installed jarvisd without
`upgrade` (pre-§8.2): the binary is renamed over the running one (`jarvisd.prev` kept in
`/usr/local/lib/jarvisd`) and the service reinstall below restarts it → fresh install: the new binary's `doctor --json` names a `ports`
check → legacy containers (the doctor's rule above)? refuse, or with `--stop-legacy` `docker
update --restart=no` + `docker stop` (never `down`/`rm`); no containers = "another program"
refusal. `--stop-legacy` also stops the legacy stack when its ports are free (its
llama-servers still hold the GPUs) and on a re-run over an installed jarvisd, and turns off the
legacy admin's **systemd user unit** `jarvis-admin.service` (7711; its reconcile runs `docker
compose up -d`): `systemctl --user disable --now` for the invoking user, under sudo for
`$SUDO_USER` via `systemctl --user -M $SUDO_USER@` (systemd ≥ 248). Limits: needs that user's
manager running (the admin's installer enables linger, so it is); when it isn't reachable but
`~/.config/systemd/user/jarvis-admin.service` exists, a warning prints the command to run as
that user; run as root without sudo, the unit is not looked for; Windows is not handled (macOS's
`com.jarvis.admin` and GPU LaunchAgents: since 2026-10-08, below) → atomic rename
into `/usr/local/bin` (`~/.local/bin` with `--user`) → `jarvisd service install [--user]`
(waits for /health) + `service status --wait 90s`; an upgrade that fails goes back to
`jarvisd.prev` → `sudo jarvisd doctor --json`: any `fix_cmds` → "[Y/n]" on `/dev/tty`
(default yes), `--yes` without a terminal, else the command is printed → `doctor`,
`setup-link`, log and manage hints. Deviations from the row: no `--channel`/`--rollback`
(ID10's rollback belongs to `jarvisd upgrade`), no GPU line, no separate HEAD size check (the
checksum covers truncation), downloads go to the temp dir rather than beside the binary.

**`install.ps1` (I4)** — Windows PowerShell 5.1. Same flow with `-Version`, `-BaseUrl`,
`-Yes`, `-StopLegacy`, `-Force`, `-Uninstall`, `-Purge` (under `irm | iex`:
`JARVISD_VERSION`, `JARVISD_RELEASE_BASE`, `JARVISD_YES=1`). Self-elevates with
`Start-Process -Verb RunAs` (re-downloading itself when run from `iex`), TLS 1.2, progress bar
off, `Get-FileHash`, `Unblock-File` on the zip and exe, `%ProgramFiles%\jarvisd\jarvisd.exe` +
machine PATH entry, `jarvisd.prev.exe` for the rollback, `throw` never `exit`. Native stderr
is read through a helper with `ErrorActionPreference=Continue` (5.1 turns redirected stderr
into error records). Uninstall retries removing the directory while the exe lock clears and
drops the PATH entry.

**Release.** A separate step after "Build and package" copies both scripts into `dist/`;
they are published as assets but kept out of `SHA256SUMS` (fetched on their own over TLS),
so a signing step over `SHA256SUMS` is unaffected.

**Verified.** CI job `install` (ci.yml) builds a release-shaped archive (`v0.0.0-ci`) plus
`SHA256SUMS`, serves it with `python3 -m http.server` and runs the scripts with `--base-url`:
ubuntu-latest (ufw enabled; a fake legacy stack — Compose project `jarvis` in
`~/.jarvis/compose` with `jarvis-config-service` on 7700 and a `llama-server`, plus a
`jarvis-admin.service` user unit (linger on) — makes the script refuse; `--stop-legacy`
stops both containers with restart policy `no` and disables + stops the unit, while `plex`
(no project) and `go2rtc` in project `cameras` keep running `unless-stopped`; a later
reinstall as root through sudo stops the re-enabled unit via `-M $SUDO_USER@`; ufw gains the `# jarvisd`
rules for the runner's 10.1.0.0/20; `Server: jarvisd` on /health; `sudo jarvisd doctor`
clean; re-run is a no-op; `--uninstall` removes unit, binary and both ufw rules and keeps
`/var/lib/jarvisd` and the account; reinstall; `--uninstall --purge --yes` removes home,
`/etc/jarvisd` and the account), macos-14 (application firewall on; after taking the app
out, doctor fails and `--fix` re-admits it; uninstall removes it from the app list; purge),
windows-latest under `powershell.exe` 5.1 (rule `jarvisd` on the exe, machine PATH, setup
link, no-op re-run, `-Uninstall` removes service, exe, rule and keeps ProgramData;
`-Uninstall -Purge -Yes`). shellcheck runs on install.sh. Not run on this dev box (no
passwordless sudo, and no services are installed here).

**Upgrade glue (2026-10-07).** Both scripts now hand a re-run with another version to `jarvisd
upgrade` before downloading the archive (§8.2 "Integration"), trust exactly `ProjectPublicKey`,
require the signature when `minisign` is installed, and `--uninstall` also removes `jarvisd.prev`.
The CI `install` job builds two releases (`v0.0.0-ci`, `v0.0.1-ci`) whose binaries trust a
throwaway key (`-X …/internal/update.extraTrustedKey=`), signed by `scripts/testsign` (a ~60-line
Go minisign-compatible signer, checked against minisign 0.12; no minisign on PATH, which would make
the scripts demand the project signature), plus an unsigned `v0.0.2-ci`. On all three OSes: install
`v0.0.0-ci`, re-run with `--base-url …/next` → "Upgrading … with `jarvisd upgrade`" → "v0.0.1-ci is up
and healthy", `/health` and `jarvisd.prev` versions, `last-upgrade.json` `succeeded`; re-run of the
unsigned one → "only installs signed releases", binary unchanged. Ubuntu (system unit; `sudo jarvisd
upgrade` swaps in process as root, the unit's `ExecStartPre` helper finds nothing pending — the helper
path itself is covered by the `upgrade` job's admin button) also checks the DB snapshot, the no-op
re-run, and finally, with `apt install minisign`, that a fresh install of the throwaway-signed release
is refused ("signature is INVALID"). macOS: the app stays `permitted` after the swap and `sudo jarvisd
doctor` is clean; on the macos-14 runner socketfilterfw kept admitting the new build, so the re-admit
step had nothing to do there (it is the guard for when it doesn't). Windows: SCM restart, rename-aside
swap, `jarvisd.prev.exe`.

**macOS legacy native services + sudo PATH (2026-10-08, after `sudo sh install.sh --stop-legacy`
on rc3 refused on a Mac dev box).** Two causes, both fixed (branch `ci/stop-legacy-native`):
(1) On a Mac the legacy GPU services are not containers but user **LaunchAgents** — what each
service's `deploy-launchd.sh` (and through it the legacy admin's native mode) installs:
`com.jarvis.llm-proxy` (7704/7705), `com.jarvis.whisper-api` (7706), `com.jarvis.tts` (7707),
`com.jarvis.ocr.service` (7031), `com.jarvis.ocr.worker`; plus the admin, `com.jarvis.admin`.
`doctor.LegacyAgents` lists them (install.sh's `LEGACY_AGENTS` is kept equal by a test); nothing
else is touched (`com.jarvis.osx-api`, `io.jarvis.host-agent`, `com.jarvis.nightly-benchmark`
are not the server's). The doctor's **legacy stack** check runs `launchctl print gui/<uid>/<label>`
for this user (under sudo `$SUDO_UID`) and warns on any loaded one, naming its pid and giving
`launchctl disable` + `bootout` and the restore commands (`launchctl enable … && launchctl
bootstrap gui/<uid> <plist>`). `--stop-legacy` disables (off at login) and boots them out in
that domain, refuses if one stays loaded, and prints the restore lines. The legacy tooling has
no Linux unit equivalents (there the services are containers; the `./jarvis` CLI's "local"
services are background processes, which the refusal now mentions: `./jarvis stop`); prod has
none (runbook §1). **Order:** with `--stop-legacy` a fresh install now stops the legacy
containers, agents and admin *first*, waits up to 15 s for the ports, and only then refuses for
"another program"; without it the refusal names both containers and agents.
(2) Under `sudo`, PATH is sudo's `secure_path`, which on macOS lacks `/usr/local/bin` and
`/opt/homebrew/bin`: Docker Desktop's CLI went missing (so the legacy containers looked like
"another program") and so did Homebrew's minisign (signature silently skipped). The script now
puts both dirs back on PATH on macOS (root reaches Docker Desktop through the
`/var/run/docker.sock` symlink), and looks for minisign on PATH, then in the Homebrew/MacPorts
dirs, then in the invoking user's login-shell PATH (`sudo -u $SUDO_USER $SHELL -lc 'command -v
minisign'`); every candidate must pass `minisign -v` (the version-manager shim guard), and the
INVALID message names the binary used. The "another program holds jarvisd's ports" refusal lists
the listeners (`lsof`, else `ss`). CI `install` on macos-14: a fake `com.jarvis.llm-proxy`
agent (python on 7704) is named by the doctor; under sudo's minimal PATH a fake
`/usr/local/bin/docker` reports a legacy container; the plain run refuses naming both, `sudo env
PATH=<secure_path> sh install.sh --stop-legacy` stops the container (`update --restart=no` +
`stop`) and the agent (booted out, disabled, restore line printed) while `com.jarvis.osx-api`
keeps running; a plain python on 7700 is listed in the refusal; and with `brew install minisign`
the throwaway-signed release is refused under the minimal PATH.

**Ports check vs a slow jarvisd (2026-10-08, A10e).** Right after `jarvisd upgrade` passed its gate on
the Mac, the post-upgrade doctor said `FAIL ports: another program holds llm (7704)` although `lsof`
showed jarvisd (same pid) there and `curl -I :7704/health` answered `Server: jarvisd`: the llm
listener's `/health` was slow while the module loaded models, and the check took "no answer within 2 s"
for "not jarvisd". Now a port that accepts but doesn't answer is classified by the process behind the
socket first (`Options.ListenerOwner`: `lsof -Fc` on macOS, `ss -ltnpH` on Linux,
`Get-NetTCPConnection` + `Get-Process` on Windows; another account's socket needs root, so it may come
back empty): jarvisd → slow, another name → another program. Unknown owner: `/health` is asked again with
8 s; still no answer counts as jarvisd's when another listener answered as jarvisd (it binds every
listener before serving any), else another program (a wedged legacy service). "jarvisd but slow" is a
`listening` **warn** ("…did not answer in time (it may still be starting, e.g. loading models); run
jarvisd doctor again in a minute"), never `ports` fail. Test: `internal/doctor/listening_test.go` with
real slow and hung jarvisd listeners.

### 8.4 macOS signing and notarization as built (ID9; 2026-10-08)

Code: `.github/workflows/release.yml` (jobs `build` → `sign-macos` → `package` → `verify` →
`publish`), `scripts/macos/jarvisd.entitlements`.

**Order.** `build` compiles all four targets and hands them on as a tar (artifacts drop the
executable bit). `sign-macos` (macos-14) signs and notarizes the darwin binary and hands it back;
`package` swaps it in, then archives, computes `SHA256SUMS` and minisign-signs it. So the checksums
and `SHA256SUMS.minisig` cover the notarized binary, and the self-update chain (§8.2) is unchanged.

**Signing.** A throwaway keychain (random password, masked) gets the `.p12`
(`APPLE_DEVELOPER_ID_P12`, base64, + `APPLE_DEVELOPER_ID_P12_PASSWORD`); `codesign --force
--timestamp --options runtime --identifier net.jarvisautomation.jarvisd --entitlements …` with the
"Developer ID Application" identity found in it. Checked right after: `codesign --verify --strict`,
identifier, `TeamIdentifier` = `APPLE_TEAM_ID`, the `runtime` flag, a secure timestamp. An
`always()` step deletes the keychain, the `.p12`, the `.p8` and the zip.

**Entitlements: `com.apple.security.cs.disable-library-validation` only.** The hardened runtime
turns on library validation (only Apple- or same-team-signed libraries may load); the sherpa-onnx
and onnxruntime dylibs jarvisd extracts to `<home>/lib/sherpa-<hash>/` and dlopens (purego) carry
upstream **ad-hoc** signatures, so without it Kokoro and speaker ID would fail to load. Not needed
and not granted: `allow-jit` / `allow-unsigned-executable-memory` (onnxruntime's CPU kernels are
precompiled; purego's callback trampolines are in the binary's text), `allow-dyld-environment-variables`.
Verified: the notarized binary renders Kokoro TTS on a dev Mac (below). The alternative — signing the
two dylibs with the Developer ID before embedding, which would make the entitlement unnecessary —
needs the darwin build on a Mac; not worth it while the libraries live in the user's own data dir.

**Notarization.** `ditto -c -k --keepParent` → `xcrun notarytool submit --key/--key-id/--issuer
--wait` (App Store Connect API key: `APPLE_API_KEY_P8`, the `.p8` text or its base64,
`APPLE_API_KEY_ID`, `APPLE_API_ISSUER_ID`); the job prints `notarytool log` always and fails unless
the status is `Accepted`. **A bare Mach-O can't be stapled**: Gatekeeper fetches the ticket online
the first time it assesses a quarantined copy, so an offline Mac refuses a browser-downloaded
`jarvisd` until it has been online once. (`curl`, the install scripts and `jarvisd upgrade` don't
quarantine, so they never meet Gatekeeper.)

**Gatekeeper check.** `spctl --assess --type execute` rejects every bare binary ("the code is valid
but does not seem to be an app"; it judges app bundles), so the job uses `spctl --assess --type open
--context context:primary-signature` and requires `accepted` + `source=Notarized Developer ID`
(retried for 2 min while the ticket propagates). The macos-14 `verify` job re-checks the archived
binary (codesign strict, identifier, Developer ID authority, runtime flag, the same `spctl`), then
runs a copy carrying a Safari-style `com.apple.quarantine` and requires `version` to print within
90 s: Gatekeeper *holds* a quarantined binary it doesn't accept at exec (a dialog no one answers),
which the watchdog turns into a failure.

**Without the secrets** a dry run warns and keeps the Go linker's ad-hoc signature (`verify` warns
too); a publishing run (tag push or `publish: true`) fails, like the minisign step. Windows stays
unsigned (ID9).

**The desktop agent in the release (2026-10-13, [01-no-cli-plan](01-no-cli-plan.md) items 2.1 and
2.6).** `build` also cross-compiles `jarvis-agent` (CGO_ENABLED=0, `-X main.version`) for the same
four targets; `package` archives each as `jarvis-agent-<tag>-<os>-<arch>.tar.gz|.zip` (the binary,
LICENSE, NOTICE) beside jarvisd's and lists all eight in the one `SHA256SUMS`, so the one minisign
signature (trusted comment `jarvisd <tag> SHA256SUMS`, unchanged) covers them. jarvisd ignores the
agent's lines (`archiveTag`, `verifySums` match jarvisd's archive names); `install.sh` now picks the
line starting `jarvisd-` (the agent's archive ends in the same platform suffix and sorts first;
`install.ps1` already filtered on the prefix), and CI's `install` job puts an agent line first in
its lists to keep it so. `verify` starts each OS's agent with `version`, and `upgrade --verify-dir`
must have checked an agent archive. The darwin agent is a bare ad-hoc binary until item 2.2 (app
bundle, notarization). **`install-agent.sh`** (decided Q8; stamped with the tag like
`install.sh`, a release asset outside `SHA256SUMS`) is the agent's one-liner for Fedora, Bazzite and
Arch: Linux only, refuses root, reads `SHA256SUMS` for the `jarvis-agent-…-linux-<arch>` archive,
requires the project signature when `minisign` runs (`JARVIS_REQUIRE_SIGNATURE=1` refuses without
it), checks the SHA-256, runs the extracted agent's `version`, then `jarvis-agent install` (the
per-user copy in `~/.local/lib/jarvis-agent`, login item, menu entry, native host, start), the
same as the `.deb`'s first launch. A re-run of the installed version only re-runs `install`;
`--uninstall [--purge]`; `--from-dir`/`--base-url` for a local release directory. Job
`install-agent` (`scripts/install-agent-check.sh`, scratch HOME, `--files-only`) on Ubuntu amd64 and
arm64 and in a `fedora:latest` container as a non-root user: install, no-download re-run, a
tampered archive refused, uninstall; then with minisign the signature must verify (a release) or a
foreign one be refused (a dry run). **Dry runs on pull requests** that touch the release workflow
or the scripts: version `v0.0.0-pr<N>`, no Apple signing, `SHA256SUMS` signed by
`scripts/testsign` with a throwaway key that only that run's binaries trust (`extraTrustedKey`), so
the whole package → verify → install-agent chain runs without the project's keys; `publish` never
runs for them.

**`install-pi.sh`** (the Go Raspberry Pi voice node, [go-pi-node.md §6](../agent/go-pi-node.md);
#162) ships the same way, stamped with the tag, but **inside** `SHA256SUMS`: it runs as root on the
Pi, so someone who trusts the key can check the script before running it. One line:
`curl -fsSLo install-pi.sh https://github.com/alexberardi/jarvis-server/releases/download/<tag>/install-pi.sh && sudo sh install-pi.sh`.
It installs the linux-arm64 agent archive (onnxruntime embedded:
[decision](../decisions/2026-10-18-pi-ort-embedded.md)). Job `install-pi` (`ubuntu-24.04-arm`,
`scripts/install-pi-check.sh dist <tag> [valid|invalid]`) runs the stamped copy under `--root`
against the run's own files, and `verify` requires it in the signed list.

**Firewall.** With a Developer ID signature the application firewall's allow entry is keyed on a
designated requirement that is the same for every release (identifier + team), so it survives
upgrades; the §8.2 re-admit guard stays for ad-hoc builds. (Not exercised on a real upgrade yet:
the dev Mac has no passwordless sudo.)

**Verified (2026-10-08).** Dry run `v0.0.0-notarize1` (run 37723014237): signed, notarization
`Accepted` in ~30 s with no issues in the log, then failed on `spctl -t execute` (the bare-binary
rejection above). `v0.0.0-notarize2` (run 37723548277): every job green; `spctl` "accepted,
source=Notarized Developer ID"; `SHA256SUMS.minisig` made with the shared project key and checked by
each OS's own binary; publish skipped. On a dev Mac (macOS 26.1, M2 Max) from that artifact: codesign
strict valid, runtime flag, only the one entitlement; `spctl -t open` accepted as Notarized Developer
ID; a quarantined copy runs `jarvisd version` at once, while a quarantined **ad-hoc** jarvisd
(control) hung at exec until killed. `jarvisd serve` from the quarantined copy (throwaway home,
ports 27xxx on loopback, mDNS off) installed Kokoro + ERes2Net through the model API and rendered
`/speak` (HTTP 200, 108 KB WAV, 24 kHz) — `tts: engine loaded` in 1.5 s, both dylibs mapped. The
extracted dylibs carry no quarantine attribute (none propagates from a quarantined parent) and keep
their ad-hoc signatures. `v0.0.0-notarize3` (run 37725013988) checked the exec watchdog.

**The macOS apps and disk images** (2026-10-15, [01-no-cli-plan](01-no-cli-plan.md) items 2.2
and 2.5; names and choices: [decision](../decisions/2026-10-15-macos-apps-and-dmgs.md)).
`scripts/build-macos-apps.sh` assembles and signs both apps on a Mac, and
`scripts/build-macos-dmgs.sh` puts each in a drag-to-Applications dmg with dmgbuild (pinned with
hashes; background with an arrow, the Applications link, lzfse).

- **`Jarvis Automation Server.app`** (`net.jarvisautomation.server`) is the installer. Its
  executable is `cmd/jarvis-server-app`, a launcher. Beside it, `Contents/MacOS/jarvisd` is the
  release's notarized jarvisd, used as given. On first open the launcher shows an NSAlert ("runs
  in the background", ☑ "Let devices on my network reach it"), then `do shell script "<bundle>/jarvisd
  install-from-app --run-as <user> [--no-firewall]" with administrator privileges` (the standard
  password dialog). While that runs (10–30 s) a progress window shows ("Installing Jarvis
  Automation Server…", a spinner; "Updating…" for an update): the root script first touches a
  file in a private temporary directory, so the window appears once the password is accepted,
  not behind its dialog, and goes before the URL opens or the error dialog ("… wasn't
  installed", with the installer's last lines) shows. It opens the URL that prints. Later opens run `jarvisd service status --json`
  and `setup-link --url` as the user (the home is theirs) and open the setup link or the admin.
  After an admin Stop it offers Start (`service start` as root, then `service status --wait 1m`
  as the user). The same progress window ("Starting Jarvis Automation Server…") shows from the
  accepted password until the server answers; then the admin opens, or the "… couldn't start"
  (the root script failed) or "… didn't start" (it never answered) dialog shows. When the app carries a newer
  jarvisd than `/usr/local/bin`, it offers Update (`install-from-app --no-firewall`). Holding
  Option while opening offers Uninstall…: `service uninstall [--purge --yes]`, then the binary and
  what upgrades leave beside it, with "Also delete … data?" defaulting to Keep (Q6).
  `--non-interactive` runs the same flow with `sudo -n` for the password dialog and prints the URL
  (CI, MDM). The LaunchDaemons name the app in `AssociatedBundleIdentifiers`.
- **`Jarvis Automation Agent.app`** (`net.jarvisautomation.agent`) is the agent with
  `internal/agent/deploy/macos/Info.plist` (LSUIElement, the `jarvis-agent:` scheme, the
  Microphone, Apple Events, Accessibility and Screen Recording usage strings, the icon) and its
  in-bundle LaunchAgent for SMAppService. Opening it the first time runs `install` (SMAppService
  login item, native hosts), then the setup page (DESIGN §13, already built).
- **Signing:** the hardened runtime on all three pieces of code. The agent's entitlements
  (`scripts/packaging/macos/agent.entitlements`) are `automation.apple-events`,
  `device.audio-input` and `cs.disable-library-validation`; the launcher has none. Ad-hoc in CI
  and dry runs, with the same flags and entitlements. CI job `macos-dmg` (macos-14,
  `scripts/macos-dmg-check.sh`) builds both dmgs, mounts them, checks layout, signatures,
  identifiers, entitlements and Info.plist keys. It builds the launcher's dialogs without showing
  them (`--check-ui`) and installs the server from the app copied out of the dmg
  (`--non-interactive`: setup link, `/health`, `/usr/local/bin/jarvisd` identical to the app's,
  the LaunchDaemon as the runner user and associated with the app; a second open gives the same
  link). It then uninstalls with the data. For the agent it runs `install`/`uninstall` from the
  app in a scratch HOME (files only, the plan uses SMAppService), then for real through
  SMAppService (the job loads in `gui/<uid>` and uninstall takes it away).
- **In the release** (`release.yml`, held for review: release signing). `build` also compiles the
  launcher, and `sign-macos` builds both apps from this run's binaries:
  - **Signed with the Developer ID:** both apps get the Developer ID (secure timestamp,
    `TeamIdentifier` checked), the nested jarvisd being the binary the step before notarized.
    They are notarized in one submission (`scripts/macos/notarize.sh`; the log is always
    printed) and each is stapled; `spctl -t execute` must say Notarized Developer ID. Then both
    dmgs are built, signed, notarized, stapled and assessed (`spctl -t open --context
    context:primary-signature`).
  - **Dry run:** a pull request's dry run, or a manual one without the secrets, builds the same
    things ad-hoc and leaves the dmgs unsigned.
  - **The darwin agent archive:** `package` unpacks the agent app (tarred with no AppleDouble
    files or xattrs, which would break the seal) into it at `<top>/Jarvis Automation
    Agent.app`, so a Mac's self-update (01 item 1.7) has its signed app. The dmgs join
    `SHA256SUMS` and its minisign signature.
  - **Checks:** on macos-14, `verify` checks the archive's app (signature, identifier, team,
    staple, `version`) and runs `scripts/macos-dmg-check.sh` on the release's dmgs, `notarized`
    when signed. `upgrade --verify-dir` must have checked both dmgs.
  - **Secrets:** the same as jarvisd's. A Developer ID Application certificate and an App Store
    Connect API key belong to the team, not to a bundle id, and none of the entitlements is
    restricted, so there is no provisioning profile.

## 9. No-terminal install (plan, 2026-10-12)

**Buildable plan:** [01-no-cli-plan.md](01-no-cli-plan.md) (2026-10-13) turns this section and agent
DESIGN §13–§14 into per-OS artifacts, phases, CI jobs, the sign-off matrix and the remaining questions.

**Goal (user, 2026-10-12):** "absolutely 0 cli involvement … we need to make it as easy and
approachable as humanly possible. that was a major point for switching to Go." A user downloads a
file from the landing page or the release page, double-clicks it, and finishes in the browser. The
`install.sh`/`install.ps1` one-liners stay, but only as the "Advanced" path.

### 9.1 Target flow

1. **Download.** The landing page has one button per OS (it detects the visitor's OS), pointing at
   release assets:
   - **macOS:** a notarized `.dmg` holding a small "Jarvis Server" app around `jarvisd`. A bare Unix
     binary would open Terminal when double-clicked.
   - **Windows:** an `.exe` installer. It is unsigned (open question 3 of `docs/agent/DESIGN.md` §13),
     so the page explains the SmartScreen click-through.
   - **Linux:** a `.deb`, so Ubuntu and Debian get the Software-center "Install" button. The
     one-liner remains for other distributions.
2. **Install.** The OS's own permission prompt appears: the macOS admin password dialog, Windows
   UAC, or polkit / the package manager on Linux. The installer then runs the same service
   registration as `install.sh`/`install.ps1` (§2), so there is one code path, and opens the
   browser at the setup link, token included.
3. **Setup wizard, in the browser.** Check → Account → Hardware → Models → Privacy, plus one new
   option: **"Also use Jarvis on this computer"** (the desktop agent).
   - **Ticked:** the wizard adds the agent's steps before Done:
     - **Get the agent:** one click downloads the agent installer for this OS. jarvisd fetches the
       release asset and verifies it against `SHA256SUMS` and its minisign signature (the upgrade
       path's check, §4.1), then serves it to the browser. The user double-clicks it.
     - **Pair:** the new agent finds the server over mDNS and asks to pair. The wizard is already
       waiting on this step, so it shows the request and the user clicks **Approve** with no code
       to read out.
     - **Browser control:** the store buttons, as in the "Desktop & browser" checklist.
     - **macOS permissions:** buttons that open Accessibility and Screen Recording, with live ticks.
   - **Not ticked:** nothing changes. The agent can be added later from the admin or app.
4. **The agent on its own.** The same agent installer is on the landing page and the release page,
   for adding other computers. Pairing uses the code approved in the admin or app (DESIGN §13).

### 9.2 Why the wizard doesn't install the agent itself

jarvisd runs as a service account (`jarvisd` on Linux and macOS, a service on Windows). It can't
install software into the signed-in user's session, can't add their login item or browser
native-messaging host, and can't answer macOS permission prompts on their behalf. So the
browser, which runs as the user, downloads the agent installer, and the user runs it. That costs
one extra double-click and stays on the right side of every OS's security model.

### 9.3 Open questions (asked one at a time)

1. **Package formats.** **Decided (user, 2026-10-12):** macOS `.dmg` (notarized app), Windows
   `.exe`, and Linux `.deb`, with the one-liner for everything else. `.rpm` and AppImage wait until
   someone asks.
   - **How a `.deb` installs:** on Ubuntu, Debian, Mint or Pop!_OS, double-clicking the `.deb`
     opens the Software app with an Install button and a password prompt. Updates then come from
     jarvisd's own updater (§8.2), not apt.
   - **What the Linux download button says:** which file is for which distributions, with the
     one-liner right under it. Arch users, for example, use the one-liner (an AUR package
     later, maybe).
   - **Open:** a headless Linux server has no desktop to double-click on and no local browser. The
     `.deb` there is installed over SSH, which is already a terminal, so the one-liner fits. How
     that user reaches the setup wizard without reading the token off the server is a separate
     question (§9.3 question 4).
2. **Landing page.** *Recommend:* OS-detected download buttons as the main path, with the
   one-liners under "Advanced (terminal)". Update the draft landing page (jarvis-installer #69) to
   match.
3. **Upgrades without a terminal.** Already covered: the admin's Updates page upgrades jarvisd
   (§8.2). *Recommend:* the agent self-updates the same way (planned for the Go node, phase 4.2),
   so neither ever needs re-downloading by hand.
4. **Headless servers and the setup link.** The setup token lives on the server
   (`<home>/setup-token`). On a desktop the installer opens the browser with it. On a headless box,
   the user has to get the link onto another device. *Options:* print it in the install output (as
   today), show a QR code in the terminal for the phone, or let the mobile app discover the
   unconfigured server over mDNS and prove physical access some other way. **Decided (user,
   2026-10-12): the QR code** ("qr code would be cool"). The install output and `jarvisd
   setup-link` print the setup link as a terminal QR code (Unicode half-blocks, no extra
   dependency) next to the plain URL. Scanning it with the phone opens the wizard with the token.
   The token never leaves the server any other way. *Built (2026-10-13, `setup-link --qr`, §8.3).*
5. **Immutable Linux (Bazzite, Fedora Atomic).** `.deb` doesn't apply, and `.rpm` would mean
   rpm-ostree layering plus a reboot, so the one-liner is the path. `install.sh` calls no
   package manager and writes only `/usr/local` (which lives under `/var` on Atomic), `/etc` and
   `/var`, or `~/.local` in user mode, so it should work. **Untested: SELinux** (enforcing on
   Fedora) may block the service binary. The user wants a friend's Bazzite machine to run the
   desktop agent (2026-10-12), without browser control. Add Bazzite to the clean-install
   sign-off matrix as the immutable-Linux case.
6. **The agent's helper programs on Linux.** **Decided (user, 2026-10-13):** anything the agent
   needs to work must come with its installer, not be a separate install the user has to know
   about. Today the Linux agent shells out to helpers that a stock desktop may not have:
   `wtype` (typing on Hyprland/sway, DESIGN §14), `xdotool` and `wmctrl` (typing and window control
   on X11), and `pactl`/`wpctl`/`amixer` (volume; one of these is on nearly every desktop).
   - **Where packages can't help.** `install.sh` calls no package manager (question 5), Bazzite
     and other immutable distros can't take a package without layering and a reboot, and Arch
     users get the one-liner, not a package. So a `.deb` `Depends:` line covers only part of
     the Linux users.
   - **Status (2026-10-13):** **done for Hyprland/sway/wlroots** (the virtual keyboard is built in,
     PR #85), **X11** (XTEST typing and EWMH window control are built in, PR #86) **and GNOME/KDE
     on Wayland** (the RemoteDesktop portal, PR #87: one `jarvis-agent dictation allow`, then no
     dialog; verified against the real portal frontend with a fake backend, not yet on a real
     GNOME/KDE desktop). The agent binary is the whole install; wtype, xdotool, wmctrl and ydotool
     are only fallbacks. Still open: volume (`pactl`/`wpctl`/`amixer`, present on nearly every
     desktop), and offering the portal permission during first run (DESIGN §14 open question 7).
   - *Recommend:* **do it in Go, without the helpers.** Typing on wlroots compositors uses the
     Wayland virtual-keyboard protocol, which is what `wtype` itself does; a pure-Go Wayland
     client (no cgo, the agent builds with `CGO_ENABLED=0`) can speak it directly. X11 typing
     and window control go through the XTEST and EWMH protocols the same way (a pure-Go X11
     client), replacing `xdotool` and `wmctrl`. Then the agent binary is the whole install on
     Hyprland, sway and X11. The helpers stay as a fallback the backend uses only when present.
   - *Until then* (now only for what is still open): the `.deb` lists `wtype`, `xdotool` and `wmctrl` under `Recommends:` (apt
     installs those by default), the first-run page and `jarvis-agent status` name any missing
     helper with the one command that installs it, and the admin's Desktop & browser checklist
     (DESIGN §13) shows it as an amber item rather than a silent missing feature.
   - **GNOME and KDE on Wayland** (Bazzite's default) have no protocol an ordinary program may use
     to type into other windows. `ydotool` needs a root daemon, which is not something an
     installer should set up silently; the path is the desktop portal's RemoteDesktop interface,
     which asks the user once in a system dialog. **Built (PR #87):** `jarvis-agent dictation
     allow` asks once; until then dictation there is off and `status` names that command.
