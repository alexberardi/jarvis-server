#!/usr/bin/env python3
"""The job pod's HTTP face for jarvisd (docs/llm/SPEC-tuned-models.md §5 B.3-5).

jarvisd reaches it through RunPod's proxy (https://<pod>-8000.proxy.runpod.net). Every request
carries `Authorization: Bearer $JOB_TOKEN`, a secret jarvisd made for this job alone.

  PUT  /in/job.json, /in/tools.json   the job's inputs (job.sh's JOB_DIR/in)
  POST /start                         run job.sh once, in the background
  GET  /status                        {"status": "...", "log": [last lines]}; "waiting" before /start
  GET  /out/<name>                    a file job.sh wrote: report.json, adapter.gguf, job.log, ...
"""
import hmac, json, os, re, subprocess, sys
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

JOB = os.environ.get("JOB_DIR", "/job")
ROOT = os.environ.get("JARVIS_SERVER", "/opt/jarvis-server")
TOKEN = os.environ.get("JOB_TOKEN", "")
INPUTS = {"job.json", "tools.json"}
MAX_IN = 8 << 20
NAME = re.compile(r"^[A-Za-z0-9._-]+$")
started = False


class H(BaseHTTPRequestHandler):
    def log_message(self, *a):  # requests carry the token; keep them out of the log
        pass

    def reply(self, code, body=b"", ctype="application/json"):
        if isinstance(body, (dict, list)):
            body = json.dumps(body).encode()
        self.send_response(code)
        self.send_header("Content-Type", ctype)
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def authed(self):
        got = self.headers.get("Authorization", "")
        if TOKEN and hmac.compare_digest(got.encode(), f"Bearer {TOKEN}".encode()):
            return True
        self.reply(401, {"error": "unauthorized"})
        return False

    def do_PUT(self):
        if not self.authed():
            return
        name = self.path.removeprefix("/in/")
        n = int(self.headers.get("Content-Length") or 0)
        if name not in INPUTS or n > MAX_IN:
            return self.reply(400, {"error": "bad input"})
        body = self.rfile.read(n)
        try:
            json.loads(body)
        except ValueError:
            return self.reply(400, {"error": "not JSON"})
        os.makedirs(f"{JOB}/in", exist_ok=True)
        with open(f"{JOB}/in/{name}", "wb") as f:
            f.write(body)
        self.reply(204)

    def do_POST(self):
        global started
        if not self.authed():
            return
        if self.path != "/start":
            return self.reply(404, {"error": "not found"})
        if started:
            return self.reply(409, {"error": "already started"})
        if not all(os.path.exists(f"{JOB}/in/{n}") for n in INPUTS):
            return self.reply(400, {"error": "inputs missing"})
        started = True
        os.makedirs(f"{JOB}/out", exist_ok=True)
        subprocess.Popen(["setsid", f"{ROOT}/scripts/finetune/nodejob/job.sh", JOB], cwd=ROOT,
                         stdin=subprocess.DEVNULL, stdout=open(f"{JOB}/run.log", "ab"), stderr=subprocess.STDOUT)
        self.reply(202, {"status": "started"})

    def do_GET(self):
        if not self.authed():
            return
        if self.path == "/status":
            status = "waiting"
            if started:
                try:
                    status = open(f"{JOB}/out/status").read().strip() or "starting"
                except OSError:
                    status = "starting"
            try:
                log = open(f"{JOB}/out/job.log", errors="replace").read().splitlines()[-20:]
            except OSError:
                log = []
            return self.reply(200, {"status": status, "log": log})
        name = self.path.removeprefix("/out/")
        if self.path.startswith("/out/") and NAME.match(name) and os.path.isfile(f"{JOB}/out/{name}"):
            with open(f"{JOB}/out/{name}", "rb") as f:
                return self.reply(200, f.read(), "application/octet-stream")
        self.reply(404, {"error": "not found"})


def main():
    if not TOKEN:
        sys.exit("agent.py: JOB_TOKEN is not set")
    ThreadingHTTPServer(("0.0.0.0", int(os.environ.get("JOB_PORT", "8000"))), H).serve_forever()


if __name__ == "__main__":
    main()
