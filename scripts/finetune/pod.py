#!/usr/bin/env python3
"""RunPod pods for fine-tuning work: create, wait for SSH, run, terminate, with a spend cap.

Usage:
  pod.py create NAME [--gpu "NVIDIA A40" ...] [--disk 80] [--max-hours 6]   prints the pod id
  pod.py ssh POD_ID [CMD...]          ssh into the pod (or run CMD there)
  pod.py addr POD_ID                  prints "host port" of its SSH
  pod.py list | status POD_ID | terminate POD_ID

The key is RUNPOD_TOKEN from ~/.config/jarvis-harness/runpod.env (or the environment).
--max-hours makes the pod remove itself after that long, from inside (runpodctl), so a lost
session can't leave it billing. Stdlib only; ssh uses ~/.ssh/id_ed25519.
"""
import argparse, json, os, subprocess, sys, time, urllib.request

API = "https://api.runpod.io/graphql"
IMAGE = "runpod/pytorch:2.2.0-cu1281-torch280-ubuntu2404"  # 24.04: the engine builds need glibc 2.38
GPUS = ["NVIDIA A40", "NVIDIA RTX A6000"]  # 48 GB, cheapest first
KEY = os.path.expanduser("~/.ssh/id_ed25519")


def token():
    t = os.environ.get("RUNPOD_TOKEN")
    if not t:
        for line in open(os.path.expanduser("~/.config/jarvis-harness/runpod.env")):
            if line.startswith("RUNPOD_TOKEN="):
                t = line.split("=", 1)[1].strip()
    if not t:
        sys.exit("pod.py: no RUNPOD_TOKEN")
    return t


def gql(query, variables=None):
    req = urllib.request.Request(API, data=json.dumps({"query": query, "variables": variables or {}}).encode(),
                                 headers={"Content-Type": "application/json", "Authorization": "Bearer " + token(),
                                          "User-Agent": "jarvis-finetune"})
    d = json.load(urllib.request.urlopen(req, timeout=60))
    if d.get("errors"):
        raise RuntimeError(d["errors"][0].get("message", d["errors"]))
    return d["data"]


POD_FIELDS = "id name desiredStatus costPerHr machine { gpuDisplayName } runtime { uptimeInSeconds ports { ip isIpPublic privatePort publicPort } }"


def status(pod_id):
    return gql("query($id:String!){ pod(input:{podId:$id}){ %s } }" % POD_FIELDS, {"id": pod_id})["pod"]


def addr(pod_id):
    p = status(pod_id) or {}
    for port in ((p.get("runtime") or {}).get("ports") or []):
        if port["privatePort"] == 22 and port["isIpPublic"]:
            return port["ip"], port["publicPort"]
    return None


def ssh_args(pod_id):
    host, port = addr(pod_id)
    return ["ssh", "-i", KEY, "-p", str(port), "-o", "StrictHostKeyChecking=no", "-o", "UserKnownHostsFile=/dev/null",
            "-o", "LogLevel=ERROR", "-o", "ServerAliveInterval=30", f"root@{host}"]


def create(name, gpus, disk, max_hours):
    pub = open(KEY + ".pub").read().strip()
    last = None
    for gpu in gpus:
        try:
            pod = gql("""mutation($in: PodFindAndDeployOnDemandInput){ podFindAndDeployOnDemand(input:$in){ id costPerHr } }""",
                      {"in": {"name": name, "imageName": IMAGE, "gpuTypeId": gpu, "gpuCount": 1, "cloudType": "SECURE",
                              "containerDiskInGb": disk, "volumeInGb": 0, "minVcpuCount": 8, "minMemoryInGb": 30,
                              "ports": "22/tcp", "startSsh": True, "env": [{"key": "PUBLIC_KEY", "value": pub}]}})["podFindAndDeployOnDemand"]
        except RuntimeError as e:
            last = e
            print(f"pod.py: {gpu}: {e}", file=sys.stderr)
            continue
        print(f"pod.py: {pod['id']} on {gpu} at ${pod['costPerHr']}/h", file=sys.stderr)
        for _ in range(120):  # up to 10 min for the image and sshd
            if addr(pod["id"]) and subprocess.run(ssh_args(pod["id"]) + ["true"], capture_output=True, timeout=60).returncode == 0:
                break
            time.sleep(5)
        else:
            terminate(pod["id"])
            sys.exit("pod.py: no SSH after 10 minutes; terminated")
        # The spend cap, from inside: it holds even if this computer goes away. An SSH session lacks
        # the container's env (RUNPOD_POD_ID, and RUNPOD_API_KEY, which runpodctl needs), so it is
        # read from PID 1; without it the timer fired as an unauthenticated `remove pod ""` (11-26).
        subprocess.run(ssh_args(pod["id"]) + [
            'set -a; . <(tr "\\0" "\\n" </proc/1/environ | grep "^RUNPOD_"); set +a; '
            f'setsid -f sh -c "sleep {int(max_hours * 3600)}; runpodctl remove pod \\$RUNPOD_POD_ID" </dev/null >/dev/null 2>&1'], check=True)
        return pod["id"]
    sys.exit(f"pod.py: no GPU available ({last})")


def terminate(pod_id):
    gql("mutation($id:String!){ podTerminate(input:{podId:$id}) }", {"id": pod_id})
    print(f"pod.py: terminated {pod_id}", file=sys.stderr)


def main():
    ap = argparse.ArgumentParser()
    sub = ap.add_subparsers(dest="cmd", required=True)
    c = sub.add_parser("create"); c.add_argument("name"); c.add_argument("--gpu", action="append")
    c.add_argument("--disk", type=int, default=80); c.add_argument("--max-hours", type=float, default=6)
    for n in ("ssh", "addr", "status", "terminate"):
        p = sub.add_parser(n); p.add_argument("pod")
        if n == "ssh":
            p.add_argument("command", nargs=argparse.REMAINDER)
    sub.add_parser("list")
    a = ap.parse_args()
    if a.cmd == "create":
        print(create(a.name, a.gpu or GPUS, a.disk, a.max_hours))
    elif a.cmd == "ssh":
        os.execvp("ssh", ssh_args(a.pod) + a.command)
    elif a.cmd == "addr":
        print(*addr(a.pod))
    elif a.cmd == "status":
        print(json.dumps(status(a.pod), indent=1))
    elif a.cmd == "terminate":
        terminate(a.pod)
    elif a.cmd == "list":
        for p in gql("query{ myself{ clientBalance pods{ %s } } }" % POD_FIELDS)["myself"]["pods"]:
            print(p["id"], p["name"], p["desiredStatus"], f"${p['costPerHr']}/h", (p.get("machine") or {}).get("gpuDisplayName"))


if __name__ == "__main__":
    main()
