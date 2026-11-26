#!/usr/bin/env bash
# A teacher model on a RunPod pod: jarvisd built from this checkout runs there with a catalogue
# model (default Gemma 4 26B-A4B, prod's live model) as its live and background labels, and its
# LLM API is tunnelled to this computer over SSH, so a sandbox here can use it exactly as it uses
# the installed jarvisd (JARVIS_HARNESS_ENV=$ENVF scripts/sandbox up --llm shared).
#
#   teacher.sh up [--model ID] [--max-hours H]   create the pod, install, tunnel, write $ENVF
#   teacher.sh finish [--model ID]              the install half of up again (after an interruption)
#   teacher.sh swap FILE.gguf                    a tuned model in the installed one's place: same
#                                                template, fold, mmproj and prompt; only the weights change
#   teacher.sh tunnel                            reopen the tunnel to the running pod
#   teacher.sh status | ssh | down               down terminates the pod
set -euo pipefail
ROOT=$(cd "$(dirname "$0")/../.." && pwd)
POD="python3 $ROOT/scripts/finetune/pod.py"
STATE=${TEACHER_STATE:-$HOME/.cache/ft-teacher}
ENVF=$HOME/.config/jarvis-harness/teacher.env
LPORT=${TEACHER_LOCAL_PORT:-17704}
MODEL=gemma-4-26b-a4b MAX_HOURS=8
say() { echo "teacher: $*" >&2; }
die() { say "$*"; exit 1; }
pod_id() { cat "$STATE/pod" 2>/dev/null || die "no pod (teacher.sh up)"; }
remote() { $POD ssh "$(pod_id)" "$@"; }

tunnel() {
  [ -f "$STATE/tunnel.pid" ] && kill "$(cat "$STATE/tunnel.pid")" 2>/dev/null || true
  read -r host port < <($POD addr "$(pod_id)")
  setsid nohup ssh -N -i ~/.ssh/id_ed25519 -p "$port" -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null \
    -o LogLevel=ERROR -o ServerAliveInterval=30 -o ExitOnForwardFailure=yes \
    -L "127.0.0.1:$LPORT:127.0.0.1:7704" "root@$host" >"$STATE/tunnel.log" 2>&1 &
  echo $! >"$STATE/tunnel.pid"
  for _ in $(seq 30); do curl -sf -m 3 "http://127.0.0.1:$LPORT/v1/models" >/dev/null && return; sleep 1; done
  die "tunnel up but the LLM API doesn't answer (log: $STATE/tunnel.log)"
}

up() {
  while [ $# -gt 0 ]; do case $1 in --model) MODEL=$2; shift 2 ;; --max-hours) MAX_HOURS=$2; shift 2 ;; *) die "unknown $1" ;; esac; done
  [ ! -f "$STATE/pod" ] || die "a pod is recorded already ($(cat "$STATE/pod")); teacher.sh down first"
  mkdir -p "$STATE"
  say "building jarvisd"
  (cd "$ROOT" && CGO_ENABLED=0 go build -trimpath -o "$STATE/jarvisd" ./cmd/jarvisd)
  $POD create jarvis-teacher --max-hours "$MAX_HOURS" >"$STATE/pod"
  say "pod $(pod_id); uploading"
  read -r host port < <($POD addr "$(pod_id)")
  scp -q -i ~/.ssh/id_ed25519 -P "$port" -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR \
    "$STATE/jarvisd" "$ROOT/scripts/seed-dev.py" "root@$host:/root/"
  # As scripts/sandbox starts it: legacy per-module ports on loopback (7701 auth, 7703 cc, 7704 llm).
  local admin_key auth_token
  admin_key=$(head -c 18 /dev/urandom | base64 | tr -d '/+=') auth_token=$(head -c 18 /dev/urandom | base64 | tr -d '/+=')
  echo "$auth_token" >"$STATE/auth-admin-token"
  # setsid -f: jarvisd must not stay a child of this ssh session's shell, or the session never ends.
  remote "mkdir -p /root/jhome && cd /root && JARVIS_LEGACY_PORTS=1 JARVIS_HOST=127.0.0.1 JARVIS_MDNS=0 JARVIS_NO_BROWSER=1 \
    ADMIN_API_KEY=$admin_key JARVIS_AUTH_ADMIN_TOKEN=$auth_token setsid -f ./jarvisd --home /root/jhome serve >jarvisd.log 2>&1 </dev/null
    for i in \$(seq 60); do curl -sf http://127.0.0.1:7703/health >/dev/null && break; sleep 1; done
    curl -sf http://127.0.0.1:7703/health >/dev/null || { tail -20 jarvisd.log; exit 1; }
    python3 seed-dev.py --home /root/jhome --base-url http://127.0.0.1 --auth-url http://127.0.0.1:7701 --cc-url http://127.0.0.1:7703 --profile minimal >seed.log 2>&1 || { tail -20 seed.log; exit 1; }"
  finish
}

# finish: install the model on the running pod, make an app client, write $ENVF, open the tunnel.
finish() {
  local auth_token
  auth_token=$(cat "$STATE/auth-admin-token")
  say "jarvisd up and seeded; installing $MODEL (download and engine take a while)"
  remote "cd /root && T=\$(curl -sf -X POST http://127.0.0.1:7701/auth/login -H 'Content-Type: application/json' \
      -d '{\"email\":\"test@jarvisautomation.io\",\"password\":\"DevPass123!\"}' | python3 -c 'import json,sys;print(json.load(sys.stdin)[\"access_token\"])') && echo \$T >token &&
    curl -sf -X POST http://127.0.0.1:7704/v1/models/install -H \"Authorization: Bearer \$T\" -H 'Content-Type: application/json' \
      -d '{\"catalog_id\":\"$MODEL\",\"assign\":[\"live\",\"background\"]}'" >"$STATE/install.json" || die "install refused: $(cat "$STATE/install.json")"
  for i in $(seq 360); do  # up to an hour
    if remote "curl -sf http://127.0.0.1:7704/v1/models" | grep -q "\"$MODEL\""; then break; fi
    remote "grep -q 'engine gave up' /root/jarvisd.log" && die "engine won't start: $(remote "grep 'engine gave up' /root/jarvisd.log | tail -1")"
    [ $((i % 6)) = 0 ] && say "still installing ($((i / 6)) min)"
    sleep 10
  done
  remote "curl -sf http://127.0.0.1:7704/v1/models" | grep -q "\"$MODEL\"" || die "$MODEL not serving after an hour (teacher.sh ssh; see /root/jarvisd.log)"
  local creds
  creds=$(remote "curl -sf -X POST http://127.0.0.1:7701/admin/app-clients -H 'X-Jarvis-Admin-Token: $auth_token' -H 'Content-Type: application/json' -d '{\"app_id\":\"teacher-harness\",\"name\":\"teacher harness\"}'")
  umask 077
  python3 - "$creds" "$LPORT" >"$ENVF" <<'PY'
import json, sys
c = json.loads(sys.argv[1])
print(f"INSTALLED_LLM_URL=http://127.0.0.1:{sys.argv[2]}\nINSTALLED_LLM_LABEL=live\nINSTALLED_APP_ID={c['app_id']}\nINSTALLED_APP_KEY={c['key']}")
PY
  tunnel
  say "ready: $MODEL on pod $(pod_id), tunnel :$LPORT, creds $ENVF; the pod removes itself at its --max-hours cap"
}

# swap: the tuned GGUF over the installed catalogue model's file (e.g. teacher.sh up --model
# qwen3.5-9b, then swap); jarvisd's supervisor restarts the engine on it. Make the GGUF with the
# llama.cpp release the pod's engine is (engines/llama-server/bNNNNN): see train.py.
swap() {
  local file=$1 name
  [ -f "$file" ] || die "swap: no file $file"
  name=$(python3 -c "import json,sys;print(next(e['file'] for e in json.load(open(sys.argv[1])) if e['id']==sys.argv[2]))" \
    "$ROOT/internal/modules/llm/models/catalog.json" "$MODEL")
  read -r host port < <($POD addr "$(pod_id)")
  say "uploading $(du -h "$file" | cut -f1) as $name"
  scp -q -i ~/.ssh/id_ed25519 -P "$port" -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR \
    "$file" "root@$host:/root/swap.gguf"
  # mv is atomic (a missing file for a moment makes the engine give up); then the engine's Retry.
  remote "p=\$(find /root/jhome -name '$name' -type f | head -1) && [ -n \"\$p\" ] && mv /root/swap.gguf \"\$p\" && pkill -x llama-server
    T=\$(curl -sf -X POST http://127.0.0.1:7701/auth/login -H 'Content-Type: application/json' \
      -d '{\"email\":\"test@jarvisautomation.io\",\"password\":\"DevPass123!\"}' | python3 -c 'import json,sys;print(json.load(sys.stdin)[\"access_token\"])')
    sleep 5; for e in \$(curl -sf http://127.0.0.1:7704/v1/hardware -H \"Authorization: Bearer \$T\" | grep -o '\"llama-[0-9a-f]*\"' | tr -d '\"' | sort -u); do
      curl -s -X POST http://127.0.0.1:7704/v1/hardware/engines/\$e/retry -H \"Authorization: Bearer \$T\" >/dev/null; done" \
    || die "swap: $name isn't installed on the pod"
  for _ in $(seq 60); do
    curl -sf -m 60 "http://127.0.0.1:$LPORT/v1/models" | grep -q "\"$MODEL\"" && remote "pgrep -x llama-server >/dev/null" && { say "swapped; serving $file"; return; }
    sleep 5
  done
  die "swap: the engine didn't come back (teacher.sh ssh; see /root/jarvisd.log)"
}
case ${1:-} in
  up) shift; up "$@" ;;
  finish) shift; while [ $# -gt 0 ]; do case $1 in --model) MODEL=$2; shift 2 ;; *) die "unknown $1" ;; esac; done; finish ;;
  swap) shift; while [ $# -gt 1 ]; do case $1 in --model) MODEL=$2; shift 2 ;; *) die "unknown $1" ;; esac; done; swap "${1:-}" ;;
  tunnel) tunnel ;;
  status) $POD status "$(pod_id)"; curl -s -m 5 "http://127.0.0.1:$LPORT/v1/models" | head -c 400; echo ;;
  ssh) shift; remote "$@" ;;
  down)
    [ -f "$STATE/tunnel.pid" ] && kill "$(cat "$STATE/tunnel.pid")" 2>/dev/null || true
    $POD terminate "$(pod_id)" && rm -f "$STATE/pod" "$STATE/tunnel.pid" "$ENVF" ;;
  *) echo "usage: teacher.sh up [--model ID] [--max-hours H] | swap [--model ID] FILE.gguf | tunnel | status | ssh | down" >&2; exit 2 ;;
esac
