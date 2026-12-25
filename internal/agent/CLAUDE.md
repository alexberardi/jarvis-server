# jarvis-agent (Go desktop node, POC)

`jarvis-agent` is a **Jarvis node that runs on a desktop**. It enrolls with jarvisd like a Pi
node, holds a node id/key, connects to jarvisd's MQTT, shows up in the app's node list, and
offers OS control as client tools: open a link or launch an installed app by name, list apps,
get/set volume, list/minimise/focus/close windows, and control the user's own browser through
the Jarvis Browser Control extension (tabs, page text, media, fill a field, click a button),
read the screen, type dictated text into a window or a named app and press dialog keys, and
answer the time and date. On Linux and macOS it is a voice node by default (wake word, the on-screen island, and on a Pi
the ReSpeaker HAT), with a status icon whose menu turns listening on/off and quits (`tray/`). Status: pre-release, built from source; not in the jarvisd release archives.
Moved here from the `jarvis-host-agent` repo on 2026-10-10 so it can share jarvisd's packages
(`internal/voice`, `internal/audio`, later `internal/update`). Design, decisions and open
questions: **[docs/agent/DESIGN.md](../../docs/agent/DESIGN.md)**: read it first. The voice/Pi
roadmap is [docs/agent/go-pi-node.md](../../docs/agent/go-pi-node.md).

The agent talks to jarvisd only as a node (HTTP client + MQTT client). Its local listeners are
user-only Unix sockets (browser, control, `setup.sock`; see `browser/`, `control/`) and, only
while `jarvis-agent setup` runs, the setup page on 127.0.0.1 behind a per-launch secret
(`firstrun/`). Nothing listens on the LAN, except `jarvis-agent provision`: a Pi in setup mode
serves the unauthenticated provisioning API on :8080 for the mobile app (`provisioning/`).

> **Identity rule:** `internal/agent/host` owns *how to do a thing on this OS*. It owns no policy, no
> routing and no voice logic. Deciding *which* window the user meant, or *whether* they may,
> belongs in command-center or the tool layer (`internal/agent/desktop`). The host answers "minimise
> window 0x1234", never "minimise the thing I was just talking about".

## Quick reference

```bash
scripts/agent-dev-run.sh --server http://<jarvisd-host>:7700 --email you@example.com   # build+enroll+run
scripts/agent-dev-run.sh                             # later runs; --install / --uninstall / --status
scripts/agent-dev-run.sh --instance my-feature       # Linux: this checkout's agent as its own node, beside the others
scripts/agent-dev-run.sh --listen my-feature         # "Hey Jarvis" goes to that one only (main | none | NAME)

export GOTOOLCHAIN=local                       # this box: mise exec go@1.27 -- go ...
go test ./internal/agent/... ./cmd/jarvis-agent  # contract, tools, node, deploy guards (any OS)
CGO_ENABLED=1 go test -race ./...              # what CI runs (whole repo)
JARVIS_HOST_NATIVE=1 go test -v -run Native ./internal/agent/host/   # drive the real host
for os in linux darwin windows; do GOOS=$os go vet ./internal/agent/... || echo FAIL $os; done
CGO_ENABLED=0 go build -o jarvis-agent ./cmd/jarvis-agent

./jarvis-agent status                          # capabilities now + enrollment + reachability
./jarvis-agent install --dry-run               # the per-user setup it would do (login item, menu, URL, native host)
./jarvis-agent install | uninstall [--purge]   # do / undo it (--files-only: no systemd/launchd/processes)
./jarvis-agent start                           # what the menu entry, shortcut and jarvis-agent://start run
./jarvis-agent setup [--no-open] [--no-start]  # the setup page (start opens it when not set up; the menu's "Set up / Settings…")
./jarvis-agent restart                         # via systemd/launchd when they run it; applies config changes
./jarvis-agent stop                            # quit until the next login or start (exit 0: no supervisor restarts it)
./jarvis-agent dictation allow                 # GNOME/KDE Wayland: the portal's one-time typing dialog
./jarvis-agent computer click 640 400          # debug: one left click through input.Native()
./jarvis-agent try                             # list the tools this host offers now
./jarvis-agent try desktop_set_volume '{"volume": 30}'   # run one tool locally, no jarvisd
./jarvis-agent apps steam                      # what a name resolves to (never launches)
./jarvis-agent apps --vocabulary               # the app names a voice turn sends for whisper (stt_vocabulary)
./jarvis-agent try desktop_open '{"target":"X"}' desktop_type_text '{"app":"X","text":"hi"}'  # a chain, one process
                                               # (nested compositor only: it launches and types)
./jarvis-agent browser install [--no-open]     # register the native host, set up the extension
./jarvis-agent browser status | uninstall      # registrations + connected browsers / remove
./jarvis-agent try browser_list_tabs           # waits for the extension, runs one browser tool
./jarvis-agent try --save-images /tmp/x desktop_read_screen '{"scope":"window"}'   # a real capture (0600 files)
JARVIS_SCREEN_NATIVE=1 go test -v -run TestNativeCapture ./internal/agent/screen/   # capture this desktop
JARVIS_DICTATE_NATIVE_LIST=1 go test -v -run TestNativeWindowsReadOnly ./internal/agent/dictate/  # list windows, read-only
./jarvis-agent run --confirm-dictation off     # don't ask before dictation sends anything (off|submit|all; default submit)
./jarvis-agent config set tray false          # the settings file run reads (agent.json); flags win
./jarvis-agent config                          # show it: every key, set or not
./jarvis-agent update [--check] [--version vX] # self-update to the server's version (agent.json auto_update
                                               # does it by itself); a dev build only with --force
CI=1 go run ./scripts/agent-upgrade-e2e        # self-update end to end (CI agent-upgrade; never on a used machine)
scripts/browser-ext-lint.sh                    # web-ext lint of the Firefox build (CI runs it)
AMO_JWT_ISSUER=… AMO_JWT_SECRET=… scripts/browser-ext-sign.sh   # Mozilla-sign (unlisted) -> signed/
scripts/browser-ext-store-zip.sh chrome|firefox   # store upload zips -> dist/ (docs/agent/store-listing.md)
./jarvis-agent enroll --server http://<jarvisd-host>:7700 --email you@example.com
./jarvis-agent run
./jarvis-agent run --voice=false               # no "Hey Jarvis" (on by default on Linux, macOS; the menu toggles it)
./jarvis-agent run --no-overlay --no-tray      # without the on-screen island / the status icon
./jarvis-agent run --voice --voice-input dsnoopmic --voice-output output   # a Pi with the HAT (--hat auto)
./jarvis-agent provision --wifi simulated     # the Pi setup API on :8080 (no radio; the app or curl)
./jarvis-agent hat cycle | hat pattern thinking --for 5s | hat button   # the HAT by hand (no poweroff)
./jarvis-agent island-demo [--hold follow_up --for 20s]   # play the island's states (no mic, no server)
./jarvis-agent listen --voice-input wav:clip.wav --voice-output wav:reply.wav --once --no-chimes
                                               # one scripted voice turn, no MQTT (exit 0 = spoken);
                                               # runs the same client tools as `run` (--no-tools: none);
                                               # --follow-up 0 turns the follow-up window off
JARVIS_SHERPA_MODELS=$PWD/.models go test ./internal/agent/voice/   # + the real-model wake test
JARVIS_AUDIO_NATIVE=1 go test -v -run Native ./internal/audio/device/   # real default mic/speaker
```

The sidecar test needs a Python that can `import jarvis_command_sdk`
(`JARVIS_SIDECAR_PYTHON`, default `python3`); it skips otherwise. Locally:
`PYTHONPATH=../jarvis-command-sdk go test ./internal/agent/sidecar/`.

Gate on exit codes: never judge a run by output piped through `tail`.

**Never launch real GUI apps or open real links on a desktop someone is using** (that includes
`jarvis-agent try desktop_open ...`). App launching is covered by the fake app trees in
`internal/agent/apps` and the fake `Sys`/`Win32` in the host contract suite. The only native test
that touches the screen, `TestNativeOpen`, is off unless `JARVIS_HOST_NATIVE_OPEN=1`; keep any
future real-launch test behind an opt-in variable the same way. Use `jarvis-agent apps NAME`
to check a resolution: it never launches.

## Layout

```
cmd/jarvis-agent/     CLI: enroll, run, status, try, apps, browser, version (+ native host mode)
cmd/jarvis-agentw/    Windows launcher (GUI subsystem, -H=windowsgui): starts jarvis-agent.exe with no console window
internal/agent/
  host/               Backend interface + Host (gate, clamp, validate) + linux/darwin/windows backends
                      -- read host.go first
  desktop/            the client tools over Host (desktop_window: one tool for the window verbs,
                      its actions computed per call; window.go), the open policy, and
                      desktop_views/desktop_view: tabs and sheets by spoken name, matched by
                      sound, a choice when unsure (views.go; VOICE-FLOWS.md Q26); Direct
                      (direct.go) is funnel stage 1 (Q27): "switch to X" done on the node with
                      no model, before command-center (voice: Pipeline.direct)
  views/              desktop's view source on Linux: the front window's page tabs from AT-SPI
                      (atspi.Tabs/SelectTab) by the window's pid; macOS/Windows not yet
  apps/               installed-app catalogue (per-OS scanners), name resolution, apps.json
  macax/              macOS Accessibility trust check + prompt (purego, no cgo)
  node/               reusable node core: creds, discovery, CC client, enroll, MQTT runner, dispatch
  sidecar/            the Python package sidecar (JSON lines over stdin/stdout); Live is the one
                      in service, swapped on every package change
  packages/           Pantry package install/update/revert/uninstall from the app (DESIGN.md §6):
                      the MQTT requests (requests.go), download (archive.go), manifest checks,
                      uv + venv (python.go), pkgs/ and the sidecar swap (manager.go)
  pkgagents/          a node's package agents (a manifest's agents: comfyui_jobs) on their schedules, run in
                      the sidecar (agent_run); their alerts in the node's queue, Failing for the app
  pkgdaemons/         a node's package daemons (a manifest's daemons: a chat channel's connection), each a
                      Python process of its own (sidecar/daemon.go), restarted when it ends (docs/CHANNELS.md)
  browser/            browser control: native-messaging host relay (nativehost.go), the agent's
                      socket + peer check (ipc.go), Hub of connected browsers (hub.go), the 9
                      browser_* tools (tools.go), host-manifest registration per OS/browser
                      (install.go), the embedded MV3 extension (extension/, extension.go) and
                      the Mozilla-signed .xpi when a build has one (signed/)
  screen/             read the screen: desktop_read_screen, grim/hyprctl/swaymsg (linux.go), X11
                      GetImage (x11.go; native.go's Linux picks per call),
                      screencapture + the purego front-window lookup (mac.go, frontwin_darwin.go)
  winmatch/           naming a window ("firefox", "the terminal", title words): Pick (screen),
                      PickUnique (dictation: one match or ambiguous_window); last tier fuzzy.go
                      (a misheard name: exactly one app within Damerau-Levenshtein ≤ 2 / 30 %,
                      or the same sound key, sound.go: "oh my right" → omawrite)
  launches/           the last app desktop_open launched (+ the windows before it), so typing
                      into it waits for its window (DESIGN.md §14 "Open, then type")
  dictate/            dictation (DESIGN.md §14): desktop_type_text, desktop_press_key and
                      desktop_confirm (tools.go, confirm.go); keyboards: the built-in Wayland
                      virtual keyboard, X11 XTEST and the RemoteDesktop portal, else
                      wtype/ydotool/xdotool (linux.go), CGEvent (mac.go, cgevent_darwin.go),
                      SendInput (win.go, sendinput_windows.go); focus: hyprctl/swaymsg (linuxwin.go), the host
                      backend + an active-window check (hostwin.go)
  portal/             typing on GNOME/KDE Wayland through xdg-desktop-portal RemoteDesktop over
                      D-Bus (godbus): one session per call, restore token 0600 (TokenStore),
                      every connection registered as net.jarvisautomation.agent (needs the .desktop file
                      `dictation allow` writes);
                      `jarvis-agent dictation allow|revoke|status` (cmd/jarvis-agent/dictation.go)
  vkbd/               the Wayland virtual keyboard (zwp_virtual_keyboard_manager_v1), pure Go:
                      what wtype does, without wtype (DESIGN.md §14); chords hold their
                      modifiers as the depressed mask (the keymap maps Control/Mod1/Mod4)
  vptr/               the wlroots virtual pointer (zwlr_virtual_pointer_manager_v1), pure Go: one
                      pointer for the agent's life, motion_absolute against the xdg-output layout
  input/              pointer and keys for computer tasks: the Input interface, macOS CGEvent
                      (mac.go), wlroots vptr + vkbd (wlroots.go; Native in a Wayland session),
                      X11 XTEST (x11.go; Native otherwise)
  x11/                X11 without helpers: XTEST typing (spare-keycode remap, settle, restore),
                      pointer, chords and root GetImage capture (pointer.go), and EWMH windows (list, activate, close, iconify, active) over a narrow
                      Conn (x11.go, unit-tested with a fake everywhere); the real Conn is
                      github.com/jezek/xgb (dial_linux.go)
  xkb/                keysyms for text and dictation's keys, and the minimal XKB keymap a
                      virtual keyboard uploads (pure, every OS)
  wlwire/             the Wayland client wire (connection, ids, args, registry), shared by the
                      island, vkbd and vptr
  settings/           the settings file (agent.json): keys that stand for run flags, applied unless
                      the command line set the flag (DESIGN.md §13 "The settings file")
  hat/                the ReSpeaker 2-mics HAT (Pi nodes): APA102 LEDs with the Python node's
                      patterns (leds.go, golden-tested), the GPIO17 button (button.go), spidev +
                      gpiocdev (device_linux.go); voice states reach it through voice.Indicator
  bluetooth/          a Pi node's bluetooth-* topics (go-pi-node.md §3.15): scan, pair, disconnect,
                      discoverable, release, auto-connect over BlueZ D-Bus (bluez_linux.go, its own
                      Agent1), Pulse routing through pactl, the reconnect loop, bluetooth.json
  pinode/             a Pi node's extra command verbs (go-pi-node.md §3.14): update_node_config
                      (trust-anchor filter, live apply, agent.json), preview_led_pattern,
                      measure_ambient_noise (through voice.Live; stats golden-tested vs numpy),
                      play_test_sound (N5: voice.Mic.TestSound, a chime ramped up from 20%)
  tray/               the status icon and its menu (DESIGN.md §15): the menu as data (tray.go),
                      the shield icon + macOS template (icon.go), StatusNotifierItem + dbusmenu
                      over godbus (sni_linux.go), NSStatusItem over purego in the island's AppKit
                      loop (mac_darwin.go), Shell_NotifyIconW on its own window thread
                      (win_windows.go); `cmd/jarvis-agent/voiceswitch.go` is the live
                      voice toggle
  island/             the on-screen voice indicator (DESIGN.md §11) and dictation's note (Note):
                      pure-Go renderer (render.go),
                      animation model + loop (island.go), NSPanel backend (mac_darwin.go, purego),
                      Wayland layer-shell client (wayland.go, over wlwire); Run keeps the main
                      thread on macOS
  voice/              the voice pipeline: wake -> record -> STT -> stream reply -> follow-up
                      window -> listen again (pipeline.go), the conversation loop: tool rounds +
                      validation questions + the final message (converse.go), client tool calls
                      (tools.go), the follow-up window and its noise/echo filters (followup.go),
                      the speech level the follow-up gate weighs (level.go),
                      Python-node endpointing (endpoint.go), the CC voice client (client.go),
                      wake-model fetch (models.go), Serve (reopen on failure)
internal/audio/device/  mic + speaker: ALSA (purego, Linux), AudioQueue (purego, macOS), wav:FILE
  control/            the running agent's control socket: single-instance lock, show-running (the
                      "Jarvis is running" pill), ping, quit, voice-on/voice-off
  firstrun/           the setup page (install plan 1.5, DESIGN.md §13 "The setup page"): loopback
                      server + security checks (firstrun.go), state and handlers (app.go), server
                      search (discover.go, mdns.go), mic meter, embedded assets/ (no CDN; the
                      Secrets section is secrets.js, answered by the running agent,
                      cmd/jarvis-agent/localsecrets.go); cmd/jarvis-agent/setup.go wires it
  keychain/           K2 in the OS credential store: macOS /usr/bin/security, Windows Credential
                      Manager, Secret Service (godbus); ErrUnavailable elsewhere (k2.json stays);
                      Memory for tests (JARVIS_KEYCHAIN_NATIVE=1 runs the real one)
  install/            `jarvis-agent install|uninstall|start`: Plan (steps as data, golden per OS) +
                      Apply (files, HKCU, SMAppService, commands; fakes in tests)
  selfupdate/         self-update (install plan 1.7, DESIGN.md §13 "Self-update"): Stage (fetch +
                      verify through internal/update), Swap/Rollback per OS (macOS: the whole
                      app), Finish (`update --finish`: swap, restart, health gate), Checker (when)
  appid/              the app identifier (bundle id, launchd label, portal app id, task name)
  deploy/             systemd user unit, LaunchAgent, Scheduled Task, macOS Info.plist (+ guard tests)
scripts/agent-dev-run.sh  build (+ sign the .app on macOS), enroll if needed, run / install
```

`internal/agent/node` knows nothing about desktops; a Go Pi node would reuse it unchanged and plug
in its own `Toolset`.

**Voice** (phase 3 of docs/agent/go-pi-node.md §7; what landed and what's measured: its §3.7)
is on by default (`voiceByDefault`; the status icon toggles it live, saved as agent.json `voice`). It uses jarvisd's shared blocks: `internal/voice/ort`
(onnxruntime over purego, the *same* embedded `libonnxruntime` as `internal/voice/sherpa`, so
linux/darwin agent binaries embed it: ~44 MB instead of ~12), `internal/voice/oww`
(openWakeWord, golden-tested against Python) and `audio.Decimator`. `internal/agent/voice`
knows nothing about desktops: the Pi node will run it with HAT device names. Self-update reuses
`internal/update`'s trust root and checks (`selfupdate/`); that pulls jarvisd's SQLite driver into
the agent (+~4.5 MB), the price of one verification path.

## How drift between platforms is prevented

1. **`host.Host` is the only caller of a `Backend`.** Capability gating, the volume clamp and
   capability-name validation live there once, so three backends can't disagree on them.
2. **`Backend.ApplyVolume` receives an already-clamped level.** One clamp (`Host.SetVolume`).
3. **One contract suite, every backend, every OS** (`internal/agent/host/contract_test.go`), with
   fakes for `Sys` (shell-outs) and `Win32`. It was mutation-checked: removing the clamp,
   no-oping the gate, echoing the requested volume, killing instead of closing (each
   platform), typo'ing a capability, skipping the unknown-capability check, splicing an
   unvalidated macOS window id, and advertising minimise without xdotool are all caught.

## Invariants & gotchas

1. **Backends are constructible on any OS.** No probes, subprocesses or syscalls at
   construction. Backend files are deliberately *not* named `*_linux.go` / `*_darwin.go` /
   `*_windows.go`; only `win32_windows.go` / `win32_other.go` are build-constrained, behind
   the `Win32` interface. Break this and the Windows backend becomes untestable off Windows.
2. **Capabilities are computed per call, never cached** (AX grants get revoked, sessions come
   and go). Tools are offered per `report_tools` from the capabilities at that moment.
3. **Volume clamps, never errors.** 150 -> 100, -5 -> 0. Don't add range validation at any
   layer; numeric strings ("30", "45%") are accepted.
4. **A backend exposes exactly the `Backend` methods** (reflect test). Platform helpers stay
   unexported.
5. **Capability names are a closed set** (`KnownCapabilities`); `Host` rejects others.
6. **`open` is fire-and-forget.** No launch confirmation; it is unreliable everywhere. Linux
   refuses without a graphical session (xdg-open on a headless box exits 0 having done nothing).
7. **Close is graceful, never a kill:** `WM_CLOSE`, `wmctrl -c`, the window's AXCloseButton,
   Hyprland's `closewindow`, sway's `kill` (its close command: the app gets its close event, no signal).
8. **Window ids are opaque** (decimal HWND, X11 `0x…`, macOS `pid/index`), but each backend
   validates its own format before an id reaches a subprocess or AppleScript. The Python
   macOS provider spliced ids into AppleScript unvalidated; don't regress that.
9. **The open policy is in `internal/agent/desktop` + `internal/agent/apps`, not `host`.** Allowed: http,
   https and mailto links, any installed app *named* by the model, resolved against the
   catalogue (platform app folders + `apps.json` allow globs − deny globs), and one of the
   user's files *named* by the model (`desktop/files.go`, decision
   2026-11-13-programs-open-after-a-confirmation): found in their Documents, Downloads or
   Desktop, opened only on a single match; a document at once, a program, script, shortcut or
   unknown type only after the user's yes (`Confirm.Ask`, whatever the confirm mode). The path
   opened is always the catalogue's or the one found: never a path, URI scheme or argument from
   the model. Ambiguity is
   reported with candidates, never guessed. `--allow-open-any` restores "anything the OS can
   open" (i.e. program execution).
10. **Runs in the user's interactive session on all three platforms** (systemd *user* unit,
    LaunchAgent in `gui/$UID`, Scheduled Task with `InteractiveToken` + `LeastPrivilege`).
    Never root/system/daemon/Session 0. `internal/agent/deploy/deploy_test.go` fails CI on a conversion.
11. **The node key never reaches a log or stdout.** `Creds` implements `slog.LogValuer` and
    `String()` without it; the creds file is 0600 in a 0700 dir and `LoadCreds` refuses a
    group/world-readable one.
12. **Every `tool_call` is verified** with `POST /commands/{rid}/verify` before running
    (single use). Broker ACLs already confine publishers; this is defence in depth for a node
    that can open things.
13. **Wayland has no cross-client window API**, so `host` drives windows only where a
    compositor exposes its own IPC: Hyprland (`hyprctl`, classic dispatch then the Lua form) and
    sway (`swaymsg`), in `host/wlcomp.go`: list (with `focused`), focus, close. Neither offers
    minimise: there's no real one, and a stand-in is never offered (DESKTOP-COMMANDS.md Q4).
    GNOME/KDE Wayland still have no window control. XWayland's `DISPLAY` does not count.
    On X11 the EWMH window manager's own requests arrange windows (`_NET_WM_STATE`
    maximise/fullscreen, `_NET_MOVERESIZE_WINDOW` into half the `_NET_WORKAREA` for snap,
    `_NET_WM_DESKTOP`), each offered only when the WM advertises it. Live check on a throwaway
    Xvfb + openbox: `TestX11ArrangingLive` (`JARVIS_X11_ARRANGE=1`, under `env -i`).
14. **macOS window control needs Accessibility for "Jarvis Automation Agent.app"** (`net.jarvisautomation.agent`, `internal/agent/appid`; was `io.jarvis.agent`) plus
    an Automation grant for System Events. A bare binary added with "+" never shows in the list
    on macOS 26, so the agent ships as a bundle and calls `AXIsProcessTrustedWithOptions`
    (prompt) at startup, which makes macOS add the entry. Grants key on the signed identity:
    Developer ID / Apple Development signing (team + identifier) survives rebuilds, ad-hoc
    (cdhash) doesn't. Run it under launchd (dev-run.sh does, even in the foreground): started
    from a terminal, TCC attributes everything to the terminal app. For the same reason
    `jarvis-agent status` from a terminal reports the terminal's grants; use
    `scripts/agent-dev-run.sh --status`. Probing really lists windows (`accessProbe`).

15. **Voice behaviour is the Python node's, ported with its numbers** (threshold 0.4, 8 s
    debounce, RMS endpointing, normaliser, non-speech filter, 48 kHz uploads, speaker_audio =
    wake clip + command). `endpoint_test.go` holds goldens computed from the Python functions;
    change them only together with the Python node, or deliberately (log it in go-pi-node.md).
16. **`/conversation/end` goes out after the turn *and* start have finished**, never on start
    alone (a test catches the early-end bug that ended conversations before the stream).
17. **Any helper that forwards `uintptr(unsafe.Pointer(&x))` to C must be
    `//go:uintptrescapes`** (`ort.Runtime.call`, `host.comCall`). Without it `x` can live on the
    goroutine stack and move during the call; onnxruntime then saw NULL inputs at random
    (`TestProcessAtAnyStackDepth`).
18. **macOS microphone = TCC.** The bundle needs `NSMicrophoneUsageDescription` (guarded in
    deploy_test.go; without it macOS kills the app on first capture), and a process started over
    SSH or from a terminal gets silence or the terminal's grant: run the bundle under launchd
    (`scripts/agent-dev-run.sh`) and allow the prompt.
19. **Only the capture goroutine touches the Capture** until `Pipeline.Run` returns (ALSA's
    blocking read can't be interrupted from another thread); Run waits for it before the
    caller closes the device.
20. **Voice turns and MQTT serve one Toolset.** `run` builds a single `node.Multi` (desktop,
    then sidecar) and passes the same value to the dispatcher and `voice.Serve`; never give voice
    its own tool list. Voice continues are the *blocking* `/voice/command/continue` so tools can
    chain (list windows -> minimise); the stream route can't chain (go-pi-node.md §3.8). Tool
    calls in a voice turn aren't `/verify`'d: they come on the node's own authenticated HTTP
    response. Each call is bounded by `Config.ToolTimeout` and a panic is a failure result.
21. **Follow-up is the Python node's, widened by command-center's gate** (go-pi-node.md §3.9,
    §3.10): a window after every reply not marked `end_of_exchange` / `not_for_me`, 8 s then 6,
    then 5 (Python: 4 then 3), ≤ 5 (silent desktop steps don't count and get an 8 s window, so a process can be said step by step; ≤ 30 turns in all), answers end after 1.2 s of silence (Python 0.5) and may run
    10 s; sent as blocking `/voice/command` follow_up turns of the same conversation with
    `level_vs_wake_db`. A `not_for_me` with `keep_listening` is ignored silently and the window
    listens again (same iteration, no flush: nothing was said), at most `MaxIgnored`, for only
    what is left of the window (≥ `IgnoredGraceSecs`, 2 s): room speech never restarts it; without
    `keep_listening` (an older server) it closes the window as before. `validation_required` is
    asked aloud and answered as `validation-response` on the blocking continue. Before
    wake-free listening *after we spoke* the queue is flushed (our own reply) and a quiet-wait
    runs; keep both, a desktop has no AEC. Windows are counted in captured chunks, never
    wall-clock, so tests script the user through `Pipeline.listening` instead of racing timers.
22. **Command signals never leave the node.** A Toolset may put `node.Signals`
    (`wait_for_input`, `clear_history`, `on_response_complete`) under `node.SignalsKey` in an
    output; every consumer (the dispatcher, the voice loop) calls `node.TakeSignals` before
    posting. A deferred step runs after the conversation ends (voice) or after the result is
    posted (MQTT).
23. **Browser control** (DESIGN.md §10). One binary is agent and native host: `main()` checks
    argv (`chrome-extension://…`, or Firefox's `<manifest> browser@jarvis.agent`) before
    anything else, and in host mode **stdout is native frames only** (a test re-execs `main`
    to check). Browser tools are offered only while a browser is connected, from the same
    `node.Multi`. Page text is untrusted: it goes back between `PageBegin`/`PageEnd` with
    `<<<`/`>>>` defanged; never extract form fields. The extension takes commands only from
    its native port, from a closed set: `TestExtensionSurface` + `TestCommandParity` guard
    that; a new command needs both sides. Tab ids are `KEY:TAB` (stable browser keys).
    Socket: user-only dir, 0600, peer uid checked; never widen it. Test with headless
    browsers only (`web-ext run --arg=-headless`, `chromium --headless=new --load-extension`)
    in a scratch HOME with `JARVIS_AGENT_BROWSER_SOCKET` set: never load the extension into
    the user's real profiles. Sun_path is ~104 bytes: keep scratch socket/TMPDIR paths short.

24. **The island never takes focus, input or the agent down** (DESIGN.md §11). Click-through
    (`ignoresMouseEvents`; an empty Wayland input region), non-activating, no Dock/taskbar
    entry; any backend failure logs once and turns it off. On macOS **AppKit runs only on the
    main thread**: `main_darwin.go` locks the main goroutine, `island.Run` must be called from
    it (`run` does, directly from `main`), and every AppKit call goes through `onMain`
    (never call it from the main thread's own callbacks into Go code that waits on the agent).
    The pipeline only *reports* state (`voice.Indicator`, nil by default); it never waits on
    the screen. That loop also makes LaunchServices see the agent as the app running, so opening
    the app or `jarvis-agent://start` sends it an Apple event, not a new `start`:
    `island.RunWith`'s `AppEvents` (reopen, get-URL) handle them, on goroutines, never blocking
    the main thread. Control requests before the island exists wait for it (`runningPill`). Don't show it on a desktop someone is using in tests: the live checks
    (`JARVIS_ISLAND_MAC_LIVE`, `JARVIS_ISLAND_WAYLAND_PROBE`) are opt-in, and the Wayland one
    never attaches a buffer.

25. **A screenshot exists only for the turn that asked** (DESIGN.md §12). Captured only by
    `desktop_read_screen` on request, kept in memory (macOS's `screencapture` file: 0600 in a
    0700 temp dir, removed before `Capture` returns), never logged, sent as `image_attachments`
    in the tool output; command-center drops it at commit. Never add a cache, a "last
    screenshot" or a capture the model didn't ask for. The island is suspended for the
    capture. Don't capture someone's desktop in tests unless they agreed (`JARVIS_SCREEN_NATIVE`
    is opt-in) and never commit a capture. **Computer tasks are the exception**
    (COMPUTER-CONTROL.md C7): `computer_observe` screenshots the task's window after every
    action because cc's loop asks for it each round, with its geometry kept per run only to map
    the next action's points (`Run.keepCapture`, the last 4); the images themselves follow the
    same rules (memory only, never logged, never kept by cc past the model call).

26. **The HAT is the Python node's, ported with its numbers** (go-pi-node.md §3.11): patterns,
    colours and brightness are golden-tested against `respeaker_led_service.py` and `apa102_pi`
    (`tools/golden/export_hat.py`, run on a Pi); button 50 ms debounce, warning at 1 s, poweroff
    at 3 s. Change them only together with the Python node, or deliberately (log it in
    go-pi-node.md). The HAT is optional at every step: not detected, an SPI or GPIO error (the
    Python node holding the button line), or `--hat off` leaves the agent running without it.
    Never press "power off" in a test: `hat button` never powers off, and `Button.OnHold` is a
    function so tests use a fake.

27. **Dictation never types into a window it couldn't confirm has focus** (DESIGN.md §14). A
    named app is resolved by `winmatch.PickUnique` (one match, or the focused/only visible one,
    else `ambiguous_window`; a near spelling only when exactly one app is near), focused, then
    the active window is polled until it is that window; otherwise `focus_failed` and nothing is
    typed. A failure's `error` says "Nothing was typed: …" and what to tell the user
    (`dictate.FailureText`), and the island shows it (`FailureNote`): small models have
    claimed success over a bare error. Text: `dictate.Sanitize` (≤ 2000 characters,
    line breaks: Enter in editors, Shift+Enter elsewhere, spaces in terminals or when the focused app is
    unknown, chosen from the focused window, never by the model; control/format characters dropped), on stdin never argv, never in a
    log (`node.RedactedArgs`) or a result. Enter as a send only as the `submit` step; keys from the closed
    `dictate.Keys` set. A confirmation (`--confirm-dictation`, default `submit`) is single use, replaced by a newer
    one, and cancels on no, unclear or timeout (`Confirmer.Now`/`Timeout` are injected in
    tests). **Never type or press keys in a desktop someone is using in tests:** use fakes, or a
    nested headless compositor (`WLR_BACKENDS=headless sway` with its own `WAYLAND_DISPLAY`,
    `env -i` so no `HYPRLAND_INSTANCE_SIGNATURE` leaks in) and `jarvis-agent try`.
    **Computer tasks are the exception** (COMPUTER-CONTROL.md C7, `computer/desktop.go`): inside
    a task the executor presses modifier chords (`computeruse.KeyNames`, minus the lock/logout
    chords of `DenyAction`) and reads and writes the clipboard (`clipboard_read`/`clipboard_write`,
    only through `computer_act`), and types where the focus is after checking the app with the
    focus (deny list, blocked apps, browsers, never a password field). Dictation, voice turns
    and every other tool keep this invariant as written; nothing else touches the clipboard.

28. **Built-in typing and window control first, helpers as fallback** (installers §9.3 item 6:
    the agent binary is the whole install). On Wayland the virtual keyboard (`vkbd`) is used
    whenever the compositor advertises it; wtype/ydotool only when it doesn't. On X11, XTEST
    (`x11`) types and EWMH drives windows (`host.Linux.X`, set only by `host.Native`, so tests never
    reach a real X server; the dictate backends read the session through `Exec.Getenv` for the
    same reason); xdotool/wmctrl only without XTEST or an EWMH window manager. An XTEST remap is
    always restored (a deferred blank of every spare keycode used). `JARVIS_X11_TYPE=…` /
    `JARVIS_X11_LIST=1` / `JARVIS_X11_CLICK=x,y` (`JARVIS_X11_CHORD=ctrl+a`) /
    `JARVIS_X11_CAPTURE=1 go test -run Native ./internal/agent/x11/` are for a throwaway Xvfb only.
    GNOME/KDE Wayland type through the RemoteDesktop portal (`portal`), after the virtual keyboard
    and wtype, before ydotool. **Only `jarvis-agent dictation allow` may show the portal's
    dialog**: probing reads properties only, typing restores from the stored token, and a token
    the portal rejects is forgotten (status then names `allow` again) rather than retried. Test
    the portal on a private `dbus-daemon` only (`TestFrontend`), never the user's session bus.
    Availability is probed per call (one connection, nothing created). A built-in backend's failure is returned, never retried through a
    helper: keys may have half-arrived. `vkbd`'s settle and clock are injected; its tests use a
    scripted compositor on a socketpair. `JARVIS_VKBD_TYPE=… go test -run TestNativeType
    ./internal/agent/vkbd/` types for real, **in a nested compositor only**.

29. **The status icon never fails the agent and never touches a live desktop in tests**
    (DESIGN.md §15). Quit is the control socket's quit (exit 0); the voice toggle goes through
    `voiceSwitch` (one pipeline at a time, saved as agent.json `voice`). Test the SNI backend on a
    private `dbus-daemon` only (`TestStatusNotifierItemOnAPrivateBus`), never the session bus.
    On macOS the status item needs the AppKit loop: `run` uses `island.RunLoop` when there is no
    island; a menu click goes straight to a goroutine (the main thread never takes the tray's
    lock). The live check (`JARVIS_TRAY_MAC_LIVE`) is opt-in; a test copy of the app runs with
    `JARVIS_AGENT_NO_AX_PROMPT=1`.

30. **The setup page is the agent's only TCP listener** (DESIGN.md §13 "The setup page"). It binds
    127.0.0.1 only, every path sits under `/s/<per-launch secret>/`, the Host must be exactly
    `127.0.0.1:<port>`, a POST needs the page's Origin, `application/json` and no cross-site
    `Sec-Fetch-Site`, and no answer carries a CORS header (`firstrun_test.go` covers each; keep it
    so). The password exists only in the sign-in POST and the call to jarvisd's login; the JWT is
    in memory until the computer is added. Never log the page's URL (it carries the secret). Test
    with headless browsers against a throwaway jarvisd in a scratch HOME with fake `systemctl`/
    `xdg-open` (Remove and Start reach the service manager), never against the user's agent.

31. **Self-update installs only what the running binary's keys verified** (DESIGN.md §13
    "Self-update"). Never add an environment variable or flag that changes the keys, skips the
    signature, or accepts an older/equal version (`--force` only lets a dev build move to a
    release). What gets installed is always unpacked from the re-verified archive, never from a
    file staged earlier. Tests use fakes (`selfupdate` fixtures, a fake codesign); the e2e
    (`scripts/agent-upgrade-e2e`) refuses to run outside CI because on macOS it would restart a
    loaded `net.jarvisautomation.agent`.

## Dependencies

Beyond jarvisd's own: `github.com/eclipse/paho.mqtt.golang` (jarvisd embeds a broker; the agent is a client), `golang.org/x/sys` (Windows syscalls),
`golang.org/x/term` (password prompt), `github.com/jezek/xgb` (X11 protocol for XTEST typing and
EWMH window control; pure Go, no dependencies, Linux builds only, +0.5 MB),
`github.com/godbus/dbus/v5` (D-Bus for the RemoteDesktop portal, the status icon and a Pi's BlueZ; pure Go, needs only x/sys, Linux
builds only), `github.com/warthog618/go-gpiocdev` (the HAT button, pure
Go), `github.com/ebitengine/purego` (macOS AX, AudioToolbox,
libasound and onnxruntime via dlopen). `CGO_ENABLED=0` builds everywhere: Windows volume is
WASAPI over raw COM vtables, windows are user32, open is ShellExecuteW, macOS AX is dlopen'd
ApplicationServices. Voice at runtime needs `libasound.so.2` on Linux (present on any desktop).

## Not in scope (unchanged)

- **Mute** (if it returns: `set_muted(bool)`, never a toggle).
- **Clipboard and file mutation** (needs allowlisted roots and trash-not-unlink first).
- **Choosing which machine to act on**: the user picks the node; multi-machine targeting
  belongs in CC.
