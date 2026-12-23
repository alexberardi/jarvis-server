#!/usr/bin/env bash
# scripts/lib/mobile.sh on each host the Android lanes run on: Linux x86_64 (KVM) and macOS arm64
# (the Hypervisor framework). A fake uname and a fake SDK stand in for the host: the emulator's
# ABI, its system image (and the Play image of the real push lane) and the cached APK's name must
# follow the host, and the adb reverse tunnels must work in macOS's bash 3.2 too.
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
fail=0
err() { echo "mobile-host: $*" >&2; fail=1; }
T=$(mktemp -d "${TMPDIR:-/tmp}/mobile-host.XXXXXX")
trap 'rm -rf "$T"' EXIT

# A fake SDK with both ABIs' images, and a fake home whose jarvis-pixel8 AVD names the x86_64 one.
SDK=$T/sdk
for d in google_apis/x86_64 google_apis/arm64-v8a google_apis_playstore/x86_64 google_apis_playstore/arm64-v8a; do
  mkdir -p "$SDK/system-images/android-36/$d"
done
mkdir -p "$T/home/.android/avd/jarvis-pixel8.avd"
echo 'image.sysdir.1=system-images/android-36/google_apis/x86_64/' >"$T/home/.android/avd/jarvis-pixel8.avd/config.ini"

# probe BASH OS MACHINE prints what mobile.sh decides on that host, one KEY=VALUE per line.
probe() {
  local sh=$1 os=$2 machine=$3 bin=$T/bin-$2-$3
  mkdir -p "$bin"
  # shellcheck disable=SC2016 # $1 is the fake uname's argument
  printf '#!/bin/sh\ncase $1 in -m) echo %s ;; *) echo %s ;; esac\n' "$machine" "$os" >"$bin/uname"
  chmod +x "$bin/uname"
  # shellcheck disable=SC2016 # expanded by the probed shell
  PATH=$bin:$PATH HOME=$T/home ANDROID_HOME=$SDK XDG_CACHE_HOME=$T/cache ROOT=$ROOT "$sh" -c '
    set -euo pipefail
    say() { :; }; die() { echo "die: $*"; exit 1; }
    . "$ROOT/scripts/lib/mobile.sh"
    echo "ABI=$ABI"
    echo "IMAGE=$(system_image)"
    echo "PLAY=$(play_image)"
    echo "APK=$(basename "$(apk_path 0123456789ab)")"
    SBX_CONFIG=http://127.0.0.1:17700 SBX_AUTH=http://127.0.0.1:17701 SBX_LOGS=http://127.0.0.1:17700/logs
    SBX_CC=http://127.0.0.1:17700/cc SBX_LLM=$SBX_CONFIG SBX_WHISPER=$SBX_CONFIG SBX_TTS=$SBX_CONFIG
    SBX_NOTIFICATIONS=$SBX_CONFIG SBX_RECIPES=$SBX_CONFIG SBX_OCR=$SBX_CONFIG SBX_ADMIN=$SBX_CONFIG
    JARVIS_PORT_OFFSET=10000
    echo "REVERSE=$(reverse_pairs | tr "\n" " ")"
  '
}

expect() { # OUT KEY WANT
  local got
  got=$(sed -n "s/^$2=//p" <<<"$1")
  [ "$got" = "$3" ] || err "$HOST: $2 is '$got', want '$3'"
}

REVERSE='tcp:17700=tcp:17700 tcp:17701=tcp:17701 tcp:11884=tcp:11884 tcp:19883=tcp:19883 tcp:7700=tcp:17700 '

check_host() { # BASH OS MACHINE ABI
  local out
  HOST="$2 $3 ($1)"
  out=$(probe "$1" "$2" "$3") || { err "$HOST: sourcing mobile.sh failed: $out"; return; }
  expect "$out" ABI "$4"
  expect "$out" IMAGE "system-images;android-36;google_apis;$4"
  expect "$out" PLAY "system-images/android-36/google_apis_playstore/$4"
  expect "$out" APK "jarvis-mobile-0123456789ab-$4-r1.apk"
  expect "$out" REVERSE "$REVERSE"
}

check_host bash Linux x86_64 x86_64
check_host bash Darwin arm64 arm64-v8a
check_host bash Linux aarch64 arm64-v8a
# macOS's own bash is 3.2: no associative arrays, no {fd} redirections.
if [ -x /bin/bash ] && [ "$(/bin/bash -c 'echo ${BASH_VERSINFO[0]}')" -lt 4 ]; then
  check_host /bin/bash Darwin arm64 arm64-v8a
fi

# check_java OUTPUT WANT: java17 with a JAVA_HOME whose java prints OUTPUT ends in WANT (ok or die).
check_java() {
  local jh=$T/jdk-$RANDOM got
  mkdir -p "$jh/bin"
  printf '#!/bin/sh\ncat >&2 <<"OUT"\n%s\nOUT\n' "$1" >"$jh/bin/java"
  chmod +x "$jh/bin/java"
  # shellcheck disable=SC2016 # expanded by the probed shell
  got=$(JAVA_HOME=$jh HOME=$T/home ANDROID_HOME=$SDK XDG_CACHE_HOME=$T/cache ROOT=$ROOT bash -c '
    set -euo pipefail
    say() { :; }; die() { echo die; exit 1; }
    . "$ROOT/scripts/lib/mobile.sh"
    java17 && echo ok
  ') || true
  [ "$got" = "$2" ] || err "java17 with java -version '$1': got '$got', want '$2'"
}
check_java 'openjdk version "17.0.9" 2023-10-17' ok
check_java 'Picked up JAVA_TOOL_OPTIONS: -Dx=y
openjdk version "21.0.1" 2023-10-17' ok
check_java 'openjdk version "1.8.0_392"' die
check_java 'openjdk version "11.0.21" 2023-10-17' die
# macOS's /usr/bin/java with no JDK installed.
check_java 'The operation couldn'"'"'t be completed. Unable to locate a Java Runtime.' die

# build_lock without flock (macOS): the lock directory. An unwritable cache dies at once with the
# reason, instead of waiting forever for a build that is not there.
nf=$T/bin-noflock
mkdir -p "$nf"
for c in mkdir cat sleep rm sh; do ln -s "$(command -v "$c")" "$nf/$c"; done
lock() { # XDG_CACHE_HOME → build_lock; build_unlock; prints what it said, exit code its own
  # shellcheck disable=SC2016 # expanded by the probed shell
  timeout 10 env HOME="$T/home" ANDROID_HOME="$SDK" XDG_CACHE_HOME="$1" ROOT="$ROOT" NF="$nf" bash -c '
    set -euo pipefail
    say() { echo "say: $*"; }; die() { echo "die: $*"; exit 1; }
    . "$ROOT/scripts/lib/mobile.sh"
    mkdir -p "$CACHE"
    PATH=$NF
    build_lock; [ -f "$CACHE/build.lock.d/pid" ] && echo locked
    build_unlock; [ ! -e "$CACHE/build.lock.d" ] && echo unlocked
  ' 2>&1
}
got=$(lock "$T/lockcache") || err "build_lock, writable cache: exit $?: $got"
[ "$got" = "locked
unlocked" ] || err "build_lock, writable cache: got '$got'"
mkdir -p "$T/rocache/jarvis-harness/mobile"
chmod 555 "$T/rocache/jarvis-harness/mobile"
if [ -w "$T/rocache/jarvis-harness/mobile" ]; then
  echo "mobile-host: skipping the read-only cache check (running as root)" >&2
else
  rc=0
  got=$(lock "$T/rocache") || rc=$?
  if [ "$rc" != 1 ] || ! grep -q "die: .*$T/rocache/jarvis-harness/mobile.* not writable" <<<"$got"; then
    err "build_lock, read-only cache: exit $rc (124 = waited), got '$got'"
  fi
fi
chmod 755 "$T/rocache/jarvis-harness/mobile"

[ "$fail" = 0 ] && echo "mobile-host: ok"
exit "$fail"
