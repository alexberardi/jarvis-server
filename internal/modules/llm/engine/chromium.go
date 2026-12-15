package engine

// KindChromium is the headless Chromium jarvisd browses with for members when none of their
// computers can (docs/decisions/2026-12-14-server-browser.md): Chrome for Testing's
// chrome-headless-shell, pinned like an engine. Not in Kinds: it is no inference engine, has only
// a CPU build, and the hardware page doesn't list it. The kind is the binary's own name, so the
// archive's chrome-headless-shell-<platform>/chrome-headless-shell lands where binPath looks.
const KindChromium Kind = "chrome-headless-shell"

// Global setting keys for the server browser's Chromium.
const (
	KeyChromiumBaseURL = "browser.chromium_base_url"
	KeyChromiumPath    = "browser.chromium_path"
)

// chromiumRelease pins Chrome for Testing's stable chrome-headless-shell (sizes and hashes
// measured from its downloads; Google publishes no checksums). Its URLs are
// <base>/<version>/<platform>/chrome-headless-shell-<platform>.zip, so the asset names carry the
// platform directory. To move to a newer build, take the version and URLs from
// https://googlechromelabs.github.io/chrome-for-testing/last-known-good-versions-with-downloads.json
// and measure each zip's size and sha256 again.
var chromiumRelease = Release{
	Kind: KindChromium, Build: "159.0.8154.59", TagPrefix: "",
	DefaultBaseURL: "https://storage.googleapis.com/chrome-for-testing-public",
	Assets: map[Platform]map[Flavour][]Asset{
		{"linux", "amd64"}:   {FlavourCPU: {{"linux64/chrome-headless-shell-linux64.zip", 131910365, "175781202ddace36fc99c5f7ea3d610bb43a6e0bebe318ac61fd4480b0d3f693"}}},
		{"linux", "arm64"}:   {FlavourCPU: {{"linux-arm64/chrome-headless-shell-linux-arm64.zip", 130026028, "d5ab64c278bdc6902aa45101a5b35901436e6f1334c4792a5272a1f1976f1359"}}},
		{"darwin", "arm64"}:  {FlavourCPU: {{"mac-arm64/chrome-headless-shell-mac-arm64.zip", 105776399, "ecc6d4de24a3b0319fd1c6b7c284d05c6798ce4649c4b74a7d657fd6ad1b4c3b"}}},
		{"windows", "amd64"}: {FlavourCPU: {{"win64/chrome-headless-shell-win64.zip", 130024795, "634e2d077112b1e86f8cdea50aaecd6c47e53c247009fe9c200c54aa281f2ea2"}}},
	},
}

func init() { Releases[KindChromium] = chromiumRelease }
