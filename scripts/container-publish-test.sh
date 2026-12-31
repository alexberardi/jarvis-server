#!/usr/bin/env bash
# Test scripts/container-publish.sh with a fake docker that logs its arguments.
set -uo pipefail
ROOT=$(cd "$(dirname "$0")/.." && pwd)
t=$(mktemp -d)
trap 'rm -rf "$t"' EXIT
mkdir -p "$t/bin" "$t/img"
cat > "$t/bin/docker" <<'FAKE'
#!/usr/bin/env bash
echo "$*" >> "$LOG"
if [ "$1" = load ]; then
	cat > /dev/null
fi
# A push prints the digest it stored (NODIGEST: as if it printed none).
if [ "$1" = push ] && [ -z "${NODIGEST:-}" ]; then
	case "$2" in *-amd64) d=$(printf 'a%.0s' {1..64}) ;; *) d=$(printf 'b%.0s' {1..64}) ;; esac
	echo "${2##*:}: digest: sha256:$d size: 856"
fi
# The join fails CREATE_FAILS times first (the registry not serving the new digests yet).
if [ "$1 $2" = "buildx imagetools" ] && [ "$3" = create ]; then
	n=$(( $(cat "$COUNT" 2>/dev/null || echo 0) + 1 )); echo "$n" > "$COUNT"
	[ "$n" -gt "${CREATE_FAILS:-0}" ] || exit 1
fi
exit 0
FAKE
chmod +x "$t/bin/docker"
PATH="$t/bin:$PATH"
export LOG=$t/log COUNT=$t/count JARVISD_IMAGE=example/jarvisd PUBLISH_RETRY_DELAY=0
for arch in amd64 arm64; do
	echo x | gzip > "$t/img/jarvisd-image-$arch.tar.gz"
done
fail=0
want() {
	printf '%s\n' load "tag jarvisd:release-amd64 example/jarvisd:$1-amd64" "push example/jarvisd:$1-amd64" \
		load "tag jarvisd:release-arm64 example/jarvisd:$1-arm64" "push example/jarvisd:$1-arm64" "$2" \
		"buildx imagetools inspect example/jarvisd:$1"
}
: > "$LOG"
if ! "$ROOT/scripts/container-publish.sh" "$t/img" v1.2.3 v1.2.3 latest > /dev/null ||
	[ "$(cat "$LOG")" != "$(want v1.2.3 "buildx imagetools create -t example/jarvisd:v1.2.3 -t example/jarvisd:latest example/jarvisd@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa example/jarvisd@sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb")" ]; then
	echo "FAIL: release"; fail=1
fi
: > "$LOG"
if ! "$ROOT/scripts/container-publish.sh" "$t/img" dev dev > /dev/null ||
	[ "$(cat "$LOG")" != "$(want dev "buildx imagetools create -t example/jarvisd:dev example/jarvisd@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa example/jarvisd@sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb")" ]; then
	echo "FAIL: dev"; fail=1
fi
: > "$LOG"
rm "$t/img/jarvisd-image-arm64.tar.gz"
"$ROOT/scripts/container-publish.sh" "$t/img" dev dev > /dev/null 2>&1
if [ $? -ne 2 ] || [ -s "$LOG" ]; then echo "FAIL: missing arm64"; fail=1; fi
: > "$LOG"
echo x | gzip > "$t/img/jarvisd-image-arm64.tar.gz"
"$ROOT/scripts/container-publish.sh" "$t/img" dev > /dev/null 2>&1
if [ $? -ne 2 ] || [ -s "$LOG" ]; then echo "FAIL: usage"; fail=1; fi
# The join is retried until the registry serves the pushed digests, then given up on.
: > "$LOG"; rm -f "$COUNT"
if ! CREATE_FAILS=2 "$ROOT/scripts/container-publish.sh" "$t/img" dev dev > /dev/null 2>&1 ||
	[ "$(grep -c 'imagetools create' "$LOG")" != 3 ]; then
	echo "FAIL: retry"; fail=1
fi
: > "$LOG"; rm -f "$COUNT"
if CREATE_FAILS=99 PUBLISH_TRIES=3 "$ROOT/scripts/container-publish.sh" "$t/img" dev dev > /dev/null 2>&1 ||
	[ "$(grep -c 'imagetools create' "$LOG")" != 3 ] || grep -q 'imagetools inspect' "$LOG"; then
	echo "FAIL: give up"; fail=1
fi
# A push without a digest stops the publish before anything is joined.
: > "$LOG"; rm -f "$COUNT"
if NODIGEST=1 "$ROOT/scripts/container-publish.sh" "$t/img" dev dev > /dev/null 2> "$t/err" || grep -q imagetools "$LOG" ||
	! grep -q 'no digest in the push' "$t/err"; then
	echo "FAIL: no digest"; fail=1
fi
exit "$fail"
