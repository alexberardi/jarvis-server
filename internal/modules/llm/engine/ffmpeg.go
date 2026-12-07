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

// ffmpegRelease pins the published builds (.github/workflows/ffmpeg-builds.yml, release
// engines-ffmpeg-8.0.1). No Intel Mac build: cameras.ffmpeg_path names a local ffmpeg there.
var ffmpegRelease = Release{
	Kind: KindFFmpeg, Build: "8.0.1", TagPrefix: "engines-ffmpeg-",
	DefaultBaseURL: "https://github.com/alexberardi/jarvis-server/releases/download",
	Assets: map[Platform]map[Flavour][]Asset{
		{"linux", "amd64"}:   {FlavourCPU: {{"ffmpeg-8.0.1-linux-amd64.tar.gz", 1268451, "36e9535079a6715816c6aabd497711a506f7e766a311d9e5bd3c34fbab84a8c3"}}},
		{"linux", "arm64"}:   {FlavourCPU: {{"ffmpeg-8.0.1-linux-arm64.tar.gz", 1260150, "7bca1ae76433260b842d7c5453824d8add74a0860c950d5e9055fcd6d9ae7411"}}},
		{"darwin", "arm64"}:  {FlavourCPU: {{"ffmpeg-8.0.1-darwin-arm64.tar.gz", 1428867, "fd2e9de5c3998c56c79ca96240350408c94e257b51cccfa980fb5c4b7db6312f"}}},
		{"windows", "amd64"}: {FlavourCPU: {{"ffmpeg-8.0.1-windows-amd64.tar.gz", 1738746, "405c03d93f62f77be2002577da4eaa8ae35e941199348295dc89011a071d1da0"}}},
	},
}

func init() { Releases[KindFFmpeg] = ffmpegRelease }
