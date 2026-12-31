"""Jarvis package sidecar.

Loads IJarvisCommand classes, from the agent's installed-packages file (a .json argument: see
load_packages) or, for the spike's --sidecar-commands, every module in a directory, and answers
JSON-lines requests on stdin:

    -> {"id": 1, "method": "describe"}
    <- {"id": 1, "result": {"tools": [{"name", "client_tool", "command", "package",
                                       "takes_over_playback_binary"}, ...],
                            "failed": {"package": "why its commands didn't load"},
                            "provider_scopes": {"package": {"google": ["scope", ...]}}}}
    -> {"id": 2, "method": "call", "params": {"command_name", "arguments", "request": {...}}}
    <- {"id": 2, "result": {"output": {...}, "signals": {"wait_for_input", "clear_history",
                                                          "on_response_complete"?}}}
    -> {"id": 3, "method": "complete", "params": {"token": "1"}}
    <- {"id": 3, "result": {"ran": true}}
    -> {"id": 4, "method": "data_summaries", "params": {"command_name", "records": [{...}, ...]}}
    <- {"id": 4, "result": {"summaries": [{"title", "subtitle", "icon"} | null, ...]}}
    -> {"id": 5, "method": "data_create", "params": {"command_name", "fields", "requesting_user_id"}}
    <- {"id": 5, "result": {"key", "record"} | {"rejected": "..."} | {"failed": "..."}}
    -> {"id": 6, "method": "reminders_due"}
    <- {"id": 6, "result": {"due": [{"id", "text", "user_id"}, ...], "pending": N}}
    -> {"id": 7, "method": "agent_run", "params": {"name": "comfyui_jobs"}}
    <- {"id": 7, "result": {"alerts": [{Alert.to_dict()}, ...]} | {"error": "..."}}
    -> {"id": 8, "method": "user_secrets", "params": {"user_id": 7}}
    <- {"id": 8, "result": {"secrets": {"command_name": [{secret}, ...]}}}   as that user
    -> {"id": 9, "method": "agent_context"}
    <- {"id": 9, "result": {"agents": {"home_assistant": {...}, ...}}}  each agent's
       get_context_data() after its last run (node_context.agents)
    <- {"id": N, "error": "..."}            on a protocol-level failure

A Pi's packages may also have background agents (the listing's "agents": IJarvisAgent
modules; describe adds them as "agents": [{"name", "package", "interval_seconds",
"run_on_startup"}]), and daemons (the listing's "daemons": IJarvisDaemon modules), which this
process only describes ("daemons": [{"name", "package", "description", "secrets"}]): each runs
in a process of its own, started as `<root> --daemon <package> <path>` (run_daemon). The Go agent owns their schedule (internal/agent/pkgagents) and runs each
with agent_run; what they post (inbox items, pushes) goes through the backends below.

A Pi's packages may also have device families and managers (the listing's "families" and
"managers"; describe adds them as "families"/"managers"). Their methods return the body the
Python node posts to jarvisd (docs/agent/go-pi-node.md §3.17):

    -> {"method": "device_scan"}                              <- {"devices": [...]}
    -> {"method": "device_list", "params": {"manager_name"}}  <- {"devices", "manager_name", "can_edit_devices"} | {"error"}
    -> {"method": "device_state", "params": {"details": {...}}}  <- {"entity_id", "domain", "state", "ui_hints"} | {..., "error"}
    -> {"method": "device_removed", "params": {"details": {...}}}  <- {"ran": bool}
    -> {"method": "store_auth", "params": {"provider", "values", "user_id"}}  <- {"stored": "family x" | null}
    -> {"method": "sign_in", "params": {"package", "provider", "values": {"code", "code_verifier", "redirect_uri"}, "user_id"}}
       <- {"stored": "..."} | {"error": "..."}
    -> {"method": "device_families"}                          <- {"families": [...], "managers": [...]}

Storage (JarvisStorage: command secrets and command data) is the agent's, not this process's
(DESIGN §16). A registered StorageBackend asks the Go agent over the same pipes, between a
request and its reply:

    <- {"from": "child", "id": K, "method": "storage.get_secret", "params": {...}}
    -> {"to": "child", "id": K, "result": ...}         or {"to": "child", "id": K, "error": "..."}

so a package reads the settings the household set from the mobile app exactly as on a Pi
(storage.get_secret(...)), with the requesting user set for user-scoped secrets.

With --backends (the Pi profile) the SDK's other node backends answer the same way: llm.*,
cc.*, timer.*, audio.*, alerts.*, inbox.*, signals.* and oauth.* go to the Go agent, which holds the
key, the timers, the alert queue and the speaker (docs/agent/go-pi-node.md §5.2).
CommandInvoker runs another loaded command in this process, and the SDK's stdlib logger
fallback writes to stderr. --backends=llm,cc,... (the desktop agent) registers only those
families; a family that isn't registered, and every family without the flag, gets the SDK's
safe defaults.

Music commands (IJarvisMusicCommand, SDK >= 0.16.0; describe marks them "music": true) are the
playback sources of docs/agent/PLAYBACK.md. The agent polls and controls them:

    -> {"method": "playback_status", "params": {"command_name"}}   <- {"state": {...} | null} | {"error"}
    -> {"method": "playback_control", "params": {"command_name", "action", "args": {...}}}
                                                                   <- {"state": {...} | null} | {"error"}
    -> {"method": "playback_artwork", "params": {"command_name"}}  <- {"mime", "data": base64} | {} | {"error"}
    -> {"method": "playback_reports"}       <- {"reports": [{"command_name", "state": {...} | null}, ...]}

A command's report() (any thread) only queues its latest state here: the agent reads stdout only
while it waits for a reply, so nothing is written unasked. playback_reports drains the queue.

"signals" are the CommandResponse fields only the node acts on; they never reach
command-center. A command's on_response_complete callable (a media command's deferred "start
playing now") stays here under a token; the agent runs it with "complete" once the spoken reply
is over.

stdout carries protocol only: print() inside commands is redirected to stderr, which the Go
agent forwards to its log. The Go agent owns the node's identity, key and MQTT; this process
never sees them.
"""

import ast
import importlib
import importlib.machinery
import importlib.util
import inspect
import json
import os
import pathlib
import re
import sys
import threading
import time
import traceback

PROTO = sys.stdout
sys.stdout = sys.stderr  # a stray print() must not corrupt the protocol

from jarvis_command_sdk import IJarvisCommand, RequestInformation  # noqa: E402
from jarvis_command_sdk.context import set_current_user_id  # noqa: E402
from jarvis_command_sdk.storage import StorageBackend, set_backend  # noqa: E402

_next_ask = 0


# A daemon's process (run_daemon): several requests may wait at once, each for its own answer,
# which a reader thread hands over. None: the serial protocol of a commands sidecar.
_WAITERS = None
_ASK_LOCK = threading.Lock()


def _ask(method: str, params: dict):
    """One reverse request to the Go agent; blocks for its answer. A commands sidecar's
    requests go one at a time; a daemon's may overlap (a chat turn takes minutes while the
    connection it holds still needs serving), so call it from a thread there."""
    global _next_ask
    if _WAITERS is None:
        # A command may ask from several threads at once: the lock is held until the answer is
        # read, so each gets its own. An answer can hold a token: never put its text in the error.
        with _ASK_LOCK:
            _next_ask += 1
            PROTO.write(json.dumps({"from": "child", "id": _next_ask, "method": method, "params": params}, default=str) + "\n")
            PROTO.flush()
            line = sys.stdin.readline()
            if not line:
                raise RuntimeError("agent closed the sidecar's input")
            msg = json.loads(line)
            if msg.get("to") != "child" or msg.get("id") != _next_ask:
                raise RuntimeError(f"unexpected answer to {method}: id {msg.get('id')}, want {_next_ask}")
    else:
        import queue

        answer = queue.SimpleQueue()
        with _ASK_LOCK:
            if _WAITERS.get("closed"):
                raise RuntimeError("agent closed the sidecar's input")
            _next_ask += 1
            _WAITERS[_next_ask] = answer
            PROTO.write(json.dumps({"from": "child", "id": _next_ask, "method": method, "params": params}, default=str) + "\n")
            PROTO.flush()
        msg = answer.get()
        if msg is None:
            raise RuntimeError("agent closed the sidecar's input")
    if msg.get("error"):
        raise RuntimeError(msg["error"])
    return msg.get("result")


class AgentStorage(StorageBackend):
    """JarvisStorage's backend: every call goes to the Go agent's settings store."""

    def save(self, command_name, data_key, data, expires_at=None):
        _ask("storage.save", {"command": command_name, "key": data_key, "data": data,
                              "expires_at": expires_at.isoformat() if expires_at else None})

    def get(self, command_name, data_key):
        return _ask("storage.get", {"command": command_name, "key": data_key})

    def get_all(self, command_name):
        return _ask("storage.get_all", {"command": command_name}) or []

    def delete(self, command_name, data_key):
        return bool(_ask("storage.delete", {"command": command_name, "key": data_key}))

    def delete_all(self, command_name):
        return int(_ask("storage.delete_all", {"command": command_name}) or 0)

    def get_secret(self, key, scope, user_id=None):
        if key in _DRAFT:  # the Secrets page's choices, not saved yet (package_setup)
            return _DRAFT[key] or None
        return _ask("storage.get_secret", {"key": key, "scope": scope, "user_id": user_id})

    def set_secret(self, key, value, scope, value_type="string", user_id=None):
        _ask("storage.set_secret", {"key": key, "value": value, "scope": scope, "value_type": value_type,
                                    "user_id": user_id})

    def delete_secret(self, key, scope, user_id=None):
        _ask("storage.delete_secret", {"key": key, "scope": scope, "user_id": user_id})


# The loaded commands, by name: CommandInvoker's lookup.
COMMANDS: dict = {}

# The values package_setup reads a package's fields with before they are saved. Empty otherwise.
_DRAFT: dict = {}


def _log_client_shim():
    """jarvis_log_client, the Python node's own log package, which N:services/reminder_service
    imports: JarvisLogger(service=...).info(msg, **fields) and the like, to stdlib logging
    (stderr, the Go agent's log)."""
    import logging
    import types

    class JarvisLogger:
        def __init__(self, service="jarvis-node", **_):
            self._log = logging.getLogger(service)

        def _emit(self, level, msg, fields):
            if fields:
                msg = f"{msg} " + " ".join(f"{k}={v}" for k, v in fields.items())
            self._log.log(level, msg, stacklevel=3)  # the caller's file, not this shim's

        def debug(self, msg, **fields):
            self._emit(logging.DEBUG, msg, fields)

        def info(self, msg, **fields):
            self._emit(logging.INFO, msg, fields)

        def warning(self, msg, **fields):
            self._emit(logging.WARNING, msg, fields)

        warn = warning

        def error(self, msg, **fields):
            self._emit(logging.ERROR, msg, fields)

        exception = error

        def critical(self, msg, **fields):
            self._emit(logging.CRITICAL, msg, fields)

    mod = types.ModuleType("jarvis_log_client")
    mod.JarvisLogger = JarvisLogger
    return mod


def register_backends(only=None) -> None:
    """The node's SDK backends: all of them (a Pi), or the families in only (a desktop has no
    timers or volume: those keep the SDK's defaults). Imported here, not at the top: a desktop
    venv may hold an SDK older than these modules."""
    import dataclasses
    import logging
    from datetime import datetime

    from jarvis_command_sdk.agent import Alert
    from jarvis_command_sdk.alert_queue import AlertQueueBackend, set_alert_queue_backend
    from jarvis_command_sdk.audio_control import AudioControlBackend, set_audio_control_backend
    from jarvis_command_sdk.cc_http import CCHttpBackend, set_cc_backend
    from jarvis_command_sdk.command_invoker import CommandInvokerBackend, set_command_invoker_backend
    from jarvis_command_sdk.inbox import InboxBackend, set_inbox_backend
    from jarvis_command_sdk.llm import LLMBackend, set_llm_backend
    from jarvis_command_sdk.signals import SignalsBackend, set_signals_backend
    from jarvis_command_sdk.timer import TimerBackend, set_timer_backend

    # get_logger's stdlib fallback; stderr is the Go agent's log.
    logging.basicConfig(stream=sys.stderr, level=logging.INFO, format="%(name)s %(levelname)s: %(message)s")
    if importlib.util.find_spec("jarvis_log_client") is None:
        sys.modules["jarvis_log_client"] = _log_client_shim()

    alert_fields = {f.name for f in dataclasses.fields(Alert)}

    def alert(d: dict):
        for k in ("created_at", "expires_at"):
            if isinstance(d.get(k), str):
                d[k] = datetime.fromisoformat(d[k])
        return Alert(**{k: v for k, v in d.items() if k in alert_fields})

    class AgentLLM(LLMBackend):
        def chat_text(self, prompt):
            return _ask("llm.chat_text", {"prompt": prompt})

    class AgentCC(CCHttpBackend):
        def post(self, path, json):
            return _ask("cc.post", {"path": path, "json": json})

    class AgentTimer(TimerBackend):
        def set(self, seconds, label=None):
            return _ask("timer.set", {"seconds": seconds, "label": label})

        def cancel(self, timer_id):
            return bool(_ask("timer.cancel", {"timer_id": timer_id}))

        def list_active(self):
            return _ask("timer.list_active", {}) or []

        def get(self, timer_id):
            return _ask("timer.get", {"timer_id": timer_id})

        def find_by_label(self, label):
            return _ask("timer.find_by_label", {"label": label})

        def clear_all(self):
            return int(_ask("timer.clear_all", {}) or 0)

    class AgentAudio(AudioControlBackend):
        def set_volume_percent(self, percent):
            return bool(_ask("audio.set_volume_percent", {"percent": percent}))

        def adjust_volume_percent(self, delta):
            return _ask("audio.adjust_volume_percent", {"delta": delta})

        def set_muted(self, muted):
            return bool(_ask("audio.set_muted", {"muted": muted}))

        def speak(self, text):
            return bool(_ask("audio.speak", {"text": text}))

    class AgentAlerts(AlertQueueBackend):
        def pending(self):
            return [alert(d) for d in _ask("alerts.pending", {}) or []]

        def flush(self):
            return [alert(d) for d in _ask("alerts.flush", {}) or []]

        def remove(self, ids):
            return int(_ask("alerts.remove", {"ids": list(ids)}) or 0)

        def count(self):
            return int(_ask("alerts.count", {}) or 0)

    class AgentInbox(InboxBackend):
        # Attachments (already validated by JarvisInbox.post) go to the agent as files, which it
        # uploads (N:services/inbox_backend.py): a path as it is, data through a temp file
        # removed once the post returns, so a 25 MB video never crosses the pipe.
        def post_inbox_item(self, command_name, *, title, summary="", body="", category="general", metadata=None,
                            user_id=None, create_push_notification=False, target_type="household", attachments=None):
            import os
            import tempfile

            temps = []
            try:
                files = []
                for att in attachments or []:
                    path = att.path
                    if path is None:
                        fd, path = tempfile.mkstemp(prefix="jarvis-inbox-")
                        temps.append(path)
                        with os.fdopen(fd, "wb") as f:
                            f.write(att.data)
                    files.append({"path": os.path.abspath(os.fspath(path)), "mime": att.mime, "filename": att.filename})
                params = {"command_name": command_name, "title": title, "summary": summary, "body": body,
                          "category": category, "metadata": metadata, "user_id": user_id,
                          "create_push_notification": create_push_notification, "target_type": target_type}
                if files:
                    params["attachments"] = files
                return _ask("inbox.post", params)
            except Exception as exc:  # a tag, never an exception, into a command
                print(f"sidecar: inbox post failed: {exc}", file=sys.stderr)
                return "http_error"
            finally:
                for path in temps:
                    try:
                        os.remove(path)
                    except OSError:
                        pass

    class AgentSignals(SignalsBackend):
        def emit_signal(self, payload):
            try:
                return _ask("signals.emit", {"payload": payload})
            except Exception as exc:
                print(f"sidecar: signal emit failed: {exc}", file=sys.stderr)
                return "http_error"

    class InProcessInvoker(CommandInvokerBackend):
        """Another loaded command, in this process; it reads its own secrets through storage,
        as the requesting user of the call in progress."""

        def invoke(self, name, request_info, /, **args):  # a package's own Python values: no _iso_dates
            cmd = COMMANDS.get(name)
            return None if cmd is None else cmd.execute(request_info, **_secrets_kwarg(cmd), **args)

    def tiles():
        # SDK 0.28.0: a package says its board tiles changed (PACKAGE-TILES.md P9). An older SDK
        # has no such call: nothing to register.
        try:
            from jarvis_command_sdk.board_tiles import TilesBackend, set_tiles_backend
        except ImportError:
            return

        class AgentTiles(TilesBackend):
            def tiles_changed(self, command_name):
                _ask("tiles.changed", {"command_name": command_name})

        set_tiles_backend(AgentTiles())

    def devices():
        # SDK 0.31.0: a package says a device's state changed (CHART-TILES.md C3). An older SDK
        # has no such call: nothing to register.
        try:
            from jarvis_command_sdk.device_events import DeviceEventsBackend, set_device_events_backend
        except ImportError:
            return

        class AgentDeviceEvents(DeviceEventsBackend):
            def device_state_changed(self, entity_id):
                _ask("devices.changed", {"entity_id": entity_id})

        set_device_events_backend(AgentDeviceEvents())

    def oauth():
        # SDK 0.36.0: get_access_token(_info) for a shared sign-in (Google, Microsoft, Spotify),
        # as the person the call runs for; the Go agent asks jarvisd. An older SDK has no oauth.
        try:
            from jarvis_command_sdk.context import get_current_user_id
            from jarvis_command_sdk.oauth import OAuthBackend, set_oauth_backend
        except ImportError:
            return

        class AgentOAuth(OAuthBackend):
            def access_token(self, provider):
                return (self.access_token_info(provider) or {}).get("token")

            def access_token_info(self, provider):
                uid = get_current_user_id()
                if uid is None:
                    return None
                info = _ask("oauth.token", {"provider": provider, "user_id": uid})
                if not info:
                    return None
                # jarvisd says "own" for the person's sign-in: name them by their user id.
                return {"token": info.get("token"), "account": str(uid) if info.get("account") == "own" else info.get("account")}

        set_oauth_backend(AgentOAuth())

    for family, register in (
            ("tiles", tiles), ("devices", devices), ("oauth", oauth),
            ("llm", lambda: set_llm_backend(AgentLLM())), ("cc", lambda: set_cc_backend(AgentCC())),
            ("timer", lambda: set_timer_backend(AgentTimer())),
            ("audio", lambda: set_audio_control_backend(AgentAudio())),
            ("alerts", lambda: set_alert_queue_backend(AgentAlerts())),
            ("inbox", lambda: set_inbox_backend(AgentInbox())),
            ("signals", lambda: set_signals_backend(AgentSignals())),
            ("invoker", lambda: set_command_invoker_backend(InProcessInvoker()))):
        if only is None or family in only:
            register()


def _commands_in(module) -> list:
    return [cls() for _, cls in inspect.getmembers(module, inspect.isclass)
            if issubclass(cls, IJarvisCommand) and cls.__module__ == module.__name__ and not inspect.isabstract(cls)]


def load_commands(directory: str) -> dict:
    """The spike's layout: every *.py in one directory is a module of commands."""
    found = {}
    for path in sorted(pathlib.Path(directory).glob("*.py")):
        spec = importlib.util.spec_from_file_location(f"jarvis_pkg_{path.stem}", path)
        if spec is None or spec.loader is None:
            continue
        module = importlib.util.module_from_spec(spec)
        try:
            spec.loader.exec_module(module)
        except Exception:
            print(f"sidecar: failed to load {path.name}:\n{traceback.format_exc()}", file=sys.stderr)
            continue
        for cmd in _commands_in(module):
            found[cmd.command_name] = cmd
    return found


# Installed packages whose commands didn't load, by package name: the agent refuses an install
# that lands here and reports the rest as unhealthy.
FAILED: dict = {}
# The package each command came from.
PACKAGE_OF: dict = {}
# The installed packages' device families by protocol_name, and device managers by name.
FAMILIES: dict = {}
MANAGERS: dict = {}
# The package each device family and manager came from.
FAMILY_PACKAGE: dict = {}
MANAGER_PACKAGE: dict = {}
# A family's file in its package (device_families/<name>/protocol.py): a camera watcher runs it.
FAMILY_FILE: dict = {}
MANAGER_FILE: dict = {}  # a Pantry manager's file in its package (state watchers, CHART-TILES.md C17)

# Forge test installs ("test:<name>" packages): what they did during the test window (their log
# lines, scans and device controls), read by the agent through test_events for Send to Forge.
TEST_ROOTS: dict = {}  # package root (resolved) -> package name
TEST_EVENTS: dict = {}  # package name -> its newest events
_TEST_LOCK = threading.Lock()
_TEST_SEQ = 0
_MAX_TEST_EVENTS = 300
_MAX_EVENT_CHARS = 4000


def _test_event(package, kind: str, **fields) -> None:
    """Keep one event of a test package (other packages are not recorded)."""
    global _TEST_SEQ
    if not package or not package.startswith("test:"):
        return
    import collections
    from datetime import datetime, timezone

    with _TEST_LOCK:
        _TEST_SEQ += 1
        ev = {"seq": _TEST_SEQ, "at": datetime.now(timezone.utc).isoformat(timespec="milliseconds"), "kind": kind, **fields}
        TEST_EVENTS.setdefault(package, collections.deque(maxlen=_MAX_TEST_EVENTS)).append(ev)


def _test_package_of(path: str):
    """The test package a source file belongs to, or None."""
    import os

    real = os.path.realpath(path or "")
    for root, package in TEST_ROOTS.items():
        if real.startswith(root + os.sep):
            return package
    return None


class _TestLogHandler(__import__("logging").Handler):
    """A test package's log records (by the file that logged them) as its events."""

    def emit(self, record):
        package = _test_package_of(record.pathname)
        if package is None:
            return
        try:
            msg = record.getMessage()
            if record.exc_info:
                msg += "\n" + "".join(traceback.format_exception(*record.exc_info))
        except Exception as exc:  # a bad format string must not break the package's call
            msg = f"{record.msg!r} (unformattable: {exc})"
        _test_event(package, "log", level=record.levelname, logger=record.name, message=msg[:_MAX_EVENT_CHARS])


def _install_test_log_handler() -> None:
    """Catch test packages' records down to INFO. A desktop node has no logging set up (records
    reached stderr only at WARNING, through logging's last resort): keep that, alongside."""
    import logging

    root = logging.getLogger()
    if not root.handlers:
        stderr = logging.StreamHandler(sys.stderr)
        stderr.setLevel(logging.WARNING)
        stderr.setFormatter(logging.Formatter("%(name)s %(levelname)s: %(message)s"))
        root.addHandler(stderr)
    handler = _TestLogHandler()
    handler.setLevel(logging.INFO)
    root.addHandler(handler)
    if root.level > logging.INFO or root.level == logging.NOTSET:
        root.setLevel(logging.INFO)


def _sensitive_values(package: str) -> list:
    """The values of the sensitive secrets a package declares (its families', managers' and
    commands'), longest first, to mask in what leaves the node. User-scoped ones are left out:
    there is no user to read them as."""
    from jarvis_command_sdk.storage import get_backend

    owners = [o for n, o in FAMILIES.items() if FAMILY_PACKAGE.get(n) == package]
    owners += [o for n, o in MANAGERS.items() if MANAGER_PACKAGE.get(n) == package]
    owners += [o for n, o in COMMANDS.items() if PACKAGE_OF.get(n) == package]
    backend, values = get_backend(), set()
    for owner in owners:
        try:
            declared = owner.required_secrets or []
        except Exception:
            continue
        for secret in declared:
            scope = getattr(secret, "scope", "integration")
            if not getattr(secret, "is_sensitive", True) or scope == "user" or backend is None:
                continue
            try:
                value = backend.get_secret(secret.key, scope)
            except Exception:
                value = None
            if value and len(str(value)) >= 4:
                values.add(str(value))
    return sorted(values, key=len, reverse=True)


def _mask(value, secrets: list):
    if isinstance(value, str):
        for s in secrets:
            value = value.replace(s, "[secret]")
        return value
    if isinstance(value, dict):
        return {k: _mask(v, secrets) for k, v in value.items()}
    if isinstance(value, list):
        return [_mask(v, secrets) for v in value]
    return value


def secret_keys(params: dict) -> dict:
    """{"packages": {package: [{"key", "scope"}]}}: the secrets each loaded package declares (its
    commands', families', managers' and agents' required_secrets, and the OAuth tokens it keeps for
    its own provider). The node forgets a removed package's keys that no package still declares."""
    owners = [(PACKAGE_OF.get(n), o) for n, o in COMMANDS.items()]
    owners += [(FAMILY_PACKAGE.get(n), o) for n, o in FAMILIES.items()]
    owners += [(MANAGER_PACKAGE.get(n), o) for n, o in MANAGERS.items()]
    owners += [(AGENT_PACKAGE.get(n), o) for n, o in AGENTS.items()]
    out: dict = {}
    for package, owner in owners:
        if not package:
            continue  # the node's built-in commands
        try:
            # all_possible_secrets too: fields that follow a person's own setting (Calendar's CalDAV server)
            declared = list(owner.required_secrets or []) + list(getattr(owner, "all_possible_secrets", None) or [])
        except Exception:
            continue
        keys = out.setdefault(package, [])
        for key in [{"key": s.key, "scope": getattr(s, "scope", "integration")} for s in declared] + _auth_keys(owner):
            if key not in keys:
                keys.append(key)
    return {"packages": out}


def _auth_keys(owner) -> list:
    """The OAuth tokens a package keeps for its own provider (token_refresh's keys), forgotten with
    it. None for a shared sign-in provider (Accounts > Google): that sign-in is the person's."""
    try:
        auth = getattr(owner, "authentication", None)
        provider = auth and auth.provider
    except Exception:
        return []
    if not provider or provider in SIGN_IN_PROVIDERS:
        return []
    scope = _refresh_scope(auth, owner)
    names = [getattr(auth, "access_token_secret_key", None), getattr(auth, "refresh_token_secret_key", None),
             f"TOKEN_EXPIRES_AT_{provider.upper()}"]
    return [{"key": n, "scope": scope} for n in names if n]


def test_events(params: dict) -> dict:
    """{"events": [...], "last": seq, "head": seq}: a test package's events after params["after"],
    with its sensitive secrets masked (they leave the node with Send to Forge). head is the newest
    event of any package: below "after", this sidecar is a new one and counts from 0 again."""
    package, after = params.get("package") or "", int(params.get("after") or 0)
    with _TEST_LOCK:
        events = [dict(e) for e in TEST_EVENTS.get(package, ()) if e["seq"] > after]
        head = _TEST_SEQ
    secrets = _sensitive_values(package) if events else []
    return {"events": [_mask(e, secrets) for e in events], "last": events[-1]["seq"] if events else after, "head": head}
# The installed packages' background agents by name, and the package each came from.
AGENTS: dict = {}
AGENT_PACKAGE: dict = {}
# Each agent's get_context_data() after its last run, or its error (N:services/
# agent_scheduler_service._context_cache): what agent_context answers and what package code
# reads through the services.agent_scheduler_service shim.
AGENT_CONTEXT: dict = {}


# The Python node's modules that Pantry packages import (services.secret_service, utils.
# config_service, device_families.domains, ...), from nodecompat/ beside this script
# ($JARVIS_NODECOMPAT): the node's own pure code copied as it is, and its I/O modules over the Go
# agent. These are the I/O ones: registered by name so they win over a Pi's jarvis-node-setup
# copies, which read the Python node's database instead of the agent's store.
_NODE_IO_MODULES = (
    "device_families.base",
    "services.secret_service", "services.command_auth_service", "services.agent_scheduler_service",
    "services.direct_device_service", "services.storage_backend", "services.node_llm_client",
    "services.proposal_client",
    "utils.config_service", "utils.service_discovery", "utils.device_family_discovery_service",
    "clients.rest_client", "scripts.text_to_speech",
)
# The node's install layout for another package's components (commands/custom_commands/<x>/):
# here every installed package's own commands/, device_families/, ... directory.
_NODE_LAYOUT = {"commands.custom_commands": "commands", "device_families.custom_families": "device_families",
                "agents.custom_agents": "agents", "device_managers.custom_managers": "device_managers"}
NODE_ROOTS: list = []
_NODE_INFO: dict = {}
_NODE_INFO_WARNED: list = []


def _node_info() -> dict:
    """The Go agent's node.info (node_id, room, household_id, command_center_url, home_context),
    once per sidecar; {} while the agent can't answer (asked again next time)."""
    if not _NODE_INFO:
        try:
            _NODE_INFO.update(_ask("node.info", {}) or {})
        except Exception as exc:  # noqa: BLE001 — no host, or no server yet
            if not _NODE_INFO_WARNED:
                _NODE_INFO_WARNED.append(True)
                print(f"sidecar: node info unavailable: {exc}", file=sys.stderr)
    return dict(_NODE_INFO)


def _node_compat_bridge():
    """jarvis_node_compat: what nodecompat's modules reach in this process and the Go agent."""
    import types

    bridge = types.ModuleType("jarvis_node_compat")
    bridge.ask = _ask
    bridge.families = lambda: FAMILIES
    bridge.agent_context = lambda: dict(AGENT_CONTEXT)
    bridge.node_info = _node_info
    return bridge


class _NodeLayoutFinder:
    """commands.custom_commands (and the like) as namespace packages over every installed
    package's commands/ (...), so `from commands.custom_commands.get_news.command import ...`
    finds the package that has it, as on the node."""

    @staticmethod
    def find_spec(fullname, path=None, target=None):
        sub = _NODE_LAYOUT.get(fullname)
        if sub is None:
            return None
        locs = [str(pathlib.Path(r, sub)) for r in NODE_ROOTS if pathlib.Path(r, sub).is_dir()]
        if not locs:
            return None
        spec = importlib.machinery.ModuleSpec(fullname, None, is_package=True)
        spec.submodule_search_locations = locs
        return spec


def _node_compat_dir() -> str:
    d = os.environ.get("JARVIS_NODECOMPAT") or ""
    return d if d and os.path.isdir(d) else ""


def _install_node_compat(roots: list) -> None:
    """Make the Python node's modules importable for packages (see _NODE_IO_MODULES): the
    nodecompat tree after the package roots on sys.path (a package's own code wins), the I/O
    modules registered by name, and the node's custom_* layout. Before the packages load."""
    sys.modules.setdefault("jarvis_node_compat", _node_compat_bridge())
    if "jarvis_log_client" not in sys.modules and importlib.util.find_spec("jarvis_log_client") is None:
        sys.modules["jarvis_log_client"] = _log_client_shim()  # the node modules log through it
    NODE_ROOTS[:] = [r for r in roots if r]
    # First: a Pi's jarvis-node-setup has its own (empty) commands/custom_commands, which would
    # otherwise hide every installed package's commands.
    if _NodeLayoutFinder not in sys.meta_path:
        sys.meta_path.insert(0, _NodeLayoutFinder)
    for name, sub in _NODE_LAYOUT.items():
        module = sys.modules.get(name)  # already imported (a Pi's built-ins): search ours too
        if module is not None and hasattr(module, "__path__"):
            locs = [str(pathlib.Path(r, sub)) for r in NODE_ROOTS if pathlib.Path(r, sub).is_dir()]
            module.__path__ = locs + [d for d in module.__path__ if d not in locs]
    compat = _node_compat_dir()
    if not compat:
        return
    for r in NODE_ROOTS:
        if r not in sys.path:
            sys.path.append(r)
    if compat not in sys.path:
        sys.path.append(compat)
    for name in _NODE_IO_MODULES:
        parent, _, leaf = name.rpartition(".")
        spec = importlib.util.spec_from_file_location(name, os.path.join(compat, *name.split(".")) + ".py")
        module = importlib.util.module_from_spec(spec)
        sys.modules[name] = module
        try:
            spec.loader.exec_module(module)
            setattr(importlib.import_module(parent), leaf, module)
        except BaseException as exc:  # one module failing must not take the others down
            del sys.modules[name]
            print(f"sidecar: node module {name} not available: {exc}", file=sys.stderr)


# What command-center reads from an agent's context (the prompt's device list and
# get_ha_entities); the rest (Home Assistant's every entity with its attributes) stays here
# for the packages, out of every conversation start and tool report.
_CONTEXT_FOR_CC = ("light_controls", "device_controls", "floors")


def agent_context() -> dict:
    """{"agents": {name: context}}: the agents' context for a conversation's node_context, only
    the keys command-center reads; an agent with none of them is left out."""
    out = {}
    for name, ctx in AGENT_CONTEXT.items():
        if isinstance(ctx, dict):
            kept = {k: ctx[k] for k in _CONTEXT_FOR_CC if k in ctx}
            if kept:
                out[name] = kept
    return {"agents": out}
# The packages' daemons, by name, for their settings only: each runs in a process of its own
# (run_daemon), never here.
DAEMONS: dict = {}
DAEMON_PACKAGE: dict = {}


def load_packages(listing: str) -> dict:
    """Installed Pantry packages, from the agent's commands file:

        {"packages": [{"name": "pkg", "root": "/abs/dir", "commands": ["commands/x/command.py"]}],
         "builtins": {"package": "commands", "skip": ["routine_command"]}}   (builtins: a Pi's)

    The built-ins load first; a package command with a built-in's name is refused.

    Each package is imported as its own top-level package (jarvis_pkgs_<name>), so two packages
    may both have a commands/get_weather/ and a command's relative imports work. Its root also
    goes on sys.path for the shared code a bundle imports by absolute name, as on a Pi.
    """
    with open(listing, encoding="utf-8") as f:
        doc = json.load(f)
    packages = doc.get("packages") or []
    found = load_builtins(doc["builtins"]) if doc.get("builtins") else {}
    roots = [pkg["root"] for pkg in packages]
    compat = _node_compat_dir()
    _share_top_level(roots + ([compat] if compat else []))
    _install_node_compat(roots)
    for pkg in packages:
        name, root = pkg["name"], pkg["root"]
        if name.startswith("test:"):
            TEST_ROOTS[str(pathlib.Path(root).resolve())] = name
        top = _mount(name, root)
        for rel in pkg.get("commands") or []:
            dotted = top + "." + rel[: -len(".py")].replace("/", ".")
            try:
                module = importlib.import_module(dotted)
                commands = _commands_in(module)
            except BaseException as exc:  # a SystemExit at import time is a broken package too
                print(f"sidecar: {name}: failed to load {rel}:\n{traceback.format_exc()}", file=sys.stderr)
                FAILED[name] = f"{rel}: {type(exc).__name__}: {exc}"
                continue
            if not commands:
                FAILED[name] = f"{rel}: no IJarvisCommand in it"
                continue
            for cmd in commands:
                try:
                    cname = cmd.command_name
                except Exception as exc:
                    FAILED[name] = f"{rel}: command_name: {exc}"
                    continue
                if cname in found and PACKAGE_OF.get(cname) != name:
                    FAILED[name] = f"{rel}: command {cname} is already provided by {PACKAGE_OF.get(cname) or 'the node'}"
                    continue
                found[cname] = cmd
                PACKAGE_OF[cname] = name
        for rel in pkg.get("families") or []:
            _load_device_component(name, top, rel, "protocol_name", FAMILIES)
        for rel in pkg.get("managers") or []:
            _load_device_component(name, top, rel, "name", MANAGERS)
        for rel in pkg.get("agents") or []:
            _load_agent(name, top, rel)
        for rel in pkg.get("daemons") or []:
            _load_daemon(name, top, rel)
    return found


def _share_top_level(roots: list) -> None:
    """A top-level package that several package roots have (each its own device_families/) is
    one package over all their directories, as the Python node's single device_families tree
    was: otherwise the first root on sys.path takes the name and the others' absolute imports
    (from device_families.zwave import …) fail. Only when every __init__.py is empty or a
    docstring and comments: one with code is left to the normal import (first root wins)."""
    dirs = {}
    for root in roots:
        try:
            entries = sorted(pathlib.Path(root).iterdir())
        except OSError:
            continue
        for d in entries:
            if d.name.isidentifier() and (d / "__init__.py").is_file():
                dirs.setdefault(d.name, []).append(d)
    for name, found in dirs.items():
        if len(found) < 2 or name in sys.modules or not all(_empty_init(d / "__init__.py") for d in found):
            continue
        spec = importlib.machinery.ModuleSpec(name, None, is_package=True)
        spec.submodule_search_locations = [str(d) for d in found]
        sys.modules[name] = importlib.util.module_from_spec(spec)


def _empty_init(path: pathlib.Path) -> bool:
    try:
        body = ast.parse(path.read_text(encoding="utf-8")).body
    except (OSError, SyntaxError, ValueError):
        return False
    return all(isinstance(n, ast.Expr) and isinstance(n.value, ast.Constant) for n in body)


def _mount(name: str, root: str) -> str:
    """Package name at root as its own top-level package, and its root on sys.path; the
    top-level package's name."""
    top = "jarvis_pkgs_" + re.sub(r"\W", "_", name)
    spec = importlib.machinery.ModuleSpec(top, None, is_package=True)
    spec.submodule_search_locations = [root]
    sys.modules[top] = importlib.util.module_from_spec(spec)
    if root not in sys.path:
        sys.path.append(root)
    deps = pathlib.Path(root, ".deps")
    if deps.is_dir():  # a test install's own Python packages: after the venv's, which win
        import site

        site.addsitedir(str(deps))
    return top


def _run_until_closed(what: str, package: str, run) -> int:
    """run() (a coroutine function) until it ends or the agent closes our input, which cancels
    it. The exit code: 0 stopped by the agent, 3 run() returned, 1 it raised."""
    import asyncio

    async def main():
        loop, task = asyncio.get_running_loop(), asyncio.current_task()

        def answers():
            for line in sys.stdin:
                try:
                    msg = json.loads(line)
                except ValueError:
                    continue
                with _ASK_LOCK:
                    waiter = _WAITERS.pop(msg.get("id"), None)
                if waiter is not None:
                    waiter.put(msg)
            with _ASK_LOCK:  # the agent closed our input: stop
                waiting = [w for k, w in _WAITERS.items() if k != "closed"]
                _WAITERS.clear()
                _WAITERS["closed"] = True
            for waiter in waiting:
                waiter.put(None)
            loop.call_soon_threadsafe(task.cancel)

        threading.Thread(target=answers, daemon=True).start()
        await run()

    try:
        asyncio.run(main())
    except asyncio.CancelledError:
        return 0
    except BaseException:
        print(f"sidecar: {what} {package} failed:\n{traceback.format_exc()}", file=sys.stderr)
        return 1
    print(f"sidecar: {what} {package}: run() returned", file=sys.stderr)
    return 3


def run_daemon(root: str, package: str, rel: str) -> int:
    """A package's daemon (daemons/<name>/daemon.py: an IJarvisDaemon), alone in this process:
    its run() until the agent closes our input, which cancels it. The exit code: 0 stopped by
    the agent, 3 run() returned, 1 it raised, 4 it couldn't be loaded."""
    global _WAITERS
    _WAITERS = {}
    try:
        from jarvis_command_sdk import IJarvisDaemon

        module = importlib.import_module(_mount(package, root) + "." + rel[: -len(".py")].replace("/", "."))
        found = [cls for _, cls in inspect.getmembers(module, inspect.isclass)
                 if issubclass(cls, IJarvisDaemon) and cls.__module__ == module.__name__ and not inspect.isabstract(cls)]
        if not found:
            raise RuntimeError(f"{rel}: no IJarvisDaemon in it")
        daemon = found[0]()
    except BaseException:
        print(f"sidecar: {package}: failed to load {rel}:\n{traceback.format_exc()}", file=sys.stderr)
        return 4
    set_current_user_id(None)
    return _run_until_closed("daemon", package, daemon.run)


# --- Camera events (jarvis-server docs/cc/camera-link.md D7, D8) ---

# Repeats of one camera's motion or detections closer together than this are dropped; ring,
# online and offline always pass.
CAMERA_COALESCE_S = 10.0
_CAMERA_NEVER_COALESCED = frozenset({"ring", "online", "offline"})
# How long jarvisd keeps each kind as a live Signal.
_CAMERA_TTL_S = {"ring": 300, "online": 600, "offline": 600}
_CAMERA_TTL_DEFAULT_S = 120


class CameraCoalescer:
    """Decides which camera events go to jarvisd: every ring, online and offline; a motion or
    detection only when the same camera hasn't sent that kind in the last CAMERA_COALESCE_S."""

    def __init__(self, window: float = CAMERA_COALESCE_S):
        self.window = window
        self.last: dict = {}

    def passes(self, entity_id: str, kind: str, now: float) -> bool:
        if kind in _CAMERA_NEVER_COALESCED:
            return True
        key = (entity_id, kind)
        prev = self.last.get(key)
        if prev is not None and now - prev < self.window:
            return False
        self.last[key] = now
        return True


def camera_signal(protocol: str, event) -> dict:
    """The JarvisSignals.emit arguments for a CameraEvent: kind camera.<kind>, one row per
    camera and kind, no summary (camera events don't go into the voice prompt)."""
    d = event.to_dict()
    return {"kind": "camera." + d["kind"], "source_key": f"camera:{d['entity_id']}:{d['kind']}",
            "facts": {"entity_id": d["entity_id"], "protocol": protocol, "at": d["at"], "detail": d["detail"]},
            "ttl_seconds": _CAMERA_TTL_S.get(d["kind"], _CAMERA_TTL_DEFAULT_S)}


async def forward_camera_events(fam, protocol: str, emit, clock=None) -> None:
    """Runs the family's watch_events() and hands each event that passes the coalescer to emit
    (JarvisSignals.emit's keyword arguments). Something that isn't a CameraEvent is logged and
    skipped. Returns when the generator ends; raises what it raises."""
    import time

    from jarvis_command_sdk import CameraEvent

    clock = clock or time.monotonic
    gen = fam.watch_events()
    if gen is None:
        raise RuntimeError(f"{protocol}: watch_events() returned None")
    co = CameraCoalescer()
    async for ev in gen:
        if not isinstance(ev, CameraEvent):
            print(f"sidecar: camera watcher {protocol}: skipping {type(ev).__name__}, not a CameraEvent", file=sys.stderr)
            continue
        if co.passes(ev.entity_id, ev.kind, clock()):
            tag = emit(**camera_signal(protocol, ev))
            if tag != "ok":
                print(f"sidecar: camera watcher {protocol}: {ev.kind} not sent: {tag}", file=sys.stderr)


def has_camera_events(fam) -> bool:
    """The family (a class or an instance) is an IJarvisCamera that overrides watch_events (an
    SDK older than 0.22.0 has no cameras: False)."""
    try:
        from jarvis_command_sdk import IJarvisCamera
    except ImportError:
        return False
    cls = fam if isinstance(fam, type) else type(fam)
    return issubclass(cls, IJarvisCamera) and cls.watch_events is not IJarvisCamera.watch_events


def run_camera_watcher(root: str, package: str, rel: str) -> int:
    """A device family's watch_events() (device_families/<name>/protocol.py: an
    IJarvisDeviceProtocol and IJarvisCamera), alone in this process, its events sent to jarvisd
    as camera.* Signals. Exit codes as run_daemon's."""
    global _WAITERS
    _WAITERS = {}
    try:
        from jarvis_command_sdk import IJarvisDeviceProtocol, JarvisSignals

        module = importlib.import_module(_mount(package, root) + "." + rel[: -len(".py")].replace("/", "."))
        found = [cls for _, cls in inspect.getmembers(module, inspect.isclass)
                 if issubclass(cls, IJarvisDeviceProtocol) and cls.__module__ == module.__name__
                 and not inspect.isabstract(cls)]
        fam = next((cls() for cls in found if has_camera_events(cls)), None)
        if fam is None:
            raise RuntimeError(f"{rel}: no IJarvisCamera with watch_events in it")
        protocol = fam.protocol_name
    except BaseException:
        print(f"sidecar: {package}: failed to load {rel}:\n{traceback.format_exc()}", file=sys.stderr)
        return 4
    set_current_user_id(None)
    signals = JarvisSignals("camera:" + protocol)
    return _run_until_closed("camera watcher", package, lambda: forward_camera_events(fam, protocol, signals.emit))


# --- Device state watchers (jarvis-server docs/CHART-TILES.md C17) ---

def has_state_watch(obj) -> bool:
    """The protocol or manager overrides watch_states (SDK 0.32.0; an older SDK: False)."""
    try:
        from jarvis_command_sdk import watches_states
    except ImportError:
        return False
    return watches_states(obj)


async def forward_states(obj, name: str, changed) -> None:
    """Runs obj's watch_states() and hands each entity_id it yields to changed (the SDK's
    device_state_changed, which the node batches). Anything else is logged and skipped. Returns
    when the generator ends; raises what it raises."""
    gen = obj.watch_states()
    if gen is None:
        raise RuntimeError(f"{name}: watch_states() returned None")
    async for entity_id in gen:
        if not isinstance(entity_id, str) or not entity_id:
            print(f"sidecar: state watcher {name}: skipping {entity_id!r}, not an entity_id", file=sys.stderr)
            continue
        changed(entity_id)


def run_state_watcher(root: str, package: str, rel: str) -> int:
    """A device family's or manager's watch_states() (device_families/<name>/protocol.py or
    device_managers/<name>/manager.py), alone in this process, each changed device sent to
    jarvisd as devices.changed. Exit codes as run_daemon's."""
    global _WAITERS
    _WAITERS = {}
    try:
        from jarvis_command_sdk import IJarvisDeviceManager, IJarvisDeviceProtocol, device_state_changed

        module = importlib.import_module(_mount(package, root) + "." + rel[: -len(".py")].replace("/", "."))
        found = [cls for _, cls in inspect.getmembers(module, inspect.isclass)
                 if issubclass(cls, (IJarvisDeviceProtocol, IJarvisDeviceManager)) and cls.__module__ == module.__name__
                 and not inspect.isabstract(cls) and has_state_watch(cls)]
        if not found:
            raise RuntimeError(f"{rel}: no device protocol or manager with watch_states in it")
        obj = found[0]()
        name = getattr(obj, "protocol_name", None) or getattr(obj, "name", None) or rel
    except BaseException:
        print(f"sidecar: {package}: failed to load {rel}:\n{traceback.format_exc()}", file=sys.stderr)
        return 4
    set_current_user_id(None)
    return _run_until_closed("state watcher", package, lambda: forward_states(obj, name, device_state_changed))


def _load_agent(package: str, top: str, rel: str) -> None:
    """A Pantry background agent (agents/<name>/agent.py: an IJarvisAgent, as
    N:utils/agent_discovery_service finds it). One that doesn't load fails its package."""
    from jarvis_command_sdk import IJarvisAgent

    try:
        module = importlib.import_module(top + "." + rel[: -len(".py")].replace("/", "."))
        found = [cls() for _, cls in inspect.getmembers(module, inspect.isclass)
                 if issubclass(cls, IJarvisAgent) and cls.__module__ == module.__name__ and not inspect.isabstract(cls)]
        if not found:
            FAILED[package] = f"{rel}: no IJarvisAgent in it"
        for agent in found:
            name = agent.name
            if name in AGENTS and AGENT_PACKAGE.get(name) != package:
                FAILED[package] = f"{rel}: agent {name} is already provided by {AGENT_PACKAGE[name]}"
                continue
            AGENTS[name] = agent
            AGENT_PACKAGE[name] = package
    except BaseException as exc:
        print(f"sidecar: {package}: failed to load {rel}:\n{traceback.format_exc()}", file=sys.stderr)
        FAILED[package] = f"{rel}: {type(exc).__name__}: {exc}"


def _load_daemon(package: str, top: str, rel: str) -> None:
    """A package's daemon (daemons/<name>/daemon.py: an IJarvisDaemon), loaded to describe its
    settings; it is never run here. One that doesn't load fails its package."""
    try:
        from jarvis_command_sdk import IJarvisDaemon

        module = importlib.import_module(top + "." + rel[: -len(".py")].replace("/", "."))
        found = [cls() for _, cls in inspect.getmembers(module, inspect.isclass)
                 if issubclass(cls, IJarvisDaemon) and cls.__module__ == module.__name__ and not inspect.isabstract(cls)]
        if not found:
            FAILED[package] = f"{rel}: no IJarvisDaemon in it"
        for daemon in found:
            DAEMONS[daemon.name] = daemon
            DAEMON_PACKAGE[daemon.name] = package
    except BaseException as exc:
        print(f"sidecar: {package}: failed to load {rel}:\n{traceback.format_exc()}", file=sys.stderr)
        FAILED[package] = f"{rel}: {type(exc).__name__}: {exc}"


def describe_daemons() -> list:
    """The loaded daemons with the settings they need."""
    out = []
    for name in sorted(DAEMONS):
        try:
            description = str(DAEMONS[name].description or "")
        except Exception:
            description = ""
        out.append({"name": name, "package": DAEMON_PACKAGE[name], "description": description,
                    "secrets": _secrets_of(DAEMONS[name], name)})
    return out


def describe_agents() -> list:
    """The loaded agents and their schedules; one whose schedule can't be read fails its package."""
    out = []
    for name in sorted(AGENTS):
        try:
            sched = AGENTS[name].schedule
            try:
                description = str(AGENTS[name].description or "")
            except Exception:
                description = ""
            out.append({"name": name, "package": AGENT_PACKAGE[name], "interval_seconds": int(sched.interval_seconds),
                        "run_on_startup": bool(sched.run_on_startup), "description": description,
                        "secrets": _secrets_of(AGENTS[name], name)})
        except Exception as exc:
            print(f"sidecar: skipping agent {name}: {exc}", file=sys.stderr)
            FAILED[AGENT_PACKAGE[name]] = f"agent {name}: schedule: {type(exc).__name__}: {exc}"
    return out


# A failed agent run's event keeps the end of its traceback (where the error is), under jarvisd's
# 2 KB per event.
_MAX_AGENT_ERROR = 1500


def agent_run(params: dict) -> dict:
    """One run of an agent (N:services/agent_scheduler_service._run_agent_safe; the Go agent
    owns the schedule and the alert queue): await run(), then its alerts. A run that raises is
    {"error"}; alerts that can't be read are none."""
    name = params.get("name")
    agent = AGENTS.get(name)
    if agent is None:
        raise RuntimeError(f"no agent {name!r} in this sidecar")
    set_current_user_id(None)
    _seed_home_context()
    package = AGENT_PACKAGE.get(name)
    started = time.monotonic()
    try:
        _run(agent.run())
    except BaseException as exc:  # a SystemExit in run() must not end the sidecar
        from datetime import datetime, timezone

        AGENT_CONTEXT[name] = {"last_error": str(exc), "error_time": datetime.now(timezone.utc).isoformat()}
        print(f"sidecar: agent {name} failed:\n{traceback.format_exc()}", file=sys.stderr)
        _test_event(package, "agent", agent=name, ms=int((time.monotonic() - started) * 1000),
                    error=traceback.format_exc()[-_MAX_AGENT_ERROR:])
        return {"error": f"{type(exc).__name__}: {exc}"}
    ms = int((time.monotonic() - started) * 1000)
    try:
        if getattr(agent, "include_in_context", True):
            AGENT_CONTEXT[name] = agent.get_context_data() or {}
    except Exception as exc:
        print(f"sidecar: agent {name}: context not read: {exc}", file=sys.stderr)
    alerts = []
    try:
        alerts = [a.to_dict() for a in agent.get_alerts() or []]
    except Exception as exc:
        print(f"sidecar: agent {name}: alerts not read: {exc}", file=sys.stderr)
        _test_event(package, "agent", agent=name, ms=ms, error=f"get_alerts: {type(exc).__name__}: {exc}")
        return {"alerts": alerts}
    # A summary: jarvisd keeps an event of up to 2 KB.
    _test_event(package, "agent", agent=name, ms=ms, ok=True, alert_count=len(alerts),
                alerts=[{"title": str(a.get("title", ""))[:100], "summary": str(a.get("summary", ""))[:200],
                         "priority": a.get("priority")} for a in alerts[:3]])
    return {"alerts": alerts}


def _load_device_component(package: str, top: str, rel: str, key: str, into: dict) -> None:
    """A Pantry device family (device_families/<name>/protocol.py: an IJarvisDeviceProtocol)
    or device manager (device_managers/<name>/manager.py: an IJarvisDeviceManager)."""
    from jarvis_command_sdk import IJarvisDeviceManager, IJarvisDeviceProtocol

    base = IJarvisDeviceProtocol if into is FAMILIES else IJarvisDeviceManager
    try:
        module = importlib.import_module(top + "." + rel[: -len(".py")].replace("/", "."))
        found = [cls() for _, cls in inspect.getmembers(module, inspect.isclass)
                 if issubclass(cls, base) and cls.__module__ == module.__name__ and not inspect.isabstract(cls)]
        if not found:
            FAILED[package] = f"{rel}: no {base.__name__} in it"
        for obj in found:
            into[getattr(obj, key)] = obj
            (FAMILY_PACKAGE if into is FAMILIES else MANAGER_PACKAGE)[getattr(obj, key)] = package
            (FAMILY_FILE if into is FAMILIES else MANAGER_FILE)[getattr(obj, key)] = rel
    except BaseException as exc:
        print(f"sidecar: {package}: failed to load {rel}:\n{traceback.format_exc()}", file=sys.stderr)
        FAILED[package] = f"{rel}: {type(exc).__name__}: {exc}"


def load_builtins(spec: dict) -> dict:
    """The node's built-in commands: every *_command module of an installed package (the
    commands package of jarvis-node-setup), less spec["skip"]. A module that fails to import is
    in FAILED as "builtin <module>"; one whose node-only code fails later fails that call."""
    import pkgutil

    found = {}
    skip = set(spec.get("skip") or [])
    try:
        pkg = importlib.import_module(spec["package"])
    except BaseException as exc:
        FAILED["builtin " + spec["package"]] = f"{type(exc).__name__}: {exc}"
        return found
    for info in sorted(pkgutil.iter_modules(pkg.__path__), key=lambda i: i.name):
        if info.ispkg or not info.name.endswith("_command") or info.name in skip:
            continue
        try:
            module = importlib.import_module(f"{spec['package']}.{info.name}")
            commands = _commands_in(module)
        except BaseException as exc:
            print(f"sidecar: failed to load built-in {info.name}:\n{traceback.format_exc()}", file=sys.stderr)
            FAILED["builtin " + info.name] = f"{type(exc).__name__}: {exc}"
            continue
        for cmd in commands:
            found[cmd.command_name] = cmd
    if "reminder" in found:
        # The Python node restores its reminders at boot (N:scripts/main.py); each sidecar does
        # here, before the command or reminders_due reads the service's cache.
        try:
            importlib.import_module("services.reminder_service").initialize_reminder_service()
        except BaseException as exc:
            print(f"sidecar: reminders not restored:\n{traceback.format_exc()}", file=sys.stderr)
            FAILED["builtin reminder_command"] = f"{type(exc).__name__}: {exc}"
            del found["reminder"]
    return found


def reminders_due() -> dict:
    """One run of N:agents/reminder_agent.py (the Go agent owns its schedule and the alerts): drop
    the one-shot reminders announced past the snooze window, mark the due ones announced (a
    recurring one moves to its next time) and push each to its owner's phone when the reminder
    settings' push_notifications is on. "pending" is how many were not announced before."""
    from jarvis_command_sdk import UserSettings
    from jarvis_command_sdk.cc_http import cc_post
    from services.reminder_service import get_reminder_service

    service = get_reminder_service()
    service.cleanup_expired()
    pending = len(service.get_all_reminders(include_announced=False))
    if not pending:
        return {"due": [], "pending": 0}
    push = UserSettings("reminder").is_enabled("push_notifications")
    due = []
    for r in service.get_due_reminders():
        service.mark_announced(r.reminder_id)
        if push:
            payload = {"title": "Reminder", "body": r.text, "priority": "high", "category": "reminder"}
            if r.user_id is not None:
                payload["user_id"] = r.user_id
                payload["target_type"] = "user"
            if cc_post("/api/v0/node/push-notification", payload) is None:
                print(f"sidecar: reminder push failed: {r.reminder_id}", file=sys.stderr)
        due.append({"id": r.reminder_id, "text": r.text, "user_id": r.user_id})
    return {"due": due, "pending": pending}


def token_refresh(commands: dict) -> dict:
    """One run of N:agents/token_refresh_agent.py (the Go agent owns its 5-minute schedule): for
    every loaded command and device family whose authentication has requires_background_refresh,
    once per provider, refresh the OAuth token with a refresh_token grant when its
    TOKEN_EXPIRES_AT_<PROVIDER> is within refresh_interval_seconds (or unknown), and store the new
    tokens through the owner's store_auth_values, as the user whose token it is. Answers each
    provider's outcome ("ok", "fresh", "failed", per user "u<id>:..."); never a token."""
    owners = list(commands.values()) + list(FAMILIES.values())
    seen, results = set(), {}
    for owner in owners:
        try:
            auth = getattr(owner, "authentication", None)
        except Exception:
            continue
        if not auth or not getattr(auth, "requires_background_refresh", False) or auth.provider in seen:
            continue
        seen.add(auth.provider)
        try:
            if _refresh_scope(auth, owner) == "user":
                users = sorted({r["user_id"] for r in (_ask("storage.all_secrets", {"scope": "user", "user_id": None}) or [])
                                if r.get("key") == auth.refresh_token_secret_key and r.get("user_id") is not None
                                and r.get("value")})
                if users:
                    results[auth.provider] = ", ".join(f"u{u}:{_refresh_one(auth, owner, u)}" for u in users)
                    continue
                # a token stored before tokens were per user: the integration row (as N:)
            results[auth.provider] = _refresh_one(auth, owner, None)
        except Exception as exc:
            print(f"sidecar: token refresh for {auth.provider} failed: {type(exc).__name__}", file=sys.stderr)
            results[auth.provider] = "error"
    return {"results": results}


def _refresh_scope(auth, owner) -> str:
    """The declared scope of the provider's refresh-token secret (N:'s _refresh_token_scope)."""
    for attr in ("all_possible_secrets", "required_secrets"):
        try:
            declared = getattr(owner, attr, None) or []
        except Exception:
            declared = []
        for secret in declared:
            if getattr(secret, "key", None) == auth.refresh_token_secret_key:
                return getattr(secret, "scope", "integration") or "integration"
    return "integration"


def _refresh_one(auth, owner, user_id) -> str:
    """"fresh" when the token has more than refresh_interval_seconds left, else the grant's outcome."""
    from datetime import datetime, timedelta, timezone

    from jarvis_command_sdk.storage import get_backend

    STORAGE = get_backend()
    scope = "user" if user_id is not None else "integration"
    expiry_key = f"TOKEN_EXPIRES_AT_{auth.provider.upper()}"
    raw = STORAGE.get_secret(expiry_key, scope, user_id=user_id)
    if raw:
        try:
            exp = datetime.fromisoformat(raw)
            if exp.tzinfo is None:
                exp = exp.replace(tzinfo=timezone.utc)
            if (exp - datetime.now(timezone.utc)).total_seconds() >= auth.refresh_interval_seconds:
                return "fresh"
        except (TypeError, ValueError):
            pass  # unreadable: refresh, as N:
    if not auth.refresh_token_secret_key or not auth.exchange_url:
        return "failed"
    refresh = STORAGE.get_secret(auth.refresh_token_secret_key, scope, user_id=user_id)
    if not refresh:
        return "failed"
    form = {"grant_type": "refresh_token", "refresh_token": refresh, "client_id": auth.client_id}
    if auth.client_secret:
        form["client_secret"] = auth.client_secret
    import urllib.parse
    import urllib.request

    req = urllib.request.Request(auth.exchange_url, data=urllib.parse.urlencode(form).encode(),
                                 headers={"Content-Type": "application/x-www-form-urlencoded",
                                          "Accept": "application/json"})
    try:
        with urllib.request.urlopen(req, timeout=15) as resp:
            data = json.loads(resp.read().decode() or "{}")
    except Exception as exc:  # the URL and body carry no token; the exception names the status
        print(f"sidecar: token refresh request for {auth.provider} failed: {type(exc).__name__}: "
              f"{getattr(exc, 'code', '')}", file=sys.stderr)
        return "failed"
    access = data.get("access_token")
    if not access:
        return "failed"
    values = {"access_token": access}
    if data.get("refresh_token"):
        values["refresh_token"] = data["refresh_token"]
    set_current_user_id(user_id)
    try:
        owner.store_auth_values(values)
    finally:
        set_current_user_id(None)
    if data.get("expires_in"):
        exp = datetime.now(timezone.utc) + timedelta(seconds=int(data["expires_in"]))
        STORAGE.set_secret(expiry_key, exp.isoformat(), scope, user_id=user_id)
    return "ok"


def load(target: str) -> dict:
    return load_packages(target) if target.endswith(".json") else load_commands(target)


_SECRET_FIELDS = ("key", "scope", "description", "value_type", "required", "is_sensitive", "friendly_name",
                  "enum_values", "presets", "show_when")


def _secrets(cmd) -> list:
    """The command's required_secrets for the settings snapshot; a bad one is skipped alone."""
    return _secrets_of(cmd, cmd.command_name)


def _browser(cmd):
    """The command's mobile data-browser settings (command_data_handler.py reads the same), or
    None when they can't be read: the command then stays out of the browser."""
    try:
        return {"mode": str(cmd.data_browser_mode), "storage_name": cmd.data_browser_storage_name,
                "supports_create": bool(cmd.data_browser_supports_create),
                "fields": [f.to_dict() for f in cmd.editable_fields()]}
    except Exception as exc:
        print(f"sidecar: {cmd.command_name}: data browser settings failed: {exc}", file=sys.stderr)
        return None


def _optional(cmd, attr):
    """A snapshot extra (associated_service, setup_guide) that a command may not have."""
    try:
        return getattr(cmd, attr, None) or None
    except Exception as exc:
        print(f"sidecar: {cmd.command_name}: {attr} failed: {exc}", file=sys.stderr)
        return None


def _context_ops(cmd) -> list:
    """The command's declared context operations (N:services/context_handler.py _declared_ops):
    a bad implementation declares none rather than breaking describe."""
    try:
        ops = list(getattr(cmd, "context_operations", None) or [])
        return [op.to_dict() if hasattr(op, "to_dict") else {"name": str(op)} for op in ops]
    except Exception as exc:
        print(f"sidecar: {cmd.command_name}: context_operations failed: {exc}", file=sys.stderr)
        return []


def _takeover(cmd):
    """The player binary a music command controls (takes_over_playback_binary), else None: the
    agent stops the other players before its "play" runs."""
    binary = _optional(cmd, "takes_over_playback_binary")
    return binary if isinstance(binary, str) else None


# --- Playback: IJarvisMusicCommand sources (docs/agent/PLAYBACK.md) ---

_REPORTS: dict = {}  # command -> its latest reported state (None: stopped), until drained
_REPORTS_LOCK = threading.Lock()


def _music_base():
    """IJarvisMusicCommand, or None with an SDK older than 0.16.0 (a desktop venv may hold one)."""
    try:
        from jarvis_command_sdk.music import IJarvisMusicCommand
    except ImportError:
        return None
    return IJarvisMusicCommand


def _is_music(cmd) -> bool:
    base = _music_base()
    return base is not None and isinstance(cmd, base)


def register_playback_backend() -> None:
    """report() queues here on every node (no --backends needed: nothing leaves the process)."""
    try:
        from jarvis_command_sdk.music import PlaybackBackend, set_playback_backend
    except ImportError:
        return

    class QueuedReports(PlaybackBackend):
        def report(self, command_name, state):
            with _REPORTS_LOCK:
                _REPORTS[command_name] = state
            return True

    set_playback_backend(QueuedReports())


def _music_command(commands: dict, params: dict):
    cmd = commands.get(params.get("command_name", ""))
    if cmd is None or not _is_music(cmd):
        raise LookupError(f"not a music command: {params.get('command_name')!r}")
    return cmd


def _state(st):
    return st.to_dict() if st is not None else None


def playback_status(commands: dict, params: dict) -> dict:
    try:
        return {"state": _state(_music_command(commands, params).playback_status())}
    except Exception as exc:
        return {"error": f"{type(exc).__name__}: {exc}"}


def playback_control(commands: dict, params: dict) -> dict:
    try:
        cmd = _music_command(commands, params)
        return {"state": _state(cmd.playback_control(params.get("action", ""), **(params.get("args") or {})))}
    except Exception as exc:
        return {"error": f"{type(exc).__name__}: {exc}"}


def playback_artwork(commands: dict, params: dict) -> dict:
    import base64

    try:
        art = _music_command(commands, params).playback_artwork()
    except Exception as exc:
        return {"error": f"{type(exc).__name__}: {exc}"}
    if art is None:
        return {}
    return {"mime": art.mime, "data": base64.b64encode(art.data).decode("ascii")}


def playback_reports() -> dict:
    with _REPORTS_LOCK:
        reports = [{"command_name": k, "state": v} for k, v in _REPORTS.items()]
        _REPORTS.clear()
    return {"reports": reports}


def describe(commands: dict) -> dict:
    tools = []
    for name, cmd in commands.items():
        try:
            tools.append({"name": name, "client_tool": cmd.to_openai_tool_schema(), "command": cmd.get_command_schema(),
                          "secrets": _secrets(cmd), "data_browser": _browser(cmd),
                          "associated_service": _optional(cmd, "associated_service"),
                          "setup_guide": _optional(cmd, "setup_guide"), "package": PACKAGE_OF.get(name),
                          "context_operations": _context_ops(cmd),
                          "call_context_description": _optional(cmd, "call_context_description"),
                          "takes_over_playback_binary": _takeover(cmd), "music": _is_music(cmd)})
        except Exception as exc:
            print(f"sidecar: skipping {name}: {exc}", file=sys.stderr)
            if name in PACKAGE_OF:
                FAILED[PACKAGE_OF[name]] = f"{name}: {type(exc).__name__}: {exc}"
    agents, daemons = describe_agents(), describe_daemons()
    return {"tools": tools, "failed": FAILED, "agents": agents, "daemons": daemons,
            "provider_scopes": provider_scopes(commands), **device_families()}


# The providers jarvisd signs people in to (cc signInProviders); it refuses a report naming another.
# Spotify isn't one: each person signs in with the package's own OAuth on each computer (A15).
SIGN_IN_PROVIDERS = ("google", "microsoft")


MAX_SCOPES, MAX_SCOPE_BYTES = 100, 512  # per package and provider; per scope (cc handleProviderScopes)


def provider_scopes(commands: dict) -> dict:
    """{package: {provider: [scopes]}} of every loaded command, device family and manager whose
    authentication names a sign-in provider and its scopes: what jarvisd asks each provider for.
    Only what jarvisd accepts: it refuses the node's whole report for one bad scope."""
    owners = [(PACKAGE_OF.get(n), o) for n, o in commands.items()]
    owners += [(FAMILY_PACKAGE.get(n), o) for n, o in FAMILIES.items()]
    owners += [(MANAGER_PACKAGE.get(n), o) for n, o in MANAGERS.items()]
    # An owner's authentication may follow a user-scoped setting (calendar's CALENDAR_TYPE), so it
    # is read with no user and as each user with settings, and the scopes merged.
    try:
        rows = _ask("storage.all_secrets", {"scope": "user", "user_id": None}) or []
    except Exception:  # no storage on this agent: no user has settings
        rows = []
    users = [None] + sorted({r["user_id"] for r in rows if r.get("user_id") is not None})
    asked = []
    for uid in users:
        set_current_user_id(uid)
        try:
            for package, owner in owners:
                try:
                    auth = getattr(owner, "authentication", None)
                    asked.append((package, auth and auth.provider, getattr(auth, "scopes", None)))
                except Exception:
                    continue
        finally:
            set_current_user_id(None)
    out, seen = {}, set()
    for package, provider, scopes in asked:
        if provider not in SIGN_IN_PROVIDERS or not scopes or (package, provider, repr(scopes)) in seen:
            continue
        seen.add((package, provider, repr(scopes)))  # the same for several users: merged and logged once
        scopes, dropped = _clean_scopes(scopes)
        have = out.get(package or "", {}).get(provider, [])
        merged = list(dict.fromkeys(have + scopes))
        if len(merged) > MAX_SCOPES:
            dropped.append(f"{len(merged) - MAX_SCOPES} over the limit of {MAX_SCOPES}")
        if merged:
            out.setdefault(package or "", {})[provider] = merged[:MAX_SCOPES]
        if dropped:
            print(f"sidecar: package {package or '(none)'}: {provider} scopes dropped: {', '.join(dropped)}",
                  file=sys.stderr)
    return out


def _clean_scopes(scopes) -> tuple:
    """A package's scopes as single words, and why any were dropped. A str is one entry, and an
    entry may hold several scopes ("openid email"), as OAuth writes them."""
    if isinstance(scopes, str):
        scopes = [scopes]
    elif not isinstance(scopes, (list, tuple, set, frozenset)):
        return [], [f"not a list ({type(scopes).__name__})"]
    good, dropped = [], []
    for entry in scopes:
        if not isinstance(entry, str):
            dropped.append(f"not a string ({type(entry).__name__})")
        elif not entry.strip():
            dropped.append("empty")
        else:
            for s in entry.split():
                if len(s.encode("utf-8", "surrogatepass")) > MAX_SCOPE_BYTES:
                    dropped.append(f"longer than {MAX_SCOPE_BYTES} bytes")
                else:
                    good.append(s)
    return good, dropped


def data_summaries(commands: dict, params: dict) -> dict:
    """display_summary for each record of a browser list; None where it raised (the agent then
    shows the Pi's fallback row)."""
    cmd = commands.get(params.get("command_name", ""))
    out = []
    for record in params.get("records") or []:
        try:
            out.append(cmd.display_summary(record).to_dict())
        except Exception as exc:
            print(f"sidecar: display_summary failed: {exc}", file=sys.stderr)
            out.append(None)
    return {"summaries": out}


def data_create(commands: dict, params: dict) -> dict:
    """data_browser_create; the command stamps the owner and persists through JarvisStorage."""
    cmd = commands.get(params.get("command_name", ""))
    if cmd is None:
        return {"rejected": "command not found"}
    try:
        key, record = cmd.data_browser_create(params.get("fields") or {}, params.get("requesting_user_id"))
    except ValueError as exc:
        return {"rejected": str(exc)}
    except Exception as exc:
        return {"failed": str(exc)}
    return {"key": key, "record": record}


# --- Devices: the Python node's device_scan/list/state handlers over the installed families ---
# (N: services/device_scan_handler.py, device_list_handler.py, device_state_handler.py,
# device_managers/jarvis_direct_manager.py, direct_device_service.remove_device). The Go agent
# owns MQTT and the uploads; these return what N: uploads.

SCAN_TIMEOUT = 10.0


def _run(coro):
    """One request's coroutine. asyncio.run shuts the loop's default executor down (N:'s note:
    a hand-rolled loop leaked to_thread workers per request)."""
    import asyncio

    return asyncio.run(coro)


def _configured(obj) -> bool:
    """validate_secrets() is empty (or absent): N:'s discovery skips a family or manager with
    missing secrets."""
    try:
        return not (obj.validate_secrets() if hasattr(obj, "validate_secrets") else [])
    except Exception as exc:
        print(f"sidecar: validate_secrets failed: {exc}", file=sys.stderr)
        return False


def _active_families() -> dict:
    return {name: fam for name, fam in FAMILIES.items() if _configured(fam)}


def _as_dict(dev) -> dict:
    import dataclasses

    d = dataclasses.asdict(dev) if dataclasses.is_dataclass(dev) else dict(vars(dev))
    d.pop("extra", None)  # internal data never leaves the node
    return d


async def _discover_all() -> list:
    """Every configured family's discover() at once, deduplicated by mac > ip > cloud_id >
    entity_id; a family that fails is logged and left out."""
    import asyncio

    families = _active_families()
    for name in FAMILIES:
        if name not in families:  # a test protocol left out of the scan says why
            _test_event(FAMILY_PACKAGE.get(name), "scan", protocol=name,
                        error="not scanned: the protocol says it isn't configured (validate_secrets)")

    async def one(fam):
        return await fam.discover(timeout=SCAN_TIMEOUT)

    names = list(families)
    results = await asyncio.gather(*(one(families[n]) for n in names), return_exceptions=True)
    by_key = {}
    for name, result in zip(names, results):
        if isinstance(result, BaseException):
            print(f"sidecar: {name}: discover failed: {result}", file=sys.stderr)
            _test_event(FAMILY_PACKAGE.get(name), "scan", protocol=name,
                        error="".join(traceback.format_exception(result))[:_MAX_EVENT_CHARS])
            continue
        print(f"sidecar: {name}: discovered {len(result)} devices", file=sys.stderr)
        _test_event(FAMILY_PACKAGE.get(name), "scan", protocol=name, count=len(result),
                    devices=[{"name": getattr(d, "name", ""), "entity_id": getattr(d, "entity_id", ""),
                              "domain": getattr(d, "domain", "")} for d in result[:20]])
        for dev in result:
            key = (dev.mac_address or "").lower() or dev.local_ip or dev.cloud_id or dev.entity_id
            by_key[key] = dev
    return list(by_key.values())


def device_scan(params: dict) -> dict:
    """{"devices": [...]} for POST /nodes/{id}/device-scan/{rid}/results: each device without
    its extra, with its protocol's supported_actions. A second device with an entity_id already
    taken gets "_<protocol>" appended (N:'s DeviceScannerService), so an import keeps both."""
    devices = _run(_discover_all())
    actions = {}
    for name, fam in FAMILIES.items():
        try:
            actions[name] = [a.to_dict() for a in fam.supported_actions]
        except Exception as exc:
            print(f"sidecar: {name}: supported_actions failed: {exc}", file=sys.stderr)
    seen = set()
    out = []
    for dev in devices:
        if dev.entity_id in seen:
            dev.entity_id = f"{dev.entity_id}_{dev.protocol}"
        seen.add(dev.entity_id)
        d = _as_dict(dev)
        if dev.protocol in actions:
            d["supported_actions"] = actions[dev.protocol]
        caps = _camera_capabilities(FAMILIES.get(dev.protocol), dev)
        if caps is not None:
            d["camera_capabilities"] = caps
        out.append(d)
    return {"devices": out}


def _camera_capabilities(fam, dev):
    """The camera's capabilities as a dict, for an IJarvisCamera family's camera; else None."""
    try:
        from jarvis_command_sdk import IJarvisCamera
    except ImportError:
        return None
    if not isinstance(fam, IJarvisCamera) or dev.domain != "camera":
        return None
    try:
        return fam.camera_capabilities(dev).to_dict()
    except Exception as exc:
        print(f"sidecar: {dev.protocol}: camera_capabilities failed: {exc}", file=sys.stderr)
        return None


class _JarvisDirect:
    """N:'s built-in JarvisDirectDeviceManager: the families' devices as manager devices."""

    name = "jarvis_direct"
    friendly_name = "Jarvis Direct"
    description = "WiFi devices controlled directly (LIFX, Kasa, Govee, etc.)"
    can_edit_devices = True
    required_secrets: list = []
    authentication = None

    async def collect_devices(self) -> list:
        from jarvis_command_sdk import DeviceManagerDevice

        return [DeviceManagerDevice(
            name=d.name, domain=d.domain, entity_id=d.entity_id, is_controllable=d.is_controllable,
            manufacturer=d.manufacturer, model=d.model, protocol=d.protocol, local_ip=d.local_ip,
            mac_address=d.mac_address, cloud_id=d.cloud_id, device_class=d.device_class, source="direct",
        ) for d in await _discover_all()]

    async def get_state(self, device):
        """The device's family's state, normalized into the catalogue's fields for its domain;
        the family's available modes/features ride along as available_features."""
        import dataclasses

        fam = _active_families().get(device.protocol or "")
        if fam is None:
            return None
        raw = await _get_state(fam, dataclasses.asdict(device))
        if raw is None or raw.get("needs_pairing") or raw.get("error"):
            return raw
        available = [str(m).lower() for m in raw.get("available_features", raw.get("available_modes", []))]
        state = _normalize(device.domain, raw)
        if available:
            state["available_features"] = available
        return state

    async def control(self, device, action, data=None):
        return await _family_control(action, data or {})


def _managers(configured_only: bool) -> dict:
    out = {"jarvis_direct": _JarvisDirect()}
    for name, mgr in MANAGERS.items():
        if not configured_only or _configured(mgr):
            out[name] = mgr
    return out


def device_list(params: dict) -> dict:
    """The body for POST /nodes/{id}/device-list/{rid}/results: manager_name's devices, or every
    manager's for "all" (one that fails is skipped), or {"error": ...}."""
    name = params.get("manager_name") or "jarvis_direct"
    managers = _managers(configured_only=True)
    if name == "all":
        devices = []
        for mname, mgr in managers.items():
            try:
                devices.extend(_run(mgr.collect_devices()))
            except Exception as exc:
                print(f"sidecar: manager {mname} failed, skipping: {exc}", file=sys.stderr)
        return {"devices": [_as_dict(d) for d in devices], "manager_name": "all", "can_edit_devices": False}
    mgr = managers.get(name)
    if mgr is None:
        return {"error": f"Device manager '{name}' not found or not configured"}
    devices = _run(mgr.collect_devices())
    return {"devices": [_as_dict(d) for d in devices], "manager_name": mgr.name,
            "can_edit_devices": mgr.can_edit_devices}


def _temp_unit() -> str:
    """NEST_TEMP_UNIT (integration secret), F or C; F by default (N:'s climate handler)."""
    from jarvis_command_sdk.storage import get_backend

    try:
        backend = get_backend()
        unit = (backend.get_secret("NEST_TEMP_UNIT", "integration") if backend else None) or ""
    except Exception:
        unit = ""
    return unit.upper() if unit.upper() in ("F", "C") else "F"


def _num(v) -> int:
    return round(float(v))


def _climate_unit(raw: dict) -> str:
    """The family's own unit when its state says (temperature_unit or unit, F or C), else
    NEST_TEMP_UNIT: one package's setting mustn't label another's numbers."""
    for key in ("temperature_unit", "unit"):
        u = raw.get(key)
        if isinstance(u, str) and u.upper() in ("F", "C"):
            return u.upper()
    return _temp_unit()


def _temp(v, unit: str):
    """A temperature for display: whole degrees in °F (Python's round, as the Python node);
    half degrees in °C, the step thermostats use there."""
    return _num(v) if unit == "F" else round(float(v) * 2) / 2


def _normalize_light(raw: dict) -> dict:
    out = {"state": str(raw.get("state", "unknown")).lower()}
    if raw.get("brightness") is not None:
        b = float(raw["brightness"])
        if b > 100:  # HA's 0-255
            b = round(b / 255 * 100)
        out["brightness"] = round(b)
    rgb = raw.get("rgb") or raw.get("rgb_color")
    if isinstance(rgb, (list, tuple)) and len(rgb) == 3:
        out["rgb"] = [int(c) for c in rgb]
    if raw.get("hue") is not None:
        out["hue"] = _num(raw["hue"])
    if raw.get("saturation") is not None:
        out["saturation"] = _num(raw["saturation"])
    hs = raw.get("hs_color")
    if isinstance(hs, (list, tuple)) and len(hs) == 2:
        out.setdefault("hue", _num(hs[0]))
        out.setdefault("saturation", _num(hs[1]))
    ct = raw.get("color_temp") or raw.get("color_temp_kelvin")
    if ct is not None:
        out["color_temp"] = int(ct)
    return out


def _normalize_climate(raw: dict, unit: str) -> dict:
    out = {"unit": unit, "online": raw.get("online", True)}
    # An unreadable state is "unknown"; the mode stays a real enum ("off" is a valid hvac mode).
    out["state"] = str(raw.get("hvac_action") or raw.get("state") or "unknown").lower()
    mode = raw.get("hvac_mode") or raw.get("mode") or "off"
    out["mode"] = str(mode).lower()
    current = raw.get("current_temperature")
    if current is None:
        current = raw.get("current_temperature_f" if unit == "F" else "current_temperature_c")
    if current is not None:
        out["current_temperature"] = _temp(current, unit)
    target = raw.get("target_temperature")
    if target is None:
        if str(mode).lower() == "cool" and "cool_setpoint" in raw:
            target = raw.get("cool_setpoint")
        elif "heat_setpoint" in raw:
            target = raw.get("heat_setpoint")
    if target is None:
        if "current_temperature" in raw or "current_temperature" in out:
            target = raw.get("temperature")
        elif raw.get("temperature") is not None and current is None:
            target = raw.get("temperature")
    if target is None:
        target = raw.get("target_temperature_f" if unit == "F" else "target_temperature_c")
    if target is not None:
        out["target_temperature"] = _temp(target, unit)
    # Auto (heat_cool): the band the thermostat holds.
    for key in ("target_temp_low", "target_temp_high"):
        if raw.get(key) is not None:
            out[key] = _temp(raw[key], unit)
    if raw.get("humidity") is not None:
        out["humidity"] = _num(raw["humidity"])
    return out


def _normalize_kettle(raw: dict) -> dict:
    out = {"online": raw.get("online", True), "state": str(raw.get("state", "unknown")).lower()}
    for key in ("current_temperature", "target_temperature"):
        if raw.get(key) is not None:
            out[key] = _num(raw[key])
    unit = raw.get("unit", "C")
    out["unit"] = unit.upper() if isinstance(unit, str) else "C"
    mode = raw.get("mode") or raw.get("work_mode")
    if mode is not None:
        out["mode"] = str(mode).lower()
    return out


def _normalize_cover(raw: dict) -> dict:
    out = {"state": str(raw.get("state", "unknown")).lower()}
    if raw.get("current_position") is not None:
        out["position"] = _num(raw["current_position"])
    return out


def _normalize_media(raw: dict) -> dict:
    out = {"state": str(raw.get("state", "unknown")).lower()}
    if raw.get("volume_level") is not None:
        out["volume"] = round(float(raw["volume_level"]) * 100)
    for key in ("media_title", "media_artist", "source"):
        if raw.get(key):
            out[key] = raw[key]
    return out


def _normalize_camera(raw: dict) -> dict:
    online = raw.get("online", raw.get("state") != "offline")
    return {"state": "online" if online else "offline", "online": bool(online)}


def _normalize_lock(raw: dict) -> dict:
    state = str(raw.get("state", "unknown")).lower()
    return {"state": state, "is_locked": state == "locked"}


def _normalize(domain: str, raw: dict) -> dict:
    """N:'s device_families/domains: a family's raw state in the catalogue's fields for
    domain; a domain without a handler keeps the raw state."""
    normalizers = {"light": _normalize_light, "climate": lambda r: _normalize_climate(r, _climate_unit(r)),
                   "switch": lambda r: {"state": str(r.get("state", "unknown")).lower()},
                   "lock": _normalize_lock, "camera": _normalize_camera, "cover": _normalize_cover,
                   "media_player": _normalize_media, "kettle": _normalize_kettle}
    fn = normalizers.get(domain)
    return fn(raw) if fn else dict(raw)


def _get_state(fam, details: dict):
    """A family's get_state, called the way it is written. The SDK's signature is
    get_state(ip, **kwargs) and gets the device's fields as keywords; families written from
    jarvis-node-setup's documented example take get_state(device) (Apple, LIFX, Kasa, Schlage,
    SimpliSafe, Home Connect) and get the DiscoveredDevice, as control() does."""
    import inspect

    from jarvis_command_sdk import DiscoveredDevice

    entity_id = details.get("entity_id") or ""
    try:
        params = inspect.signature(fam.get_state).parameters
    except (TypeError, ValueError):
        params = {"ip": None}
    if "ip" not in params:
        protocol = details.get("protocol") or ""
        return fam.get_state(DiscoveredDevice(
            entity_id=entity_id, name=details.get("name") or entity_id,
            domain=details.get("domain") or "switch", manufacturer=protocol, model=details.get("model") or "",
            protocol=protocol, cloud_id=details.get("cloud_id"), local_ip=details.get("local_ip"),
            mac_address=details.get("mac_address")))
    return fam.get_state(ip=details.get("local_ip") or "", entity_id=entity_id,
                         cloud_id=details.get("cloud_id") or "",
                         mac_address=details.get("mac_address") or "",
                         model=details.get("model") or "")


def _manager_for(details: dict):
    """The manager that owns the device: its source names it ("direct" is Jarvis Direct). A
    manager without get_state/control (optional in the SDK) gets the SDK's unsupported answer."""
    source = details.get("source") or "direct"
    return _managers(configured_only=True).get("jarvis_direct" if source == "direct" else source)


def _manager_device(details: dict):
    from jarvis_command_sdk import DeviceManagerDevice

    entity_id = details.get("entity_id") or ""
    return DeviceManagerDevice(
        name=details.get("name") or entity_id, entity_id=entity_id,
        domain=details.get("domain") or (entity_id.split(".", 1)[0] if "." in entity_id else ""),
        protocol=details.get("protocol"), source=details.get("source") or "direct", model=details.get("model"),
        local_ip=details.get("local_ip"), mac_address=details.get("mac_address"), cloud_id=details.get("cloud_id"))


def _manager_state(mgr, details: dict) -> dict:
    """A manager's device state: already in the SDK catalogue's fields, with the catalogue's UI
    hints for its domain; the device's available_features narrow the type's."""
    from jarvis_command_sdk import device_type

    dev = _manager_device(details)
    try:
        raw = _run(mgr.get_state(dev))
    except Exception as exc:
        print(f"sidecar: device state query failed for {dev.entity_id}: {exc}", file=sys.stderr)
        raw = None
    if raw and raw.get("needs_pairing"):
        return {"entity_id": dev.entity_id, "domain": dev.domain, "state": {"needs_pairing": True},
                "ui_hints": {"control_type": "pairing"}}
    if not raw or raw.get("error"):
        # No state, like jarvisd's own timeout answer: a placeholder state would read as live
        # and hide the error (the app shows the error only when state is null).
        return {"entity_id": dev.entity_id, "domain": dev.domain, "state": None,
                "error": str((raw or {}).get("error") or "Failed to query device state")}
    t = device_type(dev.domain, raw.get("unit"))
    hints = {"control_type": t["control_type"], "min_value": None, "max_value": None, "step": None, "unit": None,
             **t["ui_hints"]}
    if "available_features" in raw:
        hints["features"] = list(raw["available_features"])
    state = {k: v for k, v in raw.items() if k != "available_features"}
    return {"entity_id": dev.entity_id, "domain": dev.domain, "state": state, "ui_hints": hints}


def _manager_control(mgr, action_name: str, context: dict) -> dict:
    dev = _manager_device(context)
    try:
        result = _control_loop().run_until_complete(mgr.control(dev, action_name, context))
    except Exception as exc:
        print(f"sidecar: manager {mgr.name}: control {action_name} failed for {dev.entity_id}: {exc}", file=sys.stderr)
        return {"success": False, "error": str(exc)}
    out = {"success": bool(result.success), "error": None if result.success else result.error}
    if getattr(result, "input_required", None):
        out["input_required"] = result.input_required.to_dict()
    return out


def device_state(params: dict) -> dict:
    """The body for POST /device-state-results/{rid}: the state the device's manager reports
    (Jarvis Direct's from the device's family), with the catalogue's UI hints for its domain;
    {"needs_pairing": true} with control_type "pairing" when the device says so."""
    details = params.get("details") or {}
    entity_id = details.get("entity_id") or ""
    if not entity_id:
        return {"error": "missing entity_id"}
    domain = details.get("domain") or (entity_id.split(".", 1)[0] if "." in entity_id else "")
    mgr = _manager_for(details)
    if mgr is None:
        return {"entity_id": entity_id, "domain": domain, "state": None,
                "error": "Failed to query device state"}
    return _manager_state(mgr, {**details, "domain": domain})


def device_removed(params: dict) -> dict:
    """The device's family's on_removed (e.g. a HomeKit unpair); best effort."""
    from jarvis_command_sdk import DiscoveredDevice

    details = params.get("details") or {}
    protocol = details.get("protocol") or ""
    fam = FAMILIES.get(protocol)
    if fam is None:
        return {"ran": False}
    entity_id = details.get("entity_id") or ""
    dev = DiscoveredDevice(name=details.get("name") or "", domain=details.get("domain") or "", manufacturer=protocol,
                           model=details.get("model") or "", protocol=protocol, entity_id=entity_id,
                           local_ip=details.get("local_ip"), mac_address=details.get("mac_address"),
                           cloud_id=details.get("cloud_id"))
    try:
        _run(fam.on_removed(dev, entity_id=entity_id))
    except Exception as exc:
        print(f"sidecar: {protocol}: on_removed failed for {entity_id}: {exc}", file=sys.stderr)
        return {"ran": False, "error": str(exc)}
    return {"ran": True}


def _device_of(details: dict):
    from jarvis_command_sdk import DiscoveredDevice

    protocol = details.get("protocol") or ""
    return DiscoveredDevice(name=details.get("name") or "", domain=details.get("domain") or "camera",
                            manufacturer=protocol, model=details.get("model") or "", protocol=protocol,
                            entity_id=details.get("entity_id") or "", local_ip=details.get("local_ip"),
                            mac_address=details.get("mac_address"), cloud_id=details.get("cloud_id"))


def device_snapshot(params: dict) -> dict:
    """The body for POST /camera-stream-results/{rid} on a camera-snapshot request: the
    family's get_snapshot (an IJarvisCamera) as {"snapshot": base64 JPEG | None}."""
    import base64

    details = params.get("details") or {}
    protocol = details.get("protocol") or ""
    fam = FAMILIES.get(protocol)
    if fam is None:
        return {"error": f"no device family {protocol!r} on this node"}
    if not hasattr(fam, "get_snapshot"):  # not a camera, or an older SDK
        return {"snapshot": None}
    try:
        jpeg = _run(fam.get_snapshot(_device_of(details)))
    except Exception as exc:
        print(f"sidecar: {protocol}: get_snapshot failed for {details.get('entity_id')}: {type(exc).__name__}",
              file=sys.stderr)
        return {"error": "get_snapshot failed"}
    if not isinstance(jpeg, (bytes, bytearray)) or not jpeg:
        return {"snapshot": None}
    return {"snapshot": base64.b64encode(jpeg).decode("ascii")}


def device_live_stream(params: dict) -> dict:
    """The body for POST /camera-stream-results/{rid}: the camera's live stream from its family.
    RTSP: get_live_stream (extend_live_stream with an "extension") as {"stream": LiveStream.to_dict()}.
    WebRTC-only cameras (an "offer_sdp", or "kind": "webrtc" with an "extension"):
    get_webrtc_stream / extend_webrtc_stream as {"webrtc": WebRtcStream.to_dict()}. None when the
    family has none. Stream URLs and SDP are never logged."""
    details = params.get("details") or {}
    protocol = details.get("protocol") or ""
    fam = FAMILIES.get(protocol)
    if fam is None:
        return {"error": f"no device family {protocol!r} on this node"}
    entity_id = details.get("entity_id") or ""
    dev = _device_of(details)
    extension = details.get("extension")
    offer = details.get("offer_sdp")
    webrtc = bool(offer) or details.get("kind") == "webrtc"
    if webrtc:  # a WebRTC-only camera (SDK 0.21.0): answer jarvisd's offer, or extend the session
        hook = "extend_webrtc_stream" if extension is not None else "get_webrtc_stream"
    else:
        hook = "extend_live_stream" if extension is not None else "get_live_stream"
    key = "webrtc" if webrtc else "stream"
    if not hasattr(fam, hook):  # a family built on an older SDK
        return {key: None}
    try:
        if hook == "get_webrtc_stream":
            stream = _run(fam.get_webrtc_stream(dev, offer))
        elif hook == "extend_webrtc_stream":
            stream = _run(fam.extend_webrtc_stream(dev, extension))
        elif hook == "extend_live_stream":
            stream = _run(fam.extend_live_stream(dev, extension))
        else:
            stream = _run(fam.get_live_stream(dev))
    except Exception as exc:
        print(f"sidecar: {protocol}: {hook} failed for {entity_id}: {type(exc).__name__}", file=sys.stderr)
        return {"error": f"{hook} failed"}
    return {key: stream.to_dict() if stream is not None else None}


def store_auth(commands: dict, params: dict) -> dict:
    """OAuth credentials jarvisd holds for provider, stored by the command or family whose
    authentication names it (N:'s _pull_auth_credentials), as the user who ran the flow."""
    provider = params.get("provider") or ""
    values = params.get("values") or {}
    owners = [("command", c.command_name, c) for c in commands.values()]
    owners += [("family", name, f) for name, f in FAMILIES.items()]
    for kind, name, owner in owners:
        try:
            auth = owner.authentication
        except Exception:
            continue
        if not auth or getattr(auth, "provider", None) != provider:
            continue
        set_current_user_id(params.get("user_id"))
        try:
            owner.store_auth_values(values)
        finally:
            set_current_user_id(None)
        return {"stored": f"{kind} {name}"}
    return {"stored": None}


def _browser_sign_in(auth) -> bool:
    """A browser can run this provider's sign-in (A15): PKCE to a full URL, and no client secret."""
    return bool(auth.client_id and auth.authorize_url and auth.exchange_url and auth.supports_pkce
                and not auth.client_secret)


def sign_in(params: dict) -> dict:
    """A package's own sign-in from its page (A15): the browser ran PKCE and sealed the code, its
    verifier and the redirect URI here; this exchanges them at the provider's token URL (from the
    package's own code, never from the write) and hands the tokens to store_auth_values as the person.
    {"stored": "command x"}, or {"error": why} (never a token)."""
    import urllib.error
    import urllib.parse
    import urllib.request

    package, provider, uid = params.get("package") or "", params.get("provider") or "", params.get("user_id")
    values = params.get("values") or {}
    set_current_user_id(uid)
    try:
        for owner in _package_owners(package):
            try:
                auth = getattr(owner, "authentication", None)
                if not auth or auth.provider != provider or not hasattr(owner, "store_auth_values"):
                    continue
            except Exception:
                continue
            if not _browser_sign_in(auth):
                return {"error": f"{auth.friendly_name} can only be signed in to from the Jarvis phone app"}
            form = {**(auth.extra_exchange_params or {}), "grant_type": "authorization_code",
                    "code": values.get("code") or "", "client_id": auth.client_id,
                    "code_verifier": values.get("code_verifier") or ""}
            if auth.send_redirect_uri_in_exchange:
                form["redirect_uri"] = values.get("redirect_uri") or ""
            req = urllib.request.Request(auth.exchange_url, data=urllib.parse.urlencode(form).encode(),
                                         headers={"Content-Type": "application/x-www-form-urlencoded",
                                                  "Accept": "application/json"})
            try:
                with urllib.request.urlopen(req, timeout=15) as resp:
                    data = json.loads(resp.read().decode() or "{}")
            except urllib.error.HTTPError as exc:
                try:
                    why = json.loads(exc.read().decode() or "{}")
                    why = why.get("error_description") or why.get("error") or ""
                except Exception:
                    why = ""
                return {"error": f"{auth.friendly_name} refused the sign-in ({exc.code}){': ' + str(why)[:200] if why else ''}"}
            except Exception as exc:  # the URL and body carry the code, not a token; say only what failed
                return {"error": f"{auth.friendly_name} didn't answer ({type(exc).__name__})"}
            if not data.get("access_token"):
                return {"error": f"{auth.friendly_name} sent no access token"}
            tokens = {k: str(data[k]) for k in list(auth.keys or []) + ["expires_in"] if data.get(k) not in (None, "")}
            owner.store_auth_values(tokens)
            return {"stored": f"{type(owner).__name__} {provider}"}
        return {"error": f"nothing in {package} signs in with {provider}"}
    finally:
        set_current_user_id(None)


def _guard(errors: list, what: str, fn, default):
    """N:'s _EntryGuard: a property that raises is recorded and replaced by default."""
    try:
        return fn()
    except Exception as exc:
        errors.append(f"{what}: {type(exc).__name__}: {exc}")
        return default


def device_families() -> dict:
    """The families and managers for the settings snapshot (N:'s entries; Go adds the secrets'
    values) and the heartbeat (a family's "active": its secrets are set)."""
    families = []
    for name, fam in FAMILIES.items():
        errs: list = []
        e = {"family_name": name,
             "friendly_name": _guard(errs, "friendly_name", lambda: fam.friendly_name, ""),
             "description": _guard(errs, "description", lambda: fam.description, ""),
             "connection_type": _guard(errs, "connection_type", lambda: fam.connection_type, ""),
             "supported_domains": _guard(errs, "supported_domains", lambda: list(fam.supported_domains), []),
             "supported_actions": _guard(errs, "supported_actions",
                                         lambda: [a.to_dict() for a in fam.supported_actions], []),
             "secrets": _secrets_of(fam, name), "is_configured": _configured(fam), "is_custom": True}
        if has_camera_events(fam) and name in FAMILY_FILE:  # the agent runs its watch_events (camera-link D7)
            e["camera_watcher"] = {"package": FAMILY_PACKAGE.get(name, ""), "path": FAMILY_FILE[name]}
        if has_state_watch(fam) and name in FAMILY_FILE:  # the agent runs its watch_states (C17)
            e["state_watcher"] = {"package": FAMILY_PACKAGE.get(name, ""), "path": FAMILY_FILE[name]}
        auth = _guard(errs, "authentication", lambda: fam.authentication and fam.authentication.to_dict(), None)
        if auth:
            e["authentication"] = auth
        guide = _guard(errs, "setup_guide", lambda: getattr(fam, "setup_guide", None), None)
        if guide:
            e["setup_guide"] = guide
        if errs:
            e["_errors"] = errs
        families.append(e)
    managers = []
    for name, mgr in _managers(configured_only=False).items():
        errs = []
        avail = getattr(mgr, "is_available", None)  # N:'s own interface has it, the SDK's doesn't
        e = {"manager_name": name,
             "friendly_name": _guard(errs, "friendly_name", lambda: mgr.friendly_name, ""),
             "description": _guard(errs, "description", lambda: mgr.description, ""),
             "can_edit_devices": _guard(errs, "can_edit_devices", lambda: bool(mgr.can_edit_devices), False),
             "is_available": _guard(errs, "is_available", lambda: bool(avail()) if callable(avail) else True, False),
             "is_configured": _configured(mgr), "secrets": _secrets_of(mgr, name)}
        if has_state_watch(mgr) and name in MANAGER_FILE:  # the agent runs its watch_states (C17)
            e["state_watcher"] = {"package": MANAGER_PACKAGE.get(name, ""), "path": MANAGER_FILE[name]}
        auth = _guard(errs, "authentication", lambda: mgr.authentication and mgr.authentication.to_dict(), None)
        if auth:
            e["authentication"] = auth
        if errs:
            e["_errors"] = errs
        managers.append(e)
    return {"families": families, "managers": managers}


def _secrets_of(obj, name: str) -> list:
    out = []
    try:
        declared = obj.required_secrets or []
    except Exception as exc:
        print(f"sidecar: {name}: required_secrets failed: {exc}", file=sys.stderr)
        return out
    for secret in declared:
        try:
            out.append({f: getattr(secret, f, None) for f in _SECRET_FIELDS})
        except Exception as exc:
            print(f"sidecar: {name}: skipping a secret: {exc}", file=sys.stderr)
    return out


def _package_owners(package: str) -> list:
    """The package's commands, device families, managers and agents: what declares its settings."""
    out = [o for n, o in COMMANDS.items() if PACKAGE_OF.get(n) == package]
    out += [o for n, o in FAMILIES.items() if FAMILY_PACKAGE.get(n) == package]
    out += [o for n, o in MANAGERS.items() if MANAGER_PACKAGE.get(n) == package]
    return out + [o for n, o in AGENTS.items() if AGENT_PACKAGE.get(n) == package]


def _package_fields(owners: list) -> list:
    out, seen = [], set()
    for owner in owners:
        for field in _secrets_of(owner, type(owner).__name__):
            if field["key"] not in seen:
                seen.add(field["key"])
                out.append(field)
    return out


MAX_OPTIONS = 200  # a picker's choices


def _setup_options(owners: list, key: str) -> list:
    """The real choices for one setting (the person's calendars), from the package's optional
    setup_options(key): strings, or {"value", "label"}. None or a failure leaves a text field."""
    for owner in owners:
        hook = getattr(owner, "setup_options", None)
        if not callable(hook):
            continue
        try:
            out = []
            for o in list(hook(key) or [])[:MAX_OPTIONS]:
                value = str(o["value"] if isinstance(o, dict) else o)
                out.append({"value": value, "label": str(o.get("label") or value) if isinstance(o, dict) else value})
        except Exception as exc:
            print(f"sidecar: setup_options({key}) failed: {type(exc).__name__}", file=sys.stderr)
            continue
        if out:
            return out
    return []


def _shared_sign_in(owner):
    """The shared sign-in provider (Accounts) an owner uses, or None."""
    try:
        auth = getattr(owner, "authentication", None)
        return auth.provider if auth and auth.provider in SIGN_IN_PROVIDERS else None
    except Exception:
        return None


def package_setup(params: dict) -> dict:
    """An add-on's Secrets page (docs/SETUP-PARITY.md build item 3) as one person sees it: every
    setting its parts declare (fields that follow another setting included), a picker's real
    choices, its setup guide, the shared sign-ins it uses now and something to say to it. "draft"
    holds values picked on the page but not saved, which the fields then follow."""
    owners = _package_owners(params.get("package") or "")
    if not owners:
        return {"missing": True}
    set_current_user_id(params.get("user_id"))
    _DRAFT.update(params.get("draft") or {})
    try:
        fields = _package_fields(owners)
        if params.get("fields_only"):
            return {"fields": fields}
        for f in fields:
            if not f["is_sensitive"] and not f["enum_values"]:
                f["options"] = _setup_options(owners, f["key"])
        guides = [_guard([], "setup_guide", lambda o=o: getattr(o, "setup_guide", None), None) for o in owners]
        return {"fields": fields, "setup_guide": next((g for g in guides if g), None),
                "sign_ins": list(dict.fromkeys(p for p in map(_shared_sign_in, owners) if p)),
                "own_sign_ins": _own_sign_ins(owners, params.get("user_id")),
                "example": _setup_example(owners)}
    finally:
        _DRAFT.clear()
        set_current_user_id(None)


def _own_sign_ins(owners: list, uid) -> list:
    """The package's own OAuth sign-ins (A15), one per provider: what the page's browser needs to
    sign in (never a client secret), whether a browser can (PKCE to a full token URL, no secret;
    else only the phone app can) and whether the person is signed in (a token of theirs is kept)."""
    from jarvis_command_sdk.storage import get_backend

    out, seen = [], set()
    for owner in owners:
        try:
            auth = getattr(owner, "authentication", None)
            if not auth or auth.provider in SIGN_IN_PROVIDERS or auth.provider in seen or auth.type != "oauth":
                continue
            d = {k: v for k, v in auth.to_dict().items() if k != "client_secret"}
        except Exception:
            continue
        seen.add(auth.provider)
        d["browser"] = _browser_sign_in(auth)
        backend = get_backend()
        d["signed_in"] = backend is not None and any(
            backend.get_secret(k["key"], k["scope"], uid if k["scope"] == "user" else None)
            for k in _auth_keys(owner) if not k["key"].startswith("TOKEN_EXPIRES_AT_"))
        out.append(d)
    return out


def _setup_example(owners: list) -> str:
    """The package's first example sentence, for "Try: ..."."""
    for owner in owners:
        try:
            examples = owner.generate_prompt_examples()
        except Exception:  # a family, manager or agent has none
            continue
        for ex in sorted(examples, key=lambda e: not getattr(e, "is_primary", False)):
            if ex.voice_command:
                return str(ex.voice_command)
    return ""


def package_check(params: dict) -> dict:
    """The Secrets page's real check, as one person: {"state": "ready"}, {"state": "failed",
    "message"} or {"state": "unchecked"} (nothing in the package can be checked).

    A part with setup_check() decides for itself: None is fine, a sentence says what is wrong, and
    so does a raise. Any other command is checked by reading what it reads for the person anyway:
    its check-in items (their events, their unread email) and every board tile that needs no
    settings, whose notice ("Connect your calendar ...") means it isn't set up. A family or manager
    without setup_check fails while validate_secrets() names something missing."""
    owners = _package_owners(params.get("package") or "")
    if not owners:
        return {"state": "failed", "message": "This add-on isn't running on this device."}
    uid = params.get("user_id")
    set_current_user_id(uid)
    checked, problem = False, None
    try:
        # every sensitive value it keeps, the sign-in's tokens too (all_possible_secrets, _auth_keys)
        secrets = _values_to_mask(_package_fields(owners) + _kept_secrets(owners), uid)
        _seed_home_context()
        for owner in owners:
            try:
                ran, problem = _check_owner(owner, uid)
            except Exception as exc:
                problem = str(exc) or type(exc).__name__
            if problem:
                return {"state": "failed", "message": _mask(str(problem), secrets)[:500]}
            checked = checked or ran
    finally:
        set_current_user_id(None)
    return {"state": "ready" if checked else "unchecked"}


def _kept_secrets(owners: list) -> list:
    """The sensitive settings and tokens the owners keep beyond their setup fields, as fields."""
    out = []
    for owner in owners:
        try:
            for x in getattr(owner, "all_possible_secrets", None) or []:
                out.append({"key": x.key, "scope": getattr(x, "scope", "integration"),
                            "is_sensitive": getattr(x, "is_sensitive", True)})
        except Exception:
            pass
        out += [dict(k, is_sensitive=True) for k in _auth_keys(owner)]
    return out


def _values_to_mask(fields: list, uid) -> list:
    """The person's sensitive values, longest first: an error a package raises may quote one."""
    from jarvis_command_sdk.storage import get_backend

    backend, values = get_backend(), set()
    for f in fields:
        if f["is_sensitive"] and backend is not None:
            value = backend.get_secret(f["key"], f["scope"], uid if f["scope"] == "user" else None)
            if value and len(str(value)) >= 4:
                values.add(str(value))
    return sorted(values, key=len, reverse=True)


def _check_owner(owner, uid) -> tuple:
    """(whether anything was checked, what is wrong or None)."""
    hook = getattr(owner, "setup_check", None)
    if callable(hook):
        return True, hook() or None
    if not hasattr(owner, "command_name"):
        missing = owner.validate_secrets() if hasattr(owner, "validate_secrets") else []
        return False, f"Still needed: {', '.join(map(str, missing))}" if missing else None
    ran = False
    if any(op.get("name") == "checkin_items" for op in _context_ops(owner)):
        ran = True
        error = getattr(owner.execute_context_operation("checkin_items", {}), "error", None)
        if error:
            return True, error
    tiles = getattr(owner, "get_board_tiles", None)
    for tile_id, tile in (tiles() if callable(tiles) else {}).items():
        if any(getattr(p, "required", False) for p in tile.params):
            continue
        ran = True
        ri = RequestInformation(voice_command="", conversation_id="setup", user_id=uid)
        notice = owner.get_tile_data(tile_id, {}, ri).get("notice")
        if notice:
            return True, notice
    return ran, None


def user_secrets(commands: dict, params: dict) -> dict:
    """Every command's required_secrets as the requesting user, for that user's settings
    snapshot (N:'s build_snapshot sets the user too): a package whose fields follow a user-scoped
    setting (email's IMAP fields once EMAIL_PROVIDER is "proton") lists them. describe's list
    was read with no user, so it shows only the defaults."""
    set_current_user_id(params.get("user_id"))
    try:
        return {"secrets": {name: _secrets(cmd) for name, cmd in commands.items()}}
    finally:
        set_current_user_id(None)


def user_auth(commands: dict, params: dict) -> dict:
    """Each command's own OAuth sign-in as the requesting user sees it (Spotify, once its client ID
    is set), for that user's settings snapshot: the phone shows "Authenticate with" from it. Never
    a client secret, nor a shared sign-in (Accounts > Google), which the phone signs in to there."""
    set_current_user_id(params.get("user_id"))
    out = {}
    try:
        for name, cmd in commands.items():
            try:
                auth = getattr(cmd, "authentication", None)
                if auth and auth.type == "oauth" and auth.provider not in SIGN_IN_PROVIDERS:
                    out[name] = {k: v for k, v in auth.to_dict().items() if k != "client_secret"}
            except Exception:
                continue
        return {"auth": out}
    finally:
        set_current_user_id(None)


def context_query(commands: dict, params: dict) -> dict:
    """Run one declared context operation (the agent has checked it is declared and its required
    params are there) as the requesting user, as on a voice turn. A raise comes back as
    {"raised": message}; a result is its to_dict(), or {ok, data, error} for a bare value."""
    cmd = commands.get(params.get("command_name", ""))
    if cmd is None:
        return {"raised": "command not loaded"}
    set_current_user_id(params.get("user_id"))
    try:
        result = cmd.execute_context_operation(params.get("operation", ""), params.get("params") or {})
    except Exception as exc:
        return {"raised": str(exc)}
    finally:
        set_current_user_id(None)
    if hasattr(result, "to_dict"):
        return {"result": result.to_dict()}
    return {"result": {"ok": True, "data": result, "error": None}}


def _seed_home_context() -> None:
    """As N:'s scheduler: the household's home_context (its location) for get_home_context(),
    before code that runs outside a voice request (an agent run, a board tile)."""
    try:
        from jarvis_command_sdk import set_home_context

        set_home_context(_node_info().get("home_context"))
    except ImportError:  # an SDK before home_context
        pass


def tile_data(commands: dict, params: dict) -> dict:
    """A board tile's data (jarvis-server docs/PACKAGE-TILES.md): the command's get_tile_data,
    as the viewer (a personal tile reads their own account). {"data": wire form}, or
    {"failed": message, "code": ...}: unsupported (an SDK before board tiles), or failed (an
    unknown tile, bad params, data that doesn't fit the tile, or tile_data raising)."""
    cmd = commands.get(params.get("command_name", ""))
    if cmd is None:
        return {"failed": "command not loaded", "code": "not_installed"}
    get_tile_data = getattr(cmd, "get_tile_data", None)
    if not callable(get_tile_data):
        return {"failed": "this node's SDK has no board tiles", "code": "unsupported"}
    uid = params.get("user_id")
    set_current_user_id(uid)
    _seed_home_context()  # a drive-time tile's origin, a weather tile's place
    try:
        ri = RequestInformation(voice_command="", conversation_id="tile", user_id=uid)
        data = get_tile_data(params.get("tile_id") or "", params.get("params") or {}, ri)
    except Exception as exc:
        print(f"sidecar: {cmd.command_name}: tile {params.get('tile_id')!r} failed: {exc}", file=sys.stderr)
        return {"failed": str(exc) or type(exc).__name__, "code": "failed"}
    finally:
        set_current_user_id(None)
    return {"data": data}


# Deferred on_response_complete callables by token. Bounded: a token the agent never completes
# (a crashed turn) must not pin a command's state forever.
_PENDING: dict = {}
_PENDING_MAX = 16
_next_token = 0


def _stash(callback) -> str:
    global _next_token
    _next_token += 1
    token = str(_next_token)
    _PENDING[token] = callback
    while len(_PENDING) > _PENDING_MAX:
        _PENDING.pop(next(iter(_PENDING)))
    return token


def complete(params: dict) -> dict:
    callback = _PENDING.pop(str(params.get("token", "")), None)
    if callback is None:
        return {"ran": False}
    callback()
    return {"ran": True}


def _secrets_kwarg(cmd) -> dict:
    """{"secrets": ...} for execute when the command declares secrets, as N:'s _build_secrets:
    run(..., *, secrets) packages (OpenWeather) read their keys from it, and execute reports a
    missing required one. A command that declares none gets no kwarg, so it never shows up in
    the parameters a command echoes back. User-scoped ones are the current user's, so set the
    user first."""
    if not (cmd.required_secrets or []):
        return {}
    from jarvis_command_sdk.context import get_current_user_id
    from jarvis_command_sdk.storage import get_backend

    storage, user_id = get_backend(), get_current_user_id()
    out = {}
    for s in cmd.required_secrets or []:
        value = storage.get_secret(s.key, s.scope, user_id=user_id if s.scope == "user" else None)
        if value is not None:
            out[s.key] = value
    return {"secrets": out}


def _iso_dates(cmd, arguments: dict) -> None:
    """The SDK takes a datetime/date/time parameter only as that Python object, and a tool
    call's JSON carries an ISO string: convert it, as the Python node did. A value that
    isn't ISO stays a string, for the SDK's check to name."""
    from datetime import datetime, time

    def instant(v):  # Python 3.10's fromisoformat refuses a trailing Z
        return datetime.fromisoformat(v[:-1] + "+00:00" if v.endswith(("Z", "z")) else v)

    # A date parameter also takes a full datetime's day.
    parse = {"datetime": instant, "date": lambda v: instant(v).date(), "time": time.fromisoformat}
    for p in getattr(cmd, "parameters", None) or []:
        f, v = parse.get(p.param_type), arguments.get(p.name)
        if f and isinstance(v, str):
            try:
                arguments[p.name] = f(v)
            except ValueError:
                pass


def call(commands: dict, params: dict) -> dict:
    name = params.get("command_name", "")
    cmd = commands.get(name)
    if cmd is None:
        return {"output": {"success": False, "error": f"Unknown command: {name}"}}
    req = params.get("request") or {}
    ri = RequestInformation(
        voice_command=req.get("voice_command") or "[desktop]",
        conversation_id=req.get("tool_call_id") or "desktop",
        user_id=req.get("user_id"),
    )
    arguments = dict(params.get("arguments") or {})
    arguments.pop("secrets", None)  # the host's to give (_secrets_kwarg), never the model's
    # The model's arguments fixed up first, as N:'s command execution does for every tool call
    # (a string where the command takes a list, "true" for a boolean, a missing query).
    try:
        arguments = cmd.post_process_tool_call(arguments, req.get("voice_command") or "") or arguments
    except Exception as exc:
        print(f"sidecar: {name}: post_process_tool_call failed: {exc}", file=sys.stderr)
    _iso_dates(cmd, arguments)
    # User-scoped secrets resolve to the requesting user, as on a Pi.
    set_current_user_id(req.get("user_id"))
    try:
        resp = cmd.execute(ri, **_secrets_kwarg(cmd), **arguments)
    except Exception as exc:
        return {"output": {"success": False, "error": str(exc)}}
    finally:
        set_current_user_id(None)
    output = dict(resp.context_data or {})
    if not resp.success:
        output["error"] = resp.error_details or "Command failed"
    output["success"] = resp.success
    # Tap-to-confirm buttons (email's Send/Cancel), as N:mqtt_tts_listener.py adds them: the
    # server builds the app's confirm card from them.
    if getattr(resp, "actions", None):
        output["actions"] = [a.to_dict() for a in resp.actions]
    signals = {"wait_for_input": bool(resp.wait_for_input), "clear_history": bool(resp.clear_history)}
    callback = getattr(resp, "on_response_complete", None)
    if callback is not None:
        signals["on_response_complete"] = _stash(callback)
    return {"output": output, "signals": signals}


# --- Actions and callbacks: N:'s handle_action and handle_callback past the MQTT and HTTP, which
# the Go agent does (internal/agent/actions); these return the body N: posts. ---

_CONTROL_LOOP = None


def _control_loop():
    """N:'s persistent device loop (_get_device_protocol_loop): a family's pairing session
    (pair_start, then pair_finish with the PIN) lives on the loop it started on, across calls."""
    import asyncio

    global _CONTROL_LOOP
    if _CONTROL_LOOP is None or _CONTROL_LOOP.is_closed():
        _CONTROL_LOOP = asyncio.new_event_loop()
    return _CONTROL_LOOP


async def _family_control(action_name: str, context: dict):
    """Jarvis Direct's control (N:'s _handle_device_protocol_control): the device's family,
    configured or not. As on N:, the family's control() gets the device itself where the SDK
    says ip, and the whole action context as data."""
    from jarvis_command_sdk import DeviceControlResult, DiscoveredDevice

    protocol = context.get("protocol") or ""
    if not protocol:
        return DeviceControlResult(False, context.get("entity_id") or "", action_name,
                                   error="No protocol specified in device context")
    fam = FAMILIES.get(protocol)
    if fam is None:
        return DeviceControlResult(False, context.get("entity_id") or "", action_name,
                                   error=f"Device protocol '{protocol}' not found")
    entity_id = context.get("entity_id") or ""
    if context.get("color") and not context.get("rgb"):
        # A spoken colour also as rgb, for the families that only take rgb (LIFX, Kasa), as
        # N:'s control_device does.
        try:
            from jarvis_command_sdk import resolve_color
        except ImportError:  # an SDK before the shared palette
            resolve_color = None
        rgb = resolve_color(context["color"]) if resolve_color else None
        if rgb is not None:
            context = {**context, "rgb": list(rgb)}
    dev = DiscoveredDevice(entity_id=entity_id, name=context.get("name") or entity_id,
                           domain=context.get("domain") or "switch", manufacturer=protocol,
                           model=context.get("model") or "", protocol=protocol, cloud_id=context.get("cloud_id"),
                           local_ip=context.get("local_ip"), mac_address=context.get("mac_address"))
    package = FAMILY_PACKAGE.get(protocol)
    try:
        result = await fam.control(dev, action_name, context)
    except Exception:
        _test_event(package, "control", protocol=protocol, entity_id=entity_id, action=action_name,
                    data=context, success=False, error=traceback.format_exc()[:_MAX_EVENT_CHARS])
        raise
    _test_event(package, "control", protocol=protocol, entity_id=entity_id, action=action_name, data=context,
                success=bool(getattr(result, "success", False)), error=getattr(result, "error", None))
    return result


def action(commands: dict, params: dict) -> dict:
    """{success, error, input_required?, message} for a command's handle_action, as the
    requesting user; control_device is the control of the device's manager (its source; Jarvis
    Direct for "direct"). message is what N: speaks for a voice-originated action."""
    name = params.get("command_name") or ""
    action_name = params.get("action_name") or ""
    context = params.get("context") or {}
    if name == "control_device":
        mgr = _manager_for(context)
        if mgr is None:
            return {"success": False, "error": f"Device manager '{context.get('source')}' not found or not configured"}
        return _manager_control(mgr, action_name, context)
    cmd = commands.get(name) if params.get("enabled", True) else None
    if cmd is None:
        return {"success": False, "error": f"Command '{name}' not found on this node"}
    set_current_user_id(params.get("user_id"))
    try:
        resp = cmd.handle_action(action_name, context)
    except Exception as exc:
        print(f"sidecar: {name}: action {action_name} failed: {exc}", file=sys.stderr)
        return {"success": False, "error": str(exc)}
    finally:
        set_current_user_id(None)
    data = resp.context_data or {}
    error = data.get("error")
    if not resp.success and resp.error_details:
        error = resp.error_details
    out = {"success": bool(resp.success), "error": error, "message": data.get("message") or ""}
    if data.get("input_required"):
        out["input_required"] = data["input_required"]
    return out


def callback(commands: dict, params: dict) -> dict:
    """{success, error, context_data?} for a command's @callback, as the requesting user; every
    failure is a result too (N:'s messages), so the inbox item doesn't wait forever."""
    name = params.get("command_name") or ""
    cb_name = params.get("callback_name") or ""
    cmd = commands.get(name) if params.get("enabled", True) else None
    if cmd is None:
        return {"success": False, "error": f"Command '{name}' not found on this node"}
    get_callbacks = getattr(cmd, "get_callbacks", None)
    if not callable(get_callbacks):
        return {"success": False, "error": f"Command '{name}' does not support callbacks"}
    try:
        callbacks = get_callbacks()
    except Exception as exc:
        return {"success": False, "error": f"get_callbacks failed: {exc}"}
    fn = callbacks.get(cb_name)
    if fn is None:
        return {"success": False, "error": f"Callback '{cb_name}' not registered on '{name}'"}
    uid = params.get("user_id")
    set_current_user_id(uid)
    try:
        ri = RequestInformation(voice_command=params.get("voice_command") or f"cb:{cb_name}",
                                conversation_id=params.get("conversation_id") or "callback", user_id=uid)
        resp = fn(params.get("data") or {}, ri)
    except Exception as exc:
        print(f"sidecar: {name}: callback {cb_name} failed: {exc}", file=sys.stderr)
        return {"success": False, "error": str(exc)}
    finally:
        set_current_user_id(None)
    error = (resp.context_data or {}).get("error")
    if not resp.success and resp.error_details:
        error = resp.error_details
    out = {"success": bool(resp.success), "error": error}
    if resp.context_data is not None:
        out["context_data"] = resp.context_data
    return out


DEVICE_METHODS = {"device_scan": device_scan, "device_list": device_list, "device_state": device_state,
                  "device_live_stream": device_live_stream,
                  "device_snapshot": device_snapshot,
                  "device_removed": device_removed, "device_families": lambda params: device_families(),
                  "test_events": test_events, "secret_keys": secret_keys}


def main() -> None:
    set_backend(AgentStorage())
    register_playback_backend()
    # --backends: every family (a Pi). --backends=cc,inbox: those (a desktop).
    flag = next((a for a in sys.argv[2:] if a == "--backends" or a.startswith("--backends=")), None)
    if flag is not None:
        only = set(filter(None, flag.partition("=")[2].split(","))) or None
        try:
            register_backends(only)
        except ImportError as exc:
            if only is None:
                raise  # a Pi's built-ins need them
            print(f"sidecar: no SDK backends, the installed SDK is too old: {exc}", file=sys.stderr)
    if "--daemon" in sys.argv[2:]:
        # <root> --daemon <package> <path>: one daemon, no commands (run_daemon).
        package, rel = sys.argv[sys.argv.index("--daemon") + 1:][:2]
        sys.exit(run_daemon(sys.argv[1], package, rel))
    if "--state-watcher" in sys.argv[2:]:
        # <root> --state-watcher <package> <path>: one device family's or manager's watch_states().
        package, rel = sys.argv[sys.argv.index("--state-watcher") + 1:][:2]
        sys.exit(run_state_watcher(sys.argv[1], package, rel))
    if "--camera-watcher" in sys.argv[2:]:
        # <root> --camera-watcher <package> <path>: one device family's watch_events().
        package, rel = sys.argv[sys.argv.index("--camera-watcher") + 1:][:2]
        sys.exit(run_camera_watcher(sys.argv[1], package, rel))
    _install_test_log_handler()
    commands = None
    while True:
        line = sys.stdin.readline()  # not `for line in sys.stdin`: _ask reads replies from it too
        if not line:
            break
        line = line.strip()
        if not line:
            continue
        if commands is None:
            # Loaded once the first request is read, so a command that touches storage while it
            # is constructed gets the agent's answer, not the next request, from stdin.
            commands = load(sys.argv[1])
            COMMANDS.update(commands)
            print(f"sidecar: loaded {sorted(commands)}", file=sys.stderr)
        msg_id = None
        try:
            msg = json.loads(line)
            msg_id = msg.get("id")
            method = msg.get("method")
            if method == "describe":
                reply = {"id": msg_id, "result": describe(commands)}
            elif method == "call":
                reply = {"id": msg_id, "result": call(commands, msg.get("params") or {})}
            elif method == "action":
                reply = {"id": msg_id, "result": action(commands, msg.get("params") or {})}
            elif method == "callback":
                reply = {"id": msg_id, "result": callback(commands, msg.get("params") or {})}
            elif method == "complete":
                reply = {"id": msg_id, "result": complete(msg.get("params") or {})}
            elif method == "data_summaries":
                reply = {"id": msg_id, "result": data_summaries(commands, msg.get("params") or {})}
            elif method == "data_create":
                reply = {"id": msg_id, "result": data_create(commands, msg.get("params") or {})}
            elif method in DEVICE_METHODS:
                reply = {"id": msg_id, "result": DEVICE_METHODS[method](msg.get("params") or {})}
            elif method == "sign_in":
                reply = {"id": msg_id, "result": sign_in(msg.get("params") or {})}
            elif method == "store_auth":
                reply = {"id": msg_id, "result": store_auth(commands, msg.get("params") or {})}
            elif method == "provider_scopes":
                reply = {"id": msg_id, "result": {"packages": provider_scopes(commands)}}
            elif method == "user_secrets":
                reply = {"id": msg_id, "result": user_secrets(commands, msg.get("params") or {})}
            elif method == "user_auth":
                reply = {"id": msg_id, "result": user_auth(commands, msg.get("params") or {})}
            elif method == "package_setup":
                reply = {"id": msg_id, "result": package_setup(msg.get("params") or {})}
            elif method == "package_check":
                reply = {"id": msg_id, "result": package_check(msg.get("params") or {})}
            elif method == "context_query":
                reply = {"id": msg_id, "result": context_query(commands, msg.get("params") or {})}
            elif method == "tile_data":
                reply = {"id": msg_id, "result": tile_data(commands, msg.get("params") or {})}
            elif method == "playback_status":
                reply = {"id": msg_id, "result": playback_status(commands, msg.get("params") or {})}
            elif method == "playback_control":
                reply = {"id": msg_id, "result": playback_control(commands, msg.get("params") or {})}
            elif method == "playback_artwork":
                reply = {"id": msg_id, "result": playback_artwork(commands, msg.get("params") or {})}
            elif method == "playback_reports":
                reply = {"id": msg_id, "result": playback_reports()}
            elif method == "agent_run":
                reply = {"id": msg_id, "result": agent_run(msg.get("params") or {})}
            elif method == "agent_context":
                reply = {"id": msg_id, "result": agent_context()}
            elif method == "token_refresh":
                reply = {"id": msg_id, "result": token_refresh(commands)}
            elif method == "reminders_due":
                if "reminder" not in commands:
                    raise RuntimeError("no built-in reminder command in this sidecar")
                reply = {"id": msg_id, "result": reminders_due()}
            else:
                reply = {"id": msg_id, "error": f"unknown method {method!r}"}
        except Exception as exc:
            reply = {"id": msg_id, "error": f"{type(exc).__name__}: {exc}"}
        PROTO.write(json.dumps(reply, default=str) + "\n")
        PROTO.flush()


if __name__ == "__main__":
    main()
