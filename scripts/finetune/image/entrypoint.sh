#!/usr/bin/env bash
# The job pod's start command. It arms the spend limit before anything else: after
# JOB_MAX_SECONDS the pod removes itself with its own RUNPOD_API_KEY, so a pod stops billing
# even if jarvisd or this box goes away (TM5). PID 1's env holds RUNPOD_POD_ID and the key; an
# SSH session's doesn't, which is why the 11-26 timer never fired (pod.py).
set -u
: "${JOB_MAX_SECONDS:=14400}"
if [ -n "${RUNPOD_POD_ID:-}" ]; then
  # runpodctl is RunPod's, mounted at pod start; the API call is the same mutation without it.
  setsid sh -c "sleep $JOB_MAX_SECONDS; runpodctl remove pod $RUNPOD_POD_ID || curl -sS -X POST \
    -H 'Content-Type: application/json' -H \"Authorization: Bearer \$RUNPOD_API_KEY\" \
    -d '{\"query\":\"mutation { podTerminate(input:{podId:\\\"$RUNPOD_POD_ID\\\"}) }\"}' \
    https://api.runpod.io/graphql" </dev/null >/var/log/watchdog.log 2>&1 &
fi
exec python3 /opt/jarvis-server/scripts/finetune/image/agent.py
