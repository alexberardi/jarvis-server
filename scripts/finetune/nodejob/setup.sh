#!/usr/bin/env bash
# What a node adapter job needs on top of a CUDA PyTorch image (runpod/pytorch, Ubuntu 24.04): Go to
# build jarvisd and the pipeline driver from this checkout, the trainer's Python packages, and
# llama.cpp b11457's converter (the engine's release: its tensor names are the ones the engine reads).
set -euo pipefail
ROOT=$(cd "$(dirname "$0")/../../.." && pwd)
GO_VERSION=$(sed -n 's/^go //p' "$ROOT/go.mod")
export PIP_BREAK_SYSTEM_PACKAGES=1 DEBIAN_FRONTEND=noninteractive
apt-get -qq update && apt-get -qq install -y sqlite3 git curl >/dev/null
[ -x /usr/local/go/bin/go ] || curl -fsSL "https://go.dev/dl/go$GO_VERSION.linux-amd64.tar.gz" | tar -C /usr/local -xz
ln -sf /usr/local/go/bin/go /usr/local/bin/go
# The versions of the 2026-12-01 image build (TM9: pinned); change them with a job run to prove them.
pip install -q transformers==5.25.0 peft==0.22.0 accelerate==1.16.0 huggingface_hub==2.5.0 hf_transfer==0.1.9 \
  sentencepiece==0.2.3 protobuf==7.36.2 pillow==13.0.0 safetensors==0.8.0
python3 -c "import torchvision" 2>/dev/null || pip install -q "torchvision==0.23.*"
[ -d /opt/llama.cpp ] || git clone -q --depth 1 --branch b11457 https://github.com/ggml-org/llama.cpp /opt/llama.cpp
pip install -q /opt/llama.cpp/gguf-py
"$ROOT/scripts/fetch-sherpa-libs.sh" >/dev/null
echo "setup done"
