#!/usr/bin/env bash
# Run a node adapter job on a RunPod pod by hand, from this checkout (jarvisd launches it in slice 3).
#
#   launch.sh up JOB_DIR [--max-hours H]   JOB_DIR/in/{job.json,tools.json}: create a pod, upload, start
#   launch.sh status JOB_DIR               the job's status line and the last of its log
#   launch.sh fetch JOB_DIR                copy the pod's out/ to JOB_DIR/out
#   launch.sh down JOB_DIR                 terminate the pod
# The pod removes itself after --max-hours (default 4) from inside, so a lost session can't leave
# it billing (pod.py).
set -euo pipefail
ROOT=$(cd "$(dirname "$0")/../../.." && pwd)
POD="python3 $ROOT/scripts/finetune/pod.py"
cmd=${1:-} JOB=${2:-}
[ -n "$JOB" ] && [ -d "$JOB" ] || { echo "usage: launch.sh up|status|fetch|down JOB_DIR" >&2; exit 2; }
shift 2
pod() { cat "$JOB/pod"; }
SSHO=(-i ~/.ssh/id_ed25519 -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR)
case $cmd in
  up)
    hours=4
    [ "${1:-}" = --max-hours ] && hours=$2
    [ ! -f "$JOB/pod" ] || { echo "a pod is recorded already: $(pod)" >&2; exit 1; }
    $POD create node-adapter-job --disk 120 --max-hours "$hours" >"$JOB/pod"
    read -r host port < <($POD addr "$(pod)")
    # The checkout as committed plus local changes, without build output or sandboxes.
    (cd "$ROOT" && git ls-files -co --exclude-standard -z | tar --null -T - -czf - ) |
      ssh "${SSHO[@]}" -p "$port" "root@$host" "mkdir -p /opt/jarvis-server /job && tar -C /opt/jarvis-server -xzf -"
    scp -q "${SSHO[@]}" -P "$port" -r "$JOB/in" "root@$host:/job/"
    ssh "${SSHO[@]}" -p "$port" "root@$host" "cd /opt/jarvis-server && setsid -f bash -c \
      'scripts/finetune/nodejob/setup.sh && scripts/finetune/nodejob/job.sh /job' >/job/run.log 2>&1 </dev/null"
    echo "pod $(pod) started; launch.sh status $JOB" ;;
  status) $POD ssh "$(pod)" "cat /job/out/status 2>/dev/null || echo setup; tail -5 /job/run.log" ;;
  fetch)
    read -r host port < <($POD addr "$(pod)")
    mkdir -p "$JOB/out" && scp -q "${SSHO[@]}" -P "$port" -r "root@$host:/job/out/." "$JOB/out/" ;;
  down) $POD terminate "$(pod)" && rm -f "$JOB/pod" ;;
  *) echo "usage: launch.sh up|status|fetch|down JOB_DIR" >&2; exit 2 ;;
esac
