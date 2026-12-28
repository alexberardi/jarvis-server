#!/usr/bin/env python3
"""Seed a jarvisd dev server with realistic demo data: logins, household, nodes, content.

Rebuilds a dev install that looks lived-in: real users you can log into the admin UI and the
mobile app with, a household with rooms and devices, two registered nodes that genuinely
authenticate, plus voice history, memories, routines, a phonebook and live signals. Use it on
a fresh database to take screenshots, or to get a working dev environment back in minutes.
It is the jarvisd port of the legacy stack's scripts/seed_dev.py (umbrella repo), with the
same personas, ids and content.

Python 3 standard library only (urllib, sqlite3), so it runs anywhere without a venv.

Two layers, deliberately different:

  * IDENTITY + NODES go through jarvisd's REAL APIs: /auth/setup (with the first-run setup
    token), /auth/login, /households, invites + /auth/register, and the app's provisioning
    flow (/api/v0/provisioning/token, then /api/v0/nodes/register). Passwords get properly
    hashed and node keys are minted and registered by jarvisd, so a seeded login is a real
    login and a seeded node really authenticates. No ADMIN_API_KEY or admin token is needed.
  * CONTENT (rooms, devices, phone contacts, routines, memories, transcripts, signals, inbox
    items) is written straight into <home>/jarvis.db in ONE transaction. The APIs mint their own ids
    and stamp everything "now"; the seeder needs fixed ids and seed markers (so reruns and
    --reset are exact) and back-dated timestamps (so history looks real). jarvisd runs the
    database in WAL mode, so this is safe while the server is up.

Every run REPLACES the seeded content (it deletes the rows carrying the seed markers and
inserts them again), so it is idempotent, and timestamps stay relative to "now": run it again
right before taking screenshots and the history is recent. Identity and nodes are reused.
Transcripts span 14 days; jarvisd prunes those past memory.transcript_ttl_days (7) daily.

Personas are PSEUDONYMOUS on purpose: dev data flows into prompts and can leave the machine.
The shape mirrors a real household (two adults, a child, two dogs on medication, kitchen +
living room nodes), plus a relative with power-user rights so every household role has a login;
the names do not.

PREREQUISITES

  1. jarvisd is running, ideally on a fresh database (stop it, move <home>/jarvis.db* aside,
     start it again). The seeder can finish first-run setup itself: it reads the setup token
     from <home>/setup-token (what `jarvisd setup-link` prints), or take --setup-token.
     Do this INSTEAD of the browser wizard's account step; the rest of the wizard (hardware,
     models, privacy) still runs when you sign in to the admin afterwards.
  2. Nothing else. With no --home it uses $JARVIS_HOME, else the system install's
     /var/lib/jarvisd when it exists, else ~/.jarvisd. When this account can't write that
     home (a system install belongs to the jarvisd user), the script re-runs itself as the
     home's owner through sudo, from a temporary copy that account can read, so a plain
     `python3 scripts/seed-dev.py` works from your checkout (sudo asks for your password).

USAGE

    scripts/seed-dev.py                                      # rich profile, the detected home
    scripts/seed-dev.py --profile minimal                    # identity + topology only
    scripts/seed-dev.py --reset                              # delete the seeded content, stop
    scripts/seed-dev.py --home ~/.jarvisd                    # a specific home
    scripts/seed-dev.py --home DIR --base-url http://127.0.0.1 --auth-port 27701 --cc-port 27703

Ports default to JARVIS_PORT_AUTH / JARVIS_PORT_COMMAND_CENTER / JARVIS_PORT_ADMIN when set,
else jarvisd's legacy ports (7701, 7703, 7710). --auth-url and --cc-url give a service's whole
base URL instead (a single-port jarvisd: http://127.0.0.1:7700/auth) and win over the ports.

Node keys are stored only as hashes on the server, so the seeder keeps the plaintext keys it
minted in <home>/seed-dev-state.json (0600) and reuses them on later runs: the printed node
config stays valid across reruns. If that file is lost, the seeded nodes are re-created with
new keys (their rows are deleted directly, then provisioned again through the API).
"""

from __future__ import annotations

import argparse
import base64
import pwd
import shutil
import subprocess
import tempfile
import json
import math
import hashlib
import os
import random
import re
import sqlite3
import sys
import time
from contextlib import closing
import urllib.error
import urllib.request
from datetime import datetime, timedelta, timezone

# ── Fixed identifiers ─────────────────────────────────────────────────────────
# Deterministic so reruns are idempotent and the node config stays valid across rebuilds.
DEV_NODE_ID = "5eed0000-0000-4000-8000-00000000a0de"
LIVING_NODE_ID = "5eed0000-0000-4000-8000-00000000117e"

HOUSEHOLD_NAME = "Avery Household"
DEFAULT_PASSWORD = "DevPass123!"
PRIMARY_EMAIL = "test@jarvisautomation.io"
PARTNER_EMAIL = "carl@jarvisautomation.io"
# Rich profile only: a deactivated account in no household (the admin Users page shows it).
DEACTIVATED_EMAIL = "former@jarvisautomation.io"

PEOPLE = [
    # (email, username, display, role, is_primary)
    (PRIMARY_EMAIL, "jordan", "Jordan", "admin", True),
    (PARTNER_EMAIL, "carl", "Carl", "admin", False),
    ("sam@jarvisautomation.io", "sam", "Sam", "member", False),
    # A relative who helps run the house: a power user, the role between member and admin.
    ("robin@jarvisautomation.io", "robin", "Robin", "power_user", False),
]
# Rich profile only (N10): a child, and a guest (the dog sitter) whose access covers lights and
# music and ends two weeks after each seeding, so the People page shows both roles.
RICH_PEOPLE = [
    ("kai@jarvisautomation.io", "kai", "Kai", "child", False),
    ("pat@jarvisautomation.io", "pat", "Pat", "guest", False),
]
GUEST_SCOPES = ["lights", "music"]
GUEST_DAYS = 14

ROOMS = [
    # (name, legacy normalized name, icon); jarvisd normalizes room names as lower(trim(name)).
    ("Kitchen", "kitchen", "chef-hat"),
    ("Living Room", "living_room", "sofa"),
    ("Bedroom", "bedroom", "bed"),
    ("Office", "office", "desk"),
]

STATE_FILE = "seed-dev-state.json"

# A desktop recording's click keyframe (a mock window, the click ringed in red) and its crop,
# small JPEGs for the Recordings page's thumbnails (internal/modules/cc/recording_keyframes.go).
KEYFRAME_JPEG_B64 = (
    "/9j/2wCEABcQERQRDhcUEhQaGBcbIjklIh8fIkYyNSk5UkhXVVFIUE5bZoNvW2F8Yk5QcptzfIeLkpSSWG2grJ+OqoOPko0B"
    "GBoaIh4iQyUlQ41eUF6NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2Njf/AABEIAMgB"
    "QAMBIgACEQEDEQH/xAGiAAABBQEBAQEBAQAAAAAAAAAAAQIDBAUGBwgJCgsQAAIBAwMCBAMFBQQEAAABfQECAwAEEQUSITFB"
    "BhNRYQcicRQygZGhCCNCscEVUtHwJDNicoIJChYXGBkaJSYnKCkqNDU2Nzg5OkNERUZHSElKU1RVVldYWVpjZGVmZ2hpanN0"
    "dXZ3eHl6g4SFhoeIiYqSk5SVlpeYmZqio6Slpqeoqaqys7S1tre4ubrCw8TFxsfIycrS09TV1tfY2drh4uPk5ebn6Onq8fLz"
    "9PX29/j5+gEAAwEBAQEBAQEBAQAAAAAAAAECAwQFBgcICQoLEQACAQIEBAMEBwUEBAABAncAAQIDEQQFITEGEkFRB2FxEyIy"
    "gQgUQpGhscEJIzNS8BVictEKFiQ04SXxFxgZGiYnKCkqNTY3ODk6Q0RFRkdISUpTVFVWV1hZWmNkZWZnaGlqc3R1dnd4eXqC"
    "g4SFhoeIiYqSk5SVlpeYmZqio6Slpqeoqaqys7S1tre4ubrCw8TFxsfIycrS09TV1tfY2dri4+Tl5ufo6ery8/T19vf4+fr/"
    "2gAMAwEAAhEDEQA/AMWiiiqEFFFFABRRRQAUUUUAFFFFABRRRQAUUUUAFFFFABRRRQAUUUUAFFFFABRRRQAUUUUAFFFFABRR"
    "RQAUUUUAFFFFABRRRQAUUUUAFFFFAHQf8Iv/ANPn/kL/AOvR/wAIv/0+f+Qv/r10NFIDnv8AhF/+nz/yF/8AXo/4Rf8A6fP/"
    "ACF/9euhooA57/hF/wDp8/8AIX/16P8AhF/+nz/yF/8AXroaKAOe/wCEX/6fP/IX/wBej/hF/wDp8/8AIX/166GigDnv+EX/"
    "AOnz/wAhf/Xo/wCEX/6fP/IX/wBeuhooA57/AIRf/p8/8hf/AF6P+EX/AOnz/wAhf/XroaKAOe/4Rf8A6fP/ACF/9ej/AIRf"
    "/p8/8hf/AF66GigDnv8AhF/+nz/yF/8AXo/4Rf8A6fP/ACF/9euhooA57/hF/wDp8/8AIX/16P8AhF/+nz/yF/8AXroaKAOe"
    "/wCEX/6fP/IX/wBej/hF/wDp8/8AIX/166GigDnv+EX/AOnz/wAhf/Xo/wCEX/6fP/IX/wBeuhooA57/AIRf/p8/8hf/AF6P"
    "+EX/AOnz/wAhf/XroaKAOe/4Rf8A6fP/ACF/9ej/AIRf/p8/8hf/AF66GigDnv8AhF/+nz/yF/8AXo/4Rf8A6fP/ACF/9euh"
    "ooA57/hF/wDp8/8AIX/16P8AhF/+nz/yF/8AXroaKAOe/wCEX/6fP/IX/wBej/hF/wDp8/8AIX/166GigDnv+EX/AOnz/wAh"
    "f/Xo/wCEX/6fP/IX/wBeuhooA57/AIRf/p8/8hf/AF6P+EX/AOnz/wAhf/XroaKAOe/4Rf8A6fP/ACF/9ej/AIRf/p8/8hf/"
    "AF66GigDnv8AhF/+nz/yF/8AXo/4Rf8A6fP/ACF/9euhooAKKKKAKv2v/Y/Wj7X/ALH60fZP9v8ASj7J/t/pTAPtf+x+tH2v"
    "/Y/Wj7J/t/pR9k/2/wBKAD7X/sfrR9r/ANj9aPsn+3+lH2T/AG/0oAPtf+x+tH2v/Y/Wj7J/t/pR9k/2/wBKAD7X/sfrR9r/"
    "ANj9aPsn+3+lH2T/AG/0oAPtf+x+tH2v/Y/Wj7J/t/pR9k/2/wBKAD7X/sfrR9r/ANj9aPsn+3+lH2T/AG/0oAPtf+x+tH2v"
    "/Y/Wj7J/t/pR9k/2/wBKAD7X/sfrR9r/ANj9aPsn+3+lH2T/AG/0oAPtf+x+tH2v/Y/Wj7J/t/pR9k/2/wBKAD7X/sfrR9r/"
    "ANj9aPsn+3+lH2T/AG/0oAPtf+x+tWqq/ZP9v9KtUgCiiigAooooAKKKKACiiigAooooAKKKKACiiigAooooAq/a/wDY/Wj7"
    "X/sfrR9k/wBv9KPsn+3+lMA+1/7H60fa/wDY/Wj7J/t/pR9k/wBv9KAD7X/sfrR9r/2P1o+yf7f6UfZP9v8ASgA+1/7H60fa"
    "/wDY/Wj7J/t/pR9k/wBv9KAD7X/sfrR9r/2P1o+yf7f6UfZP9v8ASgA+1/7H60fa/wDY/Wj7J/t/pR9k/wBv9KAD7X/sfrR9"
    "r/2P1o+yf7f6UfZP9v8ASgA+1/7H60fa/wDY/Wj7J/t/pR9k/wBv9KAD7X/sfrR9r/2P1o+yf7f6UfZP9v8ASgA+1/7H61PG"
    "/mRhsYz2qD7J/t/pU8aeXGFznHekA+iiigAooooAKKKKACiiigAooooAKKKKACiiigAooooAKKKKACiiigCr9r/2P1o+1/7H"
    "60fZP9v9KPsn+3+lMA+1/wCx+tH2v/Y/Wj7J/t/pR9k/2/0oAPtf+x+tH2v/AGP1o+yf7f6UfZP9v9KAD7X/ALH60fa/9j9a"
    "Psn+3+lH2T/b/SgA+1/7H60fa/8AY/Wj7J/t/pR9k/2/0oAPtf8AsfrR9r/2P1o+yf7f6UfZP9v9KAD7X/sfrR9r/wBj9aPs"
    "n+3+lH2T/b/SgA+1/wCx+tH2v/Y/Wj7J/t/pR9k/2/0oAPtf+x+tH2v/AGP1o+yf7f6UfZP9v9KAD7X/ALH60fa/9j9aPsn+"
    "3+lH2T/b/SgA+1/7H61PG/mRhsYz2qD7J/t/pU8aeXGFznHekA+iiigAooooAKKKKACiiigAooooAKKKKACiiigAooooAKKK"
    "KACiiigAooooAKKKKACiiigAooooAKKKKACiiigAooooAKKKKACiiigAooooAKKKKACiiigAooooAKKKKACiiigAooooAKKK"
    "KACiiigAooooAKKKKACiiigAooooAKKKKACiiigAooooAKKKKACiiigAooooAKKKKACiiigAooooAKKKKACiiigAooooAKKK"
    "KACiiigAooooAKKKKACiiigAooooAKKKKACiiigAooooAKKKKACiiigAooooAKKKKACiiigAooooAKKKKACiiigAooooAKKK"
    "KACiiigAooooAKKKKACiiigAooooAKKKKACiiigAooooAKKKKACiiigAooooAKKKKACiiigAooooAKKKKACiiigAooooAKKK"
    "KACiiigAooooAKKKKACiiigAooooAKKKKACiiigAooooAKKKKACiiigAooooAKKKKACiiigAooooAKKKKACiiigAooooAKKK"
    "KACiiigArA/tG7/56/8Ajo/wrfrlq0grkyZa/tG7/wCev/jo/wAKP7Ru/wDnr/46P8Kq0VdkRdlr+0bv/nr/AOOj/Cj+0bv/"
    "AJ6/+Oj/AAqrSMcKT7UmktRq7dkWG1a5U483P0Uf4UDV7k9Zcf8AAR/hVWFQEz3NLIoKHPasrSa5tDqfslP2bT7Xv+hc/tG7"
    "/wCev/jo/wAKP7Ru/wDnr/46P8KpxHMYp1aqzVzmmnGTj2LX9o3f/PX/AMdH+FH9o3f/AD1/8dH+FVaKdkTdlr+0bv8A56/+"
    "Oj/Ct+uWrqaiasXFhRRRWZQUUUUAFFFFABRRRQAUUUUAFFFFABRRRQAUUUUAFFFFABRRRQAUUUUAFFFFABRRRQAVy1dTVX+z"
    "rT/nl/48f8auMrEyVzAorf8A7OtP+eX/AI8f8aP7OtP+eX/jx/xqudE8rMCgjII9a3/7OtP+eX/jx/xo/s60/wCeX/jx/wAa"
    "OdDUWjm1Yx/Kw47UNJvG1Aea6T+zrT/nl/48f8aT+zbT/nl/48f8ay1ta+h0+0i3zuOvrp9xgIu1QKWt/wDs60/55f8Ajx/x"
    "o/s60/55f+PH/GtFJJWOdpyd2YFFb/8AZ1p/zy/8eP8AjR/Z1p/zy/8AHj/jT50TyswK6mqv9nWn/PL/AMeP+NWqmUrlRVgo"
    "ooqCgooooAKKKKACiiigAooooAKKKKACiiigAooooAKKKKACiiigAooooAKKKKACiiigAooooAKKKKACiiigAooooAKKKKAC"
    "iiigAooooAKKKKACiiigAooooAKKKKACiiigAooooAKKKKACiiigAooooAKKKKACiiigAooooAKKKKACiiigAooooAKKKKAC"
    "iiigAooooAKKKKACiiigAooooA//2Q=="
)
# A drawn doorstep (a figure with a parcel, no face) for the seeded doorbell card's snapshot.
DOORBELL_JPEG_B64 = (
    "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"
    "wkVOa2xovyvxKeNHsvMH3K7H9b8SlOp4Ww8uy5d5S9SeTNbbd3vN3D2MYRisD5D1x/m3739Dv+fXuY2v6v4kPITlytleh6fpYZ47"
    "yj7/ANcf5t+9/QeuP82/e/ofAAjlW/0/T+H3/rj/ADb97+g9cf5t+9/Q+AA5U+n6fw+/9cf5t+9/QeuP82/e/ofAAcqfT9P4ff8A"
    "rj/Nv3v6D1x/m3739D4ADlT6fp/D7/1x/m3739B64/zb97+h8AEI5VP0/T+H3/rj/Nv3v6D1xvm3739D4EyOVPp+n8PvvXG+bvvf"
    "0KTuifN33v6HwCFtHKn0/T+HqfNvnV6t7a/Z+ibqVivmnj40+L4z6Y817m/hnW8gvah6UTLuOLrYzHPUeN8t6bl5a25YfDv7VOMz"
    "TdQ5XLafxrbvLv7VOOxDff2czazSdQ3M0nUNbEOQxpS1aRTdJ1Da3SdQwxpua0ztW0lNJaFJpLQtGlSldraa90tCV0lob5SVaNmn"
    "HdpOoa3aTqHJc01OaWlRpxX6TqGl+k6hyntND2l5VbHGfpOoaX6bqHIehoehpKpWh2m6hqdpuobnoaXIXita103UIXTdQpxClkML"
    "puoY3bqBSVLIVu3UMSOoYMAVI6gkdQkAVI6gkdQkAVI6gkdQkAAVO6ondUCQVO6ondUCQVO6ondUCQVO6ondUCQVO6ondUCQVO6o"
    "ndUCQVO6ondUCQVO6ondUCQVO6ondUCQVO6ondUCQVO6ondUCQVO6ondUCQVO6ondUCQVO6ondUCQVO6ondUCT2XmD7ldj+t+JTx"
    "yd1T2PmEqrzW2NV+V+JSnU8LYeVc+vcxtf1fxIeQnr3Pr3MbX9X8SHkJyZ+Xqek9l/1q1nObCVTH74bR703EOjzWn98P3xuA2nTT"
    "++H743AbNNP74fvjcBs00/vh++NxkjZpp/fGU3xtMoNmmpHaiPRHL1nKacd/fWnJaKR9d3OPDOr5Be1D0k827nHhnV8gvah6STj4"
    "ef6j8jx7lpP4ztvl39poYhyuWXO9Wdt4/Dv7TSxzqm36crYxDkMQ16bnVOQxzqlKvFsQ2taYY5am5qrUzq0crk/kzauUJ+i6U8kJ"
    "uKJA5v7N8qf+b/dPzO35jKqptcfk/wDT6wxyzsulpHnn7N8qf+b/AHT8zjbdyPtuw6Sau06MjFWCLMi8T0w+f56LDkzTh/dTsUiZ"
    "200+CchqchyXKtTU9y1NpVXEehoehzHuWpx3udU0itcN6Gh6HLe51Tjve6ppFa4r0NLkOS97qmhz3VNIpXHchCm5z3VNavdUuq1K"
    "SpsV7qkq91SyEmFLndUwr3VAkFTuqJ3VAkFTuqJ3VAkFTuqJ3VAkFTNtyJm25AkFTNtyJm25AkFTNtyJm25AkFTNtyJm25AkFTNt"
    "yJm25AkFTNtyJm25AkFTNtyJm25AkFTNtyJm25AkFTNtyJm25AkFTNtyJm25AkFTNtyJm25AkFTNtyJm25AkFTNtyJm25AkFTNty"
    "JmW5AkFTNtyJm25Ak9l5g+5XY/rfiU8cmbbk9j5hQ/ZbY4JD234lKdTwth5Vz69zG1/V/Eh5Cevc+vcxtf1fxIeQnJn5ep6T2X/W"
    "naPem407R703EOmeQAEJAAAAAAyYMgDKGDKAQ/vrTktOM/vrTktIqI+u7nHhnV8gvah6Sebdzjwzq+QXtQ9JLY+HB6j3vIOWvDO2"
    "+Xf2mlhyOWVb6s7b7H4d/j+M0MVtuTb9OVv0zkaZp03Ntychjm25M6tG5huaamObbk2tVLcmdWj67mN1bX9X/p9YfKcxlRU2uCQ9"
    "r/0+rOfP3LwPn+engzT8qnYp9AfP89FhyZpxT4VOxSMfI+Gcanm5ypbk1Pc23J0xWuO847zkvc23Joe5tuS8Uri6hx3nJe5tuTQ9"
    "zbcmsVrjPNDjkPc23Jpc5tuTSKVx3GtTc5zbcmtXNtyXValJU2q5tuSVc23JIgwpczbchXNtyShAKmbbkTNtyBIKmbbkTNtyBIKm"
    "bbkTNtyBIKlbdgStuwBIKlbdgStuwBIKlbdgStuwBIKlbdgStuwBIKlbdgStuwBIKlbdgStuwBIKlbdgStuwBIKlbdgStuwBIKlb"
    "dgStuwBIKlbdgStuwBIKlbdgStuwBIKlbdgStuwBJr1dVumnHitDY9WMarld1fEde9yvcrl8YFP1nuXrh9BritQCErbqvavBy/Qp"
    "ytLWTU4LwccIyiqioqdaAdiey8wfcrsf1vxKeM6Lm6jEdNBfHwPZuYUP2W2OCx9t+JSnU8Jw8q59e5ja/q/iQ8hPXufXuY2v6v4k"
    "PITlz8vU9J7L/rTtHvTcado96biHTPIACEgAAAAAZMADJlDBlANb++tOS04z++tOS0VEfX9zjwzq+QXtQ9JPNe5v4Z1fIL2oelE4"
    "+Hn+o/I8f5aX+M7b5d/aaGKb+WpfVnbfZfDv8XxnHZLdg3/TlclinIYpxmS3YN7JbsGdi0clim5qnHYrbsG1qtuwUsXj6Lmzyxs/"
    "Je/6Q17t5CEiUid7+12wf2tf0J+Z8IituwVFLsGVwlqdvuf2u2D+3r+hPzOq5xcvbNylsbNHQZqNcj0d7JEop83Ft2DCq27AmEid"
    "sOU1OUtytuwanK27BpIrWt6nHepterbsGh8t2C8itaXqcd6m98t2DQ+W7BpFK0PU0uNz0bdg1ORt2DSK1pca1Nrkbdg1qjbsF1Wt"
    "SVNio27BKo27BZCTClwbdgxBt2AJBUrbsCVt2AJBUrbsCVt2AJBUrbsCVt2AJBUjqCR1AJBUjqCR1AJBUjqCR1AJBUjqCR1AJBUj"
    "qCR1AJBUjqCR1AJBUjqCR1AJBUjqCR1AJBUjqCR1AJBUjqCR1AJBUjqCR1AJBUjqCR1AOLtboNRtTinK21rkRqqnA4pCYAAAAAOR"
    "sjuKt857fzB9yux/W/Ep4hsbVdqLBPEe38wkVOa2xovyvxKU6nhbHyrn17mNr+r+JDyE9e59e5ja/q/iQ8hOXPy9P0nsv+tO0e9N"
    "xp2j3puIdM8gAISAAAAAAQADJkwEA1v7605KHFf35pyEFRH2Pc3X+M63kF7UPSjzPubeGtbyC9qHpZbHw8/1P5HjfLa/xrbvLv7V"
    "OOxTfy413q1t3D4d/apxmNdQ319nI5LHG5jjjNR1Da1HUK2LSuW1xta44rZqGxs1DOxbbko4pHGhJivZUI0nbdMSrjX7KhhZiNG1"
    "Oca3OMLNQ1umoWkRth7jQ9xbkdQ0uR1C8itrW9TS9TY5HUNLmuoXkVrW5TU5TY5rqGtzXUNIq1KpCmxWOoSrHULIa1MFyOoYkdQl"
    "CTBSsdQSOoBIKkdQSOoBIKkdQSOoBIKkdQSOoBIAAAAAAAAAAAAAAAAAAAAAAAAMo1VWCIqqbW7LqOSKoifSRcpPKLZGkHKTY+HF"
    "/H6DPQ/l4K9zH5RzjiA3u2XUROEF+g0ua5qwcioWmUvhMsrVrsn01ROvxHBOyONr6CqszE+lCUxxgAQkAN+hoK5Uc5IJ2gbdmYrW"
    "RXrU9r5g+5XY/rfiU8aPZeYPuV2P634lKdTwnHyrn17mNr+r+JDyE9e59e5ja/q/iQ8hOXPy9T0nsv8ArTtHvTca9VivhDxE7vUu"
    "yQ6P23A07vUuyN3qXZCdtwNO71Lsjd6l2Qbbgad3qXZG71Lsg23A07vUuyN3qXZBtvBoTT1Lsjd6l2SNG6rU7603ocdum+ZFVUWB"
    "vQUj7Dua+GtbyC9qHph5l3NPDWt5Be1D00vj4ef6n8jxbl5f43t3l39qnEa45HL6/wAc2/y7+1ThtU6dfZxuS1xta44rXGxritid"
    "uU15sa84rXFo4pYnblI8qc4qPKnI0nbkT/GYV5onMK8aNtyvNbnmtXkK4nRtTnGtziXONbnFpFdsucanODlNblLyIHKa1UyqkKWV"
    "YVSVUypJIwACUMAAAAAAAAAACp3VE7qkgCp3VE7qkgCp3VE7qkgCp3VE7qkgCp3VE7qkgCp3VE7qkgCp3VE7qkgCp3VE7qkgCp3V"
    "ORoaT3pM9YJSBjZdCaD39XiQ5hjn1NfaM8s/1GEajUgiGQDBkAAAcXa9qZo+xREc6lC9s1l0dFXN9svBDp1VXKqqsVU16eG/vV8M"
    "d/dtXadRViionxQMdI1bsGoHQ2Z1F3ixdBV+gmRtDIAMgxYtRIm3pGrdg1ADb0jVuwfbczufXqbpaPJ+36LejIsE1W9bYqqxVPH1"
    "nwgIs35JdPb+emrp6/NPadXRej9N6MVrmrFFSZDyQ5XJfL+0afJG1ckaz3P0NVEXSReMjkVF9HWcU5OpNXT1fR3fT/6AjU1JIcIx"
    "I3/yTPTq3G4Gnf8AyRv/AJJOjcbgad/8kb/5I0bjcDTv/kjf/JGjcbgad/8AJG/+SNG43HI2PY9fbdbdbNpq98IwTxHB3/yT0LmY"
    "zQ9R2amkjd65V3iovGMeEfMZdXO4Y7Vyz1Ps+O27k/atgc1u1aSsmSKL1opxj0fnDp6GpyTtC7QjYNYqtV3id4jzcr0ep3JumGXK"
    "PsO5p4b1vIL2oemHmXcz8N63kF7UPTVOrHw4fU/keJ8v6jk5c29I/Dv7VOE3VdU5POFf47t/+Q/tU4CKdM8OJyU1XVLTVdU4yOKR"
    "xGhyk1XVLTWdU4qOKRxGk7cpNZ1TO+dU4qOMzkaTtyd86phdZ1TjzmFeNG3IXWdUhdV1TSriVcTpG21dV1SF1XVNauJVxOkLXVdU"
    "hdR1SFUlVLCl1HVJXUdUlVMKpKGV1HVMbx1SQShU7qmF1HVMGAKndUTuqSAKndUTuqSAKndUTuqSAKndUTuqSAKmbbkTNtySAKmb"
    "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"
    "A8vb0XHn2mxon2mxpyANjjz7TY0T7TY05AGx0fOB2suxs3jURJ06voU+fPo+dKOdsDJVgu8TsU+W3epdk6On7W2HhuBp3epdkbvU"
    "uyaL7bgad3qXZG71Lsg23A07vUuyN3qXZBtuBp3epdkbvUuyDZqd+abjSmk+ZFVUWBuFI+v7mXhvW8gvah6ceY9zLw3reQXtQ9OL"
    "4+Hnep/I8K5x+HuUP8h/ap1x2fOJW+rvKHsf6h/j+NTrpm25OyeHDUgqZtuRM23IEgqZtuRM23IEgqZtuRM23IEgqZtuRM23IEgq"
    "ZtuRM23IEgqZtuRM23IEgqZtuRM23IEgqZtuRM23IEgqZtuRM23IEgqZtuRM23IEgqZtuRM23IEgqZtuRM23IEgqZtuRM23IEgqZ"
    "tuRM23IEg7R2y6Ce840iG7JpQ9kzJTuRbhXVg7XomhZkdE0LMjuQ4V1QO16JoWZHRNCzI7kOFdUDteiaFmR0TQsyO5DhXVA7Xomh"
    "Zkl2y6MYNZx+kdyHCusB2vRNHxsyOiaFmR3InhXVA7XomhZkdE0LMjuRHCuqB2vRNCzI6JoWZHchwrqjn8lfCeY3dE0LMm3S0tPR"
    "jIkI9Zn1MuWNkadLHjlLW0Eo9FVYGYnLxrr54/LIMRERxpzx+XV8ufBec6o7XltY7rznVHb0prCOLq3ed0AA0ZgAAH1HMr+q+r/0"
    "+XO55vcq6HJu+37XunhCVKRMevjcunZGnRsmctfbg6H9qti/t63oT8x+1Wxf29b0J+Z53Y6nw7u9h8u+B0enzn2PUe1iaetFyw6k"
    "/M5vqtoWv9BF6Oc/SZ1cL+3PB1/qts9r8GF5Y2dPevwO1n8Hcx+WnnL/ACTPKJ2KfNHfcr7Vp7bszdPSRUVHR9kdR0Z9zfSbdPDK"
    "T7xth1cJPLQDf0Z9zfSOjPub6S/Grd7p/LQDf0Z9zfSOjPub6Rxp3un8tAN/Rn3N9I6M+5vpHGne6fy0A29HdGEzSujPub6Rxp3u"
    "n8tAN/Rn3N9I6K+5o4073T+X1Hcy8N63kF7UPTjyfmft2lyJyjqbRtTXOY7SViIzisYp+R9h+2/J39naPsp+ZpjPs4fUZTLPceZc"
    "4/D3KH+Q/tU647/lNmz7XyhtO0tYsNXUc9Irx4qcXomhZk3mccvCuqB2vRNCzJPRdFXexZw8axJ7kRwrrAdr0TQsyOiaFmR3IcK6"
    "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"
)

# A 2 s clip of the test camera (cameratest's clip, muxed by porch.Clip: stream copy, H.264 in MP4)
# for the porch clip card ("Someone at the bin", porch-feed D6).
BIN_CLIP_MP4_B64 = (
    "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"
)
KEYFRAME_CROP_JPEG_B64 = (
    "/9j/2wCEABcQERQRDhcUEhQaGBcbIjklIh8fIkYyNSk5UkhXVVFIUE5bZoNvW2F8Yk5QcptzfIeLkpSSWG2grJ+OqoOPko0B"
    "GBoaIh4iQyUlQ41eUF6NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2Njf/AABEIAEAA"
    "QAMBIgACEQEDEQH/xAGiAAABBQEBAQEBAQAAAAAAAAAAAQIDBAUGBwgJCgsQAAIBAwMCBAMFBQQEAAABfQECAwAEEQUSITFB"
    "BhNRYQcicRQygZGhCCNCscEVUtHwJDNicoIJChYXGBkaJSYnKCkqNDU2Nzg5OkNERUZHSElKU1RVVldYWVpjZGVmZ2hpanN0"
    "dXZ3eHl6g4SFhoeIiYqSk5SVlpeYmZqio6Slpqeoqaqys7S1tre4ubrCw8TFxsfIycrS09TV1tfY2drh4uPk5ebn6Onq8fLz"
    "9PX29/j5+gEAAwEBAQEBAQEBAQAAAAAAAAECAwQFBgcICQoLEQACAQIEBAMEBwUEBAABAncAAQIDEQQFITEGEkFRB2FxEyIy"
    "gQgUQpGhscEJIzNS8BVictEKFiQ04SXxFxgZGiYnKCkqNTY3ODk6Q0RFRkdISUpTVFVWV1hZWmNkZWZnaGlqc3R1dnd4eXqC"
    "g4SFhoeIiYqSk5SVlpeYmZqio6Slpqeoqaqys7S1tre4ubrCw8TFxsfIycrS09TV1tfY2dri4+Tl5ufo6ery8/T19vf4+fr/"
    "2gAMAwEAAhEDEQA/AOnooopiCiiigAooooAKKKKAMr+2f+mH/j//ANaj+2f+mH/j/wD9asuituVGfMzU/tn/AKYf+P8A/wBa"
    "g60B1hA/4H/9assnAJ9KiRN43PzmokrOyRrTinFyk7JGwNbB6Qg/8D/+tS/2z/0w/wDH/wD61Y7xgLleCOaeh3ICaIrWzQ5x"
    "XLzwehq/2z/0w/8AH/8A61H9s/8ATD/x/wD+tWXRV8qMeZhRWp/Y3/Tf/wAc/wDr0f2N/wBN/wDxz/69HMg5WZTDKketMicB"
    "dp4I9a2P7G/6b/8Ajn/16RtDVjzN/wCOf/XqJPW6NqbXK4TWhkyOoUgHJPpSxjagB61qDQ1XpNz/ALn/ANenf2N/03/8c/8A"
    "r0ovXmkE3Hk5IGXRWp/Y3/Tf/wAc/wDr0f2N/wBN/wDxz/69acyMeVmrRRRWJoFFFFABRRRQAUUUUAf/2Q=="
)

# Seed markers: what --reset and every rerun delete. Specific enough that nothing unseeded
# can match, and deliberately not scoped by household (an earlier run against another
# household must not leave invisible duplicates behind).
SEED_MARKERS = (
    ("cc_signals", "source_agent = 'seed'"),
    ("cc_mcp_tokens", "id LIKE 'mt_5eed%'"),
    ("cc_tool_rules", "scope_kind = 'schedule' AND scope_id LIKE 'sch_5eed%'"),
    ("cc_schedules", "id LIKE 'sch_5eed%'"),
    # The seeded suggestion card's "Never suggest this" records one of these when a test taps it.
    ("cc_proposal_suppressions", "source_key LIKE 'seed:%'"),
    ("notifications_inbox_attachments", "id LIKE '5eed0006-%'"),
    ("notifications_inbox_items", "id LIKE '5eed0004-%'"),
    ("cc_conversation_transcripts", "conversation_id LIKE 'seed-%'"),
    ("cc_user_memories", "source = 'seed'"),
    ("cc_routines", "id LIKE '5eed0003-%'"),
    ("cc_phone_contacts", "id LIKE '5eed0002-%'"),
    ("cc_boards", "id LIKE 'brd_5eed%'"),
    ("cc_skills", "id LIKE 'sk_5eed%'"),
    ("cc_house_rules", "id LIKE 'hr_5eed%'"),
    ("cc_porch_events", "device_id LIKE '5eed0001-%'"),
    ("cc_porch_cameras", "device_id LIKE '5eed0001-%'"),
    ("cc_devices", "id LIKE '5eed0001-%'"),  # their readings go with them (ON DELETE CASCADE)
    ("cc_rooms", "id LIKE '5eed0000-%'"),
)


def log(msg: str, indent: int = 0) -> None:
    print(f"{'  ' * indent}{msg}", flush=True)


class SeedError(Exception):
    pass


# ── HTTP (stdlib only) ────────────────────────────────────────────────────────
def request(method: str, url: str, body: dict | None = None, headers: dict | None = None,
            timeout: float = 20) -> tuple[int, object]:
    data = json.dumps(body).encode() if body is not None else None
    hdrs = {"Content-Type": "application/json", **(headers or {})}
    req = urllib.request.Request(url, data=data, headers=hdrs, method=method)
    try:
        with urllib.request.urlopen(req, timeout=timeout) as resp:
            raw = resp.read().decode() or "{}"
            return resp.status, json.loads(raw)
    except urllib.error.HTTPError as e:
        raw = e.read().decode() or "{}"
        try:
            return e.code, json.loads(raw)
        except json.JSONDecodeError:
            return e.code, {"detail": raw[:200]}
    except (urllib.error.URLError, OSError, ValueError) as e:
        return 0, {"detail": str(e)}


def detail(body: object) -> str:
    if isinstance(body, dict) and "detail" in body:
        return str(body["detail"])
    return json.dumps(body)[:200]


def wait_for(url: str, name: str, timeout_s: int = 60) -> None:
    deadline = time.monotonic() + timeout_s
    while True:
        status, _ = request("GET", url, timeout=5)
        if status == 200:
            log(f"ok  {name} healthy", 1)
            return
        if time.monotonic() >= deadline:
            raise SeedError(f"{name} not healthy at {url} after {timeout_s}s; is jarvisd running?")
        time.sleep(1)


def bearer(token: str) -> dict:
    return {"Authorization": f"Bearer {token}"}


def login(auth_url: str, email: str, password: str) -> tuple[int, dict]:
    status, body = request("POST", f"{auth_url}/auth/login", {"email": email, "password": password})
    return status, body if isinstance(body, dict) else {}


# ── Layer 1: identity (real APIs, real password hashes) ───────────────────────
def read_setup_token(home: str, flag: str) -> str:
    if flag:
        return flag
    if os.environ.get("JARVIS_SETUP_TOKEN"):
        return os.environ["JARVIS_SETUP_TOKEN"]
    path = os.path.join(home, "setup-token")
    # The file is jarvisd's readiness signal for setup (internal/modules/auth/setuptoken.go):
    # /health can answer before the auth module has written it, so give it a moment.
    deadline = time.monotonic() + 15
    while not os.path.exists(path) and time.monotonic() < deadline:
        time.sleep(0.2)
    try:
        with open(path, encoding="utf-8") as f:
            return f.read().strip()
    except FileNotFoundError:
        raise SeedError(f"jarvisd needs first-run setup but {path} does not exist.\n"
                        "   Is --home the running server's home? `jarvisd setup-link` prints the "
                        "token; pass it with --setup-token.") from None
    except PermissionError:
        raise SeedError(f"cannot read {path}: run as the jarvisd account "
                        "(sudo -u jarvisd ...) or pass --setup-token.") from None


def seed_identity(auth_url: str, home: str, password: str, setup_token: str, people: list) -> dict:
    """Create the superuser, name the household, and add the other members.

    Idempotent: once setup is done /auth/setup-status says so and everything falls through to
    logins and membership checks.
    """
    log("-- identity --")
    email, username, display, _, _ = PEOPLE[0]

    status, body = request("GET", f"{auth_url}/auth/setup-status")
    if status != 200:
        raise SeedError(f"/auth/setup-status failed: {status} {detail(body)}")
    if body.get("needs_setup"):
        tok = read_setup_token(home, setup_token)
        status, body = request("POST", f"{auth_url}/auth/setup",
                               {"email": email, "username": username, "password": password},
                               {"X-Jarvis-Setup-Token": tok})
        if status not in (200, 201):
            raise SeedError(f"/auth/setup failed: {status} {detail(body)}")
        log(f"created superuser {email}", 1)
    else:
        log("setup already done; reusing the accounts", 1)

    status, body = login(auth_url, email, password)
    if status != 200:
        raise SeedError(f"cannot log in as {email}: {status} {detail(body)}\n"
                        "   If this server was set up by hand or with another password, seed a "
                        "fresh database or pass --password.")
    token = body["access_token"]
    log(f"logged in as {display}", 1)

    # Household: setup made "My Home"; reuse the one Jordan administers and give it the demo
    # name. Never create a second one on a rerun, or the content would be split across two.
    status, households = request("GET", f"{auth_url}/households", headers=bearer(token))
    if status != 200 or not isinstance(households, list):
        raise SeedError(f"GET /households failed: {status} {detail(households)}")
    admin_of = [h for h in households if h.get("role") == "admin"]
    named = [h for h in admin_of if h.get("name") == HOUSEHOLD_NAME]
    pick = (named or admin_of or [None])[0]
    if pick is None:
        status, body = request("POST", f"{auth_url}/households", {"name": HOUSEHOLD_NAME}, bearer(token))
        if status not in (200, 201):
            raise SeedError(f"could not create the household: {status} {detail(body)}")
        household_id = body["id"]
        log(f"created household {household_id}", 1)
    else:
        household_id = pick["id"]
        if pick.get("name") != HOUSEHOLD_NAME:
            status, body = request("PATCH", f"{auth_url}/households/{household_id}",
                                   {"name": HOUSEHOLD_NAME}, bearer(token))
            if status != 200:
                raise SeedError(f"could not rename the household: {status} {detail(body)}")
            log(f"renamed household {household_id} to {HOUSEHOLD_NAME!r}", 1)
        else:
            log(f"reusing household {household_id}", 1)

    members = list_members(auth_url, household_id, token)
    for email_i, username_i, display_i, role, _ in people[1:]:
        if email_i not in members:
            add_member(auth_url, household_id, token, email_i, username_i, display_i, password)
            members = list_members(auth_url, household_id, token)
            if email_i not in members:
                raise SeedError(f"{display_i} is still not a member of {household_id}")
        else:
            log(f"{display_i} already a member", 1)
        uid, current = members[email_i]
        if current != role or role == "guest":
            # Invites can't grant admin, so promote afterwards (the household admin may). A
            # guest's end date moves forward on every run, so the demo guest never lapses.
            change = {"role": role}
            if role == "guest":
                end = datetime.now(timezone.utc) + timedelta(days=GUEST_DAYS)
                change.update(expires_at=end.strftime("%Y-%m-%dT%H:%M:%SZ"), scopes=GUEST_SCOPES)
            status, body = request("PATCH", f"{auth_url}/households/{household_id}/members/{uid}",
                                   change, bearer(token))
            if status != 200:
                raise SeedError(f"could not make {display_i} {role}: {status} {detail(body)}")
            log(f"{display_i}: {current} -> {role}", 1)

    # Everyone goes by their display name ("Jordan", not the username "jordan"): the prompts
    # name the speaker with it, and "who am I" answers with it.
    status, body = request("GET", f"{auth_url}/households/{household_id}/members", headers=bearer(token))
    if status != 200 or not isinstance(body, list):
        raise SeedError(f"GET members failed: {status} {detail(body)}")
    shown = {m["email"]: (int(m["user_id"]), m.get("display_name")) for m in body}
    for email_i, _, display_i, _, _ in people:
        uid, current = shown[email_i]
        if current != display_i:
            status, body = request("PATCH", f"{auth_url}/households/{household_id}/members/{uid}",
                                   {"display_name": display_i}, bearer(token))
            if status != 200:
                raise SeedError(f"could not name {email_i} {display_i}: {status} {detail(body)}")
            log(f"{email_i} goes by {display_i}", 1)

    members = list_members(auth_url, household_id, token)
    user_ids = {e: uid for e, (uid, _) in members.items()}
    return {"household_id": household_id, "token": token, "user_ids": user_ids}


def list_members(auth_url: str, household_id: str, token: str) -> dict[str, tuple[int, str]]:
    status, body = request("GET", f"{auth_url}/households/{household_id}/members", headers=bearer(token))
    if status != 200 or not isinstance(body, list):
        raise SeedError(f"GET members failed: {status} {detail(body)}")
    return {m["email"]: (int(m["user_id"]), m["role"]) for m in body}


def add_member(auth_url: str, household_id: str, token: str, email: str, username: str,
               display: str, password: str) -> None:
    status, body = request("POST", f"{auth_url}/households/{household_id}/invites",
                           {"default_role": "member", "max_uses": 1, "expires_in_days": 1}, bearer(token))
    if status not in (200, 201):
        raise SeedError(f"could not create an invite for {display}: {status} {detail(body)}")
    code = body["code"]
    payload = {"email": email, "username": username, "password": password, "invite_code": code}
    for attempt in range(2):
        status, body = request("POST", f"{auth_url}/auth/register", payload)
        if status != 429:
            break
        log(f"rate limited creating {display}; retrying once", 1)
        time.sleep(5)
    if status in (200, 201):
        log(f"created {display} ({email})", 1)
        return
    if status == 400 and "already registered" in detail(body):
        # The account exists but isn't in this household: join with the invite as that user.
        s, b = login(auth_url, email, password)
        if s != 200:
            raise SeedError(f"{email} exists but cannot log in: {s} {detail(b)}")
        s, b = request("POST", f"{auth_url}/households/join", {"invite_code": code}, bearer(b["access_token"]))
        if s not in (200, 201):
            raise SeedError(f"{display} could not join the household: {s} {detail(b)}")
        log(f"{display} existed; joined the household", 1)
        return
    raise SeedError(f"could not create {display}: {status} {detail(body)}")


# ── Layer 2: topology (nodes via the app's provisioning flow) ─────────────────
def load_state(home: str) -> dict:
    try:
        with open(os.path.join(home, STATE_FILE), encoding="utf-8") as f:
            data = json.load(f)
        return data if isinstance(data, dict) else {}
    except (FileNotFoundError, json.JSONDecodeError):
        return {}


def save_state(home: str, state: dict) -> None:
    path = os.path.join(home, STATE_FILE)
    tmp = path + ".tmp"
    fd = os.open(tmp, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
    with os.fdopen(fd, "w", encoding="utf-8") as f:
        json.dump(state, f, indent=2, sort_keys=True)
        f.write("\n")
    os.replace(tmp, path)


def node_authenticates(cc_url: str, node_id: str, key: str) -> bool:
    # /api/v0/node/devices is node-authenticated: 200 only with a valid key. /health is open,
    # so it would not prove anything.
    status, _ = request("GET", f"{cc_url}/api/v0/node/devices", headers={"X-API-Key": f"{node_id}:{key}"})
    return status == 200


def forget_node(db_path: str, node_id: str) -> None:
    """Delete a seeded node's rows so it can be provisioned again with a fresh key.

    Only reached for the fixed seed node ids whose key the seeder has lost. The app's DELETE
    route would also publish a factory-reset to a real node using that id, so it is avoided.
    """
    with closing(open_db(db_path)) as cx:
        cx.execute("BEGIN IMMEDIATE")
        cx.execute("DELETE FROM cc_nodes WHERE node_id = ?", (node_id,))
        cx.execute("DELETE FROM auth_node_registrations WHERE node_id = ?", (node_id,))
        cx.execute("COMMIT")


def seed_nodes(cc_url: str, token: str, household_id: str, node_id: str, home: str,
               db_path: str) -> dict[str, str]:
    log("-- nodes --")
    state = load_state(home)
    saved = state.get("nodes", {})
    keys: dict[str, str] = {}
    for nid, room, name in (
        (node_id, "kitchen", "dev-kitchen"),
        (LIVING_NODE_ID, "living_room", "dev-living-room"),
    ):
        status, _ = request("GET", f"{cc_url}/api/v0/admin/nodes/{nid}", headers=bearer(token))
        if status == 200:
            key = saved.get(nid, "")
            if key and node_authenticates(cc_url, nid, key):
                keys[nid] = key
                log(f"reusing {name} ({room})", 1)
                continue
            log(f"{name} exists but its key is unknown here; re-creating it with a new key", 1)
            forget_node(db_path, nid)
        elif status not in (404,):
            # 403: the node exists in another household. Don't touch it.
            raise SeedError(f"GET node {nid}: {status}")

        status, body = request("POST", f"{cc_url}/api/v0/provisioning/token",
                               {"household_id": household_id, "node_id": nid, "room": room, "name": name},
                               bearer(token))
        if status not in (200, 201):
            raise SeedError(f"provisioning token for {name}: {status} {detail(body)}")
        status, body = request("POST", f"{cc_url}/api/v0/nodes/register",
                               {"node_id": nid, "provisioning_token": body["token"], "room": room})
        if status not in (200, 201):
            raise SeedError(f"registering {name}: {status} {detail(body)}")
        keys[nid] = body["node_key"]
        saved[nid] = body["node_key"]
        state["nodes"] = saved
        save_state(home, state)
        log(f"registered {name} ({room})", 1)
    return keys


def pin_node_keys(cc_url: str, keys: dict[str, str]) -> None:
    """The node key (SETUP-PARITY Q1 b): each demo node registers an X25519 public key, as a running
    agent does, so its card shows a four-word fingerprint. A fixed key per node id: a rerun offers
    the same key (200), and a node re-created with a new id pins it afresh."""
    for nid, key in keys.items():
        pub = base64.b64encode(hashlib.sha256(f"seed-node-key:{nid}".encode()).digest()).decode()
        status, body = request("PUT", f"{cc_url}/api/v0/node/public-key", {"public_key": pub},
                               {"X-API-Key": f"{nid}:{key}"})
        if status != 200:
            raise SeedError(f"node key for {nid}: {status} {detail(body)}")
        log(f"{nid} key pinned ({body.get('fingerprint')})", 1)


def quiet_living_node(db_path: str) -> None:
    """Help me fix it (SIMPLE-SETUP.md N8): the living-room speaker went quiet three hours ago, so
    the Nodes page shows its "is offline since … · Help me fix it" line. Runs after verify, whose
    node key check stamps last_seen; an update, so a rerun redoes it."""
    cx = open_db(db_path)
    try:
        cx.execute("UPDATE cc_nodes SET last_seen = ? WHERE node_id = ?",
                   (ts(datetime.now(timezone.utc) - timedelta(hours=3)), LIVING_NODE_ID))
    finally:
        cx.close()
    log("living-room node set offline (3 h ago)", 1)


# ── Layer 3: content (direct SQLite, one transaction) ─────────────────────────
def open_db(path: str) -> sqlite3.Connection:
    if not os.path.exists(path):
        raise SeedError(f"{path} does not exist; is --home the running jarvisd's home?")
    cx = sqlite3.connect(path, timeout=30, isolation_level=None)
    cx.execute("PRAGMA busy_timeout = 30000")
    cx.execute("PRAGMA foreign_keys = ON")
    return cx


def ts(t: datetime) -> str:
    """jarvisd's cc timestamp format (dbTime): UTC, milliseconds, Z."""
    return t.astimezone(timezone.utc).strftime("%Y-%m-%dT%H:%M:%S.") + f"{t.microsecond // 1000:03d}Z"


def contact_norm(name: str) -> str:
    """phone.NormalizeName: lowercase, strip [^a-z0-9 ], trim."""
    return re.sub(r"[^a-z0-9 ]", "", name.lower()).strip()


def slugify(name: str) -> str:
    """cc routines slugify: lowercase, runs of non-alphanumerics -> '_'."""
    return re.sub(r"[^a-z0-9]+", "_", name.strip().lower()).strip("_") or "routine"


def routine_steps(steps: list[dict]) -> list[dict]:
    """Legacy {command, args: {k: v}} -> jarvisd's stored [{command, args: [{key, value}], label}].

    Values are strings; lists/objects are JSON-encoded, as the routine editor stores them.
    """
    out = []
    for s in steps:
        args = [{"key": k, "value": v if isinstance(v, str) else json.dumps(v)}
                for k, v in s.get("args", {}).items()]
        out.append({"command": s["command"], "args": args, "label": s.get("label", "")})
    return out


def delete_seeded(cx: sqlite3.Connection) -> dict[str, int]:
    removed = {}
    for tbl, where in SEED_MARKERS:
        removed[tbl] = cx.execute(f"DELETE FROM {tbl} WHERE {where}").rowcount
    return removed


def reset_content(db_path: str) -> None:
    log("-- reset --")
    with closing(open_db(db_path)) as cx:
        cx.execute("BEGIN IMMEDIATE")
        removed = delete_seeded(cx)
        cx.execute("COMMIT")
    for tbl, n in removed.items():
        log(f"{tbl}: -{n}", 1)


def seed_content(db_path: str, household_id: str, node_id: str, user_ids: dict[str, int],
                 rng: random.Random, rich: bool) -> dict[str, int]:
    log("-- content --")
    now = datetime.now(timezone.utc)
    stamp = ts(now)
    primary = user_ids[PRIMARY_EMAIL]
    partner = user_ids.get(PARTNER_EMAIL, primary)
    counts: dict[str, int] = {}

    def insert(cx: sqlite3.Connection, sql: str, args: tuple) -> int:
        return cx.execute(sql, args).rowcount

    cx = open_db(db_path)
    mode = cx.execute("PRAGMA journal_mode").fetchone()[0]
    if mode.lower() != "wal":
        log(f"warning: journal_mode is {mode}, not wal; writes may block jarvisd briefly", 1)
    try:
        cx.execute("BEGIN IMMEDIATE")
        delete_seeded(cx)  # replace: reruns stay exact and timestamps move with "now"

        # Rooms -------------------------------------------------------------
        room_ids: dict[str, str] = {}
        n = 0
        for i, (name, legacy_norm, icon) in enumerate(ROOMS):
            rid = f"5eed0000-0000-4000-8000-{i:012d}"
            norm = name.strip().lower()
            n += insert(cx, """INSERT INTO cc_rooms (id, household_id, name, normalized_name, icon,
                created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?) ON CONFLICT DO NOTHING""",
                        (rid, household_id, name, norm, icon, stamp, stamp))
            # A room the household already had under that name keeps its id.
            row = cx.execute("SELECT id FROM cc_rooms WHERE household_id = ? AND normalized_name = ?",
                             (household_id, norm)).fetchone()
            room_ids[legacy_norm] = row[0]
        counts["rooms"] = n

        # Devices -----------------------------------------------------------
        devices = [
            ("light.kitchen_ceiling", "Kitchen Ceiling", "light", "kitchen", "lifx"),
            ("light.kitchen_under_cabinet", "Under Cabinet", "light", "kitchen", "lifx"),
            ("kettle.smart_kettle", "Smart Kettle", "kettle", "kitchen", "govee"),
            ("light.living_room_lamp", "Living Room Lamp", "light", "living_room", "lifx"),
            ("climate.thermostat", "Thermostat", "climate", "living_room", "nest"),
            ("camera.front_door", "Front Door", "camera", "living_room", "nest"),
            ("lock.front_door", "Front Door Lock", "lock", "living_room", "schlage"),
            ("light.bedroom_lamp", "Bedroom Lamp", "light", "bedroom", "lifx"),
            ("switch.office_fan", "Office Fan", "switch", "office", "kasa"),
        ]
        n = 0
        for i, (eid, name, domain, room, proto) in enumerate(devices):
            n += insert(cx, """INSERT INTO cc_devices (id, household_id, room_id, entity_id, name, domain,
                protocol, source, is_controllable, is_active, created_at, updated_at)
                VALUES (?, ?, ?, ?, ?, ?, ?, 'seed', 1, 1, ?, ?) ON CONFLICT DO NOTHING""",
                        (f"5eed0001-0000-4000-8000-{i:012d}", household_id, room_ids.get(room), eid, name,
                         domain, proto, stamp, stamp))
        counts["devices"] = n

        # Phonebook ---------------------------------------------------------
        # 555-01xx is the reserved fictional range, so a stray auto-dial can't reach anyone.
        contacts = [
            ("Cedar Street Pharmacy", "+15550100", "pharmacy", "24 Cedar St"),
            ("Dr. Nkemelu Family Practice", "+15550101", "doctor", "8 Field Rd"),
            ("Brightpaw Veterinary", "+15550102", "vet", "150 Mill Ave"),
            ("Nonna's Pizza", "+15550103", "restaurant", "31 Market St"),
            ("Riverside Dental", "+15550104", "dentist", "9 Riverside Dr"),
            ("Meadow Lane School", "+15550105", "school", "2 Meadow Ln"),
            ("Ace Plumbing", "+15550106", "trade", None),
            ("Kwik Auto Service", "+15550107", "trade", "77 Depot St"),
        ]
        n = 0
        for i, (name, number, kind, addr) in enumerate(contacts):
            n += insert(cx, """INSERT INTO cc_phone_contacts (id, household_id, name, normalized_name, number,
                address, source, notes, do_not_call, created_at, updated_at)
                VALUES (?, ?, ?, ?, ?, ?, 'manual', ?, 0, ?, ?) ON CONFLICT DO NOTHING""",
                        (f"5eed0002-0000-4000-8000-{i:012d}", household_id, name, contact_norm(name), number,
                         addr, kind, stamp, stamp))
        counts["phone_contacts"] = n

        # Routines ----------------------------------------------------------
        # Slugged the way jarvisd slugs names, so the lazily seeded node defaults ("Good
        # Morning", "Good Night") yield to these instead of appearing twice.
        routines = [
            ("Good Morning", ["good morning", "start the day"],
             [{"command": "get_weather", "args": {}},
              {"command": "get_calendar_events", "args": {"resolved_datetimes": ["today"]}}],
             "Give a warm short briefing."),
            ("Good Night", ["good night", "bedtime"],
             [{"command": "control_device", "args": {"entity_id": "light.kitchen_ceiling",
                                                     "action": "turn_off"}}],
             "Confirm briefly and wish them a good night."),
            ("Leaving Home", ["i'm heading out", "leaving now"],
             [{"command": "control_device", "args": {"entity_id": "lock.front_door",
                                                     "action": "lock"}}],
             "Confirm what was secured in one line."),
        ]
        n = 0
        for i, (name, phrases, steps, instr) in enumerate(routines):
            n += insert(cx, """INSERT INTO cc_routines (id, household_id, slug, name, trigger_phrases, steps,
                response_instruction, response_length, enabled, created_at, updated_at)
                VALUES (?, ?, ?, ?, ?, ?, ?, 'short', 1, ?, ?) ON CONFLICT DO NOTHING""",
                        (f"5eed0003-0000-4000-8000-{i:012d}", household_id, slugify(name), name,
                         json.dumps(phrases), json.dumps(routine_steps(steps)), instr, stamp, stamp))
        counts["routines"] = n

        if rich:
            counts.update(seed_rich(cx, household_id, node_id, primary, partner, rng, now))
            # House rules (N15): as Jarvis would have read them on save (house_rules.go).
            kai = user_ids.get("kai@jarvisautomation.io")
            thermostat = '{"tools":["control_device"],"actions":["set_temperature","set_mode"]}'
            door = '{"tools":["control_device"],"actions":["unlock"],"device":"front door"}'
            rules = [
                ("hr_5eed0001", "Never unlock the front door.", None, door, "can't unlock the front door"),
                ("hr_5eed0002", "No music after 9 pm on school nights.", None, None,
                 "It's about a time of day. Jarvis can't check this one before acting, so it's guidance only."),
            ]
            if kai:
                rules.insert(1, ("hr_5eed0003", "Kai can't change the thermostat.", kai, thermostat,
                                 "can't change the thermostat's temperature or mode"))
            for i, (rid, text, person, limit, reading) in enumerate(rules):
                insert(cx, """INSERT INTO cc_house_rules (id, household_id, text, person_id, limit_json, reading,
                    created_by, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT DO NOTHING""",
                       (rid, household_id, text, person, limit, reading, primary, ts(now - timedelta(days=30 - i))))
            counts["house_rules"] = len(rules)
            counts.update(seed_charts(cx, household_id, room_ids, primary, rng, now))
        cx.execute("COMMIT")
    except BaseException:
        if cx.in_transaction:
            cx.execute("ROLLBACK")
        raise
    finally:
        cx.close()

    if not rich:
        log("minimal profile: no memories, transcripts, signals or inbox items", 1)
    for k, v in counts.items():
        log(f"{k}: {v}", 2)
    return counts


def seed_charts(cx: sqlite3.Connection, household_id: str, room_ids: dict[str, str], primary: int,
                rng: random.Random, now: datetime) -> dict[str, int]:
    """Sensors with 30 days of 5-minute readings (and 60 days of hourly ones before) and a household "Climate" board that charts them
    (docs/CHART-TILES.md). Seeded devices have no node behind them, so the recorder's own samples
    after this are gaps: each line ends at seed time."""
    stamp = ts(now)
    sensors = [  # (index, entity, name, room, unit)
        (100, "sensor.bedroom_temperature", "Bedroom Temperature", "bedroom", "°F"),
        (101, "sensor.outside_temperature", "Outside Temperature", None, "°F"),
        (102, "sensor.living_room_humidity", "Living Room Humidity", "living_room", "%"),
    ]
    dev = {}
    for i, eid, name, room, _ in sensors:
        dev[eid] = f"5eed0001-0000-4000-8000-{i:012d}"
        cx.execute("""INSERT INTO cc_devices (id, household_id, room_id, entity_id, name, domain, protocol,
            source, is_controllable, is_active, created_at, updated_at)
            VALUES (?, ?, ?, ?, ?, 'sensor', 'zigbee', 'seed', 0, 1, ?, ?) ON CONFLICT DO NOTHING""",
                   (dev[eid], household_id, room_ids.get(room) if room else None, eid, name, stamp, stamp))
    thermostat = "5eed0001-0000-4000-8000-000000000004"  # climate.thermostat in seed_content

    # Each series: a daily curve (coldest ~5 AM, warmest ~3 PM), a slow drift over the month and noise.
    def day(t: datetime) -> float:  # -1 at 5 AM, +1 at 5 PM
        h = t.hour + t.minute / 60
        return -math.cos((h - 5) / 24 * 2 * math.pi)

    series = [  # (device, field, unit, value at time t, days ago)
        (dev["sensor.bedroom_temperature"], "state", "°F", lambda t, d: 66 + 2.6 * day(t) - 0.04 * d),
        (dev["sensor.outside_temperature"], "state", "°F", lambda t, d: 38 + 9 * day(t) + 6 * math.sin(d / 4.5)),
        (thermostat, "current_temperature", "°F", lambda t, d: 68 + 0.8 * day(t)),
        (dev["sensor.living_room_humidity"], "state", "%", lambda t, d: 44 - 5 * day(t) + 3 * math.sin(d / 3)),
    ]
    step = 5 * 60
    end = int(now.timestamp()) // step * step
    outage = range(end - 4 * 86400, end - 4 * 86400 + 3 * 3600)  # the outside sensor's battery died for 3 h
    rows, hourly = [], []
    for device, field, unit, f in series:
        # Before the 5-minute readings: 60 more days as hourly roll-ups, as a month-old install has.
        for hour in range(end // 3600 * 3600 - 90 * 86400, end - 30 * 86400, 3600):
            t = datetime.fromtimestamp(hour + 1800, timezone.utc).astimezone()
            avg = round(f(t, (end - hour) / 86400), 1)
            hourly.append((device, field, hour * 1000, avg, round(avg - rng.uniform(0.2, 0.6), 1),
                           round(avg + rng.uniform(0.2, 0.6), 1)))
        for at in range(end - 30 * 86400, end + 1, step):
            t = datetime.fromtimestamp(at, timezone.utc).astimezone()  # the dev box's local day
            value = None if device == dev["sensor.outside_temperature"] and at in outage \
                else round(f(t, (end - at) / 86400) + rng.uniform(-0.25, 0.25), 1)
            rows.append((device, field, at * 1000, value))
        cx.execute("""INSERT INTO cc_recorded_sensors (device_id, field, unit, last_charted_at)
            VALUES (?, ?, ?, ?) ON CONFLICT DO NOTHING""", (device, field, unit, stamp))
    cx.executemany("INSERT OR REPLACE INTO cc_readings (device_id, field, at, value) VALUES (?, ?, ?, ?)", rows)
    cx.executemany("""INSERT OR REPLACE INTO cc_readings_hourly (device_id, field, hour, avg, min, max)
        VALUES (?, ?, ?, ?, ?, ?)""", hourly)

    tiles = [
        {"type": "heading", "size": "full", "text": "Temperatures"},
        {"type": "chart", "size": "large", "title": "Indoors and out", "chart": "line", "range": "24h",
         "series": [{"device": dev["sensor.bedroom_temperature"], "field": "state"},
                    {"device": dev["sensor.outside_temperature"], "field": "state"},
                    {"device": thermostat, "field": "current_temperature"}]},
        {"type": "chart", "size": "wide", "chart": "line", "range": "7d",
         "series": [{"device": dev["sensor.outside_temperature"], "field": "state"}]},
        {"type": "device", "size": "small", "ref": thermostat},
        {"type": "chart", "size": "wide", "chart": "line", "range": "30d",
         "series": [{"device": dev["sensor.living_room_humidity"], "field": "state"}]},
    ]
    n = cx.execute("""INSERT INTO cc_boards (id, household_id, owner_user_id, kind, name, visibility, tiles,
        created_at, updated_at) VALUES ('brd_5eed000000000001', ?, ?, 'custom', 'Climate', 'household', ?, ?, ?)
        ON CONFLICT DO NOTHING""", (household_id, primary, json.dumps(tiles), stamp, stamp)).rowcount
    return {"sensors": len(sensors), "readings": len(rows), "hourly_readings": len(hourly), "boards": n}


def seed_rich(cx: sqlite3.Connection, household_id: str, node_id: str, primary: int, partner: int,
              rng: random.Random, now: datetime) -> dict[str, int]:
    counts: dict[str, int] = {}
    stamp = ts(now)

    # MCP access tokens (SKILLS-AND-MCP-SERVER.md M3) ------------------------
    # Only a hash is stored; these hash random tokens nobody holds, so they are for show.
    for tid, name, made, used, expires in (
        ("mt_5eed0001", "Claude Code on the laptop", 21, timedelta(hours=3), None),
        ("mt_5eed0002", "Cursor", 40, timedelta(days=9), now + timedelta(days=50)),
    ):
        cx.execute("""INSERT INTO cc_mcp_tokens (id, household_id, user_id, name, token_hash, created_at, expires_at,
            last_used_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)""",
                   (tid, household_id, primary, name, hashlib.sha256(os.urandom(32)).hexdigest(),
                    ts(now - timedelta(days=made)), ts(expires) if expires else None, ts(now - used)))
    counts["cc_mcp_tokens"] = 2

    # User memories ---------------------------------------------------------
    # embedding stays NULL: jarvisd's embedding sweep fills it once an embedder is configured.
    memories = [
        (primary, "pets", "Has two golden retrievers, Biscuit and Pepper"),
        (primary, "pets", "Biscuit takes anti-seizure medication twice a day"),
        (primary, "family", "Partner is Carl; they have a toddler named Rowan"),
        (primary, "preferences", "Prefers coffee black, no sugar"),
        (primary, "preferences", "Does not want jokes about work stress"),
        (primary, "home", "Lives in Brookfield"),
        (primary, "food", "Enjoys pizza on Friday nights"),
        (primary, "schedule", "Cuts the grass on Sunday evenings"),
        (partner, "pets", "Biscuit is the older of the two dogs"),
        (partner, "preferences", "Prefers tea in the morning"),
        (partner, "family", "Rowan naps around 1pm"),
        (partner, "schedule", "Works from home on Tuesdays and Thursdays"),
    ]
    for uid, cat, content in memories:
        when = ts(now - timedelta(days=rng.randint(1, 60)))
        cx.execute("""INSERT INTO cc_user_memories (user_id, household_id, category, content, source,
            is_active, is_pinned, created_at, updated_at) VALUES (?, ?, ?, ?, 'seed', 1, 0, ?, ?)""",
                   (uid, household_id, cat, content, when, when))
    counts["user_memories"] = len(memories)

    # Conversation transcripts ----------------------------------------------
    exchanges = [
        ("What's the weather today?", "It's 68 and sunny — nice day for it."),
        ("Turn on the kitchen lights", None),
        ("Biscuit took his medicine", None),
        ("What's on my calendar tomorrow?", "You've got a dentist appointment at 9."),
        ("Set a timer for 10 minutes", None),
        ("Who is Rowan?", "Rowan is your toddler."),
        ("Play something upbeat", None),
        ("Lock the front door", None),
        ("Is the front door locked?", "Yes, it's locked."),
        ("Add milk to the shopping list", None),
        ("How long does it take to get to the vet?", "About 12 minutes right now."),
        ("Good morning", "Morning! It's 64 out and you're clear until noon."),
        ("What did I ask you to remind me about?", "To call the pharmacy back."),
        ("Turn the thermostat down two degrees", None),
        ("Thanks", "Anytime."),
    ]
    n_tx = 0
    for day in range(14):
        for user_msg, assistant in rng.sample(exchanges, rng.randint(2, 5)):
            uid = rng.choice([primary, partner])
            created = now - timedelta(days=day, hours=rng.randint(0, 14))
            cx.execute("""INSERT INTO cc_conversation_transcripts (user_id, household_id, conversation_id,
                user_message, assistant_message, is_processed, processed_at, created_at)
                VALUES (?, ?, ?, ?, ?, 1, ?, ?)""",
                       (uid, household_id, f"seed-{day}-{n_tx}", user_msg, assistant, ts(created), ts(created)))
            n_tx += 1
    counts["conversation_transcripts"] = n_tx

    # Signals ---------------------------------------------------------------
    signals = [
        ("presence.seen", "jordan", "Jordan was heard in the kitchen"),
        ("presence.seen", "carl", "Carl was heard in the living room"),
        ("appt.upcoming", "dentist", "Dentist appointment tomorrow at 9:00 AM"),
    ]
    n = 0
    for i, (kind, subject, summary) in enumerate(signals):
        n += cx.execute("""INSERT INTO cc_signals (household_id, user_id, node_id, room, kind, subject,
            source_key, summary, source_agent, cacheable, is_active, observed_at, created_at, updated_at)
            VALUES (?, ?, ?, 'kitchen', ?, ?, ?, ?, 'seed', 0, 1, ?, ?, ?) ON CONFLICT DO NOTHING""",
                        (household_id, primary, node_id, kind, subject, f"seed:{kind}:{i}", summary,
                         stamp, stamp, stamp)).rowcount
    counts["signals"] = n

    # Taught workflows and recordings (computer control, plan P3) ---------------
    # For the admin's Workflows and Recordings pages (e2e/web/tests/workflows.spec.ts): the
    # primary's bank download (a month param, one typed literal, one step that asks first), the
    # partner's shared bill payment, and two of the primary's recordings. Shapes:
    # internal/modules/cc/workflows.go and recordings.go.
    def wstep(intent, action, element=None, risk=""):
        st = {"intent": intent, "target": "browser", "site": "bank.example.com",
              "action": {"intent": intent, **action}}
        if element:
            st["element"] = element
        if risk:
            st["risk"] = risk
        return st
    bank_steps = [
        wstep("Open the bank", {"kind": "navigate", "url": "https://bank.example.com/login"}),
        wstep("Go to statements", {"kind": "press", "ref": "e3"},
              {"role": "link", "name": "Statements", "selector": "#nav-statements"}),
        wstep("Enter the month {month}", {"kind": "type", "text": "{month}"},
              {"role": "textbox", "name": "Statement month", "selector": "#month"}),
        wstep("Pick the checking account", {"kind": "select", "text": "checking", "ref": "e5"},
              {"role": "combobox", "name": "Account", "selector": "#account"}),
        wstep("Download the CSV", {"kind": "press", "ref": "e9"},
              {"role": "button", "name": "Download CSV", "selector": "[data-testid=download-csv]"}),
    ]
    water_steps = [
        {"intent": "Open the water company", "target": "browser", "site": "water.example.com",
         "action": {"kind": "navigate", "intent": "Open the water company", "url": "https://water.example.com/billing"}},
        {"intent": "Pay the balance", "target": "browser", "site": "water.example.com",
         "action": {"kind": "press", "intent": "Pay the balance", "ref": "e4"},
         "element": {"role": "button", "name": "Pay now"}, "risk": "pay"},
    ]
    # The bank workflow has a skill (docs/agent/WORKFLOW-SKILLS.md); the water bill is one taught
    # before skills.
    bank_skill = {
        "goal": {"reason": "Keep a copy of each month's statement for the household records.",
                 "end_state": "The statement for {month} is in Downloads as a CSV file."},
        "when_to_use": "You ask for a bank statement.",
        "prerequisites": [{"kind": "signed_in", "site": "bank.example.com"}],
        "notes": [{"text": "The bank signs you out after five minutes without a click."}],
    }
    bank_steps[1].update(goal="Get to the list of statements",
                         expect={"url_contains": "bank.example.com/statements"})
    bank_steps[2].update(goal="Pick which statement to download",
                         expect={"screen": "The month field shows {month}"})
    workflows = [
        ("tw_5eed000000000001", primary, "Download bank statement", ["download my bank statement"],
         [{"name": "month", "kind": "month", "example": "2026-09", "description": "the statement month"}],
         bank_steps, {"download": {"name_like": "statement*.csv"}}, bank_skill, 0, "rec_5eed000000000001", 0),
        ("tw_5eed000000000002", partner, "Pay the water bill", ["pay the water bill"], [],
         water_steps, {"text_present": ["Payment received"]}, {}, 1, None, 1),
    ]
    n = 0
    # proven: the bank download has never run (its page says so); the water bill has.
    for wid, owner, name, triggers, params, steps, success, skill, shared, rec, proven in workflows:
        n += cx.execute("""INSERT INTO cc_taught_workflows (id, household_id, owner_id, name, slug,
            trigger_phrases, params, steps, success, skill, shared, recording_id, version, created_at, updated_at, proven)
            VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 1, ?, ?, ?) ON CONFLICT DO NOTHING""",
                        (wid, household_id, owner, name, slugify(name), json.dumps(triggers), json.dumps(params),
                         json.dumps(steps), json.dumps(success), json.dumps(skill), shared, rec, stamp, stamp, proven)).rowcount
    counts["taught_workflows"] = n
    bank_trace = [
        {"seq": 1, "kind": "navigate", "url": "https://bank.example.com/login"},
        {"seq": 2, "kind": "change", "element": {"role": "textbox", "name": "Password", "type": "password"}, "masked": True},
        {"seq": 3, "kind": "click", "element": {"role": "link", "name": "Statements"}},
        {"seq": 4, "kind": "change", "element": {"role": "textbox", "name": "Statement month"}, "value": "2026-09"},
        {"seq": 5, "kind": "change", "element": {"role": "combobox", "name": "Account"}, "value": "checking"},
        {"seq": 6, "kind": "click", "element": {"role": "button", "name": "Download CSV"}},
        {"seq": 7, "kind": "download", "filename": "statement-2026-09.csv"},
    ]
    recordings = [
        ("rec_5eed000000000001", "browser", bank_trace, "this is how I get the bank statement", 3, 2),
        ("rec_5eed000000000002", "browser", bank_trace[:3], "", 0, 9),
        ("rec_5eed000000000003", "desktop", [
            {"seq": 1, "kind": "click", "app": "gnome-calculator", "window": {"title": "Calculator"},
             "element": {"role": "button", "name": "Equals"}, "keyframe_point": {"x": 248, "y": 158}},
            {"seq": 2, "kind": "key", "key": "ctrl+c", "app": "gnome-calculator", "window": {"title": "Calculator"}},
            {"seq": 3, "kind": "click", "app": "gedit", "window": {"title": "notes.txt"},
             "element": {"role": "button", "name": "Paste"}},
        ], "", 2, 12),
    ]
    n = 0
    for rid, mode, trace, narration, keyframes, age in recordings:
        made = now - timedelta(days=age)
        n += cx.execute("""INSERT INTO cc_recordings (id, household_id, owner_id, node_id, mode, trace,
            narration, keyframes, created_at, expires_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
            ON CONFLICT DO NOTHING""",
                        (rid, household_id, primary, node_id, mode, json.dumps(trace), narration, keyframes,
                         ts(made), ts(made + timedelta(days=30)))).rowcount
    counts["recordings"] = n
    # Its keyframes, in jarvisd's blob store (its default, <home>/blobs; blob.FS's format: a JSON
    # header line, then the bytes): seq 1's with its crop, seq 3's without.
    db_file = cx.execute("PRAGMA database_list").fetchone()[2]
    blobs = os.path.join(os.path.dirname(db_file), "blobs", "recordings", "rec_5eed000000000003")
    os.makedirs(blobs, mode=0o700, exist_ok=True)
    for name, b64 in (("1.jpg", KEYFRAME_JPEG_B64), ("1.crop.jpg", KEYFRAME_CROP_JPEG_B64),
                      ("3.jpg", KEYFRAME_JPEG_B64)):
        with open(os.path.join(blobs, name), "wb") as f:
            f.write(b'{"content_type":"image/jpeg"}\n' + base64.b64decode(b64))

    # Inbox: one item per screen the mobile app opens one with (jarvis-node-mobile
    # InboxListScreen routeForCategory), the primary's, for its Inbox flows. scripts/e2e passes
    # the titles to the flows (flow_env, INBOX_*): change them together. adapter_proposal is
    # left out: its screen loads /api/v0/adapters/proposals/{id}, which jarvisd does not serve
    # (the LoRA pipeline is cut, docs/cc/13 §3.4). Newest first: the list's order is this one.
    inbox = [
        # InboxDetail: a markdown body with its sources, as deep research posts it.
        ("deep_research", "Research: heat pumps in cold climates",
         "Modern heat pumps keep working well below freezing.",
         "## Findings\n\nCold-climate heat pumps hold **most of their capacity** down to -15 °C, "
         "and a backup strip heater covers the coldest nights.\n\n- Look for an HSPF2 of 8 or more\n"
         "- Size for the coldest week, not the average one",
         {"sources": [{"title": "Cold-climate heat pump guide", "url": "https://energy.example.com/heat-pumps"},
                      {"title": "Heat pumps below freezing", "url": "https://research.example.org/cold"}],
          "elapsed_seconds": 42, "pages_scraped": 6, "pages_attempted": 8}),
        # InboxDetail with tappable elements: a suggestion card (cc emitProposalCard's shape)
        # whose buttons run on the server, so no node needs to be online, and open the result
        # screen (navigation_type "stack": InboxCallbackResult). "Never suggest this" answers
        # "Won't suggest that again" and records a suppression (SuppressedSuggestions lists it).
        ("proposal", "Turn off the office fan at night?",
         "The office fan has been left on overnight three times this week.",
         "The office fan was still on at midnight on Monday, Wednesday and Thursday.",
         {"interactive_elements": [
             {"id": "dismiss-seed-office-fan", "label": "Not now", "kind": "dismiss",
              "command": "jarvis.proposable_action", "callback": "dismiss", "target": "server",
              "data": {"_action": {"idempotency_key": "seed:office-fan"}}, "navigation_type": "stack"},
             {"id": "suppress-seed-office-fan", "label": "Never suggest this", "kind": "suppress",
              "command": "jarvis.proposable_action", "callback": "suppress", "target": "server",
              "data": {"_action": {"target_command": "control_device", "idempotency_key": "seed:office-fan"},
                       "source": "seed:office-fan", "descriptor": "turning off the office fan at night"},
              "navigation_type": "stack"}]}),
        # InteractiveList: the SDK's interactive_list v1 payload, its actions on the kitchen node.
        ("interactive_list", "Restock the pantry", "Three things are running low.", "",
         {"type": "interactive_list", "version": 1, "command_name": "shopping_list", "node_id": node_id,
          "sections": [{"title": "Running low", "rows": [
              {"key": "milk", "label": "Milk", "control": "checkbox", "default": {"selected": True}},
              {"key": "eggs", "label": "Eggs", "control": "checkbox_stepper",
               "default": {"selected": True, "quantity": 12}},
              {"key": "coffee", "label": "Coffee beans", "caption": "Last bought three weeks ago",
               "control": "checkbox"}]}],
          "actions": [{"label": "Add {n} to the list", "callback": "add_selected", "style": "primary"},
                      {"label": "Not now", "callback": "dismiss", "style": "secondary"}]}),
        # AdapterDeployed: renders from the item alone (its Revert calls the cut adapters API).
        ("adapter_deployed", "Voice assistant updated", "A new voice adapter is live.",
         "The new adapter passed 47 of 50 checks.",
         {"adapter_hash": "5eedadab" * 8, "previous_adapter_hash": "5eedbeef" * 8, "pass_rate": 0.94,
          "latency_s": 0.82, "provider_name": "mlx"}),
    ]
    n = 0
    for i, (category, title, summary, body, meta) in enumerate(inbox):
        n += cx.execute("""INSERT INTO notifications_inbox_items (id, user_id, household_id, title, summary,
            body, category, source_service, metadata_json, is_read, created_at)
            VALUES (?, ?, ?, ?, ?, ?, ?, 'seed', ?, 0, ?) ON CONFLICT DO NOTHING""",
                        (f"5eed0004-0000-4000-8000-{i:012d}", primary, household_id, title, summary, body,
                         category, json.dumps(meta), ts(now - timedelta(hours=i + 1)))).rowcount
    # A high-priority alert (as a push marked high marks the item it backs), newest of all, for the
    # Today board's Alerts tile (docs/BOARDS.md Q24).
    n += cx.execute("""INSERT INTO notifications_inbox_items (id, user_id, household_id, title, summary,
        body, category, source_service, metadata_json, is_read, created_at, priority)
        VALUES (?, NULL, ?, ?, ?, '', 'alert', 'seed', NULL, 0, ?, 'high') ON CONFLICT DO NOTHING""",
                    (f"5eed0004-0000-4000-8000-{len(inbox):012d}", household_id, "Garage door open for 20 minutes",
                     "The garage door has been open since 5:40 PM.", ts(now - timedelta(minutes=20)))).rowcount
    # A ring at the Front Door camera 45 minutes ago, household-wide like a real ring's card, with
    # its snapshot (an inbox attachment in the blob store, as the notifications module keeps one):
    # the Today board's Doorbell tile shows it (docs/BOARDS.md Q25).
    ring_id = f"5eed0004-0000-4000-8000-{len(inbox) + 1:012d}"
    front_door = "5eed0001-0000-4000-8000-000000000005"  # camera.front_door in devices above
    n += cx.execute("""INSERT INTO notifications_inbox_items (id, user_id, household_id, title, summary,
        body, category, source_service, metadata_json, is_read, created_at)
        VALUES (?, NULL, ?, 'Someone is at the Front Door', 'A courier left a parcel on the step.', '',
        'doorbell', 'seed', ?, 0, ?) ON CONFLICT DO NOTHING""",
                    (ring_id, household_id, json.dumps({"device_id": front_door, "entity_id": "camera.front_door"}),
                     ts(now - timedelta(minutes=45)))).rowcount
    jpeg = base64.b64decode(DOORBELL_JPEG_B64)
    sha = hashlib.sha256(jpeg).hexdigest()
    cx.execute("""INSERT INTO notifications_inbox_attachments (id, item_id, owner, household_id, sha256, mime,
        size, width, height, position) VALUES ('5eed0006-0000-4000-8000-000000000000', ?, 'camera', ?, ?,
        'image/jpeg', ?, 640, 360, 0) ON CONFLICT DO NOTHING""", (ring_id, household_id, sha, len(jpeg)))
    db_file = cx.execute("PRAGMA database_list").fetchone()[2]
    pic = os.path.join(os.path.dirname(db_file), "blobs", "inbox", "sha256", sha[:2])
    os.makedirs(pic, mode=0o700, exist_ok=True)
    with open(os.path.join(pic, sha), "wb") as f:
        f.write(b'{"content_type":"image/jpeg"}\n' + jpeg)
    # The Front Door camera's porch feed with a bin area marked "Record clips", and a clip of someone
    # at it 2 hours ago: the porch event with its clip in the blob store, and the card that was
    # pushed (the still and the clip, which the inbox plays) (porch-feed D6).
    blobs = os.path.join(os.path.dirname(db_file), "blobs")
    areas = [{"id": "porch", "kind": "porch", "points": [[0.3, 0.55], [0.7, 0.55], [0.75, 1], [0.25, 1]]},
             {"id": "bin", "kind": "bin", "points": [[0.02, 0.6], [0.2, 0.6], [0.2, 0.95], [0.02, 0.95]], "record": True}]
    cx.execute("""INSERT INTO cc_porch_cameras (device_id, household_id, enabled, areas, updated_at)
        VALUES (?, ?, 1, ?, ?) ON CONFLICT DO NOTHING""", (front_door, household_id, json.dumps(areas), stamp))
    at = now - timedelta(hours=2)
    event = cx.execute("""INSERT INTO cc_porch_events (household_id, device_id, kind, class, areas, started_at,
        ended_at, detail, created_at) VALUES (?, ?, 'person', 'person', '["bin"]', ?, ?, '{}', ?)""",
                       (household_id, front_door, ts(at), ts(at + timedelta(seconds=20)), ts(at))).lastrowid
    mp4 = base64.b64decode("".join(BIN_CLIP_MP4_B64))
    clip_key = f"porch/{household_id}/{event}.mp4"
    os.makedirs(os.path.dirname(os.path.join(blobs, clip_key)), mode=0o700, exist_ok=True)
    with open(os.path.join(blobs, clip_key), "wb") as f:
        f.write(b'{"content_type":"video/mp4"}\n' + mp4)
    cx.execute("UPDATE cc_porch_events SET clip = ? WHERE id = ?", (clip_key, event))
    clip_card = f"5eed0004-0000-4000-8000-{len(inbox) + 2:012d}"
    n += cx.execute("""INSERT INTO notifications_inbox_items (id, user_id, household_id, title, summary,
        body, category, source_service, metadata_json, is_read, created_at)
        VALUES (?, NULL, ?, 'Someone at the bin', ?, ?, 'porch_clip', 'seed', ?, 0, ?) ON CONFLICT DO NOTHING""",
                    (clip_card, household_id, "Front Door: 2 s of video from when someone was at the bin.",
                     "Front Door: 2 s of video from when someone was at the bin.",
                     json.dumps({"device_id": front_door, "entity_id": "camera.front_door", "porch_event_id": event, "area": "bin"}),
                     ts(at + timedelta(seconds=25)))).rowcount
    clip_sha = hashlib.sha256(mp4).hexdigest()
    for pos, (aid, digest, mime, size, w, h, name) in enumerate([
            ("5eed0006-0000-4000-8000-000000000001", sha, "image/jpeg", len(jpeg), 640, 360, None),
            ("5eed0006-0000-4000-8000-000000000002", clip_sha, "video/mp4", len(mp4), None, None, f"bin-{event}.mp4")]):
        cx.execute("""INSERT INTO notifications_inbox_attachments (id, item_id, owner, household_id, sha256, mime,
            size, width, height, name, position) VALUES (?, ?, 'camera', ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT DO NOTHING""",
                   (aid, clip_card, household_id, digest, mime, size, w, h, name, pos))
    vid = os.path.join(blobs, "inbox", "sha256", clip_sha[:2])
    os.makedirs(vid, mode=0o700, exist_ok=True)
    with open(os.path.join(vid, clip_sha), "wb") as f:
        f.write(b'{"content_type":"video/mp4"}\n' + mp4)
    counts["inbox_items"] = n
    # The Today board: each member's own unread inbox, only the urgent items, and the front door's
    # last ring (Q23-Q25).
    today = [{"type": "inbox", "size": "wide", "priority": "high", "title": "Alerts"},
             {"type": "inbox", "size": "large"},
             {"type": "doorbell", "ref": "5eed0001-0000-4000-8000-000000000005", "size": "wide"}]
    counts["today_board"] = cx.execute(
        """INSERT INTO cc_boards (id, household_id, owner_user_id, kind, name, visibility, tiles, created_at,
        updated_at) VALUES ('brd_5eed000000000002', ?, ?, 'custom', 'Today', 'household', ?, ?, ?)
        ON CONFLICT DO NOTHING""", (household_id, primary, json.dumps(today), stamp, stamp)).rowcount

    # Scheduled errands for Tasks: a standing task (approved once, runs on its own: its
    # schedule-scoped rule) and one that still asks each run (ALWAYS-ON.md G9). jarvisd arms
    # their triggers when it starts (reconcileScheduleTriggers).
    # Next fires in UTC for America/New_York (12:00 and 13:00 UTC in winter; jarvisd recomputes
    # them from the cron after each fire).
    tomorrow = (now + timedelta(days=1)).replace(minute=0, second=0, microsecond=0)
    friday = tomorrow + timedelta(days=(4 - tomorrow.weekday()) % 7)
    schedules = [
        ("sch_5eed0000000000000000000000000001", "Send me the top 3 AI news stories",
         '{"type": "cron", "cron": "0 7 * * *"}', tomorrow.replace(hour=12), True),
        ("sch_5eed0000000000000000000000000002", "Check the Costco gas price and tell me",
         '{"type": "cron", "cron": "0 8 * * 5"}', friday.replace(hour=13), False),
    ]
    n = 0
    for sid, intent, rec, nxt, standing in schedules:
        n += cx.execute(
            """INSERT INTO cc_schedules (id, household_id, user_id, node_id, intent, timezone, next_fire_at,
            recurrence, state, created_at, updated_at) VALUES (?, ?, ?, ?, ?, 'America/New_York', ?, ?, 'active', ?, ?)
            ON CONFLICT DO NOTHING""", (sid, household_id, primary, node_id, intent, ts(nxt), rec, stamp, stamp)).rowcount
        if standing:
            cx.execute(
                """INSERT INTO cc_tool_rules (household_id, scope_kind, scope_id, tool, target, effect, note, updated_by,
                updated_at) VALUES (?, 'schedule', ?, 'quick_search', '', 'allow', 'approved for this standing task', ?, ?)
                ON CONFLICT DO NOTHING""", (household_id, sid, primary, stamp))
    counts["schedules"] = n
    # Skills (SKILLS-AND-MCP-SERVER.md S1, S2, S5): the primary's own, one shared by the partner and
    # a draft from chat waiting for Save, for the Skills page on the web and the phone.
    skills = [
        ("sk_5eed000000000001", primary, "Weekly groceries", "household", 1,
         "Ordering the week's groceries from the shopping list",
         ["do the weekly groceries", "order the groceries for Saturday", "time for the big shop"],
         "1. Read what's on the shopping list.\n2. Add milk, eggs and bread if they're not there.\n"
         "3. Order it all for Saturday morning delivery.\n4. Tell me the total."),
        ("sk_5eed000000000002", primary, "Morning inbox sweep", "private", 1,
         "Going through this morning's email and pulling out what needs me",
         ["sweep my inbox", "what needs me in my email", "go through my email"],
         "Look at email from the last 12 hours. Skip newsletters and receipts. List anything from a person "
         "that needs an answer, oldest first, with one line on what they want."),
        ("sk_5eed000000000003", partner, "Bin night", "household", 1,
         "Getting the bins out on collection night",
         ["is it bin night", "remind us about the bins", "bins tonight?"],
         "Check whether recycling or rubbish goes out this week (recycling on even weeks). "
         "Remind everyone at 8pm which bin to take out."),
        ("sk_5eed000000000004", primary, "Plant watering", "private", 0,
         "Watering the house plants on schedule",
         ["water the plants", "do the plants need water", "plant care"],
         "1. Check the soil sensors in the living room and office.\n2. If any reads below 30%, remind me to water it."),
    ]
    n = 0
    for sid, owner, name, vis, saved, when, examples, steps in skills:
        n += cx.execute(
            """INSERT INTO cc_skills (id, household_id, user_id, name, when_to_use, examples, instructions, visibility,
            may_send, saved, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT DO NOTHING""",
            (sid, household_id, owner, name, when, json.dumps(examples), steps, vis,
             int(name == "Bin night"),  # it reminds everyone: "may send to others" (S6)
             saved, stamp, stamp)).rowcount
    counts["skills"] = n

    # A deactivated account, in no household (so no role login picks it), for the admin's
    # Users page (e2e/web/tests/admin/users.spec.ts). No API deactivates a user; its password
    # hash matches no password, so it can never sign in.
    counts["deactivated_users"] = cx.execute(
        """INSERT INTO auth_users (email, username, password_hash, is_active, created_at, updated_at)
        VALUES (?, ?, '!', 0, ?, ?) ON CONFLICT DO NOTHING""",
        (DEACTIVATED_EMAIL, "former", stamp, stamp)).rowcount
    return counts


# ── Verify ────────────────────────────────────────────────────────────────────
def verify(auth_url: str, cc_url: str, password: str, keys: dict[str, str], people: list) -> bool:
    """A green run must mean it actually works, not that inserts succeeded."""
    log("-- verify --")
    ok = True
    for email, _, display, _, _ in people:
        status, _ = login(auth_url, email, password)
        log(f"{'ok ' if status == 200 else 'BAD'} login {display} ({email})", 1)
        ok &= status == 200
    for nid, key in keys.items():
        good = bool(key) and node_authenticates(cc_url, nid, key)
        log(f"{'ok ' if good else 'BAD'} node {nid} authenticates to command-center", 1)
        ok &= good
    if not keys:
        log("BAD no node keys: node registration failed", 1)
        ok = False
    return ok


def env_port(name: str, default: int) -> int:
    v = os.environ.get(name, "")
    return int(v) if v.isdigit() else default


SYSTEM_HOME = "/var/lib/jarvisd"
_REEXEC_ENV = "JARVIS_SEED_REEXEC"


def default_home() -> str:
    """$JARVIS_HOME, else the Linux system install's home when it exists, else ~/.jarvisd."""
    if os.getenv("JARVIS_HOME"):
        return os.environ["JARVIS_HOME"]
    if os.path.isdir(SYSTEM_HOME):
        return SYSTEM_HOME
    return os.path.expanduser("~/.jarvisd")


def run_as_home_owner(home: str, argv: list[str]) -> int | None:
    """Re-run this script as the owner of home when this account can't write it.

    A system install's home belongs to the jarvisd user, which can't read the developer's
    checkout, so the script copies itself to a temporary file that account can read and runs
    that through sudo with the same arguments (plus an explicit --home). Returns the child's
    exit status, or None when no re-run is needed.
    """
    if os.access(home, os.W_OK) or os.getenv(_REEXEC_ENV):
        return None
    try:
        owner = pwd.getpwuid(os.stat(home).st_uid).pw_name
    except (OSError, KeyError) as e:
        raise SeedError(f"can't tell who owns {home}: {e}")
    if owner == pwd.getpwuid(os.getuid()).pw_name:
        raise SeedError(f"{home} is yours but not writable; check its permissions")
    if not shutil.which("sudo"):
        raise SeedError(f"{home} belongs to {owner}; run this script as that user")
    fd, copy = tempfile.mkstemp(prefix="seed-dev-", suffix=".py", dir="/tmp")  # not $TMPDIR: it may be private to you
    try:
        with os.fdopen(fd, "w") as out, open(os.path.abspath(__file__)) as src:
            out.write(src.read())
        os.chmod(copy, 0o644)
        args = [a for a in argv if not a.startswith("--home")]
        if "--home" in argv:  # "--home DIR" form: drop its value too
            i = argv.index("--home")
            args = argv[:i] + argv[i + 2:]
        log(f"{home} belongs to {owner}: re-running as {owner} through sudo")
        cmd = ["sudo", "-u", owner, f"{_REEXEC_ENV}=1", sys.executable or "python3", copy, "--home", home, *args]
        return subprocess.call(cmd, cwd="/")
    finally:
        try:
            os.unlink(copy)
        except OSError:
            pass


def main() -> int:
    p = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    p.add_argument("--home", default="", help="the running jarvisd's data directory (holds jarvis.db); default: $JARVIS_HOME, else /var/lib/jarvisd if it exists, else ~/.jarvisd")
    p.add_argument("--base-url", default="http://localhost", help="scheme and host of jarvisd (default %(default)s)")
    p.add_argument("--auth-port", type=int, default=env_port("JARVIS_PORT_AUTH", 7701))
    p.add_argument("--cc-port", type=int, default=env_port("JARVIS_PORT_COMMAND_CENTER", 7703))
    p.add_argument("--auth-url", default="", help="auth's base URL; wins over --base-url/--auth-port")
    p.add_argument("--cc-url", default="", help="command center's base URL; wins over --base-url/--cc-port")
    p.add_argument("--admin-port", type=int, default=env_port("JARVIS_PORT_ADMIN", 7710),
                   help="only printed in the summary")
    p.add_argument("--setup-token", default="",
                   help="first-run setup token (default: $JARVIS_SETUP_TOKEN, else <home>/setup-token)")
    p.add_argument("--password", default=os.getenv("SEED_PASSWORD", DEFAULT_PASSWORD),
                   help="password for every seeded user (default %(default)s)")
    p.add_argument("--node-id", default=DEV_NODE_ID, help="kitchen node id (default: the fixed dev one)")
    p.add_argument("--profile", choices=("minimal", "rich"), default="rich")
    p.add_argument("--reset", action="store_true",
                   help="delete the seeded content rows and stop (users, household and nodes stay)")
    p.add_argument("--seed", type=int, default=1337, help="RNG seed (determinism)")
    args = p.parse_args()

    home = os.path.abspath(os.path.expanduser(args.home or default_home()))
    try:
        rc = run_as_home_owner(home, sys.argv[1:])
    except SeedError as e:
        log(f"error: {e}")
        return 1
    if rc is not None:
        return rc
    db_path = os.path.join(home, "jarvis.db")
    base = args.base_url.rstrip("/")
    auth_url = args.auth_url.rstrip("/") or f"{base}:{args.auth_port}"
    cc_url = args.cc_url.rstrip("/") or f"{base}:{args.cc_port}"

    try:
        if args.reset:
            reset_content(db_path)
            log("seeded content removed; rerun without --reset to seed again")
            return 0

        log("Seeding jarvisd dev data")
        log(f"home={home}  auth={auth_url}  cc={cc_url}  profile={args.profile}")
        log("")
        log("-- services --")
        wait_for(f"{auth_url}/health", "auth")
        wait_for(f"{cc_url}/health", "command-center")

        people = PEOPLE + (RICH_PEOPLE if args.profile == "rich" else [])
        ident = seed_identity(auth_url, home, args.password, args.setup_token, people)
        household_id = ident["household_id"]
        keys = seed_nodes(cc_url, ident["token"], household_id, args.node_id, home, db_path)
        seed_content(db_path, household_id, args.node_id, ident["user_ids"],
                     random.Random(args.seed), rich=args.profile == "rich")
        ok = verify(auth_url, cc_url, args.password, keys, people)
        if args.profile == "rich":
            quiet_living_node(db_path)
            pin_node_keys(cc_url, keys)
    except SeedError as e:
        print(f"FAILED: {e}", file=sys.stderr)
        return 1

    log("")
    log("=" * 66)
    log(f"admin     : {base}:{args.admin_port}")
    log(f"household : {household_id} ({HOUSEHOLD_NAME})")
    log(f"password  : {args.password}   (all users)")
    for email, _, display, role, _ in people:
        log(f"  {display:8} {email:34} {role}")
    node_key = keys.get(args.node_id, "")
    if node_key:
        log("")
        log("node config.json snippet for the dev Pi (kitchen):")
        log(json.dumps({"node_id": args.node_id, "api_key": node_key, "command_center_url": cc_url}, indent=2))
    other = keys.get(LIVING_NODE_ID, "")
    if other:
        log(f"living-room node: {LIVING_NODE_ID}  key {other}")
    log("=" * 66)
    log("dev environment ready" if ok else "seeded, but verification FAILED")
    return 0 if ok else 1


if __name__ == "__main__":
    sys.exit(main())
