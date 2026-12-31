#!/usr/bin/env bash
# Push the two single-arch jarvisd images and join them into multi-arch tags.
# Usage: scripts/container-publish.sh DIR BASE TAG...
#   DIR holds jarvisd-image-amd64.tar.gz and jarvisd-image-arm64.tar.gz (docker save of
#   jarvisd:release-<arch>). Pushes IMAGE:BASE-amd64 and IMAGE:BASE-arm64, then each IMAGE:TAG
#   as an index of both. IMAGE is $JARVISD_IMAGE (default ghcr.io/alexberardi/jarvisd).
#   Needs a docker login to the registry. Tested by scripts/container-publish-test.sh.
set -euo pipefail

if [ $# -lt 3 ]; then
	echo "usage: $0 DIR BASE TAG..." >&2
	exit 2
fi
DIR=$1
BASE=$2
shift 2
IMAGE=${JARVISD_IMAGE:-ghcr.io/alexberardi/jarvisd}

for arch in amd64 arm64; do
	[ -f "$DIR/jarvisd-image-$arch.tar.gz" ] || {
		echo "no $DIR/jarvisd-image-$arch.tar.gz" >&2
		exit 2
	}
done
# The index joins the digests the pushes stored, never the tags: right after a push the
# registry can still answer a tag with the previous image (main's :dev was republished stale
# on 2026-12-31) and a new digest with "not found", so the join retries until it can read them.
refs=()
for arch in amd64 arm64; do
	gunzip -c "$DIR/jarvisd-image-$arch.tar.gz" | docker load
	docker tag "jarvisd:release-$arch" "$IMAGE:$BASE-$arch"
	out=$(docker push "$IMAGE:$BASE-$arch")
	echo "$out"
	digest=$(grep -oE 'digest: sha256:[0-9a-f]{64}' <<< "$out" | tail -1 | cut -d' ' -f2 || true)
	[ -n "$digest" ] || {
		echo "no digest in the push of $IMAGE:$BASE-$arch" >&2
		exit 1
	}
	refs+=("$IMAGE@$digest")
done
tags=()
for t in "$@"; do
	tags+=(-t "$IMAGE:$t")
done
tries=${PUBLISH_TRIES:-12}
[ "$tries" -ge 1 ] || tries=1
for i in $(seq 1 "$tries"); do
	docker buildx imagetools create "${tags[@]}" "${refs[@]}" && break
	[ "$i" -lt "$tries" ] || {
		echo "could not join ${refs[*]} after $tries tries" >&2
		exit 1
	}
	sleep "${PUBLISH_RETRY_DELAY:-10}"
done
docker buildx imagetools inspect "$IMAGE:$1"
