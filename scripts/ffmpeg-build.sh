#!/usr/bin/env bash
# Builds the cut-down ffmpeg porch-feed decodes camera video with (docs/cc/porch-feed.md D1, D5):
# H.264 in on a pipe (jarvisd's own camera connection feeds it, so ffmpeg never sees a camera
# address or password), raw frames out on a pipe. Nothing else: no network, no encoders but
# rawvideo, no audio, no devices, no libraries found on the build machine
# (--disable-autodetect), and never --enable-gpl or --enable-nonfree, so the result is LGPL-2.1+.
#
#   scripts/ffmpeg-build.sh OUTDIR            # downloads and verifies the pinned source
#   FFMPEG_SRC=/path/ffmpeg-8.0.1.tar.xz scripts/ffmpeg-build.sh OUTDIR
#
# Writes OUTDIR/ffmpeg-<version>-<os>-<arch>.tar.gz: one top directory holding ffmpeg, the LGPL
# text and BUILD.txt (source URL, sha256 and the exact configure line: what the LGPL asks a
# distributor to make available). Needs a C compiler, make and nasm on PATH (x86 only; without
# it H.264 decoding is several times slower, so the build refuses rather than silently degrade).
set -euo pipefail

VERSION=8.0.1
URL="https://ffmpeg.org/releases/ffmpeg-$VERSION.tar.xz"
# Verified 2026-12-06 against the FFmpeg release signing key FCF986EA15E6E293A5644F10B4322F04D67658D8.
SHA256=05ee0b03119b45c0bdb4df654b96802e909e0a752f72e4fe3794f487229e5a41

# shellcheck disable=SC2054 # the commas are inside ffmpeg flags (--enable-protocol=file,pipe)
CONFIGURE=(
	--disable-everything --disable-autodetect --disable-doc --disable-debug
	--disable-ffplay --disable-ffprobe --disable-avdevice --disable-swresample
	--enable-static --disable-shared
	--disable-network
	--enable-protocol=file,pipe
	--enable-demuxer=h264
	--enable-decoder=h264
	--enable-parser=h264
	--enable-filter=fps,scale,format,null
	--enable-encoder=rawvideo
	--enable-muxer=rawvideo
)

out=${1:?usage: scripts/ffmpeg-build.sh OUTDIR}
mkdir -p -- "$out"
out=$(cd -- "$out" && pwd)

os=$(uname -s | tr '[:upper:]' '[:lower:]')
case "$(uname -m)" in
x86_64 | amd64) arch=amd64 ;;
aarch64 | arm64) arch=arm64 ;;
*) echo "ffmpeg-build: unsupported machine $(uname -m)" >&2; exit 1 ;;
esac
case "$os" in mingw* | msys* | cygwin*) os=windows ;; esac
if [[ $arch == amd64 ]] && ! command -v nasm >/dev/null; then
	echo "ffmpeg-build: nasm is not on PATH (apt install nasm / brew install nasm)" >&2
	exit 1
fi

work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT

src=${FFMPEG_SRC:-}
if [[ -z $src ]]; then
	src="$work/ffmpeg-$VERSION.tar.xz"
	curl -fsSL -o "$src" "$URL"
fi
got=$( (sha256sum "$src" 2>/dev/null || shasum -a 256 "$src") | cut -d' ' -f1)
if [[ $got != "$SHA256" ]]; then
	echo "ffmpeg-build: $src has sha256 $got, want $SHA256" >&2
	exit 1
fi

tar -xJf "$src" -C "$work"
name="ffmpeg-$VERSION-$os-$arch"
dest="$work/$name"
mkdir -p "$dest"
(
	cd "$work/ffmpeg-$VERSION"
	./configure --prefix="$work/prefix" "${CONFIGURE[@]}" >"$work/configure.log" ||
		{ tail -30 "$work/configure.log" ffbuild/config.log >&2; exit 1; }
	if grep -qE '^(CONFIG_GPL|CONFIG_NONFREE)=yes' ffbuild/config.mak; then
		echo "ffmpeg-build: configure enabled GPL or nonfree code" >&2
		exit 1
	fi
	exe=ffmpeg
	[[ $os == windows ]] && exe=ffmpeg.exe # make's target carries the suffix there too
	make -j"$( (nproc || sysctl -n hw.ncpu) 2>/dev/null)" "$exe" >"$work/make.log" 2>&1 ||
		{ tail -40 "$work/make.log" >&2; exit 1; }
	cp "$exe" "$dest/"
	cp COPYING.LGPLv2.1 "$dest/LICENSE"
)
{
	echo "FFmpeg $VERSION, built for porch-feed (jarvis-server scripts/ffmpeg-build.sh). LGPL-2.1-or-later."
	echo "Source: $URL"
	echo "Source sha256: $SHA256"
	echo "Configure: ./configure ${CONFIGURE[*]}"
} >"$dest/BUILD.txt"

# Smoke test: it runs, and the build is what we asked for.
"$dest/ffmpeg" -hide_banner -version | grep -q -- '--disable-everything'
if "$dest/ffmpeg" -hide_banner -version | grep -qE -- '--enable-(gpl|nonfree)'; then
	echo "ffmpeg-build: the binary reports GPL or nonfree" >&2
	exit 1
fi

tar -czf "$out/$name.tar.gz" -C "$work" "$name"
echo "$out/$name.tar.gz"
