#!/usr/bin/env bash
# A node adapter training job, run on a GPU pod (docs/llm/SPEC-tuned-models.md §5 B.3-5).
#
#   job.sh JOB_DIR      JOB_DIR/in/job.json and JOB_DIR/in/tools.json in; JOB_DIR/out/ out
#
# job.json: {"student": "qwen3-4b", "hf_base": "Qwen/Qwen3-4B", "teacher": "gemma-4-26b-a4b",
#            "train_per_tool": 12, "heldout_per_tool": 4, "repeats": 3, "epochs": 2, "lr": 1e-4}
# tools.json: the node's tools as it reports them (an array of OpenAI tool definitions).
#
#   job.sh JOB_DIR --from train|adapter   again after a failure in that step or later
#
# Steps, all on this pod, from this checkout:
#  1. An eval sandbox runs the student (the stock catalogue GGUF) as its own local engine; its
#     effective prompt provider and LLM mode are what the node's household will send.
#  2. A teacher jarvisd runs the teacher model; it writes training and held-out requests from
#     the tools (scenarios.py).
#  3. The base is scored on the held-out set (repeats runs each).
#  4. A teacher sandbox, set to the student's prompt and mode, plays the training requests through
#     the teacher; the calls of runs that made the expected call are the examples (build_dataset.py).
#  5. The teacher stops; train.py trains a LoRA on the student's Hugging Face weights; llama.cpp
#     b11457 (the engine's release) converts it to a GGUF LoRA.
#  6. The adapter goes on the eval sandbox's node, applied per request as it will run at home
#     (never merged), and the held-out set runs again. report.py compares the two.
# out/: adapter.gguf, report.json, the scenarios, train.jsonl, job.log; out/status is
# "running <step>", "done" or "failed <step>".
set -euo pipefail
JOB=$(cd "$1" && pwd)
FROM=${3:-} # --from train|adapter: the steps before it already ran (the eval sandbox is still up)
case ${2:-}:$FROM in :|--from:train|--from:adapter) ;; *) echo "usage: job.sh JOB_DIR [--from train|adapter]" >&2; exit 2 ;; esac
ROOT=$(cd "$(dirname "$0")/../../.." && pwd)
IN=$JOB/in OUT=$JOB/out WORK=$JOB/work
mkdir -p "$OUT" "$WORK"
exec > >(tee -a "$OUT/job.log") 2>&1
cfg() { python3 -c "import json,sys; print(json.load(open('$IN/job.json')).get('$1', '$2'))"; }
STUDENT=$(cfg student qwen3-4b) HF_BASE=$(cfg hf_base Qwen/Qwen3-4B) TEACHER=$(cfg teacher gemma-4-26b-a4b)
NTRAIN=$(cfg train_per_tool 12) NHELD=$(cfg heldout_per_tool 4) REPEATS=$(cfg repeats 3)
EPOCHS=$(cfg epochs 2) LR=$(cfg lr 1e-4)
LLAMA_CPP=${LLAMA_CPP:-/opt/llama.cpp}
STEP=start
step() { STEP=$1; echo "running $1" >"$OUT/status"; echo "== $(date -u +%H:%M:%S) $1"; }
trap 'echo "failed $STEP" >"$OUT/status"; echo "== failed in $STEP"' ERR
cd "$ROOT"

json() { python3 -c "import json,sys; d=json.load(sys.stdin); print($1)"; }
login() { # base-url → a superuser token of a seeded instance
  curl -sf -X POST "$1/auth/login" -H 'Content-Type: application/json' \
    -d '{"email":"test@jarvisautomation.io","password":"DevPass123!"}' | json 'd["access_token"]'
}
put() { # url token json-value
  curl -sf -o /dev/null -X PUT "$1" -H "Authorization: Bearer $2" -H 'Content-Type: application/json' -d "{\"value\": $3}"
}
# shellcheck disable=SC1090 # each sandbox writes its own
sbx() { (set +u; source "$ROOT/.sandbox/$1/sandbox.env"; echo "${!2}"); }
engine_with() { # cmdline-pattern: a llama-server whose command line matches is running
  local p
  for p in $(pgrep -x llama-server); do tr '\0' ' ' </proc/"$p"/cmdline | grep -q -- "$1" && return 0; done
  return 1
}
score() { # sandbox dir: the held-out set, REPEATS runs each
  mkdir -p "$2/runs"
  "$ROOT/.sandbox/$1/pipeline" run --sandbox "$1" --repeat "$REPEATS" --json --out "$2/runs" \
    "$OUT/scenarios/heldout.json" >"$2/summary.json" || true # a failed scenario is a score, not an error
  python3 -c "import json,sys; s=json.load(open(sys.argv[1])); print(sum(x['passed'] for x in s), '/', sum(x['runs'] for x in s))" "$2/summary.json"
}
until_ok() { # tries seconds cmd... : until cmd succeeds
  local n=$1 s=$2; shift 2
  for _ in $(seq "$n"); do "$@" >/dev/null 2>&1 && return 0; sleep "$s"; done
  return 1
}

if [ -z "$FROM" ]; then
step "eval sandbox: the student"
scripts/sandbox up --name eval --offset 10000 --llm none
EV_LLM=$(sbx eval SBX_LLM) EV_AUTH=$(sbx eval SBX_AUTH) EV_ADMIN=$(sbx eval SBX_ADMIN) EV_NODE=$(sbx eval SBX_NODE_ID)
T=$(login "$EV_AUTH")
put "$EV_LLM/settings/llm.background.engine" "$T" '"shared"'
put "$EV_LLM/settings/llm.live.parallel" "$T" 1
put "$EV_LLM/settings/llm.live.engine" "$T" '"local"'
curl -sf -X POST "$EV_LLM/v1/models/install" -H "Authorization: Bearer $T" -H 'Content-Type: application/json' \
  -d "{\"catalog_id\":\"$STUDENT\",\"assign\":[\"live\"]}" >/dev/null
until_ok 240 5 sh -c "'$ROOT/.sandbox/eval/pipeline' say --sandbox eval --tools none 'hello' | grep -q '‹'" \
  || { echo "the student never answered"; false; }
curl -sf "$EV_ADMIN/api/prompt-provider" -H "Authorization: Bearer $T" >"$WORK/mode.json"
PROVIDER=$(json 'd["effective"]' <"$WORK/mode.json") TC=$(json 'd["tool_calling"]["effective"]' <"$WORK/mode.json")
TH=$(json 'd["thinking_switch"]["effective"]' <"$WORK/mode.json")
echo "student $STUDENT: prompt $PROVIDER, tools $TC, thinking $TH"

step "teacher jarvisd"
# As scripts/finetune's teacher pod: legacy per-module ports on loopback (7701 auth, 7704 llm).
CGO_ENABLED=0 go build -o "$WORK/jarvisd" ./cmd/jarvisd
mkdir -p "$WORK/teacher"
ADMIN_TOKEN=$(head -c 18 /dev/urandom | base64 | tr -d '/+=')
(cd "$WORK" && JARVIS_LEGACY_PORTS=1 JARVIS_HOST=127.0.0.1 JARVIS_MDNS=0 JARVIS_NO_BROWSER=1 \
  ADMIN_API_KEY=$(head -c 18 /dev/urandom | base64 | tr -d '/+=') JARVIS_AUTH_ADMIN_TOKEN=$ADMIN_TOKEN \
  setsid -f ./jarvisd --home "$WORK/teacher" serve >"$WORK/teacher.log" 2>&1 </dev/null)
until_ok 60 1 curl -sf http://127.0.0.1:7703/health
python3 scripts/seed-dev.py --home "$WORK/teacher" --base-url http://127.0.0.1 --auth-url http://127.0.0.1:7701 \
  --cc-url http://127.0.0.1:7703 --profile minimal >"$WORK/teacher-seed.log" 2>&1
TT=$(login http://127.0.0.1:7701)
curl -sf -X POST http://127.0.0.1:7704/v1/models/install -H "Authorization: Bearer $TT" -H 'Content-Type: application/json' \
  -d "{\"catalog_id\":\"$TEACHER\",\"assign\":[\"live\",\"background\"]}" >/dev/null
CREDS=$(curl -sf -X POST http://127.0.0.1:7701/admin/app-clients -H "X-Jarvis-Admin-Token: $ADMIN_TOKEN" \
  -H 'Content-Type: application/json' -d '{"app_id":"node-job","name":"node adapter job"}')
JARVIS_APP_ID=$(echo "$CREDS" | json 'd["app_id"]') JARVIS_APP_KEY=$(echo "$CREDS" | json 'd["key"]')
export JARVIS_APP_ID JARVIS_APP_KEY
(umask 077; printf 'INSTALLED_LLM_URL=http://127.0.0.1:7704\nINSTALLED_LLM_LABEL=live\nINSTALLED_APP_ID=%s\nINSTALLED_APP_KEY=%s\n' \
  "$JARVIS_APP_ID" "$JARVIS_APP_KEY" >"$WORK/teacher.env")
until_ok 360 10 sh -c "curl -sf -H 'X-Jarvis-App-Id: $JARVIS_APP_ID' -H 'X-Jarvis-App-Key: $JARVIS_APP_KEY' \
  http://127.0.0.1:7704/v1/models | grep -q '\"$TEACHER\"'" || { echo "the teacher never came up"; false; }

step "scenarios"
cp "$IN/tools.json" "$OUT/tools.json"
python3 scripts/finetune/nodejob/scenarios.py --tools "$OUT/tools.json" --llm http://127.0.0.1:7704 \
  --out "$OUT/scenarios" --train "$NTRAIN" --heldout "$NHELD"

step "base score"
echo "base: $(score eval "$WORK/base")"

step "teacher answers"
JARVIS_HARNESS_ENV=$WORK/teacher.env scripts/sandbox up --name teach --offset 20000 --llm shared
TE_CC=$(sbx teach SBX_CC) TE_AUTH=$(sbx teach SBX_AUTH)
TS=$(login "$TE_AUTH")
# The teacher answers the student's prompt, in the student's mode: the examples are the student's requests.
put "$TE_CC/settings/llm.prompt_provider" "$TS" "\"$PROVIDER\""
put "$TE_CC/settings/llm.tool_calling" "$TS" "\"$TC\""
put "$TE_CC/settings/llm.thinking_switch" "$TS" "\"$TH\""
mkdir -p "$WORK/teach-runs"
"$ROOT/.sandbox/teach/pipeline" run --sandbox teach --json --out "$WORK/teach-runs" "$OUT/scenarios/train.json" \
  >"$WORK/teach-summary.json" || true
python3 scripts/finetune/build_dataset.py --pipeline "$WORK/teach-runs" --out "$OUT/train.jsonl"
N=$(wc -l <"$OUT/train.jsonl")
echo "$N training examples"
[ "$N" -ge 20 ] || { echo "too few examples to train on"; false; }

fi

if [ "$FROM" != adapter ]; then
step "train"
scripts/sandbox down --name teach --purge || true # gone already on a --from train
pkill -x -f "./jarvisd --home $WORK/teacher serve" || true # it stops its engines on the way out
until_ok 60 2 sh -c "! curl -sf http://127.0.0.1:7703/health" && until_ok 60 2 bash -c "$(declare -f engine_with); ! engine_with '-m $WORK/teacher/'"
export HF_HUB_ENABLE_HF_TRANSFER=1
hf download "$HF_BASE" --local-dir "$WORK/base" >/dev/null
TEMPLATE=$(python3 -c "import json,sys; print(next(e['chat_template'] for e in json.load(open(sys.argv[1])) if e['id']==sys.argv[2]))" \
  internal/modules/llm/models/catalog.json "$STUDENT")
FOLD=$(python3 -c "import json,sys; print('--fold' if next(e.get('fold_system_messages') for e in json.load(open(sys.argv[1])) if e['id']==sys.argv[2]) else '')" \
  internal/modules/llm/models/catalog.json "$STUDENT")
PYTORCH_CUDA_ALLOC_CONF=expandable_segments:True python3 scripts/finetune/train.py --model "$WORK/base" \
  --template "internal/modules/llm/models/templates/$TEMPLATE" $FOLD --data "$OUT/train.jsonl" \
  --epochs "$EPOCHS" --lr "$LR" --no-merge --out "$WORK/lora"
python3 "$LLAMA_CPP/convert_lora_to_gguf.py" --base "$WORK/base" --outtype f16 --outfile "$OUT/adapter.gguf" "$WORK/lora"

fi

step "adapter score"
EV_NODE=$(sbx eval SBX_NODE_ID)
DB=$ROOT/.sandbox/eval/home/jarvis.db
SHA=$(sqlite3 "$DB" "SELECT json_extract(files, '\$[0].sha256') FROM llm_models WHERE id = '$STUDENT'")
mkdir -p "$ROOT/.sandbox/eval/home/adapters"
cp "$OUT/adapter.gguf" "$ROOT/.sandbox/eval/home/adapters/$EV_NODE.gguf"
sqlite3 "$DB" "INSERT OR REPLACE INTO cc_node_adapters (node_id, base_sha256, path) VALUES ('$EV_NODE', '$SHA', '$ROOT/.sandbox/eval/home/adapters/$EV_NODE.gguf')"
# The engine restarts with the adapter on its next reconcile.
until_ok 60 5 bash -c "$(declare -f engine_with); engine_with '--lora .*/eval/home/adapters/'" \
  || { echo "the engine never loaded the adapter"; false; }
until_ok 120 5 sh -c "'$ROOT/.sandbox/eval/pipeline' say --sandbox eval --tools none 'hello' | grep -q '‹'"
echo "adapter: $(score eval "$WORK/adapter")"
python3 scripts/finetune/nodejob/report.py "$WORK/base" "$WORK/adapter" >"$OUT/report.json"
cat "$OUT/report.json"
scripts/sandbox down --name eval --purge
echo 'done' >"$OUT/status"
echo "== $(date -u +%H:%M:%S) done"
