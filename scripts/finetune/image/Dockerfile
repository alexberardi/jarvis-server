# The node adapter job's pod image (docs/llm/SPEC-tuned-models.md TM9): this checkout, its Go
# builds warmed, the trainer's packages and llama.cpp b11457's converter, on RunPod's CUDA
# PyTorch base. jarvisd creates the pod from ghcr.io/alexberardi/jarvis-finetune:<tag> and talks
# to agent.py on port 8000. Built by .github/workflows/finetune-image.yml, never in PR CI.
FROM runpod/pytorch:2.2.0-cu1281-torch280-ubuntu2404
COPY . /opt/jarvis-server
WORKDIR /opt/jarvis-server
RUN scripts/finetune/nodejob/setup.sh \
 && CGO_ENABLED=0 go build -o /dev/null ./cmd/jarvisd ./tools/pipeline \
 && pip freeze >/opt/pip-freeze.txt
ENTRYPOINT ["/opt/jarvis-server/scripts/finetune/image/entrypoint.sh"]
