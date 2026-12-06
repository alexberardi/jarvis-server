package engine

// KindFFmpeg is the cut-down, LGPL ffmpeg porch-feed decodes camera video with
// (docs/cc/porch-feed.md D1, D5): H.264 in on a pipe, raw frames out. Built by
// scripts/ffmpeg-build.sh and published as this repo's release engines-ffmpeg-<version>. Not in
// Kinds: it is no inference engine, has only a CPU build, and the hardware page doesn't list it.
const KindFFmpeg Kind = "ffmpeg"

// Global setting keys for ffmpeg (D5: the download base URL is a setting so the install is
// tested against a local server before anything is published).
const (
	KeyFFmpegBaseURL = "cameras.ffmpeg_base_url"
	KeyFFmpegPath    = "cameras.ffmpeg_path"
)

// ffmpegRelease pins the published builds. shortcut: no assets until the first
// engines-ffmpeg release is published; until then cameras.ffmpeg_path names a local build.
var ffmpegRelease = Release{
	Kind: KindFFmpeg, Build: "8.0.1", TagPrefix: "engines-ffmpeg-",
	DefaultBaseURL: "https://github.com/alexberardi/jarvis-server/releases/download",
	Assets:         map[Platform]map[Flavour][]Asset{},
}

func init() { Releases[KindFFmpeg] = ffmpegRelease }
